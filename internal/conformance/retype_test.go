package conformance

import (
	"cmp"
	"slices"
	"strings"
	"testing"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

// withStratum is the capture with an NTP stratum, which the NTP units find
// and change.
func withStratum(t *testing.T, extra string) string {
	t.Helper()
	text := capture(t)
	if !strings.Contains(text, "ntp\n server") {
		t.Fatal("the capture holds no NTP server")
	}
	return strings.Replace(text, "ntp\n server", "ntp\n"+extra+" master stratum 5\n server", 1)
}

// keepsStratum keeps "master", as the ICX6430 keeps NTP "disable", where a
// stratum is typed over it.
func keepsStratum(held, line conf.Tree) bool {
	_, has := held["stratum"]
	_, typed := line["stratum"]
	return !has && typed
}

// Where the switch keeps a line of the starting configuration that a unit
// changed and the plan back types over it, the way back removes the line
// as printed and types the starting one; where the switch refuses that,
// it removes the block and types its starting lines again; where the
// block holds what cannot be typed again, the run stops.
func TestRetype(t *testing.T) {
	t.Parallel()
	const refused = "Error - not now"
	// ntpBefore is the grammar as it held NTP "disable serve" to overwrite
	// "disable", as the run on the ICX6430 that stopped there had it.
	ntpBefore := fastiron.Grammar().Copy()
	nodeAt(ntpBefore, []conf.PathElem{{Name: "ntp"}, {Name: "disable"}}).Keeps = nil
	cases := []struct {
		name  string
		extra string
		// root is the grammar of the run, fastiron's where nil; units the
		// pattern of its units, the stratum's where empty.
		root  *conf.Node
		units string
		dev   sim.Deviations
		// form is the removal the way back records, empty where the run
		// stops; never is a line it must not type.
		form, never string
	}{
		{name: "NTP disable", extra: " disable serve\n", root: ntpBefore, units: "node/ntp/disable/serve/*", form: `"ntp; no disable"`},
		{name: "the line", form: `"ntp; no master"`,
			dev: sim.Deviations{Keeps: map[string]func(held, line conf.Tree) bool{"/ntp/master": keepsStratum}}},
		{name: "the block", form: `"no ntp"`,
			dev: sim.Deviations{Keeps: map[string]func(held, line conf.Tree) bool{"/ntp/master": keepsStratum},
				Refuse: map[string]string{"no master": refused}}},
		{name: "a block that holds a secret", extra: " authentication-key key-id 7 md5 2 $ZW5jcnlwdGVkLWtleQ\n", never: "no ntp",
			dev: sim.Deviations{Keeps: map[string]func(held, line conf.Tree) bool{"/ntp/master": keepsStratum},
				Refuse: map[string]string{"no master": refused}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			sw := newSwitch(t)
			sw.RunningConfig = withStratum(t, c.extra)
			sw.Deviate = c.dev
			before := running(t, sw)
			units := cmp.Or(c.units, "node/ntp/master/stratum/*")
			o := testOptions(t.TempDir(), units)
			o.root = c.root
			rep, err := runOn(t.Context(), t, sw, o, nil)
			if r := result(t, rep, strings.TrimSuffix(units, "*")+"readback"); r.Status != Differs {
				t.Errorf("readback %s; want it to differ", r.Status)
			}
			if slices.ContainsFunc(sw.Lines(), func(l sim.Line) bool { return c.never != "" && l.Text == c.never }) {
				t.Errorf("%q typed", c.never)
			}
			if c.form == "" {
				if !strings.HasPrefix(rep.Outcome, "stopped: ") || !strings.HasPrefix(rep.Guard, "left scheduled") || len(rep.Residue) == 0 {
					t.Fatalf("outcome %q, guard %q, residue %q, %v", rep.Outcome, rep.Guard, rep.Residue, err)
				}
				return
			}
			if rep.Outcome != "complete" || rep.Guard != "cancelled" {
				t.Fatalf("outcome %q, guard %q, %v\n%s", rep.Outcome, rep.Guard, err, strings.Join(rep.Notes, "\n"))
			}
			if !slices.ContainsFunc(rep.Changes, func(ch Change) bool { return ch.What == changeWayBack && strings.Contains(ch.Detail, c.form) }) {
				t.Errorf("no way back %s among the changes %v", c.form, rep.Changes)
			}
			backAtStart(t, sw, before, rep)
		})
	}
}

// A unit whose way back the model itself cannot plan, played first on a
// fake switch, is not run.
func TestPreviewRefusesWayBack(t *testing.T) {
	t.Parallel()
	root := fastiron.Grammar().Copy()
	master := nodeAt(root, []conf.PathElem{{Name: "ntp"}, {Name: "master"}})
	master.Admits = func(_ *conf.Node, _, block conf.Tree, v any) error {
		line, _ := v.(conf.Tree)
		if _, held := block["master"]; held && line["stratum"] != nil {
			return &conf.PrintedError{Text: "Error - a stratum over master"}
		}
		return nil
	}
	if _, err := conf.Compile(root); err != nil {
		t.Fatal(err)
	}
	sw := newSwitch(t)
	sw.RunningConfig, sw.Grammar = withStratum(t, ""), root
	before := running(t, sw)
	o := testOptions(t.TempDir(), "node/ntp/master/stratum/*", "node/ntp/peer/readback")
	o.root, o.preview = root, true
	rep, err := runOn(t.Context(), t, sw, o, nil)
	if err != nil || rep.Outcome != "complete" {
		t.Fatalf("outcome %q, %v", rep.Outcome, err)
	}
	if r := result(t, rep, "node/ntp/master/stratum/readback"); r.Status != NotRun || !strings.Contains(r.Reason, "its way back fails") {
		t.Errorf("%s: %s", r.Status, r.Reason)
	}
	if r := result(t, rep, "node/ntp/peer/readback"); r.Status != Held {
		t.Errorf("node/ntp/peer/readback: %s %s", r.Status, r.Reason)
	}
	if slices.ContainsFunc(sw.Lines(), func(l sim.Line) bool { return strings.HasPrefix(l.Text, "master") }) {
		t.Error("a line of the refused unit was typed")
	}
	backAtStart(t, sw, before, rep)
}

// Units that change the starting configuration run after the others.
func TestPreviewOrder(t *testing.T) {
	t.Parallel()
	sw := newSwitch(t)
	o := testOptions(t.TempDir(), "node/ntp/*")
	o.preview = true
	var out strings.Builder
	rep, err := runOn(t.Context(), t, sw, o, &out)
	if err != nil || rep.Outcome != "complete" {
		t.Fatalf("outcome %q, %v", rep.Outcome, err)
	}
	changing, others := 0, 0
	for _, line := range strings.Split(out.String(), "\n") {
		id, ok := strings.CutPrefix(line, "[")
		if !ok {
			continue
		}
		_, id, _ = strings.Cut(id, "] ")
		id, _, _ = strings.Cut(id, ":")
		switch {
		case len(rep.Touches[id].Existing) > 0:
			changing++
		case changing > 0:
			t.Errorf("%s, which changes nothing of the starting configuration, runs after one that does", id)
		default:
			others++
		}
	}
	if changing == 0 || others == 0 {
		t.Errorf("%d units change the starting configuration, %d do not", changing, others)
	}
}
