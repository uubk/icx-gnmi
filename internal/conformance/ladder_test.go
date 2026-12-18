package conformance

import (
	"strings"
	"testing"

	"github.com/uubk/icx-gnmi/v2/sim"
)

// Where the switch keeps what a check made after the grammar's removal,
// the way back tries other removal forms: a shorter one, the one the
// switch prints, a longer one it prints; it records the one that works,
// and the run stops where none does.
func TestRemovalLadder(t *testing.T) {
	t.Parallel()
	const refused = "Error - not now"
	cases := []struct {
		name  string
		units string
		dev   sim.Deviations
		// form is the removal form found, empty where none works.
		form string
	}{
		{name: "shorter", units: "node/mac-age-time/*", form: "no mac-age",
			dev: sim.Deviations{Refuse: map[string]string{"no mac-age 500": refused}, Alias: map[string]string{"no mac-age": "no mac-age 500"}}},
		{name: "as printed", units: "node/mac-age-time/*", form: "no mac-age 500 seconds",
			dev: sim.Deviations{Refuse: map[string]string{"no mac-age 500": refused}, Reprint: map[string]string{"mac-age 500": "mac-age 500 seconds"},
				Alias: map[string]string{"no mac-age 500 seconds": "no mac-age 500"}}},
		{name: "longer, as printed", units: "node/snmp-server/host/readback", form: "no snmp-server host 198.51.100.163 version v1",
			dev: sim.Deviations{Refuse: map[string]string{"no snmp-server host 198.51.100.163": refused}}},
		{name: "none", units: "node/mac-age-time/*",
			dev: sim.Deviations{Refuse: map[string]string{"no mac-age 500": refused}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			sw := newSwitch(t)
			sw.Deviate = c.dev
			before := running(t, sw)
			rep, err := runOn(t.Context(), t, sw, testOptions(t.TempDir(), c.units), nil)
			if c.form == "" {
				if !strings.HasPrefix(rep.Outcome, "stopped: ") || !strings.HasPrefix(rep.Guard, "left scheduled") || len(rep.Residue) == 0 {
					t.Fatalf("outcome %q, guard %q, residue %q, %v", rep.Outcome, rep.Guard, rep.Residue, err)
				}
				n := 0
				for _, l := range sw.Lines() {
					if strings.HasPrefix(l.Text, "no mac-age") {
						n++
					}
				}
				if n > maxRemovalTries+8 {
					t.Errorf("%d removals typed", n)
				}
				return
			}
			if rep.Outcome != "complete" || rep.Guard != "cancelled" {
				t.Fatalf("outcome %q, guard %q, %v\n%s", rep.Outcome, rep.Guard, err, strings.Join(rep.Notes, "\n"))
			}
			found := false
			for _, ch := range rep.Changes {
				found = found || (ch.What == changeRemoval && strings.Contains(ch.Detail, "\""+c.form+"\" took it away"))
			}
			if !found {
				t.Errorf("no removal form %q among the changes %v", c.form, rep.Changes)
			}
			backAtStart(t, sw, before, rep)
		})
	}
}

// The ladder types no form whose words begin a line the starting
// configuration holds in the same block.
func TestRemovalFormSpares(t *testing.T) {
	t.Parallel()
	r := &runner{base: observed{text: "vlan 5 by port\n untagged ethe 1/1/4\n spanning-tree\n!\nsnmp-server host 192.0.2.32 version v3 priv user\nmac-age 300\n"}}
	cases := []struct {
		context []string
		line    string
		spares  bool
	}{
		{nil, "no snmp-server host 192.0.2.32", true},
		{nil, "no snmp-server host 192.0.2.33", false},
		{nil, "no mac-age", true},
		{nil, "no spanning-tree", false},
		{[]string{"vlan 5 by port"}, "no spanning-tree", true},
		{[]string{"vlan 6 by port"}, "no spanning-tree", false},
		{[]string{"vlan 5 by port"}, "no untagged ethe 1/1/5", false},
	}
	for _, c := range cases {
		if got := r.startHolds(removalForm{context: c.context, line: c.line}); got != c.spares {
			t.Errorf("%q in %q: %v, want %v", c.line, c.context, got, c.spares)
		}
	}
}
