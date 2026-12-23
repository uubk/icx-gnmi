package plan_test

import (
	"reflect"
	"testing"

	"github.com/uubk/gnxi-kit/v2/cli/plan"
	"github.com/uubk/icx-gnmi/v2/fastiron"
)

// The plans for changes of the configurations composed from the manuals.
func TestPlanComposed(t *testing.T) {
	const (
		acls   = "../fastiron/testdata/manual/acl-management.conf"
		ospf   = "../fastiron/testdata/manual/ospf-tunnels.conf"
		auth   = "../fastiron/testdata/manual/port-authentication.conf"
		deny10 = "access-list 10 deny 198.51.100.0 0.0.0.255 log"
		any10  = "access-list 10 permit any"
		host11 = "access-list 10 permit host 192.0.2.11"
	)
	cases := []struct {
		name, file string
		// edit is pairs of old and new text in the file.
		edit []string
		// want is the plan from the file to the edited text, back the plan
		// the other way.
		want, back []string
	}{
		{
			// A rule goes in only at the end of a list: the rules after it
			// go and come back.
			name: "insert a rule into a numbered access list", file: acls,
			edit: []string{deny10, host11 + "\n" + deny10},
			want: []string{"no " + any10, "no " + deny10, host11, deny10, any10},
			back: []string{"no " + any10, "no " + deny10, "no " + host11, deny10, any10},
		},
		{
			name: "append a rule to a named access list", file: acls,
			edit: []string{" deny any\n", " deny any\n permit host 192.0.2.21\n"},
			want: []string{"ip access-list standard mgmt-hosts", "permit host 192.0.2.21", "exit"},
			back: []string{"ip access-list standard mgmt-hosts", "no permit host 192.0.2.21", "exit"},
		},
		{
			name: "attach an access list the other way", file: acls,
			edit: []string{"ip access-group 10 in", "ip access-group 10 out"},
			want: []string{"interface ve 30", "no ip access-group 10 in", "ip access-group 10 out", "exit"},
			back: []string{"interface ve 30", "no ip access-group 10 out", "ip access-group 10 in", "exit"},
		},
		{
			name: "move an interface to another OSPF area", file: ospf,
			edit: []string{" ip ospf area 0\n ip ospf cost 10\n", " ip ospf area 2\n ip ospf cost 10\n"},
			want: []string{"interface ve 10", "no ip ospf area 0", "ip ospf area 2", "exit"},
			back: []string{"interface ve 10", "no ip ospf area 2", "ip ospf area 0", "exit"},
		},
		{
			name: "make an area a stub", file: ospf,
			edit: []string{" area 2\n", " area 2 stub 3\n"},
			want: []string{"router ospf", "no area 2", "area 2 stub 3", "exit"},
			back: []string{"router ospf", "no area 2 stub 3", "area 2", "exit"},
		},
		{
			name: "turn a GRE tunnel into an IPv6 one", file: ospf,
			edit: []string{"tunnel mode gre ip", "tunnel mode ipv6ip"},
			want: []string{"interface tunnel 1", "no tunnel mode gre ip", "tunnel mode ipv6ip", "exit"},
			back: []string{"interface tunnel 1", "no tunnel mode ipv6ip", "tunnel mode gre ip", "exit"},
		},
		{
			name: "remove a tunnel", file: ospf,
			edit: []string{"interface tunnel 2\n port-name ManualTunnel1\n", "interface tunnel 3\n port-name ManualTunnel1\n"},
			want: []string{"no interface tunnel 2", "interface tunnel 3", "port-name ManualTunnel1", "tunnel mode ipv6ip",
				"tunnel source ethernet 1/1/9", "tunnel destination 198.51.100.6", "ipv6 address 2001:db8:11::1/64",
				"ipv6 address 2001:db8:12::1/64", "ipv6 ospf area 0", "exit"},
			back: []string{"no interface tunnel 3", "interface tunnel 2", "port-name ManualTunnel1", "tunnel mode ipv6ip",
				"tunnel source ethernet 1/1/9", "tunnel destination 198.51.100.6", "ipv6 address 2001:db8:11::1/64",
				"ipv6 address 2001:db8:12::1/64", "ipv6 ospf area 0", "exit"},
		},
		{
			name: "enable 802.1X on another port", file: auth,
			edit: []string{"dot1x enable ethe 1/1/11 ethe 1/1/24", "dot1x enable ethe 1/1/11 to 1/1/12 ethe 1/1/24"},
			want: []string{"authentication", "dot1x enable ethe 1/1/12", "exit"},
			back: []string{"authentication", "no dot1x enable ethe 1/1/12", "exit"},
		},
		{
			name: "change the RADIUS key", file: auth,
			edit: []string{"radius-server key 1 $-ndUno", "radius-server key 2 $Z2xvcmlh"},
			want: []string{"radius-server key 2 $Z2xvcmlh"},
			back: []string{"radius-server key 1 $-ndUno"},
		},
		{
			name: "take the dual-mode VLAN off a port", file: auth,
			edit: []string{" dual-mode  100\n", " dual-mode\n"},
			want: []string{"interface ethernet 1/1/24", "no dual-mode 100", "dual-mode", "exit"},
			back: []string{"interface ethernet 1/1/24", "no dual-mode", "dual-mode 100", "exit"},
		},
	}
	root := fastiron.Grammar()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			text := readFile(t, c.file)
			from, to := parse(t, text), parse(t, replaced(t, text, c.edit...))
			for _, dir := range []struct {
				name string
				want []string
				p    func() (plan.Plan, error)
			}{
				{"there", c.want, func() (plan.Plan, error) { return plan.New(root, from, to) }},
				{"back", c.back, func() (plan.Plan, error) { return plan.New(root, to, from) }},
			} {
				p, err := dir.p()
				if err != nil {
					t.Fatalf("%s: New: %v", dir.name, err)
				}
				if got := lines(p); !reflect.DeepEqual(got, dir.want) {
					t.Errorf("%s:\n got %q\nwant %q", dir.name, got, dir.want)
				}
			}
		})
	}
}
