package conformance

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/cli/plan"
	"github.com/uubk/gnxi-kit/v2/cli/session"
)

// The last resort of the way back, for an object of the starting
// configuration that a node unit's own lines changed and that neither the
// plan nor the replay takes back, as where the switch keeps a line typed
// over another (the ICX6430 keeps NTP "disable" where "disable serve" is
// typed over it). The ladder does not apply: it targets objects the
// starting configuration lacks. Two attempts, in order, for an object on
// the unit's own path:
//
//   - the line: "no" and the line of the object as the switch now prints
//     it, then the plan back, which types the starting line;
//   - the block: the removal of the block with a mode of its own that holds
//     the object, then the plan back, which types the block's starting
//     lines again; only for a block at or above the unit's path, not one
//     the switch always has, whose starting lines hold no secret, no
//     excluded object, no port but the test ports and no line the grammar
//     does not know.
//
// After each the run reads the switch back; where an attempt left it
// missing more of the starting configuration than before, the run stops at
// once. Where none gets the text back, the run stops with the guard
// pending. A sequence that works is an implied change of the grammar.

// maxRetypes bounds the attempts after a unit.
const maxRetypes = 4

// retypeTry is one attempt: the removal line typed in the blocks context
// enters, before the plan back.
type retypeTry struct {
	what    string
	context []string
	line    string
}

func (t retypeTry) key() string { return strings.Join(append(slices.Clone(t.context), t.line), "\n") }

// unitPath is the grammar path of the node unit label names, empty for
// another.
func unitPath(label string) string {
	rest, ok := strings.CutPrefix(label, kindNode+"/")
	if !ok {
		return ""
	}
	return "/" + rest
}

// onPath reports whether grammar path p is the unit's path u, above it or
// below it.
func onPath(p, u string) bool {
	return p == u || strings.HasPrefix(u, p+"/") || strings.HasPrefix(p, u+"/")
}

// retype tries the attempts for the objects of the starting configuration
// cur differs at on the unit's path. It returns what the switch holds
// after, and errStop where an attempt took away more of the starting
// configuration than before.
func (r *runner) retype(ctx context.Context, label string, cur observed) (observed, error) {
	unit := unitPath(label)
	if unit == "" {
		return cur, nil
	}
	tried := map[string]bool{}
	for tries := 0; tries < maxRetypes && !r.restored(cur); {
		var next []retypeTry
		for _, t := range r.retypeTries(unit, cur) {
			if !tried[t.key()] {
				next = append(next, t)
			}
		}
		if len(next) == 0 {
			return cur, nil
		}
		t := next[0]
		tried[t.key()] = true
		tries++
		before := cur
		lines := make([]session.Line, 0, len(t.context)+1)
		for _, l := range append(slices.Clone(t.context), t.line) {
			lines = append(lines, session.Line{Text: l})
		}
		m := r.typed(ctx, move{label: fmt.Sprintf("the way back: %q after %s", t.line, label), from: cur, after: cur}, lines)
		if m.readErr != nil {
			return cur, nil
		}
		back := r.apply(ctx, m.after, r.base.tree, fmt.Sprintf("restore after %q after %s", t.line, label))
		if back.readErr != nil {
			return m.after, nil
		}
		cur = back.after
		if r.restored(cur) {
			r.retyped(label, t, back.plan)
			return cur, nil
		}
		if lost := r.lost(before, cur); lost != "" {
			return cur, fmt.Errorf("%w: after %s the removal of %s, %q, and the plan back took away what the starting configuration holds: %s",
				errStop, label, t.what, t.line, lost)
		}
	}
	return cur, nil
}

// retypeTries are the attempts for the objects of the starting
// configuration o differs at on the unit's path, the line before the
// block for each.
func (r *runner) retypeTries(unit string, o observed) []retypeTry {
	var out []retypeTry
	add := func(t retypeTry, ok bool) {
		if ok && !slices.ContainsFunc(out, func(x retypeTry) bool { return x.key() == t.key() }) {
			out = append(out, t)
		}
	}
	for _, d := range plan.Verify(r.root, r.base.tree, o.tree) {
		if d.Want == nil || !onPath(pathNames(d.Path), unit) || slices.ContainsFunc(r.excl, func(x exclusion) bool { return x.covers(d.Path) }) {
			continue
		}
		at := ownLine(r.root, d.Path)
		if at == nil {
			continue
		}
		if n := nodeAt(r.root, at); !n.Block() {
			add(r.lineTry(at, o))
			at = at[:len(at)-1]
		}
		add(r.blockTry(unit, enclosingBlock(r.root, at), o))
	}
	return out
}

