//go:build darwin || linux

package conformance

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

// A run as the command line states it, over a serial device: a
// pseudo-terminal to the console of the fake switch, which someone left
// at a paged display behind a login.
func TestRunOverSerialDevice(t *testing.T) {
	t.Parallel()
	sw := newSwitch(t)
	sw.ConsoleUser, sw.ConsolePassword = "exampleCo-admin", "c0nsole-pw"
	before := running(t, sw)
	console := sw.Console()
	console.Type("\r" + sw.ConsoleUser + "\r" + sw.ConsolePassword + "\renable\rshow running-config\r")
	pty, err := sim.OpenPTY(console.Attach())
	if err != nil {
		t.Skipf("no pseudo-terminal here: %v", err)
	}
	defer pty.Close()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "console-password"), []byte(sw.ConsolePassword+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	o, err := parseFlags([]string{
		"-serial", pty.Path, "-user", sw.ConsoleUser, "-secrets", dir, "-password-secret", "console-password",
		"-lab-switch", "-out", filepath.Join(dir, "run"), "-test-ports", strings.Join(testPorts, ","),
		"-select", "known/login,known/console-*,known/exec-error,known/exit-privileged,known/reload-*,known/unsolicited-output,node/vlan/name/*,node/ip/ssh/*",
	}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if o.reach.CommandTimeout != 2*time.Minute {
		t.Errorf("a command may take %v over the console", o.reach.CommandTimeout)
	}
	dial, sopts, err := o.reach.Open(t.Context(), fastiron.Dialect())
	if err != nil {
		t.Fatal(err)
	}
	// Shorter than a switch needs, for the time the test takes, and as long
	// as the tests of session give: a pseudo-terminal answers within it
	// unless the machine stalls the test binary for longer.
	sopts.Settle = 500 * time.Millisecond
	rep, err := run(t.Context(), o, dial, sopts, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Outcome != "complete" || rep.Guard != "cancelled" {
		t.Errorf("outcome %q, guard %q", rep.Outcome, rep.Guard)
	}
	held, ssh := 0, 0
	for _, r := range rep.Results {
		switch r.Status {
		case Differs:
			t.Errorf("%s differs (%s)\nexpected:\n%s\nobserved:\n%s", r.ID, r.At, r.Expected, r.Observed)
		case Held:
			held++
			if strings.HasPrefix(r.ID, "node/ip/ssh/") {
				ssh++
			}
		}
	}
	if ssh == 0 {
		t.Error("no check of ip ssh held: over the console it is not excluded")
	}
	for _, id := range []string{"known/login", "known/console-login", "known/console-logout", "known/reload-after"} {
		if r := result(t, rep, id); r.Status != Held {
			t.Errorf("%s: %s %s", r.ID, r.Status, r.Reason)
		}
	}
	t.Logf("%d checks, %d held", len(rep.Results), held)
	pty.Close()
	if got := console.State(); got != sim.LoggedOut {
		t.Errorf("after the run the console is %s", got)
	}
	backAtStart(t, sw, before, rep)
}
