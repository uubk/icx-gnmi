package sim

import (
	"strings"
	"testing"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/icx-gnmi/v2/fastiron"
)

func TestSubMode(t *testing.T) {
	cases := []struct {
		cmd  string
		mode string
		ok   bool
	}{
		{"interface ve 10", "config-vif-10", true},
		{"interface ethernet 1/3/1", "config-if-e1000-1/3/1", true},
		{"interface ethe 11", "config-if-e1000-11", true},
		{"vlan 5", "config-vlan-5", true},
		{"vlan 1 name DEFAULT-VLAN by port", "config-vlan-1", true},
		{"hostname sw", "", false},
		{"interface ve", "", false},
		{"vlan", "", false},
	}
	for _, c := range cases {
		mode, ok := subMode(c.cmd)
		if mode != c.mode || ok != c.ok {
			t.Errorf("subMode(%q) = %q, %v; want %q, %v", c.cmd, mode, ok, c.mode, c.ok)
		}
	}
}

// What a show command of state prints from is not the tree another
// session types configuration into.
func TestViewIsACopy(t *testing.T) {
	sw := &Switch{Hostname: "sw", RunningConfig: "interface ethernet 1/1/1\n port-name before\n!\nend\n", Grammar: fastiron.Grammar(),
		Ports: []string{"1/1/1"}, Oper: &Oper{}}
	v := sw.view()
	cur := sw.config().Cursor()
	for _, line := range []string{"interface ethernet 1/1/1", "port-name after", "disable"} {
		if _, err := cur.Line(line); err != nil {
			t.Fatal(err)
		}
	}
	if got := conf.Render(fastiron.Grammar(), v.tree); strings.Contains(got, "after") || strings.Contains(got, "disable") {
		t.Errorf("the view holds what was typed after it was taken:\n%s", got)
	}
	if p := sw.view().ports[0]; p.description != "after" || !p.disabled {
		t.Errorf("the next view: %+v", p)
	}
}
