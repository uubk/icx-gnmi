package conformance

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/icx-gnmi/v2/fastiron"
)

// The SNMP community of the capture, as the ICX6430 prints it, and as it
// printed it after "no snmp-server community ..... rw "default"" for a
// community it lacked.
const (
	community        = `snmp-server community ..... ro "default"`
	communityCleared = `snmp-server community ..... ro ""`
)

func imageOptions(dir string, sel selection) options {
	return options{lab: true, preview: true, out: dir, set: settings{
		Switch: switchImageAddress, Addresses: []string{switchImageAddress}, Peers: []string{"198.51.100.111"},
		TestPorts: portsInUse, Guard: defaultGuard, Select: sel,
	}}
}

// A list keyed by a secret the switch prints masked is excluded whole where
// the starting configuration holds an entry of it: a new community prints
// as the one there does. Without one, a new community is added and taken
// away again, by its secret.
func TestMaskedKeyList(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		without bool
		status  Status
	}{
		{name: "the starting configuration has a community", status: NotRun},
		{name: "it has none", without: true, status: Held},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			sw := switchImage(t)
			if c.without {
				sw.RunningConfig = strings.Replace(sw.RunningConfig, community+"\n", "", 1)
			}
			before := running(t, sw)
			rep, err := runOn(t.Context(), t, sw, imageOptions(t.TempDir(), selection{Patterns: []string{"node/snmp-server/community/*"}}), nil)
			if err != nil {
				t.Fatal(err)
			}
			r := result(t, rep, "node/snmp-server/community/readback")
			if r.Status != c.status {
				t.Fatalf("readback %s: %s\n%s", r.Status, r.Reason, r.Observed)
			}
			if c.status == NotRun && !strings.Contains(r.Reason, "/snmp-server/community is excluded") {
				t.Errorf("reason %q", r.Reason)
			}
			for _, l := range sw.Lines() {
				if strings.Contains(l.Text, "community .....") {
					t.Errorf("typed %q", l.Text)
				}
			}
			if len(rep.SideEffects) > 0 {
				t.Errorf("side effects %+v", rep.SideEffects)
			}
			backAtStart(t, sw, before, rep)
		})
	}
}

// A unit whose line changes an excluded object, as a line for a new SNMP
// community changed the existing one on the ICX6430, stops the run before
// the way back types anything for that object; the report names the unit.
func TestSideEffectOnExcluded(t *testing.T) {
	t.Parallel()
	sw := switchImage(t)
	sw.Deviate.After = map[string]map[string]string{"snmp-server contact conformance test": {community: communityCleared}}
	rep, err := runOn(t.Context(), t, sw, imageOptions(t.TempDir(), selection{Patterns: []string{"node/snmp-server/contact/*", "node/lldp/*"}}), nil)
	if !errors.Is(err, errStop) || !strings.HasPrefix(rep.Outcome, "stopped") {
		t.Fatalf("run: %v, outcome %q", err, rep.Outcome)
	}
	want := sideEffect{Unit: "node/snmp-server/contact", Object: "/snmp-server/community"}
	if !slices.ContainsFunc(rep.SideEffects, func(e sideEffect) bool {
		return e.Unit == want.Unit && e.Object == want.Object && e.Excluded != ""
	}) {
		t.Errorf("side effects %+v; want %+v, excluded", rep.SideEffects, want)
	}
	for _, l := range sw.Lines() {
		if strings.Contains(l.Text, "snmp-server community") {
			t.Errorf("typed %q", l.Text)
		}
	}
	if _, pending := sw.Reload(); !pending || !strings.HasPrefix(rep.Guard, "left scheduled") {
		t.Errorf("guard %q, pending %t", rep.Guard, pending)
	}
	if slices.ContainsFunc(rep.Results, func(r Result) bool { return strings.HasPrefix(r.ID, "node/lldp/") }) {
		t.Error("a unit after the stop ran")
	}
}

// A unit that changes a list of which the starting configuration holds an
// entry with a secret runs only with -risky, and then after all others.
func TestRiskyLast(t *testing.T) {
	t.Parallel()
	for _, risky := range []bool{false, true} {
		sw := switchImage(t)
		before := running(t, sw)
		rep, err := runOn(t.Context(), t, sw, imageOptions(t.TempDir(), selection{Patterns: []string{"node/username/*", "node/lldp/*"}, Risky: risky}), nil)
		if err != nil {
			t.Fatal(err)
		}
		user := slices.IndexFunc(rep.Results, func(r Result) bool { return r.ID == "node/username/readback" })
		lldp := slices.IndexFunc(rep.Results, func(r Result) bool { return r.ID == "node/lldp/run/readback" })
		if user < 0 || lldp < 0 || user < lldp {
			t.Errorf("-risky %t: username at %d, lldp at %d", risky, user, lldp)
			continue
		}
		r := rep.Results[user]
		if ran := r.Status != NotRun; ran != risky {
			t.Errorf("-risky %t: %s %s", risky, r.Status, r.Reason)
		}
		backAtStart(t, sw, before, rep)
	}
}

// -stop-before ends a complete run before the unit it names, which a
// resumed run then makes.
func TestStopBefore(t *testing.T) {
	t.Parallel()
	sw := switchImage(t)
	o := imageOptions(t.TempDir(), selection{Patterns: []string{"node/cdp-run/*", "node/lldp/*"}})
	o.stopBefore = []string{"node/lldp*"}
	rep, err := runOn(t.Context(), t, sw, o, nil)
	if err != nil || rep.Outcome != "complete up to node/lldp/run (-stop-before)" || rep.Guard != "cancelled" {
		t.Fatalf("run: %v, outcome %q, guard %q", err, rep.Outcome, rep.Guard)
	}
	if slices.ContainsFunc(rep.Results, func(r Result) bool { return strings.HasPrefix(r.ID, "node/lldp/") }) {
		t.Error("the unit -stop-before names ran")
	}
	o.stopBefore, o.resume = nil, true
	rep, err = runOn(t.Context(), t, sw, o, nil)
	if err != nil || rep.Outcome != "complete" {
		t.Fatalf("resumed: %v, outcome %q", err, rep.Outcome)
	}
	if r := result(t, rep, "node/lldp/run/readback"); r.Status != Held {
		t.Errorf("resumed: %s %s", r.Status, r.Reason)
	}
}

// The lists of the grammar keyed by a secret the switch prints masked,
// which a run excludes whole where the starting configuration holds one of
// their entries: users, RADIUS, TACACS+ and SNMP hosts, SNMP users and NTP
// keys are keyed by what the switch prints as it is.
func TestMaskedKeyLists(t *testing.T) {
	var got []string
	var walk func(n *conf.Node, path string)
	walk = func(n *conf.Node, path string) {
		for _, c := range n.Children {
			if maskedKey(c) {
				got = append(got, path+"/"+c.Name)
			}
			walk(c, path+"/"+c.Name)
		}
	}
	walk(fastiron.Grammar(), "")
	if want := []string{"/snmp-server/community"}; !slices.Equal(got, want) {
		t.Errorf("%v; want %v", got, want)
	}
}
