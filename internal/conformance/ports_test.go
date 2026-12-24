package conformance

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

// portsInUse are ports of the ICX6430 capture without a link, each with
// lines of its own, in VLANs other than the management VLAN.
var portsInUse = []string{"1/1/4", "1/1/5", "1/1/6"}

// The test ports of a switch in use carry configuration. With -new-only, a
// run on them changes nothing of the starting configuration but the test
// ports, by every line the switch gets, and leaves the switch as it was. A
// check that puts them into a VLAN takes them out of the VLANs that hold
// them untagged first, as the switch needs; their membership counts as
// part of the test ports, so it runs there.
func TestPortsInUse(t *testing.T) {
	t.Parallel()
	sw := switchImage(t)
	before := running(t, sw)
	patterns := []string{"known/hostname-prompt", "known/port-list-form", "node/interface/ethernet/*", "node/vlan/untagged/*", "node/lag/*"}
	if *full {
		patterns = nil
	}
	o := options{lab: true, out: t.TempDir(), preview: true, set: settings{
		Switch: switchImageAddress, Addresses: []string{switchImageAddress}, Peers: []string{"198.51.100.111"},
		TestPorts: portsInUse, Guard: defaultGuard, Select: selection{Patterns: patterns, NewOnly: true},
	}}
	var out strings.Builder
	rep, err := runOn(t.Context(), t, sw, o, &out)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s", out.String())
	if rep.Outcome != "complete" {
		t.Errorf("outcome %q", rep.Outcome)
	}
	var excluded []string
	for _, x := range rep.Excluded {
		excluded = append(excluded, x.Path)
	}
	for _, want := range []string{"/lag", "/interface/ethernet/inline-power", "/vlan[id=6]"} {
		if !slices.Contains(excluded, want) {
			t.Errorf("%s is not excluded: %v", want, excluded)
		}
	}
	if r := result(t, rep, knownID("hostname-prompt")); r.Status != NotRun || !strings.Contains(r.Reason, "-new-only") {
		t.Errorf("hostname-prompt, which renames the switch: %s %s", r.Status, r.Reason)
	}
	for _, id := range []string{"node/interface/ethernet/port-name/readback", "node/interface/ethernet/disable/readback"} {
		if r := result(t, rep, id); r.Status != Held {
			t.Errorf("%s %s: %s%s", id, r.Status, r.Reason, r.Observed)
		}
	}
	for _, id := range []string{"node/vlan/untagged/readback", "known/port-list-form"} {
		if r := result(t, rep, id); r.Status != Held {
			t.Errorf("%s %s: %s%s", id, r.Status, r.Reason, r.Observed)
		}
	}
	root := fastiron.Grammar()
	start, _ := conf.Parse(root, before)
	base := conf.Normalize(root, start)
	r := &runner{root: root, set: o.set}
	changed := map[string]bool{}
	changedLines(t, sw, before, func(l sim.Line, now conf.Tree) {
		for _, c := range conf.Diff(root, base, conf.Normalize(root, now)) {
			switch kind, what := r.touch(base, c); kind {
			case touchExisting:
				t.Errorf("%q (in %s) changes %s of the starting configuration", l.Text, l.Mode, what)
			case touchPort:
				for _, w := range what {
					changed[w] = true
				}
			}
		}
	})
	if len(changed) == 0 {
		t.Error("no line of a test port changes")
	}
	backAtStart(t, sw, before, rep)
}

