package conformance

import (
	"slices"
	"testing"

	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

// A switch that refuses the rules of a new named access list holds the
// list empty, which it does not print: the way back removes it all the
// same, and the residue check finds no list left.
func TestOpenedBlockRemoved(t *testing.T) {
	t.Parallel()
	sw := newSwitch(t)
	sw.Deviate = sim.Deviations{Refuse: map[string]string{"permit ip any any": "Error - the rule is refused"}}
	before := running(t, sw)
	rep, err := runOn(t.Context(), t, sw, testOptions(t.TempDir(), "node/ip/access-list/*"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if r := result(t, rep, "node/ip/access-list/accept"); r.Status != Differs {
		t.Errorf("node/ip/access-list/accept: %s; want it to differ", r.Status)
	}
	if r := result(t, rep, checkID(kindRead, "residue")); r.Status != Held {
		t.Errorf("read/residue: %s %s\n%s", r.Status, r.Reason, r.Observed)
	}
	if held := accessLists(t, sw); slices.Contains(held, "conftest-ext") {
		t.Errorf("the switch holds %v after the run", held)
	}
	backAtStart(t, sw, before, rep)
}

// A list the switch holds and does not print is residue.
func TestResidueFound(t *testing.T) {
	t.Parallel()
	sw := newSwitch(t)
	s, err := session.New(t.Context(), sw.Conn(sim.PrefixSSH), session.Options{Dialect: fastiron.Dialect()})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EnterConfig(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Configure(t.Context(), []session.Line{{Text: "ip access-list standard left-over"}, {Text: "exit"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.ExitConfig(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.Close()
	rep, err := runOn(t.Context(), t, sw, testOptions(t.TempDir(), "node/ntp/accept"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if r := result(t, rep, checkID(kindRead, "residue")); r.Status != Differs {
		t.Errorf("read/residue: %s; want it to differ\n%s", r.Status, r.Observed)
	}
}

// accessLists are the access lists sw holds, printed or not.
func accessLists(t *testing.T, sw *sim.Switch) []string {
	t.Helper()
	s, err := session.New(t.Context(), sw.Conn(sim.PrefixSSH), session.Options{Dialect: fastiron.Dialect()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	out, err := s.Exec(t.Context(), showACLs)
	if err != nil {
		t.Fatal(err)
	}
	names, _ := aclNames(out)
	return names
}

func TestACLNames(t *testing.T) {
	t.Parallel()
	cases := []struct {
		out           string
		names, unread []string
	}{
		{out: ""},
		{out: "Standard IP access list 10 : 1 entries\n permit any\nExtended IP access list conftest-ext\n deny ip any any", names: []string{"10", "conftest-ext"}},
		{out: "Extended IP access list conftest-ext: 2 entries", names: []string{"conftest-ext"}},
		{out: "ACL conftest-ext (extended)\n permit ip any any", unread: []string{"ACL conftest-ext (extended)", "permit ip any any"}},
	}
	for _, c := range cases {
		names, unread := aclNames(c.out)
		if !slices.Equal(names, c.names) || !slices.Equal(unread, c.unread) {
			t.Errorf("%q: %q, %q; want %q, %q", c.out, names, unread, c.names, c.unread)
		}
	}
}
