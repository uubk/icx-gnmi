package sim_test

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

func TestApply(t *testing.T) {
	const (
		ve10    = "interface ve 10"
		addr    = "ip address 192.0.2.1 255.255.255.0"
		vrf     = "vrf forwarding red"
		modeVif = "config-vif-10"
		warning = "Warning: All IPv4 and IPv6 addresses (including link-local) on this interface have been removed\n"
		start   = "vlan 10 by port\n router-interface ve 10\n!\nvrf red\nexit-vrf\n!\ninterface ve 10\n ip address 192.0.2.1 255.255.255.0\n!\nend\n"
	)
	type result struct {
		line   string
		output string
		mode   session.Mode
		status session.Status
	}
	ok := func(line string, mode session.Mode) result { return result{line: line, mode: mode} }
	cases := []struct {
		name      string
		responses map[string]sim.Response
		results   []result
		running   string
	}{
		{
			name: "a value already there is a duplicate",
			results: []result{
				ok(ve10, modeVif),
				{addr, "Error: refused: fastiron/interface/ve/ip/address holds 192.0.2.1/24 already\n", modeVif, session.StatusError},
				ok("ip address 192.0.2.2 255.255.255.0", modeVif),
				ok("exit", session.ModeConfig),
			},
			running: "vlan 10 by port\n router-interface ve 10\n!\nvrf red\nexit-vrf\n!\n" +
				"interface ve 10\n ip address 192.0.2.1 255.255.255.0\n ip address 192.0.2.2 255.255.255.0\n!\nend\n",
		},
		{
			name: "a VRF takes the addresses of an interface",
			results: []result{
				ok(ve10, modeVif), {vrf, warning, modeVif, session.StatusWarning}, ok(vrf, modeVif),
				{"no " + vrf, warning, modeVif, session.StatusWarning},
			},
			running: "vlan 10 by port\n router-interface ve 10\n!\nvrf red\nexit-vrf\n!\nend\n",
		},
		{
			// The lines meant for the block then run at the top.
			name: "a rejected line enters no mode",
			results: []result{
				{"vlan 5000 by port", "Invalid input -> vlan 5000 by port\nType ? for a list\n", session.ModeConfig, session.StatusError},
				{"spanning-tree", "Invalid input -> spanning-tree\nType ? for a list\n", session.ModeConfig, session.StatusError},
			},
			running: start,
		},
		{
			name:      "a scripted rejection changes nothing",
			responses: map[string]sim.Response{"hostname sw": {Output: "Error: no", Reject: true}, ve10: {Reject: true}},
			results: []result{
				{"hostname sw", "Error: no\n", session.ModeConfig, session.StatusError},
				ok(ve10, session.ModeConfig),
			},
			running: start,
		},
		{
			// Where the grammar has no prompt, the mode is named after the node.
			name: "modes of nested blocks",
			results: []result{
				ok("vrf blue", "config-vrf-blue"), ok("address-family ipv4", "config-address-family-ipv4"),
				ok("exit-address-family", "config-vrf-blue"), ok("exit-vrf", session.ModeConfig),
				ok("router bgp", "config-bgp"), ok("address-family ipv6 unicast vrf blue", "config-vrf-address-family-ipv6-blue"),
				ok("vlan 20 by port", "config-vlan-20"), ok("interface ethernet 1/1/1", "config-if-e1000-1/1/1"),
				ok("ip access-list extended a", "config-ext-nacl"),
			},
			running: "vlan 10 by port\n router-interface ve 10\nvlan 20 by port\n!\nvrf red\nexit-vrf\n" +
				"vrf blue\n address-family ipv4\n exit-address-family\nexit-vrf\n!\ninterface ve 10\n ip address 192.0.2.1 255.255.255.0\n!\n" +
				"router bgp\n address-family ipv4 unicast\n exit-address-family\n address-family ipv6 unicast\n exit-address-family\n" +
				" address-family ipv6 unicast vrf blue\n exit-address-family\n!\nend\n",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sw := &sim.Switch{Hostname: "sw", RunningConfig: start, Grammar: fastiron.Grammar(), Responses: c.responses}
			opts := session.Options{Dialect: fastiron.Dialect()}
			s, err := session.New(t.Context(), sw.Conn(sim.PrefixSSH), opts)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if err := s.EnterConfig(t.Context()); err != nil {
				t.Fatal(err)
			}
			var got []result
			for _, want := range c.results {
				// An error stops Configure, so each line is a call of its own.
				results, _ := s.Configure(t.Context(), []session.Line{{Text: want.line}})
				if len(results) != 1 {
					t.Fatalf("%q: no result", want.line)
				}
				r := results[0]
				got = append(got, result{r.Line, r.Output, r.Mode, r.Status})
			}
			if !reflect.DeepEqual(got, c.results) {
				t.Errorf("results:\n got %+v\nwant %+v", got, c.results)
			}
			if err := s.ExitConfig(t.Context()); err != nil {
				t.Fatal(err)
			}
			running, err := s.RunningConfig(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if running != c.running {
				t.Errorf("running configuration:\n%s\nwant:\n%s", running, c.running)
			}
		})
	}
}

