package conformance

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/cli/plan"
	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/gnxi-kit/v2/cli/transcript"
)

// The way back types the grammar's removal of what a unit made. Where the
// switch keeps an object after it, the removal form of the grammar is
// wrong, and the ladder tries others before the run gives up: "no" and
// the line as the switch prints it, a masked secret as the unit typed it
// or left out; "no" and the lines the unit typed for it, then shorter and
// shorter prefixes of them down to its key. It targets only what the
// switch holds and the starting configuration lacks, outside the
// exclusions, and types no form whose words begin a line the starting
// configuration holds in the same block. A form that works is an implied
// change of the grammar.

// maxRemovalTries bounds the removal forms the ladder types after a unit.
const maxRemovalTries = 16

// madeObject is what the switch holds and the starting configuration
// lacks: an object of the grammar at path, or a line it does not know.
type madeObject struct {
	path     []conf.PathElem
	node     *conf.Node
	unparsed string
	// context are the lines that enter the blocks it stands in.
	context []string
}

func (o madeObject) String() string {
	if o.node == nil {
		return fmt.Sprintf("the line %q", o.unparsed)
	}
	return conf.FormatPath(o.path)
}

// removalForm is a line the ladder types in the blocks context enters.
type removalForm struct {
	context []string
	line    string
}

func (f removalForm) key() string { return strings.Join(append(slices.Clone(f.context), f.line), "\n") }

// ladder takes away, form by form, what the switch holds after label that
// the starting configuration lacks; own are the lines typed since it was
// last there, cur what it holds. It returns what the switch holds after;
// errStop where a form took away what the starting configuration holds.
func (r *runner) ladder(ctx context.Context, label string, own [][]session.Line, cur observed) (observed, error) {
	tried := map[string]bool{}
	tries := 0
	typed := r.played(own).Tree()
	var secrets []string
	for _, batch := range own {
		for _, l := range batch {
			secrets = append(secrets, l.Secrets...)
		}
	}
	for tries < maxRemovalTries {
		progress := false
		for _, o := range r.madeObjects(cur) {
			for _, f := range r.removalForms(o, own, typed, cur) {
				if tried[f.key()] || r.startHolds(f) {
					continue
				}
				if tries == maxRemovalTries {
					return cur, nil
				}
				tried[f.key()] = true
				tries++
				before := cur
				lines := make([]session.Line, 0, len(f.context)+1)
				for _, l := range append(slices.Clone(f.context), f.line) {
					held := slices.DeleteFunc(slices.Clone(secrets), func(s string) bool { return !strings.Contains(l, s) })
					lines = append(lines, session.Line{Text: l, Secrets: held})
				}
				shown := masked(f.line, secrets)
				m := r.typed(ctx, move{label: fmt.Sprintf("removal form %q after %s", shown, label), from: cur, after: cur}, lines)
				if m.readErr != nil {
					return cur, nil
				}
				if lost := r.lost(cur, m.after); lost != "" {
					return m.after, fmt.Errorf("%w: after %s the removal form %q took away what the starting configuration holds: %s",
						errStop, label, shown, lost)
				}
				cur = m.after
				if !slices.ContainsFunc(r.madeObjects(cur), func(x madeObject) bool { return x.String() == o.String() }) {
					r.removed(label, o, shown, before)
					progress = true
					break
				}
			}
			if progress {
				break
			}
		}
		if !progress {
			break
		}
	}
	return cur, nil
}

// takeRemovals gives the removal forms found since the last call to the
// results of the unit that made the switch keep what they took away: to
// the first that differs, else the first.
func (r *runner) takeRemovals(results []Result) {
	if len(r.removals) == 0 || len(results) == 0 {
		return
	}
	i := max(0, slices.IndexFunc(results, func(res Result) bool { return res.Status == Differs }))
	results[i].Changes = append(results[i].Changes, r.removals...)
	r.removals = nil
}

// masked is line with the secrets in it masked.
func masked(line string, secrets []string) string {
	for _, s := range secrets {
		line = strings.ReplaceAll(line, s, transcript.Mask)
	}
	return line
}

// removed records the form, as shown, that took o away; held is what the
// switch held before.
func (r *runner) removed(label string, o madeObject, form string, held observed) {
	detail := fmt.Sprintf("after %s the switch kept %s; %q took it away", label, o, form)
	path := ""
	if o.node != nil {
		path = pathNames(o.path)
		if t, ok := objectTree(r.root, held.tree, o.path); ok {
			if c, ok := o.node.Command(t.tree, t.own, true); ok {
				detail += fmt.Sprintf(", where the grammar types %q", masked(c.Line, c.Secrets))
			}
		}
	}
	r.notes = append(r.notes, "removal form: "+detail)
	r.removals = append(r.removals, Change{What: changeRemoval, Path: path, Detail: detail})
}

// madeObjects are the objects the switch holds in o and the starting
// configuration lacks, outside the exclusions, the outermost first, then
// the lines the grammar does not know that appeared.
func (r *runner) madeObjects(o observed) []madeObject {
	var out []madeObject
	for _, d := range plan.Verify(r.root, r.base.tree, o.tree) {
		if d.Want != nil || d.Got == nil || slices.ContainsFunc(r.excl, func(x exclusion) bool { return x.covers(d.Path) }) {
			continue
		}
		n := nodeAt(r.root, d.Path)
		context, ok := contextOf(r.root, o.tree, d.Path)
		if n == nil || !ok {
			// A form typed outside its block might take away another.
			continue
		}
		out = append(out, madeObject{path: d.Path, node: n, context: context})
	}
	slices.SortStableFunc(out, func(a, b madeObject) int { return len(a.path) - len(b.path) })
	seen := map[string]int{}
	for _, u := range r.base.unparsed {
		seen[strings.TrimSpace(u.Text)]++
	}
	blocks := textBlocks(o.text)
	for _, u := range o.unparsed {
		t := strings.TrimSpace(u.Text)
		if seen[t] > 0 {
			seen[t]--
			continue
		}
		var context []string
		if u.Line-1 < len(blocks) {
			context = blocks[u.Line-1].context
		}
		if indentOf(u.Text) > 0 && len(context) == 0 {
			continue
		}
		out = append(out, madeObject{unparsed: t, context: context})
	}
	return out
}

// lost says what of the starting configuration after holds otherwise than
// before, empty if nothing.
func (r *runner) lost(before, after observed) string {
	was := map[string]bool{}
	for _, d := range plan.Verify(r.root, r.base.tree, before.tree) {
		was[d.String()] = true
	}
	var out []string
	for _, d := range plan.Verify(r.root, r.base.tree, after.tree) {
		if d.Want != nil && !was[d.String()] {
			out = append(out, d.String())
		}
	}
	return strings.Join(out, "; ")
}
