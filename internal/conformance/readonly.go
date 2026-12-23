package conformance

import (
	"fmt"
	"slices"
	"strings"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
)

// maxShown is how many differences of one kind a result names.
const maxShown = 12

// readOnly are the checks of the starting configuration and of what the
// switch says of itself, which change nothing.
func (r *runner) readOnly(at map[string]string, startup string) []Result {
	read := func(name string) *verdict { return newVerdict(checkID(kindRead, name), kindRead, "", "", at[name]) }
	var out []Result

	v := read("target")
	t := r.target
	out = append(out, v.done("what show version and show interfaces brief say",
		fmt.Sprintf("model %s, image %s (%s), version %s, %d units, %d ports listed, %d with link up", or(t.Model), or(t.Image), or(t.Router), or(t.Version), t.Units, len(t.Ports), len(t.Up))))

	v = read("parse")
	for i, u := range r.base.unparsed {
		if i < maxShown {
			v.differ("line %d, in %s: %q", u.Line, u.Mode, strings.TrimSpace(u.Text))
		}
		v.change(changePrintForm, fmt.Sprintf("no command of the grammar reads %q (in %s)", strings.TrimSpace(u.Text), u.Mode))
	}
	if len(r.base.unparsed) > maxShown {
		v.differ("and %d more", len(r.base.unparsed)-maxShown)
	}
	out = append(out, v.done("every line read by a command of the grammar", fmt.Sprintf("%d lines without a command", len(r.base.unparsed))))

	v = read("render")
	got, want := significant(r.base.text, r.base.unparsed), significant(conf.Render(r.root, r.base.tree), nil)
	diffs := hunks(want, got)
	for i, h := range diffs {
		if i < maxShown {
			v.differ("the switch prints otherwise than the renderer %s", h)
		}
		v.change(changePrintForm, "starting configuration: renderer "+strings.Join(h.Removed, " | ")+"; switch "+strings.Join(h.Added, " | ")+" (after "+h.After+")")
	}
	out = append(out, v.done("rendering the parsed configuration gives the lines the switch printed", fmt.Sprintf("%d places differ", len(diffs))))

	out = append(out, r.sectionOrder(read("order")))
	out = append(out, r.evidenceCheck(read("evidence")))
	out = append(out, framing(read("framing-running"), "show running-config", r.base.text))
	out = append(out, framing(read("framing-startup"), "show configuration", startup))

	v = read("saved")
	if d := hunks(significant(startup, nil), significant(r.base.text, nil)); len(d) > 0 {
		v.differ("the running configuration differs from the saved one, which a guard reload boots:\n%s", hunksString(d[:min(len(d), maxShown)]))
	}
	out = append(out, v.done("the running configuration is the saved one", ""))
	return out
}

func or(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}

// framing checks that a configuration listing, as the session returns it
// without the header it knows, is the configuration alone: from its "ver"
// line to "end".
func framing(v *verdict, cmd, text string) Result {
	lines := significant(text, nil)
	var before []string
	for _, l := range lines {
		if strings.HasPrefix(l, "ver ") {
			break
		}
		before = append(before, l)
	}
	if len(before) == len(lines) {
		v.differ("%s prints no ver line", cmd)
	} else if len(before) > 0 {
		v.differ("%s prints before the ver line: %q", cmd, before)
		v.change(changeAssumption, fmt.Sprintf("%s prints a header: %q", cmd, before))
	}
	last := ""
	if len(lines) > 0 {
		last = lines[len(lines)-1]
	}
	if last != "end" {
		v.differ("%s ends with %q, not end", cmd, last)
	}
	return v.done("the configuration alone, from its ver line to end", fmt.Sprintf("%d lines before ver, last line %q", len(before), last))
}

// sectionOrder compares the order of the top-level lines of the starting
// configuration with the order of their nodes in the grammar.
func (r *runner) sectionOrder(v *verdict) Result {
	index := map[*conf.Node]int{}
	var number func(n *conf.Node)
	number = func(n *conf.Node) {
		index[n] = len(index)
		for _, c := range n.Children {
			number(c)
		}
	}
	number(r.root)
	type placed struct {
		node *conf.Node
		line string
	}
	var seq []placed
	for _, line := range strings.Split(r.base.text, "\n") {
		line = strings.TrimRight(line, " \r")
		if line == "" || line[0] == ' ' || line == "!" || line == "end" {
			continue
		}
		t, unparsed := conf.Parse(r.root, line)
		if len(unparsed) > 0 {
			continue
		}
		if n := firstNode(r.root, t); n != nil {
			seq = append(seq, placed{n, line})
		}
	}
	count := 0
	for i := 1; i < len(seq); i++ {
		a, b := seq[i-1], seq[i]
		if index[b.node] < index[a.node] {
			count++
			if count <= maxShown {
				v.differ("%q comes after %q; the grammar has it before", b.line, a.line)
			}
			v.change(changeOrder, fmt.Sprintf("the switch prints %q after %q", b.line, a.line))
		}
	}
	return v.done("the top-level lines in the order of the grammar", fmt.Sprintf("%d top-level lines, %d out of order", len(seq), count))
}

// firstNode is the first node with a command that t sets.
func firstNode(n *conf.Node, t conf.Tree) *conf.Node {
	for _, c := range n.Children {
		v, ok := t[c.Name]
		if !ok {
			continue
		}
		if c.Cmd != "" {
			return c
		}
		switch v := v.(type) {
		case conf.Tree:
			return firstNode(c, v)
		case []conf.Tree:
			if len(v) > 0 {
				return firstNode(c, v[0])
			}
		}
	}
	return nil
}

// evidenceCheck lists the nodes the starting configuration sets, by their
// evidence; those not yet Captured are now.
func (r *runner) evidenceCheck(v *verdict) Result {
	counts := map[conf.Evidence]int{}
	var promote []string
	var walk func(n *conf.Node, t conf.Tree, path string)
	walk = func(n *conf.Node, t conf.Tree, path string) {
		for _, c := range n.Children {
			val, ok := t[c.Name]
			if !ok {
				continue
			}
			at := path + "/" + c.Name
			if c.Cmd != "" {
				counts[c.Evidence]++
				if c.Evidence != conf.Captured && !slices.Contains(promote, at) {
					promote = append(promote, at)
				}
			}
			switch val := val.(type) {
			case conf.Tree:
				walk(c, val, at)
			case []conf.Tree:
				for _, e := range val {
					walk(c, e, at)
				}
			}
		}
	}
	walk(r.root, r.base.tree, "")
	for _, p := range promote {
		v.Changes = append(v.Changes, Change{What: changePromote, Path: p, Detail: "the starting configuration holds it"})
	}
	var parts []string
	for _, e := range conf.Evidences() {
		parts = append(parts, fmt.Sprintf("%s %d", e, counts[e]))
	}
	return v.done("the nodes the starting configuration sets", strings.Join(parts, ", ")+"; to promote: "+strings.Join(promote, ", "))
}
