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

// runNode checks one node of the grammar: it makes a minimal instance of
// it on top of the starting configuration, adds it and takes it away, and
// compares each step with the model. A node the starting configuration
// holds already is taken away first and then added again.
func runNode(ctx context.Context, r *runner, u *unit) []Result {
	inst, err := r.b.build(u.chain, 1)
	if err != nil {
		return u.notRun(err.Error())
	}
	if reason := r.refuse(inst); reason != "" {
		return u.notRun(reason)
	}
	results := map[string]Result{}
	cur := r.base
	var add, remove move
	if inst.present {
		remove = r.apply(ctx, cur, inst.without, u.id+": take it away")
		add = r.apply(ctx, remove.after, inst.with, u.id+": add it again")
	} else {
		setup := r.apply(ctx, cur, inst.without, u.id+": its context")
		if f := setupFailed(r, setup); f != "" {
			return u.notRun(fmt.Sprintf("its context could not be made (%s): %s", setup.at, f))
		}
		add = r.apply(ctx, setup.after, inst.with, u.id+": add it")
	}
	// A node the model takes no line for, as one whose context the instance
	// lacks, is not typed: none of its checks says anything.
	for _, m := range []move{add, remove} {
		if m.planErr != nil {
			return u.notRun(fmt.Sprintf("%s: %s: %v", m.label, noPlan, m.planErr))
		}
	}
	cur = add.after
	added := add.failed() == "" && len(r.verify(inst.with, add.after.tree)) == 0
	for _, a := range []string{aspectChange, aspectDuplicate} {
		id := nodeCheckID(u.path, a)
		if !slices.Contains(u.checks, id) {
			continue
		}
		if !added {
			results[id] = notRun(id, kindNode, u.path, u.evidenceName(), "the node could not be added")
			continue
		}
		if len(r.verify(inst.with, cur.tree)) > 0 {
			cur = r.apply(ctx, cur, inst.with, u.id+": back to it").after
		}
		var res Result
		if a == aspectChange {
			res, cur = r.changeCheck(ctx, u, inst, cur)
		} else {
			res, cur = r.duplicateCheck(ctx, u, inst, cur)
		}
		results[id] = res
	}
	if !inst.present {
		if added && len(r.verify(inst.with, cur.tree)) > 0 {
			cur = r.apply(ctx, cur, inst.with, u.id+": back to it").after
		}
		remove = r.apply(ctx, cur, inst.without, u.id+": take it away")
		cur = remove.after
	}
	moves := []move{add, remove}
	if inst.present {
		moves = []move{remove, add}
	}
	ev := u.evidenceName()
	for _, a := range []string{aspectAccept, aspectMode, aspectOutput, aspectReadback} {
		id := nodeCheckID(u.path, a)
		v := newVerdict(id, kindNode, u.path, ev, moves[0].at)
		switch a {
		case aspectAccept:
			results[id] = r.judgeAccept(v, moves...)
		case aspectMode:
			results[id] = r.judgeMode(v, moves...)
		case aspectOutput:
			results[id] = r.judgeOutput(v, moves...)
		case aspectReadback:
			results[id] = r.judgeReadback(v, inst.node, add, moves...)
		}
	}
	if id := nodeCheckID(u.path, aspectOrder); slices.Contains(u.checks, id) {
		results[id] = r.orderCheck(ctx, u)
	}
	out := make([]Result, 0, len(u.checks))
	for _, id := range u.checks {
		out = append(out, results[id])
	}
	return out
}

// refuse says why an instance is not to be typed, empty if it may be.
func (r *runner) refuse(inst instance) string {
	if same(r.root, inst.with, inst.without) {
		return "the instance holds nothing the switch prints: a block that is always there is checked with its content"
	}
	for _, t := range []conf.Tree{inst.with, inst.without} {
		if x := touched(r.root, r.excl, r.base.tree, t); x != nil {
			return fmt.Sprintf("it would change %s, which is excluded: %s", x.Path, x.Reason)
		}
	}
	return ""
}

// setupFailed says why a move to a context failed, empty if the switch
// holds the context.
func setupFailed(r *runner, m move) string {
	if f := m.failed(); f != "" {
		return f
	}
	if d := r.verify(m.want, m.after.tree); len(d) > 0 {
		return "the switch differs from it at " + d.String()
	}
	return ""
}

