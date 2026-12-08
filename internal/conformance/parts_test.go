package conformance

import (
	"io"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/uubk/icx-gnmi/conf"
	"github.com/uubk/icx-gnmi/fastiron"
)

func TestHunks(t *testing.T) {
	cases := []struct {
		name string
		a, b []string
		want []hunk
	}{
		{"same", []string{"a", "b"}, []string{"a", "b"}, nil},
		{"added in the middle", []string{"a", "c"}, []string{"a", "b", "c"}, []hunk{{After: "a", Added: []string{"b"}}}},
		{"removed first", []string{"a", "b"}, []string{"b"}, []hunk{{Removed: []string{"a"}}}},
		{"changed", []string{"a", "b", "c"}, []string{"a", "x", "c"}, []hunk{{After: "a", Removed: []string{"b"}, Added: []string{"x"}}}},
		{"two places", []string{"a", "b", "c", "d"}, []string{"a", "x", "b", "c", "y", "d"},
			[]hunk{{After: "a", Added: []string{"x"}}, {After: "c", Added: []string{"y"}}}},
	}
	for _, c := range cases {
		if got := hunks(c.a, c.b); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v; want %+v", c.name, got, c.want)
		}
	}
}

func TestTarget(t *testing.T) {
	cases := []struct {
		name, version, ports string
		want                 target
	}{
		{"6610 router", version6610, "Port   Link    State\n1/1/1  Up      Forward\n1/1/2  Down    None\nmgmt1  Up      None\n",
			target{Model: "ICX6610-48", Image: "FCXR08030u", Router: "router", Version: "08.0.30uT7f3", Units: 2, Ports: []string{"1/1/1", "1/1/2"}, Up: []string{"1/1/1"}}},
		{"6450 switch image", "  UNIT 1: compiled on Jan 1 2016 labeled as ICX64S08030u\n  SW: Version 08.0.30uT311\n  HW: Stackable ICX6450-24\n", "",
			target{Model: "ICX6450-24", Image: "ICX64S08030u", Router: "switch", Version: "08.0.30uT311", Units: 1}},
		{"unknown", "something else", "", target{}},
	}
	for _, c := range cases {
		var got target
		got.learnVersion(c.version)
		got.learnPorts(c.ports)
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v; want %+v", c.name, got, c.want)
		}
	}
	root := fastiron.Grammar()
	node := func(path ...string) *conf.Node {
		n := root
		for _, name := range path {
			n = n.Child(name)
		}
		return n
	}
	for _, c := range []struct {
		router string
		node   *conf.Node
		has    bool
	}{
		{"switch", node("router", "bgp", "local-as"), false},
		{"switch", node("interface", "ve"), false},
		{"switch", node("vlan", "tagged"), true},
		{"switch", node("vlan", "management-vlan"), true},
		{"router", node("vlan", "management-vlan"), false},
		{"router", node("ip", "address"), false},
		{"router", node("router", "bgp"), true},
		{"", node("ip", "address"), true},
		{"", node("interface", "tunnel"), true},
	} {
		tg := target{Router: c.router, Image: "label"}
		if got := tg.cannot(c.node) == ""; got != c.has {
			t.Errorf("a %q image has %s: %t; want %t", c.router, c.node.Name, got, c.has)
		}
	}
}

func TestExpandPorts(t *testing.T) {
	got, err := expandPorts([]string{"1/1/20-22", "2/1/5", "1/1/21"})
	if err != nil || !slices.Equal(got, []string{"1/1/20", "1/1/21", "1/1/22", "2/1/5"}) {
		t.Errorf("expandPorts: %v, %v", got, err)
	}
	for _, bad := range []string{"1/1", "1/1/5-3", "a/1/1", "1/1/x-2"} {
		if _, err := expandPorts([]string{bad}); err == nil {
			t.Errorf("%q is taken", bad)
		}
	}
}

