package conformance

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/cli/plan"
	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/fastiron"
)

// expectation is what the model says of one typed line.
type expectation struct {
	node    *conf.Node
	removal bool
	note    string
	cleared bool
	err     error
}

// expect runs lines on the model from a configuration; it stops at the
// first line the model refuses, as the session does. It returns what the
// model holds after.
func (r *runner) expect(from conf.Tree, typed []session.Line) ([]expectation, conf.Tree) {
	cfg := conf.NewConfig(r.root, from)
	k := cfg.Cursor()
	out := make([]expectation, 0, len(typed))
	for _, l := range typed {
		eff, err := k.Line(l.Text)
		for _, c := range l.Continuation {
			if err == nil {
				_, err = k.Line(c)
			}
		}
		e := expectation{node: eff.Node, removal: eff.Removal, cleared: eff.Cleared, err: err}
		if p := eff.Note().Print; p != nil && err == nil {
			_, block := k.Block()
			e.note = p(l.Text, eff.NoteBlock(block))
		}
		out = append(out, e)
		if err != nil {
			break
		}
	}
	return out, cfg.Tree()
}

func modelText(root *conf.Node, t conf.Tree) string { return conf.NewConfig(root, t).Text() }

// printedLines are the significant lines of what the switch printed, each
// encrypted secret as the stand-in the model prints (conf.StandIns).
func (r *runner) printedLines(o observed) []string {
	return significant(strings.NewReplacer(conf.StandIns(r.root, o.tree)...).Replace(o.text), o.unparsed)
}

// modelLines are the significant lines of the model's text of t, likewise.
func (r *runner) modelLines(t conf.Tree) []string {
	text := modelText(r.root, t)
	printed := r.parsedText(text).tree
	return significant(strings.NewReplacer(conf.StandIns(r.root, printed)...).Replace(text), nil)
}

// errorOutput reports whether out has an error line.
func errorOutput(out string) bool {
	return slices.ContainsFunc(strings.Split(out, "\n"), func(l string) bool { return fastiron.ErrorLine(strings.TrimSpace(l)) })
}

func stepLines(m move) []session.Line { return lines(m.plan) }

// unplanned is why none of moves was planned, empty if one was.
func unplanned(moves []move) string {
	var why []string
	for _, m := range moves {
		if m.planErr == nil {
			return ""
		}
		why = append(why, fmt.Sprintf("%s: %s: %v", m.label, noPlan, m.planErr))
	}
	return strings.Join(why, "; ")
}

func (v *verdict) notRun(reason string) Result {
	return notRun(v.ID, v.Kind, v.Path, v.Evidence, reason)
}

func (r *runner) judgeAccept(v *verdict, moves ...move) Result {
	if why := unplanned(moves); why != "" {
		return v.notRun(why)
	}
	var expected, observed []string
	for _, m := range moves {
		if m.planErr != nil {
			observed = append(observed, fmt.Sprintf("%s: not planned: %v", m.label, m.planErr))
			continue
		}
		for i, s := range m.plan.Steps {
			expected = append(expected, s.Label())
			if i < len(m.results) && m.results[i].Status == session.StatusError {
				out := strings.TrimSpace(m.results[i].Output)
				if errorOutput(out) {
					v.differ("%q is refused: %s", s.Label(), out)
				} else {
					v.differ("%q prints %q, which the session takes for a refusal", s.Label(), out)
				}
			}
		}
		var lineErr *session.LineError
		if m.err != nil && (!errors.As(m.err, &lineErr) || !errors.Is(m.err, session.ErrRejected) && !errors.Is(m.err, session.ErrMode)) {
			v.differ("%s: %v", m.label, m.err)
		}
	}
	return v.done("every line taken:\n"+strings.Join(expected, "\n"), strings.Join(observed, "\n"))
}

func (r *runner) judgeMode(v *verdict, moves ...move) Result {
	if why := unplanned(moves); why != "" {
		return v.notRun(why)
	}
	var expected, observed []string
	for _, m := range moves {
		prev := session.ModeConfig
		for i, s := range m.plan.Steps {
			want := "the same mode"
			switch {
			case s.Mode != "":
				want = s.Mode
			case s.Moves:
				want = "another mode"
			case s.Kind != plan.Command:
				want = "any mode"
			}
			expected = append(expected, fmt.Sprintf("%s -> %s", s.Label(), want))
			if i >= len(m.results) {
				break
			}
			got := m.results[i].Mode
			observed = append(observed, fmt.Sprintf("%s -> %s", s.Label(), got))
			switch {
			case s.Mode != "" && !session.Mode(s.Mode).Matches(got):
				v.differ("after %q the prompt shows %s; the grammar says %s", s.Label(), got, s.Mode)
				v.change(changePrompt, fmt.Sprintf("the block of %q shows the mode %s, not %s", s.Label(), got, s.Mode))
			case s.Kind == plan.Command && got != prev:
				v.differ("after %q the prompt shows %s, not %s as before", s.Label(), got, prev)
			case s.Moves && got == prev:
				v.differ("after %q the prompt stays %s", s.Label(), got)
			case s.Kind == plan.Enter && s.Mode == "" && got != prev:
				v.change(changePrompt, fmt.Sprintf("the grammar names no prompt for %q; the switch shows %s", s.Label(), got))
			}
			prev = got
		}
	}
	return v.done(strings.Join(expected, "\n"), strings.Join(observed, "\n"))
}

