package plan_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/uubk/gnxi-kit/v2/cli/plan"
	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/apply"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

// The notes of the manuals and of the ICX6430 are allowed for the lines that
// print them, as a plan types them; the switch prints them as scripted.
func TestNotes(t *testing.T) {
	const (
		reload    = "Reload required.  Please write memory and then reload or power cycle."
		bgpErased = "router bgp mode now disabled and runtime configuration is erased. All bgp config data will be lost when \nwriting to flash!"
		bgpBlock  = "router bgp\n local-as 64500\n address-family ipv4 unicast vrf red\n neighbor 192.0.2.2 remote-as 64501\n exit-address-family\n address-family ipv6 unicast vrf red\n neighbor 2001:db8::2 remote-as 64501\n exit-address-family\n!\n"
		stackUnit = "stack unit 1\n  module 1 icx6610-48-port-management-module\n"
		ospf      = "router ospf\n area 0\n!\n"
		ospfv3    = "ipv6 router ospf\n area 0\n!\n"
	)
	cases := []struct {
		name string
		// start and desired are pairs of old and new text in base.
		start, desired []string
		// line prints out.
		line   string
		out    string
		status session.Status
	}{
		{name: "system-max", desired: []string{"2000", "3000"}, line: "system-max ip-route-default-vrf 3000", out: reload},
		{
			name: "system-max with totals", desired: []string{"2000", "10000"}, line: "system-max ip-route-default-vrf 10000",
			out: "Total max configured ipv4 routes are 12000\n  - Max ipv4 routes configured for default VRF are 10000\n" +
				"  - Max ipv4 routes available for all non-default VRFs are 2000\nWarning: Please revalidate these values to be valid for your configuration.\n" + reload,
			status: session.StatusWarning,
		},
		{
			name: "system-max ip-route", desired: []string{"vrf red", "system-max ip-route 10000\nvrf red"}, line: "system-max ip-route 10000",
			out: "ip-route and ip6-route values changed.\nip-route: 10000\nip6-route: 1408\n" + reload,
		},
		{name: "system-max with an error", desired: []string{"2000", "3000"}, line: "system-max ip-route-default-vrf 3000", out: reload + "\nError: too many", status: session.StatusError},
		{
			name: "router bgp", start: []string{bgpBlock, ""}, line: "router bgp",
			out: "BGP4: Please configure 'local-as' parameter in order to enable BGP4.",
		},
		{name: "no router bgp", desired: []string{bgpBlock, ""}, line: "no router bgp", out: bgpErased},
		{name: "no router bgp on one line", desired: []string{bgpBlock, ""}, line: "no router bgp", out: strings.ReplaceAll(bgpErased, " \n", " ")},
		{
			name: "no router ospf", start: []string{"interface ethernet", ospf + "interface ethernet"}, line: "no router ospf",
			out: "router ospf mode now disabled. All ospf config data will be lost when writing to flash!",
		},
		{
			name: "no ipv6 router ospf", start: []string{"interface ethernet", ospfv3 + "interface ethernet"}, line: "no ipv6 router ospf",
			out: "ipv6 router ospf mode now disabled. All ospf config data will be lost when writing to flash!",
		},
		{
			name: "stack enable", desired: []string{"vlan 10", "stack enable\nvlan 10"}, line: "stack enable",
			out: "Enable stacking. This unit actively participates in stacking",
		},
		{
			name: "stack-port", start: []string{"vlan 10", stackUnit + "vlan 10"}, desired: []string{"vlan 10", stackUnit + "  stack-port 1/2/1\nvlan 10"},
			line: "stack-port 1/2/1", out: "Set only one stacking port 1/2/1",
		},
		{
			name: "untagged", desired: []string{" untagged ethe 1/1/6\n", " untagged ethe 1/1/6 to 1/1/7\n"}, line: "untagged ethe 1/1/7",
			out: "added untagged port ethe 1/1/7 to port-vlan 20.",
		},
		{
			name: "tagged as in a multi-range VLAN", desired: []string{"1/1/1 to 1/1/2", "1/1/1 to 1/1/3"}, line: "tagged ethe 1/1/3",
			out: "Added tagged port(s) ethernet 1/1/3 to port-vlan10.",
		},
		{
			name: "untagged with something else", desired: []string{" untagged ethe 1/1/6\n", " untagged ethe 1/1/6 to 1/1/7\n"}, line: "untagged ethe 1/1/7",
			out: "added untagged port ethe 1/1/7 to port-vlan 20.\nport 1/1/7 is in use", status: session.StatusError,
		},
		{
			name: "jumbo", desired: []string{"hostname sw", "jumbo\nhostname sw"}, line: "jumbo",
			out: "Jumbo mode setting requires a reload to take effect!",
		},
		{name: "jumbo with the reload note", desired: []string{"hostname sw", "jumbo\nhostname sw"}, line: "jumbo", out: reload},
		{
			name: "no jumbo", start: []string{"hostname sw", "jumbo\nhostname sw"}, line: "no jumbo",
			out: "Jumbo mode setting changes requires a reload to take effect!",
		},
		{
			name: "no jumbo with the reload note", start: []string{"hostname sw", "jumbo\nhostname sw"}, line: "no jumbo",
			out: reload, status: session.StatusError,
		},
		{
			name: "no web-management https", start: []string{"hostname sw", "hostname sw\nweb-management https"}, line: "no web-management https",
			out: "Note: ip ssl client continues to be in enabled mode if enabled",
		},
		{name: "a note of another command", desired: []string{"hostname sw", "hostname other"}, line: "hostname other", out: reload, status: session.StatusError},
		{name: "no note at all", desired: []string{"hostname sw", "hostname other"}, line: "hostname other"},
	}
	root := fastiron.Grammar()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			start := edited(t, c.start...)
			p, err := plan.New(root, parse(t, start), parse(t, edited(t, c.desired...)))
			if err != nil {
				t.Fatal(err)
			}
			typed := apply.Lines(p)
			i := slices.IndexFunc(typed, func(l session.Line) bool { return l.Text == c.line })
			if i < 0 {
				t.Fatalf("the plan %q lacks %q", lines(p), c.line)
			}
			sw := &sim.Switch{Hostname: "sw", RunningConfig: start, Grammar: root, Responses: map[string]sim.Response{c.line: {Output: c.out}}}
			s, err := session.New(t.Context(), sw.Conn(sim.PrefixSSH), session.Options{Dialect: fastiron.Dialect()})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if err := s.EnterConfig(t.Context()); err != nil {
				t.Fatal(err)
			}
			results, err := s.Configure(t.Context(), typed[:i+1])
			if len(results) != i+1 {
				t.Fatalf("stopped after %d of %d lines: %v", len(results), i+1, err)
			}
			if got := results[i].Status; got != c.status || (err != nil) != (c.status == session.StatusError) {
				t.Errorf("%q: %v, %v; want %v", c.line, got, err, c.status)
			}
		})
	}
}
