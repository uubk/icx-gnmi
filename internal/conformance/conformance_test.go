package conformance

import (
	"context"
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/gnxi-kit/v2/cli/transcript"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

// full makes TestSimHolds run every check, as a run on a switch does,
// rather than the subset (about 15 seconds, 150 with -race).
var full = flag.Bool("full", false, "run every check against the fake switch")

// The fake switch shares the model, so every check that runs holds there.
func TestSimHolds(t *testing.T) {
	t.Parallel()
	sw := newSwitch(t)
	sw.EnablePassword = "en4ble-pw"
	before := running(t, sw)
	patterns := subset
	if *full {
		patterns = nil
	}
	opts := session.Options{Dialect: fastiron.Dialect(), EnablePassword: sw.EnablePassword}
	o := testOptions(t.TempDir(), patterns...)
	rep, err := run(t.Context(), o, dialer(sw), opts, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	sameAnswers(t, o.out)
	if rep.Outcome != "complete" || rep.Guard != "cancelled" {
		t.Errorf("outcome %q, guard %q", rep.Outcome, rep.Guard)
	}
	held := 0
	for _, r := range rep.Results {
		switch r.Status {
		case Differs:
			t.Errorf("%s differs (%s)\nexpected:\n%s\nobserved:\n%s", r.ID, r.At, r.Expected, r.Observed)
		case Held:
			held++
		}
	}
	// Every named check that the switch can answer runs and holds.
	for _, k := range knownChecks {
		if k.never != "" || k.console {
			continue
		}
		for _, id := range append([]string{k.name}, k.ids...) {
			if len(k.ids) > 0 && id == k.name {
				continue
			}
			if r := result(t, rep, knownID(id)); r.Status != Held {
				t.Errorf("%s: %s %s", r.ID, r.Status, r.Reason)
			}
		}
	}
	t.Logf("%d checks, %d held", len(rep.Results), held)
	backAtStart(t, sw, before, rep)
}

// sameAnswers plays the transcripts of a run on a fake switch to one,
// with compareSim, and checks that it answers as recorded, uptimes aside.
// Every masked
// secret is sent as the same stand-in, so where the run typed a second,
// other secret for a value, the switch it plays to holds the same one:
// such a line may be answered otherwise, as may later lines of its
// transcript that depend on it.
func sameAnswers(t *testing.T, dir string) {
	t.Helper()
	c, err := compareRun(dir)
	if err != nil {
		t.Fatal(err)
	}
	masked := map[string]bool{}
	for _, d := range c.diffs {
		file, _, _ := strings.Cut(d.At, ":")
		if strings.Contains(d.Sent, transcript.Mask) {
			masked[file] = true
		}
		if !masked[file] && !maskedLinesOnly(d.Want, d.Got) {
			t.Errorf("%s after %q:\n  switch: %q\n  sim:    %q", d.At, strings.TrimSpace(d.Sent), d.Want, d.Got)
		} else {
			t.Logf("%s after %q differs with a masked secret", d.At, strings.TrimSpace(d.Sent))
		}
	}
}

// maskedLinesOnly reports whether a and b differ only in lines that print
// a secret masked: entries keyed by two secrets the fake switch got as one.
func maskedLinesOnly(a, b string) bool {
	var masks []string
	var walk func(n *conf.Node)
	walk = func(n *conf.Node) {
		if n.Secret && n.Mask != "" {
			masks = append(masks, n.Mask)
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(fastiron.Grammar())
	count := map[string]int{}
	for _, l := range strings.Split(a, "\n") {
		count[l]++
	}
	for _, l := range strings.Split(b, "\n") {
		count[l]--
	}
	for l, n := range count {
		if n != 0 && !slices.ContainsFunc(masks, func(m string) bool { return strings.Contains(l, m) }) {
			return false
		}
	}
	return true
}

// A switch that deviates from the model is reported by the check that
// looks at what deviates, and the run still gets it back.
func TestDeviationsDetected(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		dev      sim.Deviations
		patterns []string
		differ   []string
		held     []string
	}{
		{
			name: "a section printed elsewhere", dev: sim.Deviations{Last: []string{"/ntp"}},
			patterns: []string{"node/ntp/*"}, differ: []string{"read/order", "node/ntp/readback"},
			held: []string{"node/ntp/accept", "node/ntp/server/accept"},
		},
		{
			name: "a command overwrites where the grammar takes a removal first", dev: sim.Deviations{Overwrite: []string{"/vlan/router-interface"}},
			patterns: []string{"node/vlan/router-interface/*"}, differ: []string{"node/vlan/router-interface/change"},
			held: []string{"node/vlan/router-interface/accept", "node/vlan/router-interface/readback"},
		},
		{
			name: "IPv6 addresses abbreviated otherwise", dev: sim.Deviations{FullIPv6: true},
			patterns: []string{"known/ipv6-abbreviation"}, differ: []string{"known/ipv6-abbreviation", "read/render"},
			held: []string{"read/parse"},
		},
		{
			name: "a note on success", dev: sim.Deviations{Notes: map[string]string{"/ntp/server": "NTP server added"}},
			patterns: []string{"node/ntp/server/*"}, differ: []string{"node/ntp/server/output"},
			held: []string{"node/ntp/server/mode"},
		},
		{
			name: "another mode prompt", dev: sim.Deviations{Prompts: map[string]string{"/vlan": "config-vl-{id}"}},
			patterns: []string{"node/vlan/*"}, differ: []string{"node/vlan/mode", "node/vlan/tagged/mode"},
			held: []string{"node/vlan/readback", "node/vlan/tagged/readback", "node/vlan/tagged/accept"},
		},
		{
			name: "a derived entry does not appear", dev: sim.Deviations{Underived: true},
			patterns: []string{"known/bgp-cross-listing*"}, differ: []string{"known/bgp-cross-listing"},
			held: []string{"known/bgp-cross-listing-one-family"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			sw := newSwitch(t)
			sw.Deviate = c.dev
			before := running(t, sw)
			rep, err := runOn(t.Context(), t, sw, testOptions(t.TempDir(), c.patterns...), nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, id := range c.differ {
				if r := result(t, rep, id); r.Status != Differs {
					t.Errorf("%s: %s; want it to differ", id, r.Status)
				} else if len(r.Changes) == 0 && !strings.HasPrefix(id, "known/") {
					t.Errorf("%s differs without a grammar change", id)
				}
			}
			for _, id := range c.held {
				if r := result(t, rep, id); r.Status != Held {
					t.Errorf("%s: %s; want it held\n%s", id, r.Status, r.Observed)
				}
			}
			backAtStart(t, sw, before, rep)
		})
	}
}

// A run recorded against a switch plays back from its transcripts alone
// to the same report; a run that types otherwise is caught at the first
// line that differs.
func TestRecordReplay(t *testing.T) {
	t.Parallel()
	patterns := []string{"known/login", "known/reload-*", "known/secret-mask-*", "known/exit-privileged", "node/vlan/name/*", "node/hostname/*"}
	sw := newSwitch(t)
	sw.EnablePassword = "en4ble-pw"
	recorded := testOptions(t.TempDir(), patterns...)
	opts := session.Options{Dialect: fastiron.Dialect(), EnablePassword: sw.EnablePassword}
	first, err := run(t.Context(), recorded, dialer(sw), opts, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	files, err := transcript.Files(filepath.Join(recorded.out, transcriptsDir))
	if err != nil || len(files) < 3 {
		t.Fatalf("transcripts %v, %v", files, err)
	}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{sw.EnablePassword, "conftest-pw"} {
			if strings.Contains(string(data), secret) {
				t.Errorf("%s holds the secret %q", f, secret)
			}
		}
	}

	replay := func(t *testing.T, o options) (*Report, []*transcript.Replay, error) {
		var mu sync.Mutex
		var played []*transcript.Replay
		dial := func(context.Context) (io.ReadWriteCloser, error) {
			mu.Lock()
			defer mu.Unlock()
			if len(played) == len(files) {
				return nil, errors.New("the recording has no more sessions")
			}
			r, err := transcript.Open(files[len(played)])
			played = append(played, r)
			return r, err
		}
		rep, err := run(t.Context(), o, dial, opts, io.Discard)
		return rep, played, err
	}

	t.Run("the same run", func(t *testing.T) {
		t.Parallel()
		o := recorded
		o.out = t.TempDir()
		second, played, err := replay(t, o)
		if err != nil {
			t.Fatal(err)
		}
		if len(played) != len(files) {
			t.Errorf("%d sessions played of %d", len(played), len(files))
		}
		for _, p := range played {
			if p.Err() != nil || !p.Done() {
				t.Errorf("replay: %v, done %t", p.Err(), p.Done())
			}
		}
		if len(first.Results) != len(second.Results) {
			t.Fatalf("%d results, recorded %d", len(second.Results), len(first.Results))
		}
		for i, r := range first.Results {
			s := second.Results[i]
			if r.ID != s.ID || r.Status != s.Status || r.Expected != s.Expected || r.Observed != s.Observed || r.At != s.At {
				t.Errorf("result %d: recorded %+v\nreplayed %+v", i, r, s)
			}
		}
	})
	t.Run("another run", func(t *testing.T) {
		t.Parallel()
		o := recorded
		o.out = t.TempDir()
		o.set.TestPorts = []string{"1/2/9"}
		o.set.Select.Patterns = []string{"node/vlan/tagged/*"}
		_, played, _ := replay(t, o)
		var m *transcript.Mismatch
		if !slicesContainsFunc(played, func(p *transcript.Replay) bool { return errors.As(p.Err(), &m) }) {
			t.Errorf("no mismatch reported")
		}
	})
}

func slicesContainsFunc[T any](s []T, f func(T) bool) bool {
	for _, v := range s {
		if f(v) {
			return true
		}
	}
	return false
}

func selected(t *testing.T, patterns ...string) []*unit {
	t.Helper()
	s := selection{Patterns: patterns}
	var out []*unit
	for _, u := range catalogue(newSwitch(t).Grammar) {
		if s.selects(u) {
			out = append(out, u)
		}
	}
	return out
}

// No line any check types changes what the management session depends on.
func TestExclusionsUntouched(t *testing.T) {
	t.Parallel()
	sw := newSwitch(t)
	start := capture(t)
	rep, err := runOn(t.Context(), t, sw, testOptions(t.TempDir(),
		"node/vlan/*", "node/interface/ve/*", "node/ip/route/*", "node/username/*", "node/router/bgp/vrf-address-family/*",
		"known/vrf-forwarding*", "known/router-interface-removal", "known/no-vrf-side-effect", "known/hostname-prompt"), nil)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, x := range rep.Excluded {
		paths = append(paths, x.Path)
	}
	for _, want := range []string{"/interface/ve[id=1]", "/vlan[id=1]", "/ip/route[next-hop=198.51.100.1][prefix=0.0.0.0/0]", "/username[name=root]", "/aaa"} {
		if !slicesContainsFunc(paths, func(p string) bool { return p == want }) {
			t.Errorf("%s is not excluded; excluded: %v", want, paths)
		}
	}
	base, _ := conf.Parse(sw.Grammar, start)
	base = conf.Normalize(sw.Grammar, base)
	lines := 0
	changedLines(t, sw, start, func(l sim.Line, now conf.Tree) {
		lines++
		for _, c := range conf.Diff(sw.Grammar, base, conf.Normalize(sw.Grammar, now)) {
			for _, x := range rep.Excluded {
				if x.covers(c.Path) {
					t.Errorf("%q (in %s) changes %s, which is excluded", l.Text, l.Mode, conf.FormatPath(c.Path))
				}
			}
		}
	})
	if lines < 100 {
		t.Errorf("only %d lines typed", lines)
	}
}

// The transcripts of a run played to the fake switch show where it answers
// otherwise than the recorded switch.
func TestCompareSim(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		dev  sim.Deviations
		want string
	}{
		{"the same switch", sim.Deviations{}, "0 answers differ"},
		{"a switch with another prompt", sim.Deviations{Prompts: map[string]string{"/vlan": "config-vl-{id}"}}, "config-vl-"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			sw := newSwitch(t)
			sw.Deviate = c.dev
			// The reload check and the exit check open a second session
			// while the first is open; the host name check makes the
			// switch pick a name.
			o := testOptions(t.TempDir(), "node/vlan/name/*", "known/reload-*", "known/exit-privileged", "node/hostname/*")
			if _, err := runOn(t.Context(), t, sw, o, nil); err != nil {
				t.Fatal(err)
			}
			var out strings.Builder
			if err := compareSim(o.out, &out); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out.String(), c.want) {
				t.Errorf("compare:\n%s\nwant %q", out.String(), c.want)
			}
		})
	}
}
