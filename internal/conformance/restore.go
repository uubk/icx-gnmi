package conformance

import (
	"context"
	"fmt"
	"strings"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/cli/plan"
	"github.com/uubk/gnxi-kit/v2/cli/session"
)

// restored reports whether o is the starting configuration: the text the
// switch prints is the same, byte for byte, so that no line the grammar
// does not know can hide, and so is the tree.
func (r *runner) restored(o observed) bool {
	return o.text == r.base.text && len(plan.Verify(r.root, r.base.tree, o.tree)) == 0
}

// residue says where o differs from the starting configuration.
func (r *runner) residue(o observed) []string {
	var out []string
	for _, d := range plan.Verify(r.root, r.base.tree, o.tree) {
		out = append(out, d.String())
	}
	seen := map[string]int{}
	for _, u := range r.base.unparsed {
		seen[strings.TrimSpace(u.Text)]++
	}
	for _, u := range o.unparsed {
		if t := strings.TrimSpace(u.Text); seen[t] > 0 {
			seen[t]--
		} else {
			out = append(out, fmt.Sprintf("a line the grammar does not know appeared in %s: %q", u.Mode, t))
		}
	}
	for t, n := range seen {
		if n > 0 {
			out = append(out, fmt.Sprintf("a line the grammar does not know is gone: %q", t))
		}
	}
	if len(out) == 0 && o.text != r.base.text {
		out = append(out, "the configuration prints otherwise: "+hunksString(hunks(strings.Split(r.base.text, "\n"), strings.Split(o.text, "\n"))))
	}
	return out
}

// restore brings the switch back to the starting configuration and checks
// that it is: twice by a plan from what it holds, the second time through a
// new session, then by undoing the lines typed since it was last there,
// then by other removal forms (ladder), then by retyping what of the
// starting configuration a node unit changed (retype). Then it removes the
// blocks those lines opened that the switch may hold unseen (clearOpened).
// It returns errStop with the residue when the switch stays elsewhere.
func (r *runner) restore(ctx context.Context, label string) error {
	own := r.since
	r.restoring = true
	defer func() { r.restoring, r.since = false, nil }()
	if err := r.restoreText(ctx, label, own); err != nil {
		return err
	}
	return r.clearOpened(ctx, label, own)
}

// restoreText takes the switch back to the text of the starting
// configuration; own are the lines typed since it was last there.
func (r *runner) restoreText(ctx context.Context, label string, own [][]session.Line) error {
	var last []string
	for attempt := range 2 {
		if attempt > 0 {
			r.drop()
		}
		cur, err := r.read(ctx)
		if err != nil {
			last = []string{err.Error()}
			continue
		}
		if r.restored(cur) {
			return nil
		}
		effects := r.changedObjects(cur)
		if attempt == 0 {
			for _, e := range effects {
				e.Unit = label
				r.effects = append(r.effects, e)
			}
		}
		if x := excludedChanged(effects); x != "" {
			return fmt.Errorf("%w: after %s the switch differs at %s; the way back types no line for an excluded object", errStop, label, x)
		}
		m := r.apply(ctx, cur, r.base.tree, "restore after "+label)
		if m.readErr == nil && r.restored(m.after) {
			return nil
		}
		last = r.residue(m.after)
		if f := m.failed(); f != "" {
			last = append(last, f)
		}
	}
	if r.planOnly {
		return fmt.Errorf("%w: the plan back does not take the switch back after %s: %s", errStop, label, strings.Join(last, "; "))
	}
	if len(own) > 0 {
		m := r.undo(ctx, label, own)
		if m.readErr == nil && r.restored(m.after) {
			r.notes = append(r.notes, fmt.Sprintf("after %s the plan from what the switch printed did not take it back (%s); undoing the lines typed did", label, strings.Join(last, "; ")))
			return nil
		}
		if f := m.failed(); f != "" {
			last = append(last, "undoing the lines typed: "+f)
		}
		if held, err := r.read(ctx); err == nil {
			cur, err := r.ladder(ctx, label, own, held)
			if err != nil {
				return err
			}
			if !r.restored(cur) {
				cur = r.apply(ctx, cur, r.base.tree, "restore after the removal forms after "+label).after
			}
			if r.restored(cur) {
				r.notes = append(r.notes, fmt.Sprintf("after %s neither the plan nor undoing the lines typed took the switch back (%s); other removal forms did", label, strings.Join(last, "; ")))
				return nil
			}
			last = append(last, "after the removal forms: "+strings.Join(r.residue(cur), "; "))
			if cur, err = r.retype(ctx, label, cur); err != nil {
				return err
			}
			if r.restored(cur) {
				return nil
			}
			if unitPath(label) != "" {
				last = append(last, "after retyping what the unit changed: "+strings.Join(r.residue(cur), "; "))
			}
		}
	}
	return fmt.Errorf("%w: the switch is not back at the starting configuration after %s: %s", errStop, label, strings.Join(last, "; "))
}

// undo plays the lines typed since the switch was last at the starting
// configuration on the model, from there, and types the plan from what the
// model then holds back to the start: the removal of what the lines made,
// which reaches what the switch prints in a way the grammar does not read.
// A line the model refuses changes nothing of what it holds.
func (r *runner) undo(ctx context.Context, label string, typed [][]session.Line) move {
	return r.apply(ctx, observed{tree: r.played(typed).Tree()}, r.base.tree, "undo after "+label)
}

// played is the model of batches of lines typed from the starting
// configuration. A line the model refuses changes nothing of what it
// holds.
func (r *runner) played(batches [][]session.Line) *conf.Config {
	cfg := conf.NewConfig(r.root, r.base.tree)
	for _, batch := range batches {
		k := cfg.Cursor()
		for _, l := range batch {
			_, _ = k.Line(l.Text)
			for _, c := range l.Continuation {
				_, _ = k.Line(c)
			}
		}
	}
	return cfg
}