// What the session depends on is excluded, by what the starting
// configuration says of the way to its peer.
func TestExclusions(t *testing.T) {
	root := fastiron.Grammar()
	base, _ := conf.Parse(root, capture(t))
	dynamic := "/router: no static route or connected subnet reaches"
	cases := []struct {
		name          string
		switches      string
		peer          string
		want, without []string
	}{
		{"peer on the subnet of the interface", "203.0.113.10", "203.0.113.50",
			[]string{"/interface/ve[id=1]", "/vlan[id=1]", "/ip/route[next-hop=198.51.100.1][prefix=0.0.0.0/0]", "/username[name=root]", "/aaa", "/stack"},
			[]string{dynamic, "/vrf[name=blue]", "/ipv6/unicast-routing"}},
		{"peer through the default route", "203.0.113.10", "192.0.2.200",
			[]string{"/ip/route[next-hop=198.51.100.1][prefix=0.0.0.0/0]"}, []string{dynamic}},
		{"interface in a VRF", "192.0.2.1", "192.0.2.9",
			[]string{"/interface/ve[id=1242]", "/vlan[id=1242]", "/vrf[name=blue]"}, []string{"/interface/ve[id=1]"}},
		{"address on no interface", "198.51.100.200", "192.0.2.200",
			[]string{"/vlan[id=1]", "/interface/ve[id=1]", dynamic}, nil},
		{"over IPv6", "2001:db8:1:a001:1000:1000:1000:1001", "2001:db8:1:a001:1000:1000:1000:1009",
			[]string{"/ipv6/unicast-routing", "/interface/ve[id=1242]"}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := mgmt{switches: []netip.Addr{netip.MustParseAddr(c.switches)}, peers: []netip.Addr{netip.MustParseAddr(c.peer)}}
			excl, _ := exclusions(root, base, m, nil)
			var got []string
			for _, x := range excl {
				got = append(got, x.Path+": "+x.Reason)
			}
			all := strings.Join(got, "\n")
			for _, w := range c.want {
				if !strings.Contains(all, w) {
					t.Errorf("%s is not excluded:\n%s", w, all)
				}
			}
			for _, w := range c.without {
				if strings.Contains(all, w) {
					t.Errorf("%s is excluded:\n%s", w, all)
				}
			}
		})
	}
	excl, _ := exclusions(root, base, mgmt{}, []string{"/global-stp"})
	if slices.ContainsFunc(excl, func(x exclusion) bool { return x.Path == "/global-stp" }) {
		t.Error("-allow does not lift a policy exclusion")
	}
}

func TestParseFlags(t *testing.T) {
	const sw = "-switch 192.0.2.1 -user u -password-secret pw -host-key k -out o -mgmt-peer 192.0.2.9 "
	cases := []struct {
		args string
		// err is part of the error; empty for none.
		err string
	}{
		{sw + "-lab-switch", ""},
		{sw + "-dry-run", ""},
		{sw, "without -lab-switch"},
		{"-switch 192.0.2.1 -user u -password-secret pw -host-key k -mgmt-peer 192.0.2.9 -lab-switch", "-out is required"},
		{"-switch 192.0.2.1 -user u -password-secret pw -host-key k -out o -lab-switch", "-mgmt-peer is required"},
		{"-switch sw.example -user u -password-secret pw -host-key k -out o -mgmt-peer 192.0.2.9 -lab-switch", "-mgmt-address"},
		{sw + "-lab-switch -reload-guard 90s", "whole minutes"},
		{sw + "-lab-switch -reload-guard 2m", "at least 5m"},
		{sw + "-lab-switch -reload-guard 0", ""},
		{sw + "-lab-switch -test-ports 1/1/20-23,2/1/1", ""},
		{sw + "-lab-switch -test-ports 1/1", "not a port"},
		{sw + "-lab-switch -evidence guessed", "-evidence"},
		{sw + "-lab-switch -kind other", "-kind"},
		{sw + "-lab-switch -resume-restore", "needs -resume"},
		{sw + "-lab-switch -mgmt-peer peer", "not an address"},
		{sw + "-lab-switch -new-only -allow-session-vlan-ports", ""},
		{sw + "-lab-switch -new-only -preview=false", "needs -preview"},
		{sw + "-lab-switch -exclude /telnet,/snmp-server/enable-vlan", ""},
		{sw + "-lab-switch -exclude /no-such-node", "-exclude"},
		{sw + "-lab-switch -exclude telnet", "-exclude"},
		{"-compare-sim dir", ""},
		{"-compare-sim dir -out o", "no other flag"},
		{"-out o -mgmt-peer 192.0.2.9 -lab-switch", "-switch <host> or -serial <device> is required"},
		{"-switch 192.0.2.1 -out o -mgmt-peer 192.0.2.9 -lab-switch", "-switch needs -user"},
		{"-serial /dev/ttyUSB0 -out o -lab-switch", ""},
		{"-serial /dev/ttyUSB0 -baud 115200 -user u -password-secret pw -enable-password-secret en -out o -lab-switch -test-ports 1/1/9-12", ""},
		{"-serial /dev/ttyUSB0 -out o -lab-switch -mgmt-peer 192.0.2.9", "are for -switch"},
		{"-serial /dev/ttyUSB0 -out o -lab-switch -baud 1234", "1234 baud"},
		{"-serial /dev/ttyUSB0 -out o -lab-switch -user u", "-user needs -password-secret"},
		{"-serial /dev/ttyUSB0 -out o -lab-switch -host-key k", "-host-key is for -switch"},
		{"-serial /dev/ttyUSB0 -out o -lab-switch -jump j", "-jump is for -switch"},
		{"-serial /dev/ttyUSB0 -switch 192.0.2.1 -out o -lab-switch", "exclude each other"},
		{sw + "-lab-switch -baud 9600", "-baud needs -serial"},
	}
	for _, c := range cases {
		_, err := parseFlags(strings.Fields(c.args), io.Discard)
		if c.err == "" && err != nil || c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)) {
			t.Errorf("parseFlags(%q) = %v; want %q", c.args, err, c.err)
		}
	}
}