func (r *runner) judgeOutput(v *verdict, moves ...move) Result {
	if why := unplanned(moves); why != "" {
		return v.notRun(why)
	}
	var expected, observed []string
	for _, m := range moves {
		exp, _ := r.expect(m.from.tree, stepLines(m))
		for i, s := range m.plan.Steps {
			if i >= len(m.results) || i >= len(exp) {
				break
			}
			res, e := m.results[i], exp[i]
			switch {
			case e.note != "":
				expected = append(expected, fmt.Sprintf("%s -> %q", s.Label(), e.note))
			case e.cleared:
				expected = append(expected, fmt.Sprintf("%s -> a warning", s.Label()))
			}
			out := strings.TrimSpace(res.Output)
			if out != "" {
				observed = append(observed, fmt.Sprintf("%s -> %q", s.Label(), out))
			}
			if res.Status == session.StatusError && errorOutput(out) {
				continue
			}
			warned := false
			for _, line := range strings.Split(out, "\n") {
				line = strings.TrimSpace(line)
				switch {
				case line == "":
				case slices.ContainsFunc(s.Notes, func(n *regexp.Regexp) bool { return n.MatchString(line) }),
					e.note != "" && slices.Contains(strings.Split(e.note, "\n"), line):
				case strings.HasPrefix(line, "Warning"):
					warned = true
					if !e.cleared {
						v.differ("%q warns %q; the model expects no warning", s.Label(), line)
						v.change(changeNote, fmt.Sprintf("%q prints the warning %q", s.Label(), line))
					}
				default:
					v.differ("%q prints %q, which the grammar does not allow", s.Label(), line)
					v.change(changeNote, fmt.Sprintf("%q prints %q on success", s.Label(), line))
				}
			}
			if e.cleared && !warned {
				v.differ("%q prints no warning; the model drops configuration with it", s.Label())
			}
		}
	}
	if len(expected) == 0 {
		expected = []string{"no output"}
	}
	return v.done(strings.Join(expected, "\n"), strings.Join(observed, "\n"))
}

// judgeReadback compares, for each move, the lines that changed in the
// running configuration with those that change in the model's text.
func (r *runner) judgeReadback(v *verdict, n *conf.Node, add move, moves ...move) Result {
	if why := unplanned(moves); why != "" {
		return v.notRun(why)
	}
	var expected, observed []string
	for _, m := range moves {
		if m.planErr != nil || m.readErr != nil {
			observed = append(observed, fmt.Sprintf("%s: %s", m.label, m.failed()))
			continue
		}
		exp := hunks(r.modelLines(m.from.tree), r.modelLines(m.want))
		got := hunks(r.printedLines(m.from), r.printedLines(m.after))
		expected = append(expected, m.label+": "+hunksString(exp))
		observed = append(observed, m.label+": "+hunksString(got))
		if !equalHunks(exp, got) {
			v.differ("%s: the switch prints\n%s\nthe model prints\n%s", m.label, hunksString(got), hunksString(exp))
			what := changePrintForm
			if sameLines(exp, got) {
				what = changeOrder
			}
			v.change(what, fmt.Sprintf("%s: model %s; switch %s", m.label, hunksString(exp), hunksString(got)))
		}
		if d := r.verify(m.want, m.after.tree); len(d) > 0 {
			v.differ("%s: the switch holds otherwise than wanted at %s", m.label, d)
		}
	}
	res := v.done(strings.Join(expected, "\n"), strings.Join(observed, "\n"))
	if res.Status == Held && n.Evidence != conf.Captured && add.planErr == nil {
		got := hunks(r.printedLines(add.from), r.printedLines(add.after))
		res.Changes = append(res.Changes, Change{What: changePromote, Path: v.Path, Detail: "the switch printed it as the grammar does:\n" + hunksString(got)})
	}
	return res
}