// The notes are those of the grammar; each line is a call of its own, since
// lines without notes allowed stop at a note.
func TestNotes(t *testing.T) {
	const start = "stack unit 1\n  module 1 icx6610-48-port-management-module\n!\nvlan 10 by port\n!\nend\n"
	cases := []struct {
		name string
		// lines are typed in order; the last one prints note.
		lines []string
		note  string
	}{
		{"stack enable", []string{"stack enable"}, "Enable stacking. This unit actively participates in stacking\n"},
		{"system-max", []string{"system-max vlan 2048"}, "Reload required.  Please write memory and then reload or power cycle.\n"},
		{"router bgp", []string{"router bgp"}, "BGP4: Please configure 'local-as' parameter in order to enable BGP4.\n"},
		{"router bgp with an AS", []string{"router bgp", "local-as 64512", "exit", "router bgp"}, ""},
		{"no router bgp", []string{"router bgp", "exit", "no router bgp"},
			"router bgp mode now disabled and runtime configuration is erased. All bgp config data will be lost when \nwriting to flash!\n"},
		{"stack-port", []string{"stack unit 1", "stack-port 1/2/1"}, "Set only one stacking port 1/2/1\n"},
		{"untagged", []string{"vlan 10 by port", "untagged ethe 1/1/1 to 1/1/2"}, "Added untagged port(s) ethe 1/1/1 to 1/1/2 to port-vlan 10.\n"},
		{"tagged", []string{"vlan 10 by port", "tagged ethe 1/1/3"}, "Added tagged port(s) ethe 1/1/3 to port-vlan 10.\n"},
		{"no untagged of a port left", []string{"vlan 10 by port", "untagged ethe 1/1/1 to 1/1/2", "no untagged ethe 1/1/1"}, ""},
		{"no untagged of the last port", []string{"vlan 10 by port", "untagged ethe 1/1/1", "no untagged ethe 1/1/1"},
			"Deleted untagged port(s) to port-vlan 10.\n"},
		{"no router ospf", []string{"router ospf", "exit", "no router ospf"},
			"router ospf mode now disabled. All ospf config data will be lost when writing to flash!\n"},
		{"no ipv6 router ospf", []string{"ipv6 router ospf", "exit", "no ipv6 router ospf"},
			"ipv6 router ospf mode now disabled. All ospf config data will be lost when writing to flash!\n"},
		{"stack-port with two ports", []string{"stack unit 1", "stack-port 1/2/1 1/2/6"}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sw := &sim.Switch{Hostname: "sw", RunningConfig: start, Grammar: fastiron.Grammar(), Notes: true}
			s, err := session.New(t.Context(), sw.Conn(sim.PrefixSSH), session.Options{Dialect: fastiron.Dialect()})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if err := s.EnterConfig(t.Context()); err != nil {
				t.Fatal(err)
			}
			var last session.Result
			for _, l := range c.lines {
				results, _ := s.Configure(t.Context(), []session.Line{{Text: l}})
				if len(results) != 1 {
					t.Fatalf("%q: no result", l)
				}
				last = results[0]
			}
			if last.Output != c.note {
				t.Errorf("%q: %q; want %q", last.Line, last.Output, c.note)
			}
		})
	}
}

// A delayed answer comes after the delay, and the command runs as without.
func TestResponseDelay(t *testing.T) {
	const delay = 100 * time.Millisecond
	sw := &sim.Switch{Hostname: "sw", RunningConfig: "hostname sw\nend\n", Grammar: fastiron.Grammar(),
		Responses: map[string]sim.Response{"show running-config": {Delay: delay}}}
	s, err := session.New(t.Context(), sw.Conn(sim.PrefixSSH), session.Options{Dialect: fastiron.Dialect()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	start := time.Now()
	text, err := s.RunningConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took < delay || !strings.Contains(text, "hostname sw") {
		t.Errorf("answered after %v with %q", took, text)
	}
}