// Every node of the grammar with a line of its own has a check, or its
// line is checked with its parent.
func TestCatalogue(t *testing.T) {
	root := fastiron.Grammar()
	units := catalogue(root)
	ids := map[string]bool{}
	for _, u := range units {
		for _, id := range u.checks {
			if ids[id] {
				t.Errorf("check %s stands twice", id)
			}
			ids[id] = true
		}
	}
	var walk func(n *conf.Node, path string)
	walk = func(n *conf.Node, path string) {
		for _, c := range n.Children {
			at := path + "/" + c.Name
			if c.Cmd != "" && !ids[nodeCheckID(at, aspectAccept)] {
				t.Errorf("%s has a line and no check", at)
			}
			walk(c, at)
		}
	}
	walk(root, "")
	if _, err := newBuilder(root, conf.Tree{}, nil, nil, conf.AnyImage); err != nil {
		t.Errorf("the lab fragment: %v", err)
	}
}

func TestGlobMatch(t *testing.T) {
	cases := []struct {
		pattern, s string
		want       bool
	}{
		{"known/login", "known/login", true},
		{"known/login", "known/login2", false},
		{"known/*", "known/login", true},
		{"node/*/key/readback", "node/radius-server/key/readback", true},
		{"node/*/key/readback", "node/radius-server/key/accept", false},
		{"*", "", true},
		{"a*b*c", "abc", true},
		{"a*b*c", "aXbYbZc", true},
		{"a*b*c", "acb", false},
		{"ab*ba", "aba", false},
		{"*.x", "a.x.x", true},
	}
	for _, c := range cases {
		if got := globMatch(c.pattern, c.s); got != c.want {
			t.Errorf("globMatch(%q, %q) = %t; want %t", c.pattern, c.s, got, c.want)
		}
	}
}

// Answers that differ only in the numbers of an uptime are alike once
// timeless; others are not.
func TestTimeless(t *testing.T) {
	const a = "HW: Stackable ICX6610-48\nSTACKID 1  system uptime is 0 day(s) 0 hour(s) 0 minute(s) 1 second(s)\nSSH@sw#"
	cases := []struct {
		b    string
		same bool
	}{
		{strings.Replace(a, "1 second", "0 second", 1), true},
		{strings.Replace(a, "ICX6610-48", "ICX6610-24", 1), false},
		{strings.Replace(a, "uptime is", "uptime was", 1), false},
	}
	for _, c := range cases {
		if got := timeless(a) == timeless(c.b); got != c.same {
			t.Errorf("%q: alike %t; want %t", c.b, got, c.same)
		}
	}
}

// A path -exclude names is not run, nor is a node whose instance changes
// it.
func TestExcludeFlag(t *testing.T) {
	t.Parallel()
	o := testOptions(t.TempDir(), "node/hostname/*", "node/ntp/server/*")
	o.set.Exclude = []string{"/hostname", "/ntp"}
	rep, err := runOn(t.Context(), t, newSwitch(t), o, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Results) == 0 {
		t.Fatal("no results")
	}
	for _, r := range rep.Results {
		if r.Kind == kindNode && (r.Status != NotRun || !strings.Contains(r.Reason, "-exclude")) {
			t.Errorf("%s: %s %s", r.ID, r.Status, r.Reason)
		}
	}
}
