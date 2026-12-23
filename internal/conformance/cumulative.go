package conformance

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/icx-gnmi/v2/fastiron"
)

// Runs add up: every result carries the hash of what its unit expects, and
// a run skips a unit whose checks held in an earlier run with the same
// hash (-skip-held); -merge makes one report of several runs, each check
// with its latest verdict and the run that gave it.

// unitHash is the hash of what unit u expects: the starting configuration,
// for a node unit the grammar of its nodes and the instances it types, for
// a named check the whole grammar.
func (r *runner) unitHash(u *unit) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00%s\x00", u.id, strings.Join(u.checks, ","), r.base.text)
	if u.kind != kindNode {
		if r.grammarYANG == "" {
			r.grammarYANG = conf.YANG(fastiron.YANGModule(), r.root)
		}
		fmt.Fprint(h, r.grammarYANG)
		return hex.EncodeToString(h.Sum(nil))[:16]
	}
	for _, n := range u.chain[:len(u.chain)-1] {
		describe(h, n, false)
	}
	describe(h, u.node(), true)
	counts := []int{1}
	if slices.Contains(u.checks, nodeCheckID(u.path, aspectOrder)) {
		counts = append(counts, 2)
	}
	for _, count := range counts {
		inst, err := r.b.build(u.chain, count)
		if err != nil {
			fmt.Fprintf(h, "%v\x00", err)
			continue
		}
		fmt.Fprintf(h, "%s\x00%s\x00", modelText(r.root, inst.with), modelText(r.root, inst.without))
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// describe writes what of n makes its lines and how the switch takes
// them, with its children when deep.
func describe(w io.Writer, n *conf.Node, deep bool) {
	notes := func(nt conf.Note) string {
		var out []string
		for _, re := range nt.Lines {
			out = append(out, re.String())
		}
		return strings.Join(out, "|")
	}
	yang := ""
	if n.Type != nil {
		yang = n.Type.YANG
	}
	fmt.Fprintf(w, "%s %d %q %q %v %q %t %d %t %q %t %q %d %q %q %t %t %t %t %v %q %q %q %d %t\x00",
		n.Name, n.Kind, n.Cmd, n.Remove, n.Keys, yang, n.Overwrite, n.Repeat, n.Content, n.After, n.Default, n.Unprinted,
		n.Indent, n.Exit, n.Prompt, n.SameMode, n.Once, n.Reload, n.Admits != nil, n.Clears,
		notes(n.Notes), notes(n.RemoveNotes), notes(n.OpenNotes), n.Image, n.Secret)
	// Written where set only, so that the hash of a node without them
	// stays.
	if n.Implied != "" || n.RemoveAbsent != "" || n.Members || n.Stays {
		fmt.Fprintf(w, "%q %q %t %t\x00", n.Implied, n.RemoveAbsent, n.Members, n.Stays)
	}
	if n.Keeps != nil {
		fmt.Fprint(w, "keeps\x00")
	}
	if deep {
		for _, c := range n.Children {
			describe(w, c, true)
		}
	}
}

// earlier are the results of earlier runs, by check ID, the latest of each
// first.
type earlier map[string]Result

// loadEarlier reads the reports of dirs, merged ones too.
func loadEarlier(dirs []string) (earlier, error) {
	reps, err := loadReports(dirs)
	if err != nil {
		return nil, err
	}
	return earlier(latest(reps)), nil
}

// skip gives the results of unit u from an earlier run, where each of its
// checks has a result there with the hash of u, none of them differs, and
// one held; nil otherwise.
func (e earlier) skip(u *unit, hash string) []Result {
	held := false
	out := make([]Result, 0, len(u.checks))
	for _, id := range u.checks {
		res, ok := e[id]
		if !ok || res.Hash != hash || res.Status == Differs {
			return nil
		}
		held = held || res.Status == Held
		out = append(out, res)
	}
	if !held {
		return nil
	}
	return out
}

// loadReports reads the report of each of dirs, oldest first, each result
// marked with its run where it has none.
func loadReports(dirs []string) ([]*Report, error) {
	var out []*Report
	for _, d := range dirs {
		rep, err := loadReport(d)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", d, err)
		}
		for i := range rep.Results {
			if rep.Results[i].Run == "" {
				rep.Results[i].Run = filepath.Base(filepath.Clean(d))
			}
		}
		out = append(out, rep)
	}
	slices.SortStableFunc(out, func(a, b *Report) int { return a.Started.Compare(b.Started) })
	return out, nil
}

// latest is the latest verdict of each check over reps, oldest first: the
// latest that held or differs, else the latest reason it was not run. A
// check not run with other expectations than those of its verdict (another
// hash: the grammar changed) has none, nor has one the model has no plan
// for any more: the verdict was typed from a plan, and the hash, which
// holds a function of the grammar only by whether it is there, misses
// that change.
func latest(reps []*Report) map[string]Result {
	out := map[string]Result{}
	for _, rep := range reps {
		for _, res := range rep.Results {
			if old, ok := out[res.ID]; ok && res.Status == NotRun && old.Status != NotRun &&
				(res.Hash == "" || res.Hash == old.Hash) && !strings.Contains(res.Reason, ": "+noPlan+": ") {
				continue
			}
			out[res.ID] = res
		}
	}
	return out
}

// merge writes into out the report of the runs in dirs: each check the
// grammar has with its latest verdict and its run, the settings and target
// of the latest run, the side effects of all.
func merge(dirs []string, out string, w io.Writer) error {
	reps, err := loadReports(dirs)
	if err != nil {
		return err
	}
	if len(reps) == 0 {
		return fmt.Errorf("-merge: no run")
	}
	last := reps[len(reps)-1]
	m := &Report{
		Tool: tool, Started: reps[0].Started, Finished: last.Finished, Settings: last.Settings, Target: last.Target,
		Excluded: last.Excluded, Guard: last.Guard, Residue: last.Residue,
		Outcome: fmt.Sprintf("merged from %d runs", len(reps)),
	}
	byID := latest(reps)
	known := map[string]bool{}
	for _, u := range catalogue(fastiron.Grammar()) {
		for _, id := range u.checks {
			known[id] = true
		}
	}
	var order, gone []string
	for _, rep := range reps {
		for _, res := range rep.Results {
			switch {
			case slices.Contains(order, res.ID), slices.Contains(gone, res.ID):
			case !known[res.ID] && res.Kind != kindRead:
				gone = append(gone, res.ID)
			default:
				order = append(order, res.ID)
			}
		}
		m.Notes = append(m.Notes, fmt.Sprintf("run %s, started %s: %s", rep.runName(), rep.Started.Format(time.RFC3339), rep.Outcome))
		m.SideEffects = append(m.SideEffects, rep.SideEffects...)
	}
	for _, id := range order {
		m.Results = append(m.Results, byID[id])
	}
	if len(gone) > 0 {
		m.Notes = append(m.Notes, fmt.Sprintf("left out, as the grammar has these checks no more: %s", strings.Join(gone, ", ")))
	}
	if err := os.MkdirAll(out, 0o700); err != nil {
		return err
	}
	if err := m.save(out); err != nil {
		return err
	}
	m.summaryText(w)
	return nil
}

// runName names the run of a report by its first result.
func (rep *Report) runName() string {
	if len(rep.Results) == 0 {
		return "(empty)"
	}
	return rep.Results[0].Run
}