// trial types lines where the switch holds from, and compares whether the
// switch takes them and what it holds after with the model.
//
// The model starts from model, the configuration the switch is meant to
// hold, as it knows the secrets the switch prints masked.
func (r *runner) trial(ctx context.Context, v *verdict, label string, from observed, model conf.Tree, typed []session.Line, what string) (Result, move) {
	exp, after := r.expect(model, typed)
	modelTakes := !slices.ContainsFunc(exp, func(e expectation) bool { return e.err != nil })
	m := r.typed(ctx, move{label: label, want: after, from: from, after: from}, typed)
	v.At = m.at
	takes := m.err == nil
	switch {
	case m.err != nil && !usable(m.err):
		v.differ("the session failed: %v", m.err)
	case takes != modelTakes:
		verb := map[bool]string{true: "takes", false: "refuses"}
		v.differ("the switch %s %s; the model %s it", verb[takes], what, verb[modelTakes])
		v.change(changeAnnotation, fmt.Sprintf("the switch %s %s; the grammar has the model %s it", verb[takes], what, verb[modelTakes]))
	}
	expH := hunks(r.modelLines(model), r.modelLines(after))
	gotH := hunks(r.printedLines(from), r.printedLines(m.after))
	if m.readErr == nil && !equalHunks(expH, gotH) {
		v.differ("after it the switch prints\n%s\nthe model\n%s", hunksString(gotH), hunksString(expH))
	}
	var shown []string
	for _, res := range m.results {
		shown = append(shown, fmt.Sprintf("%s -> %s %q", res.Line, res.Status, strings.TrimSpace(res.Output)))
	}
	expected := fmt.Sprintf("the switch %s it; then %s", map[bool]string{true: "takes", false: "refuses"}[modelTakes], hunksString(expH))
	return v.done(expected, strings.Join(shown, "\n")+"\nthen "+hunksString(gotH)), m
}

// maxSecondValues is how many values a change check tries before it gives
// up.
const maxSecondValues = 4

// changeCheck types a new value of the node where it holds one, without
// taking the old one away, as a value the grammar marks Overwrites is
// changed.
func (r *runner) changeCheck(ctx context.Context, u *unit, inst instance, cur observed) (Result, observed) {
	id := nodeCheckID(u.path, aspectChange)
	n := inst.node
	h0 := holderAt(conf.Clone(inst.with), inst.holder)[n.Name]
	var old string
	switch v := h0.(type) {
	case string:
		old = v
	case []string:
		old = v[len(v)-1]
	default:
		return notRun(id, kindNode, u.path, u.evidenceName(), "the node holds no value"), cur
	}
	// The second value is the first that the model takes where the
	// instance stands: one the switch refuses there for a reason the
	// grammar knows (the global default VLAN of a port's) says nothing of
	// a change.
	var changed conf.Tree
	var p plan.Plan
	why := "no second value fits"
	st := newState()
	for range maxSecondValues {
		v2, ok := r.b.other(n, old, st)
		if !ok {
			break
		}
		try := conf.Clone(inst.with)
		h := holderAt(try, inst.holder)
		if vs, ok := h0.([]string); ok {
			h[n.Name] = append(slices.Clone(vs[:len(vs)-1]), v2)
		} else {
			h[n.Name] = v2
		}
		// What the second value needs, such as its VLAN, is made first,
		// the old value kept.
		trial := st.clone()
		if err := r.b.prerequisites(try, trial); err != nil {
			why = "the second value needs what cannot be made: " + err.Error()
			continue
		}
		var err error
		if p, err = plan.New(r.root, withoutHolderOf(try, inst), try); err != nil {
			why = "no line sets the second value: " + err.Error()
			continue
		}
		changed, st = try, trial
		break
	}
	if changed == nil {
		return notRun(id, kindNode, u.path, u.evidenceName(), why), cur
	}
	before := conf.Clone(changed)
	holderAt(before, inst.holder)[n.Name] = h0
	if !same(r.root, before, inst.with) {
		if reason := r.refuse(instance{with: before, without: inst.with}); reason != "" {
			return notRun(id, kindNode, u.path, u.evidenceName(), "the second value needs a change: "+reason), cur
		}
		m := r.apply(ctx, cur, before, u.id+": what the new value needs")
		if f := setupFailed(r, m); f != "" {
			return notRun(id, kindNode, u.path, u.evidenceName(), "what the second value needs could not be made: "+f), m.after
		}
		cur = m.after
	}
	what := "a new value where one is set"
	if n.Overwrite {
		what += " (the grammar: it overwrites)"
	}
	v := newVerdict(id, kindNode, u.path, u.evidenceName(), "")
	res, m := r.trial(ctx, v, u.id+": a new value over the old", cur, before, lines(p), what)
	return res, m.after
}

