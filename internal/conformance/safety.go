package conformance

import (
	"fmt"
	"slices"
	"strings"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/cli/plan"
)

// What a unit may change of the starting configuration, beyond what the
// preview tells: a line for a new object can change an existing one, as
// "no snmp-server community <name> rw "default"", for a community the
// ICX6430 lacked, cleared that word of the community it had. After every
// unit the run compares what the switch prints with the starting
// configuration, records what of it the unit changed, and types no line
// for an excluded object: it stops, and the guard reload reboots the
// switch into its saved configuration.

// sideEffect is an object of the starting configuration that a unit
// changed.
type sideEffect struct {
	Unit   string `json:"unit"`
	Object string `json:"object"`
	// Excluded is why the object is excluded, empty if it is not.
	Excluded string `json:"excluded,omitempty"`
}

// maskedKey reports whether the entries of list n are keyed by a secret the
// switch prints masked, so that all of them print alike.
func maskedKey(n *conf.Node) bool {
	if n == nil || n.Kind != conf.KList {
		return false
	}
	return slices.ContainsFunc(n.Keys, func(k string) bool { return n.Child(k).Secret })
}

// holdsSecretValue reports whether t, below n, holds a secret.
func holdsSecretValue(n *conf.Node, t conf.Tree) bool {
	for _, c := range n.Children {
		switch v := t[c.Name].(type) {
		case conf.Tree:
			if holdsSecretValue(c, v) {
				return true
			}
		case []conf.Tree:
			if slices.ContainsFunc(v, func(e conf.Tree) bool { return holdsSecretValue(c, e) }) {
				return true
			}
		case string:
			if c.Secret {
				return true
			}
		}
	}
	return false
}

// maskedLists excludes the lists keyed by a masked secret that the starting
// configuration holds entries of, whole: a new entry prints as one of its
// own, and no line can name one of them.
func maskedLists(n *conf.Node, t conf.Tree, path []conf.PathElem) []exclusion {
	var out []exclusion
	for _, c := range n.Children {
		at := append(slices.Clip(path), conf.PathElem{Name: c.Name})
		switch v := t[c.Name].(type) {
		case conf.Tree:
			out = append(out, maskedLists(c, v, at)...)
		case []conf.Tree:
			if maskedKey(c) {
				out = append(out, excluding(at, fmt.Sprintf("its entries are keyed by a secret the switch prints masked (%s), and the starting configuration holds %d: a new one prints as these do, and no line can name one of them", c.Child(c.Keys[0]).Mask, len(v)), false))
			}
		}
	}
	return out
}

// risky says why unit u is left to the end of a run, and not run without
// -risky, empty if it is not: it changes a list of which the starting
// configuration holds an entry with a secret, which a slip changes in a
// way the way back cannot restore.
func (r *runner) risky(u *unit) string {
	if u.kind != kindNode {
		return ""
	}
	t := r.base.tree
	for i, n := range u.chain {
		if n.Kind == conf.KList && slices.ContainsFunc(entries(t, n.Name), func(e conf.Tree) bool { return holdsSecretValue(n, e) }) {
			return fmt.Sprintf("%s holds entries with secrets in the starting configuration", grammarPath(u.chain[:i+1]))
		}
		next, _ := t[n.Name].(conf.Tree)
		if n.Kind == conf.KList || next == nil {
			return ""
		}
		t = next
	}
	return ""
}

// changedObjects are the objects of the starting configuration that o
// differs from it at, the test ports aside, with the exclusion of each, if
// one covers it.
func (r *runner) changedObjects(o observed) []sideEffect {
	base := conf.Normalize(r.root, r.base.tree)
	var out []sideEffect
	for _, c := range conf.Diff(r.root, base, conf.Normalize(r.root, o.tree)) {
		kind, what := r.touch(base, c)
		if kind != touchExisting {
			continue
		}
		e := sideEffect{Object: what[0]}
		for _, x := range r.excl {
			if x.covers(c.Path) {
				e.Excluded = x.Reason
				break
			}
		}
		if !slices.Contains(out, e) {
			out = append(out, e)
		}
	}
	return out
}

// excludedChanged says which excluded objects of the starting
// configuration o differs at, empty if none: the way back types no line for
// them.
func excludedChanged(effects []sideEffect) string {
	var out []string
	for _, e := range effects {
		if e.Excluded != "" {
			out = append(out, fmt.Sprintf("%s (excluded: %s)", e.Object, e.Excluded))
		}
	}
	return strings.Join(out, "; ")
}

// holdsMaskedKey reports whether t, below n, holds an entry of a list keyed
// by a masked secret.
func holdsMaskedKey(n *conf.Node, t conf.Tree) bool {
	for _, c := range n.Children {
		switch v := t[c.Name].(type) {
		case conf.Tree:
			if holdsMaskedKey(c, v) {
				return true
			}
		case []conf.Tree:
			if maskedKey(c) && len(v) > 0 || slices.ContainsFunc(v, func(e conf.Tree) bool { return holdsMaskedKey(c, e) }) {
				return true
			}
		}
	}
	return false
}

// verify is where got, a configuration the switch printed, does not hold
// want: as the switch prints want, where want keys an entry by a secret
// the switch masks.
func (r *runner) verify(want, got conf.Tree) plan.Differences {
	if holdsMaskedKey(r.root, want) {
		want = r.parsedText(modelText(r.root, want)).tree
	}
	return plan.Verify(r.root, want, got)
}

// typedModel is the model of the lines typed since the switch was last at
// the starting configuration, played from there, where it prints as o
// does: it knows the secrets that key the entries o prints masked.
func (r *runner) typedModel(o observed) (conf.Tree, bool) {
	t := r.played(r.since).Tree()
	return t, slices.Equal(r.modelLines(t), r.printedLines(o))
}
