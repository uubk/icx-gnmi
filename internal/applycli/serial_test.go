//go:build darwin || linux

package applycli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/cli/transcript"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

// The command as its command line states it, over a serial device: a
// pseudo-terminal to the console of a fake switch with the factory
// defaults, which someone left in config mode. It takes the configuration
// as JSON, reloads for jumbo, and saves.
func TestApplyOverSerialDevice(t *testing.T) {
	sw := newSwitch(t)
	console := sw.Console()
	console.Type("\renable\rconfigure terminal\rvlan 77 by port\rshow vl")
	pty, err := sim.OpenPTY(console.Attach())
	if err != nil {
		t.Skipf("no pseudo-terminal here: %v", err)
	}
	defer pty.Close()
	root := fastiron.Grammar()
	data, err := conf.MarshalJSON(fastiron.YANGModule(), root, parse(t, wantedText))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "wanted.json")
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatal(err)
	}
	o, err := parseFlags([]string{"-serial", pty.Path, "-save=true", "-reload=true", "-record", filepath.Join(dir, "record"), file}, os.Stderr)
	if err != nil {
		t.Fatal(err)
	}
	o.retry = 10 * time.Millisecond
	input, err := input(o.file, nil)
	if err != nil {
		t.Fatal(err)
	}
	desired, err := wanted(input, os.Stderr)
	if err != nil {
		t.Fatal(err)
	}
	dial, sopts, err := o.reach.Open(t.Context(), fastiron.Dialect())
	if err != nil {
		t.Fatal(err)
	}
	// Shorter than a switch needs, for the time the test takes, and as long
	// as the tests of session give: a pseudo-terminal answers within it
	// unless the machine stalls the test binary for longer.
	sopts.Settle = 500 * time.Millisecond
	var out strings.Builder
	if err := run(t.Context(), o, desired, dial, sopts, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	t.Log(out.String())
	pty.Close()
	if reloads(sw) != 1 || sw.Saves() != 2 {
		t.Errorf("%d reloads, %d saves; commands %q", reloads(sw), sw.Saves(), sw.Commands())
	}
	holds(t, "the running configuration", runningOf(t, sw))
	holds(t, "the saved configuration", sw.Saved())
	if strings.Contains(runningOf(t, sw), "vlan 77") {
		t.Error("the VLAN someone left stays")
	}
	if got := console.State(); got != sim.LoggedOut {
		t.Errorf("the console is left %s", got)
	}
	// The transcripts hold the sessions, without the secret typed.
	files, err := transcript.Files(filepath.Join(dir, "record"))
	if err != nil || len(files) < 2 {
		t.Fatalf("transcripts %v: %v", files, err)
	}
	for _, f := range files {
		text, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(text), "cl3ar-text") {
			t.Errorf("%s holds the secret", f)
		}
	}
}
