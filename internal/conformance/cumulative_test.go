package conformance

import (
	"io"
	"path/filepath"
	"strings"
	"testing"
)

// A second run skips the units whose checks held in the first with the
// same expectations, and runs them where the starting configuration
// differs; the merged report has each check from the run that gave it.
func TestSkipHeldAndMerge(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	runs := []struct {
		name   string
		reword string // a line of the starting configuration said otherwise
		skip   []string
		typed  bool
	}{
		{name: "a", typed: true},
		{name: "b", skip: []string{"a"}, typed: false},
		{name: "c", skip: []string{"a", "b"}, reword: "logging console", typed: true},
	}
	sel := selection{Patterns: []string{"node/lldp/*", "node/cdp-run/*"}}
	for _, r := range runs {
		sw := switchImage(t)
		if r.reword != "" {
			sw.RunningConfig = strings.Replace(sw.RunningConfig, r.reword+"\n", "", 1)
		}
		o := imageOptions(filepath.Join(dir, r.name), sel)
		for _, s := range r.skip {
			o.skipHeld = append(o.skipHeld, filepath.Join(dir, s))
		}
		rep, err := runOn(t.Context(), t, sw, o, nil)
		if err != nil || rep.Outcome != "complete" {
			t.Fatalf("%s: %v, %q", r.name, err, rep.Outcome)
		}
		res := result(t, rep, "node/lldp/run/readback")
		if res.Status != Held || res.Hash == "" {
			t.Errorf("%s: %s, hash %q", r.name, res.Status, res.Hash)
		}
		if typed := len(sw.Lines()) > 0; typed != r.typed {
			t.Errorf("%s: typed %t, want %t; result from run %q", r.name, typed, r.typed, res.Run)
		}
	}
	out := filepath.Join(dir, "merged")
	if err := merge([]string{filepath.Join(dir, "a"), filepath.Join(dir, "b"), filepath.Join(dir, "c")}, out, io.Discard); err != nil {
		t.Fatal(err)
	}
	m, err := loadReport(out)
	if err != nil {
		t.Fatal(err)
	}
	if res := result(t, m, "node/lldp/run/readback"); res.Status != Held || res.Run != "c" {
		t.Errorf("merged: %s from run %q", res.Status, res.Run)
	}
	if !strings.HasPrefix(m.Outcome, "merged from 3 runs") {
		t.Errorf("outcome %q", m.Outcome)
	}
}

// A later run that does not run a check keeps its verdict, unless it did
// not run it with other expectations or for want of a plan.
func TestLatest(t *testing.T) {
	t.Parallel()
	const id = "node/lldp/run/readback"
	cases := []struct {
		name string
		then Result
		want Status
	}{
		{"not run, same expectations", Result{ID: id, Status: NotRun, Hash: "a"}, Differs},
		{"not run, no hash", Result{ID: id, Status: NotRun}, Differs},
		{"not run, other expectations", Result{ID: id, Status: NotRun, Hash: "b"}, NotRun},
		{"no plan any more", Result{ID: id, Status: NotRun, Hash: "a", Reason: "node/lldp/run: add it: " + noPlan + ": refused"}, NotRun},
		{"held", Result{ID: id, Status: Held, Hash: "b"}, Held},
	}
	for _, c := range cases {
		reps := []*Report{{Results: []Result{{ID: id, Status: Differs, Hash: "a"}}}, {Results: []Result{c.then}}}
		if got := latest(reps)[id].Status; got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}
