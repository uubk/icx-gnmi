package conformance

import (
	"context"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

const testDevice = "/dev/ttyUSB0"

// consoleOptions are those of a run over the serial console: no address.
func consoleOptions(dir string, patterns ...string) options {
	return options{
		lab: true, out: dir,
		set: settings{Switch: testDevice, Serial: testDevice, TestPorts: testPorts, Guard: defaultGuard, Select: selection{Patterns: patterns}},
	}
}

// consoleDialer attaches a stream to the console of sw for each session.
func consoleDialer(sw *sim.Switch) func(context.Context) (io.ReadWriteCloser, error) {
	return func(context.Context) (io.ReadWriteCloser, error) { return sw.Console().Attach(), nil }
}

// notOverConsole are the named checks a run over the console does not make.
var notOverConsole = map[string]string{
	"ssh": "serial console", "hostname-elsewhere": oneSession, "reload-across-sessions": oneSession,
}

// The run over the serial console of the fake switch holds as the one over
// SSH does: from a console someone left in config mode behind a login, with
// one session, without the exclusions that protect a session over the
// network, and it leaves the console logged out.
func TestSimHoldsOverConsole(t *testing.T) {
	t.Parallel()
	sw := newSwitch(t)
	sw.EnablePassword = "en4ble-pw"
	sw.ConsoleUser, sw.ConsolePassword = "exampleCo-admin", "c0nsole-pw"
	before := running(t, sw)
	console := sw.Console()
	defer console.Close()
	console.Type("\r" + sw.ConsoleUser + "\r" + sw.ConsolePassword + "\renable\r" + sw.EnablePassword + "\rconfigure terminal\rinterface ethernet 1/1/5\rport-na")
	if got := console.State(); !strings.HasPrefix(got, "config-if-") {
		t.Fatalf("the console starts in %s", got)
	}
	patterns := append(slices.Clone(subset), "node/ip/ssh/*", "node/global-stp/*", "node/port-security/*", "node/logging/*", "node/aaa/*")
	if *full {
		patterns = nil
	}
	opts := session.Options{Dialect: fastiron.Dialect(), EnablePassword: sw.EnablePassword, Console: &session.Console{User: sw.ConsoleUser, Password: sw.ConsolePassword}}
	o := consoleOptions(t.TempDir(), patterns...)
	rep, err := run(t.Context(), o, consoleDialer(sw), opts, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Outcome != "complete" || rep.Guard != "cancelled" {
		t.Errorf("outcome %q, guard %q", rep.Outcome, rep.Guard)
	}
	for _, r := range rep.Results {
		if r.Status == Differs {
			t.Errorf("%s differs (%s)\nexpected:\n%s\nobserved:\n%s", r.ID, r.At, r.Expected, r.Observed)
		}
	}
	for _, k := range knownChecks {
		if k.never != "" {
			continue
		}
		for _, id := range append([]string{k.name}, k.ids...) {
			if len(k.ids) > 0 && id == k.name {
				continue
			}
			r := result(t, rep, knownID(id))
			if why, not := notOverConsole[id]; not {
				if r.Status != NotRun || !strings.Contains(r.Reason, why) {
					t.Errorf("%s: %s %s, want it not run: %s", r.ID, r.Status, r.Reason, why)
				}
			} else if r.Status != Held {
				t.Errorf("%s: %s %s", r.ID, r.Status, r.Reason)
			}
		}
	}
	// What protects a session over the network runs; what decides how the
	// console logs in, and what makes it print unasked, does not.
	ran := func(prefix string) (held, excluded int) {
		for _, r := range rep.Results {
			if strings.HasPrefix(r.ID, prefix) {
				switch {
				case r.Status == Held:
					held++
				case strings.Contains(r.Reason, "is excluded"):
					excluded++
				}
			}
		}
		return held, excluded
	}
	for _, p := range []string{"node/ip/ssh/", "node/global-stp/", "node/port-security/", "node/logging/buffered"} {
		if held, excluded := ran(p); held == 0 || excluded > 0 {
			t.Errorf("%s: %d checks held, %d excluded", p, held, excluded)
		}
	}
	for _, p := range []string{"node/logging/console/", "node/aaa/"} {
		if held, excluded := ran(p); held > 0 || excluded == 0 {
			t.Errorf("%s: %d checks held, %d excluded", p, held, excluded)
		}
	}
	if got := console.State(); got != sim.LoggedOut {
		t.Errorf("after the run the console is %s", got)
	}
	if slices.ContainsFunc(sw.Lines(), func(l sim.Line) bool { return strings.HasPrefix(l.Text, "port-na") }) {
		t.Error("the run ran the line left half typed")
	}
	backAtStart(t, sw, before, rep)
}

// The checks of a port's "disable" hold over a console that prints what an
// ICX6430 prints for it: a log message in the answer, and a notice with
// its log message before the echo of the next line.
func TestDisableHoldsOverConsoleWithNotices(t *testing.T) {
	t.Parallel()
	const checks = "node/interface/ethernet/disable/"
	sw := newSwitch(t)
	sw.ConsoleNotices = true
	before := running(t, sw)
	defer sw.Console().Close()
	rep, err := run(t.Context(), consoleOptions(t.TempDir(), checks+"*"), consoleDialer(sw), session.Options{Dialect: fastiron.Dialect(), Console: &session.Console{}}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Outcome != "complete" {
		t.Errorf("outcome %q", rep.Outcome)
	}
	held := 0
	for _, r := range rep.Results {
		switch {
		case r.Status == Differs:
			t.Errorf("%s differs (%s)\nexpected:\n%s\nobserved:\n%s", r.ID, r.At, r.Expected, r.Observed)
		case r.Status == Held && strings.HasPrefix(r.ID, checks):
			held++
		}
	}
	if held == 0 {
		t.Errorf("no check of %s* held", checks)
	}
	if !slices.ContainsFunc(sw.Lines(), func(l sim.Line) bool { return l.Text == "disable" && strings.HasPrefix(l.Mode, "config-if-") }) {
		t.Error("the run disabled no port, so the console printed no notice")
	}
	backAtStart(t, sw, before, rep)
}

// The transcripts of a run over a console that was logged out play back on
// the console of a fake switch with the same answers.
func TestCompareSimConsole(t *testing.T) {
	t.Parallel()
	sw := newSwitch(t)
	sw.EnablePassword = "en4ble-pw"
	sw.ConsoleUser, sw.ConsolePassword = "exampleCo-admin", "c0nsole-pw"
	defer sw.Console().Close()
	opts := session.Options{Dialect: fastiron.Dialect(), EnablePassword: sw.EnablePassword, Console: &session.Console{User: sw.ConsoleUser, Password: sw.ConsolePassword}}
	o := consoleOptions(t.TempDir(), "known/login", "known/console-*", "known/reload-*", "known/exit-privileged", "node/vlan/name/*", "node/hostname/*")
	rep, err := run(t.Context(), o, consoleDialer(sw), opts, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Outcome != "complete" {
		t.Errorf("outcome %q", rep.Outcome)
	}
	sameAnswers(t, o.out)
}
