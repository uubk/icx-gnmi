package plan_test

import (
	"reflect"
	"testing"

	"github.com/uubk/gnxi-kit/v2/cli/plan"
	"github.com/uubk/icx-gnmi/v2/fastiron"
)

// formsBase holds lines whose forms the ICX6430 showed: SNMP hosts keyed
// by address and version, SNMP groups keyed by their security level too,
// lines of a DHCP pool that add addresses, values
// typed over the old, RSTP settings of a port, a RADIUS host that keeps its
// key, NTP's server off.
const formsBase = `ver 08.0.30uT7f3
vlan 10 by port
 tagged ethe 1/1/1 to 1/1/2
 spanning-tree 802-1w
 spanning-tree 802-1w priority 8192
 spanning-tree 802-1w ethe 1/1/1 admin-edge-port
!
mac-age 500
ntp
 disable serve
!
ip dhcp-server pool users
 dhcp-default-router 192.0.2.1
 lease 1 0 0
 network 192.0.2.0 255.255.255.0
!
radius-server host 192.0.2.40 auth-port 1645 acct-port 1646 default key 2 $ZW5jcnlwdGVkLWtleQ
snmp-server host 192.0.2.162 version v1
snmp-server group conftest v1
snmp-server group conftest v3 noauth
`

func TestPlanForms(t *testing.T) {
	const (
		vlan10 = "vlan 10 by port"
		pool   = "ip dhcp-server pool users"
	)
	cases := []struct {
		name string
		// edit is pairs of old and new text in formsBase.
		edit       []string
		want, back []string
	}{
		{
			name: "an SNMP host of another version at the same address",
			edit: []string{"version v1\n", "version v1\nsnmp-server host 192.0.2.162 version v2c\n"},
			want: []string{"snmp-server host 192.0.2.162 version v2c"},
			back: []string{"no snmp-server host 192.0.2.162 version v2c"},
		},
		{
			// A removal leaves version v1 out.
			name: "remove an SNMP host of v1",
			edit: []string{"snmp-server host 192.0.2.162 version v1\n", ""},
			want: []string{"no snmp-server host 192.0.2.162"},
			back: []string{"snmp-server host 192.0.2.162 version v1"},
		},
		{
			name: "an SNMP group at another security level",
			edit: []string{"v3 noauth\n", "v3 noauth\nsnmp-server group conftest v3 auth\n"},
			want: []string{"snmp-server group conftest v3 auth"},
			back: []string{"no snmp-server group conftest v3 auth"},
		},
		{
			name: "remove an SNMP group of v1",
			edit: []string{"snmp-server group conftest v1\n", ""},
			want: []string{"no snmp-server group conftest v1"},
			back: []string{"snmp-server group conftest v1"},
		},
		{
			name: "add a default router to a pool",
			edit: []string{"dhcp-default-router 192.0.2.1", "dhcp-default-router 192.0.2.1 192.0.2.2"},
			want: []string{pool, "dhcp-default-router 192.0.2.2", "exit"},
			back: []string{pool, "no dhcp-default-router 192.0.2.2", "exit"},
		},
		{
			name: "replace the default router of a pool",
			edit: []string{"dhcp-default-router 192.0.2.1", "dhcp-default-router 192.0.2.2"},
			want: []string{pool, "no dhcp-default-router 192.0.2.1", "dhcp-default-router 192.0.2.2", "exit"},
			back: []string{pool, "no dhcp-default-router 192.0.2.2", "dhcp-default-router 192.0.2.1", "exit"},
		},
		{
			name: "deploy a pool",
			edit: []string{" network 192.0.2.0 255.255.255.0\n", " network 192.0.2.0 255.255.255.0\n deploy\n"},
			want: []string{pool, "deploy", "exit"},
			back: []string{pool, "no deploy", "exit"},
		},
		{
			name: "a new pool, deployed after its network",
			edit: []string{"!\nradius-server", "!\nip dhcp-server pool guests\n network 198.51.100.0 255.255.255.0\n deploy\n!\nradius-server"},
			want: []string{"ip dhcp-server pool guests", "network 198.51.100.0 255.255.255.0", "deploy", "exit"},
			back: []string{"no ip dhcp-server pool guests"},
		},
		{
			// A host line typed again keeps a key it leaves out.
			name: "take the key off a RADIUS host",
			edit: []string{" key 2 $ZW5jcnlwdGVkLWtleQ", ""},
			want: []string{"no radius-server host 192.0.2.40", "radius-server host 192.0.2.40 auth-port 1645 acct-port 1646 default"},
			back: []string{"radius-server host 192.0.2.40 auth-port 1645 acct-port 1646 default key 2 $ZW5jcnlwdGVkLWtleQ"},
		},
		{
			name: "change the MAC age",
			edit: []string{"mac-age 500", "mac-age 300"},
			want: []string{"mac-age 300"},
			back: []string{"mac-age 500"},
		},
		{
			// "disable" takes the place of "disable serve"; "disable serve"
			// typed over "disable" is kept.
			name: "NTP off where its server is off",
			edit: []string{" disable serve", " disable"},
			want: []string{"ntp", "disable", "exit"},
			back: []string{"ntp", "no disable", "disable serve", "exit"},
		},
		{
			name: "change the 802.1W priority",
			edit: []string{"priority 8192", "priority 4096"},
			want: []string{vlan10, "spanning-tree 802-1w priority 4096", "exit"},
			back: []string{vlan10, "spanning-tree 802-1w priority 8192", "exit"},
		},
		{
			name: "an RSTP setting of another port",
			edit: []string{"1/1/1 admin-edge-port\n", "1/1/1 admin-edge-port\n spanning-tree 802-1w ethe 1/1/2 admin-edge-port\n"},
			want: []string{vlan10, "spanning-tree 802-1w ethe 1/1/2 admin-edge-port", "exit"},
			back: []string{vlan10, "no spanning-tree 802-1w ethe 1/1/2 admin-edge-port", "exit"},
		},
	}
	root := fastiron.Grammar()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			from, to := parse(t, formsBase), parse(t, replaced(t, formsBase, c.edit...))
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
					t.Fatalf("%s: %v", dir.name, err)
				}
				if got := lines(p); !reflect.DeepEqual(got, dir.want) {
					t.Errorf("%s:\n got %q\nwant %q", dir.name, got, dir.want)
				}
			}
		})
	}
}
