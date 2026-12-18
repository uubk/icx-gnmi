package conformance

import (
	"strings"
	"testing"

	"github.com/uubk/icx-gnmi/v2/sim"
)

// A check that leaves lines the grammar does not read is undone by the
// removal of what it typed; where the switch refuses that too, the run
// stops with the guard left to reboot the switch.
func TestRestoreUndo(t *testing.T) {
	t.Parallel()
	// The banner as the grammar does not read it.
	unread := sim.Deviations{Reprint: map[string]string{"banner motd $": "banner motd ^C"}}
	cases := []struct {
		name      string
		responses map[string]sim.Response
		outcome   string
		guard     string
	}{
		{name: "undone", outcome: "complete", guard: "cancelled"},
		{name: "not undone", responses: map[string]sim.Response{"no banner motd": {Output: "Error - not now", Reject: true}},
			outcome: "stopped: ", guard: "left scheduled"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			sw := newSwitch(t)
			sw.Deviate, sw.Responses = unread, c.responses
			before := running(t, sw)
			rep, err := runOn(t.Context(), t, sw, testOptions(t.TempDir(), "known/banner-lines", "node/lldp/*"), nil)
			if !strings.HasPrefix(rep.Outcome, c.outcome) || !strings.HasPrefix(rep.Guard, c.guard) {
				t.Fatalf("outcome %q, guard %q, %v", rep.Outcome, rep.Guard, err)
			}
			if r := result(t, rep, knownID("banner-lines")); r.Status != Differs {
				t.Errorf("banner-lines %s", r.Status)
			}
			if c.guard != "cancelled" {
				if len(rep.Residue) == 0 {
					t.Error("no residue reported")
				}
				return
			}
			if !strings.Contains(strings.Join(rep.Notes, "\n"), "undoing the lines typed did") {
				t.Errorf("notes %q", rep.Notes)
			}
			if r := result(t, rep, "node/lldp/run/readback"); r.Status != Held {
				t.Errorf("the run does not go on: %s", r.Status)
			}
			backAtStart(t, sw, before, rep)
		})
	}
}
