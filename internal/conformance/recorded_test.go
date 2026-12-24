package conformance

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/gnxi-kit/v2/cli/transcript"
	"github.com/uubk/icx-gnmi/v2/fastiron"
)

// knownRun is the recording, anonymised, of "-kind known -new-only" on the
// ICX6430 of the capture, with test ports 1/1/4 to 1/1/6 and a guard of 30
// minutes, which ends after known/banner-lines, where that run stopped.
const knownRun = "testdata/icx6430-known"

// knownRunDir lays the recording out as the run directory it came from.
func knownRunDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files, err := filepath.Glob(filepath.Join(knownRun, "*"+transcript.Suffix))
	if err != nil || len(files) == 0 {
		t.Fatalf("recording: %v, %v", files, err)
	}
	copies := map[string]string{runningFile: switchImageCapture, versionFile: switchImageVersion, portsFile: switchImagePorts}
	for _, f := range files {
		copies[filepath.Join(transcriptsDir, filepath.Base(f))] = f
	}
	if err := os.MkdirAll(filepath.Join(dir, transcriptsDir), 0o700); err != nil {
		t.Fatal(err)
	}
	for to, from := range copies {
		if err := os.WriteFile(filepath.Join(dir, to), []byte(readFile(t, from)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// The fake switch answers every line of the recording as the ICX6430 did,
// but where it is known not to.
func TestKnownRunOnSim(t *testing.T) {
	t.Parallel()
	c, err := compareRun(knownRunDir(t))
	if err != nil {
		t.Fatal(err)
	}
	// Answers the fake switch is known to give otherwise.
	known := map[string]string{
		"001.transcript:36":   "its table of show interfaces brief is made up",
		"001.transcript:2112": "it words the refusal of a VLAN id out of range otherwise",
		"001.transcript:4355": "its show version is a file with the uptime of another read",
		"001.transcript:8054": "it encrypts a key otherwise",
		"001.transcript:8289": "it encrypts a key otherwise",
	}
	for _, d := range c.diffs {
		switch {
		case known[d.At] != "":
			t.Logf("%s differs: %s", d.At, known[d.At])
			delete(known, d.At)
		case digitless(d.Want) == digitless(d.Got):
			// The time left of a reload: the fake switch plays faster.
		default:
			t.Errorf("%s after %q:\n  switch: %q\n  sim:    %q", d.At, d.Sent, d.Want, d.Got)
		}
	}
	for at, why := range known {
		t.Errorf("%s does not differ, though %s", at, why)
	}
}

// The recording, played back to the run, gives the verdicts of the switch
// up to the first line the run types otherwise than the recording.
func TestKnownRunReplay(t *testing.T) {
	t.Parallel()
	dir := knownRunDir(t)
	files, err := transcript.Files(filepath.Join(dir, transcriptsDir))
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	played := 0
	dial := func(context.Context) (io.ReadWriteCloser, error) {
		mu.Lock()
		defer mu.Unlock()
		if played == len(files) {
			return nil, errors.New("the recording has no more sessions")
		}
		played++
		return transcript.Open(files[played-1])
	}
	o := options{lab: true, preview: true, out: t.TempDir(), set: settings{
		Switch: switchImageAddress, Addresses: []string{switchImageAddress}, Peers: []string{"198.51.100.111"},
		TestPorts: portsInUse, Guard: defaultGuard, Select: selection{Kinds: []string{kindKnown}, NewOnly: true},
	}}
	rep, _ := run(t.Context(), o, dial, session.Options{Dialect: fastiron.Dialect()}, io.Discard)
	if rep == nil {
		t.Fatal("no report")
	}
	cases := []struct {
		id     string
		status Status
	}{
		{"reload-after", Held}, {"reload-across-sessions", Held}, {"reload-cancel-none", Held}, {"reload-show", Held},
		{"exec-error", Held}, {"absent-removal", Held}, {"rejected-block", Held}, {"bang-line", Held},
		{"exit-privileged", Held}, {"long-line-echo", Held}, {"uptime", Held},
		// Its VLAN takes the test ports out of VLANs 3 and 5.
		{"port-list-form", NotRun},
	}
	for _, c := range cases {
		if r := result(t, rep, knownID(c.id)); r.Status != c.status {
			t.Errorf("%s %s; want %s\n%s%s", c.id, r.Status, c.status, r.Reason, r.Observed)
		}
	}
}

// The run of the recording, on a fake switch that answers as the ICX6430
// did (TestKnownRunOnSim), runs to its end: every check that runs holds.
func TestKnownRunOnSwitchImage(t *testing.T) {
	t.Parallel()
	sw := switchImage(t)
	before := running(t, sw)
	o := options{lab: true, preview: true, out: t.TempDir(), set: settings{
		Switch: switchImageAddress, Addresses: []string{switchImageAddress}, Peers: []string{"198.51.100.111"},
		TestPorts: portsInUse, Guard: defaultGuard, Select: selection{Kinds: []string{kindKnown}, NewOnly: true},
	}}
	rep, err := runOn(t.Context(), t, sw, o, nil)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Outcome != "complete" || rep.Guard != "cancelled" {
		t.Errorf("outcome %q, guard %q", rep.Outcome, rep.Guard)
	}
	held := 0
	for _, r := range rep.Results {
		switch {
		case r.Kind != kindKnown:
		case r.Status == Held:
			held++
		case r.Status == Differs:
			t.Errorf("%s differs (%s)\nexpected:\n%s\nobserved:\n%s", r.ID, r.At, r.Expected, r.Observed)
		default:
			t.Logf("%s not run: %s", r.ID, r.Reason)
		}
	}
	t.Logf("%d known checks held", held)
	backAtStart(t, sw, before, rep)
}