// duplicateCheck types the line of the node again where the switch holds
// it.
func (r *runner) duplicateCheck(ctx context.Context, u *unit, inst instance, cur observed) (Result, observed) {
	id := nodeCheckID(u.path, aspectDuplicate)
	minus := inst.without
	if inst.node.Cmd == "" {
		minus = withoutHolderOf(inst.with, inst)
	}
	p, err := plan.New(r.root, minus, inst.with)
	if err != nil {
		return notRun(id, kindNode, u.path, u.evidenceName(), "no line sets it: "+err.Error()), cur
	}
	v := newVerdict(id, kindNode, u.path, u.evidenceName(), "")
	res, m := r.trial(ctx, v, u.id+": the same line again", cur, inst.with, lines(p), "its line again where it is set")
	return res, m.after
}

// withoutHolderOf is t without the value of the instance's node: without
// the leaf, or without the block or entry whose line holds it.
func withoutHolderOf(t conf.Tree, inst instance) conf.Tree {
	out := conf.Clone(t)
	if inst.node.Cmd != "" {
		delete(holderAt(out, inst.holder), inst.node.Name)
		return out
	}
	parent := inst.holder[:len(inst.holder)-1]
	last := inst.holder[len(inst.holder)-1]
	h := holderAt(out, parent)
	if last.Keys == nil {
		delete(h, last.Name)
		return out
	}
	h[last.Name] = slices.DeleteFunc(entries(h, last.Name), func(e conf.Tree) bool { return hasKeys(e, last.Keys) })
	return out
}

// orderCheck adds two new values of the node, the greater first, and
// compares the order the switch prints them in with the model's.
func (r *runner) orderCheck(ctx context.Context, u *unit) Result {
	id := nodeCheckID(u.path, aspectOrder)
	inst, err := r.b.build(u.chain, 2)
	if err != nil {
		return notRun(id, kindNode, u.path, u.evidenceName(), err.Error())
	}
	if reason := r.refuse(inst); reason != "" {
		return notRun(id, kindNode, u.path, u.evidenceName(), reason)
	}
	// The two values stand in a context of their own.
	if err := r.restore(ctx, u.id); err != nil {
		return notRun(id, kindNode, u.path, u.evidenceName(), err.Error())
	}
	m := r.apply(ctx, r.base, inst.with, u.id+": two values, the greater first")
	v := newVerdict(id, kindNode, u.path, u.evidenceName(), m.at)
	if f := m.failed(); f != "" {
		v.differ("%s", f)
		return v.done("", "")
	}
	model, _ := conf.Parse(r.root, modelText(r.root, inst.with))
	want, got := order(inst, model), order(inst, m.after.tree)
	if !slices.Equal(want, got) {
		v.differ("the switch prints %s; the model %s", strings.Join(got, ", "), strings.Join(want, ", "))
		v.change(changeOrder, fmt.Sprintf("the switch prints %s in the order %s, not %s as entered", u.path, strings.Join(got, ", "), strings.Join(want, ", ")))
	}
	return v.done(strings.Join(want, ", "), strings.Join(got, ", "))
}

// order is the instance's values in the order t holds them.
func order(inst instance, t conf.Tree) []string {
	h, ok := lookupHolder(t, inst.holder)
	if !ok {
		return nil
	}
	n := inst.node
	var out []string
	if n.Kind == conf.KList {
		for _, e := range entries(h, n.Name) {
			if slices.ContainsFunc(inst.values, func(v any) bool { return n.Entry([]conf.Tree{v.(conf.Tree)}, e) != nil }) {
				out = append(out, conf.FormatPath([]conf.PathElem{{Name: n.Name, Keys: keysOf(n, e)}}))
			}
		}
		return out
	}
	values, _ := h[n.Name].([]string)
	for _, v := range values {
		if slices.Contains(inst.values, any(v)) {
			out = append(out, v)
		}
	}
	return out
}