// ownLine is the deepest prefix of path whose node has a line of its own,
// nil where none has.
func ownLine(root *conf.Node, path []conf.PathElem) []conf.PathElem {
	for i := len(path); i > 0; i-- {
		if n := nodeAt(root, path[:i]); n != nil && n.Cmd != "" {
			return path[:i]
		}
	}
	return nil
}

// enclosingBlock is the deepest prefix of path, path included, whose node
// is a block with a mode of its own, nil where none is.
func enclosingBlock(root *conf.Node, path []conf.PathElem) []conf.PathElem {
	for i := len(path); i > 0; i-- {
		if n := nodeAt(root, path[:i]); n != nil && n.Block() {
			return path[:i]
		}
	}
	return nil
}

// lineTry is "no" and the line of the object at path as o holds it, where
// it holds it and the line holds no secret.
func (r *runner) lineTry(path []conf.PathElem, o observed) (retypeTry, bool) {
	n := nodeAt(r.root, path)
	t, ok := objectTree(r.root, o.tree, path)
	if !ok || n.Kind != conf.KContainer && n.Kind != conf.KList && t.own == nil {
		return retypeTry{}, false
	}
	context, ok := contextOf(r.root, o.tree, path)
	if !ok || n.Secret || holdsSecretValue(n, t.tree) {
		return retypeTry{}, false
	}
	c, ok := n.Command(t.tree, t.own, true)
	if !ok || len(c.Secrets) > 0 {
		return retypeTry{}, false
	}
	return retypeTry{what: "the line " + conf.FormatPath(path), context: context, line: c.Line}, true
}

// blockTry is the removal of the block at path, where it may be removed
// and every line it starts with typed again.
func (r *runner) blockTry(unit string, path []conf.PathElem, o observed) (retypeTry, bool) {
	if path == nil || !strings.HasPrefix(unit+"/", pathNames(path)+"/") {
		return retypeTry{}, false
	}
	n := nodeAt(r.root, path)
	start, held := lookupHolder(r.base.tree, path)
	now, holds := lookupHolder(o.tree, path)
	if !held || !holds || n.Fixed(start) || holdsSecretValue(n, start) || r.namesOtherPorts(n, start) {
		return retypeTry{}, false
	}
	if slices.ContainsFunc(r.excl, func(x exclusion) bool { return x.covers(path) }) {
		return retypeTry{}, false
	}
	names := pathNames(path)
	if slices.ContainsFunc(r.base.unparsed, func(u conf.Unparsed) bool { return u.Mode == names || strings.HasPrefix(u.Mode, names+"/") }) {
		return retypeTry{}, false
	}
	context, ok := contextOf(r.root, o.tree, path)
	if !ok {
		return retypeTry{}, false
	}
	c, ok := n.Command(now, nil, true)
	if !ok || len(c.Secrets) > 0 {
		return retypeTry{}, false
	}
	return retypeTry{what: "the block " + conf.FormatPath(path), context: context, line: c.Line}, true
}

// namesOtherPorts reports whether t, below n, names a port other than the
// test ports in a port list.
func (r *runner) namesOtherPorts(n *conf.Node, t conf.Tree) bool {
	for _, c := range n.Children {
		switch v := t[c.Name].(type) {
		case conf.Tree:
			if r.namesOtherPorts(c, v) {
				return true
			}
		case []conf.Tree:
			if slices.ContainsFunc(v, func(e conf.Tree) bool { return r.namesOtherPorts(c, e) }) {
				return true
			}
		case []string:
			if c.Ranges != nil && slices.ContainsFunc(v, func(p string) bool { return !slices.Contains(r.set.TestPorts, p) }) {
				return true
			}
		}
	}
	return false
}

// retyped records the attempt that took the switch back, and the plan that
// followed it, as an implied change of the grammar.
func (r *runner) retyped(label string, t retypeTry, back plan.Plan) {
	var typed []string
	for _, s := range back.Steps {
		typed = append(typed, s.Label())
	}
	detail := fmt.Sprintf("after %s the plan back did not take the switch back; the removal of %s, %q, then %q, did",
		label, t.what, strings.Join(append(slices.Clone(t.context), t.line), "; "), strings.Join(typed, "; "))
	r.notes = append(r.notes, "way back: "+detail)
	r.removals = append(r.removals, Change{What: changeWayBack, Path: unitPath(label), Detail: detail})
}