// Without -new-only, a check that tags ports untagged in other VLANs takes
// them out of those first, and the way back puts them back.
func TestPortsInUseFreed(t *testing.T) {
	t.Parallel()
	sw := switchImage(t)
	before := running(t, sw)
	o := options{lab: true, out: t.TempDir(), set: settings{
		Switch: switchImageAddress, Addresses: []string{switchImageAddress}, Peers: []string{"198.51.100.111"},
		TestPorts: portsInUse, Guard: defaultGuard, Select: selection{Patterns: []string{"known/port-list-form"}},
	}}
	rep, err := runOn(t.Context(), t, sw, o, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r := result(t, rep, knownID("port-list-form")); r.Status != Held {
		t.Errorf("port-list-form %s: %s%s", r.Status, r.Reason, r.Observed)
	}
	backAtStart(t, sw, before, rep)
}

// What makes a port of a starting configuration unfit to be a test port.
func TestPortRefusalParts(t *testing.T) {
	const text = `lag up static id 1
 ports ethernet 1/1/1 to 1/1/2
!
vlan 6 by port
 tagged ethe 1/1/3
 untagged ethe 1/1/4
 management-vlan
!
vlan 7 by port
 untagged ethe 1/1/5
!
interface ethernet 1/1/6
 port-name "six"
 frobnicate
!
interface ethernet 1/1/7
 port-name "seven"
!
interface ethernet 1/1/8
 disable
!
end
`
	root := fastiron.Grammar()
	tree, unparsed := conf.Parse(root, text)
	o := observed{text: text, tree: tree, unparsed: unparsed}
	base := conf.Normalize(root, tree)
	session := []exclusion{excluding([]conf.PathElem{{Name: "vlan", Keys: map[string]string{"id": "6"}}}, "the management VLAN", false)}
	cases := []struct {
		port, lag, vlan, line string
		disabled              bool
	}{
		{port: "1/1/2", lag: "up"},
		{port: "1/1/3", vlan: "6"},
		{port: "1/1/4", vlan: "6"},
		{port: "1/1/5"},
		{port: "1/1/6", line: "frobnicate"},
		{port: "1/1/7"},
		{port: "1/1/8", disabled: true},
	}
	for _, c := range cases {
		lag, vlan, line := lagOf(base, c.port), sessionVLANOf(base, session, c.port), unknownLineOf(o, c.port)
		if lag != c.lag || vlan != c.vlan || line != c.line || disabled(base, c.port) != c.disabled {
			t.Errorf("%s: LAG %q, session VLAN %q, unknown line %q, disabled %t; want %q, %q, %q, %t",
				c.port, lag, vlan, line, disabled(base, c.port), c.lag, c.vlan, c.line, c.disabled)
		}
	}
	// A value that names the VLAN of the session makes a port a member.
	for _, c := range []struct {
		line    string
		touches bool
	}{
		{"interface ethernet 1/1/7\n dual-mode 6\n", true},
		{"interface ethernet 1/1/7\n voice-vlan 6\n", true},
		{"interface ethernet 1/1/7\n dual-mode 7\n", false},
	} {
		with, _ := conf.Parse(root, strings.Replace(text, "end\n", c.line+"end\n", 1))
		if got := touched(root, session, tree, with) != nil; got != c.touches {
			t.Errorf("%q touches the session VLAN: %t; want %t", c.line, got, c.touches)
		}
	}
}

// A change is told apart by what of the starting configuration it touches.
func TestClassify(t *testing.T) {
	root := fastiron.Grammar()
	tree, _ := conf.Parse(root, readFile(t, switchImageCapture))
	base := conf.Normalize(root, tree)
	r := &runner{root: root, set: settings{TestPorts: portsInUse}}
	vlan := func(id string, rest ...string) []conf.PathElem {
		return append([]conf.PathElem{{Name: "vlan", Keys: map[string]string{"id": id}}}, elems(rest...)...)
	}
	port := func(p string, rest ...string) []conf.PathElem {
		return append([]conf.PathElem{{Name: "interface"}, {Name: "ethernet", Keys: map[string]string{"port": p}}}, elems(rest...)...)
	}
	cases := []struct {
		path []conf.PathElem
		kind int
		what string
	}{
		{elems("hostname"), touchExisting, "/hostname"},
		{elems("ntp", "master"), touchExisting, "/ntp"},
		{elems("snmp-server", "location"), touchNew, "/snmp-server/location"},
		{vlan("5", "tagged"), touchExisting, "/vlan[id=5]/tagged"},
		{vlan("5", "name"), touchExisting, "/vlan[id=5]"},
		{vlan("3001", "tagged"), touchNew, "/vlan[id=3001]"},
		{port("1/1/4", "disable"), touchPort, "1/1/4"},
		{port("1/1/4", "port-name"), touchPort, "1/1/4"},
		{port("1/1/9", "disable"), touchExisting, "/interface/ethernet[port=1/1/9]"},
	}
	for _, c := range cases {
		if kind, what := r.classify(base, c.path); kind != c.kind || what != c.what {
			t.Errorf("%s: %d %q; want %d %q", conf.FormatPath(c.path), kind, what, c.kind, c.what)
		}
	}
}

// A line of a test port that the switch does not take back stops the run
// with the guard reload pending, so that the switch reboots into its saved
// configuration.
func TestPortNotBack(t *testing.T) {
	t.Parallel()
	sw := switchImage(t)
	sw.Responses = map[string]sim.Response{"stp-protect": {Output: "Error - stp-protect cannot be set", Reject: true}}
	o := options{lab: true, out: t.TempDir(), set: settings{
		Switch: switchImageAddress, Addresses: []string{switchImageAddress}, Peers: []string{"198.51.100.111"},
		TestPorts: portsInUse, Guard: defaultGuard,
		Select: selection{Patterns: []string{"node/interface/ethernet/stp-protect/*", "node/interface/ethernet/limit/broadcast-limit/*"}},
	}}
	rep, err := runOn(t.Context(), t, sw, o, nil)
	if !errors.Is(err, errStop) || !strings.HasPrefix(rep.Outcome, "stopped") {
		t.Fatalf("run: %v, outcome %q", err, rep.Outcome)
	}
	if !slices.ContainsFunc(rep.Residue, func(s string) bool { return strings.Contains(s, "1/1/4") && strings.Contains(s, "protect") }) {
		t.Errorf("residue %q", rep.Residue)
	}
	if _, pending := sw.Reload(); !pending || !strings.HasPrefix(rep.Guard, "left scheduled") {
		t.Errorf("guard %q, pending %t", rep.Guard, pending)
	}
	if slices.ContainsFunc(rep.Results, func(r Result) bool { return strings.HasPrefix(r.ID, "node/interface/ethernet/limit/") }) {
		t.Error("a unit after the stop ran")
	}
	if sw.Saves() != 0 {
		t.Error("the run saved the configuration")
	}
}
