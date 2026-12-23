package conformance

import (
	"maps"
	"slices"
	"strings"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/cli/session"
)

// The removal forms the ladder derives for an object: from the lines the
// switch prints for it and the lines a unit typed for it, and where to
// type them.

// pathNames is path without its keys.
func pathNames(path []conf.PathElem) string {
	var b strings.Builder
	for _, e := range path {
		b.WriteString("/" + e.Name)
	}
	return b.String()
}

// removalForms are the forms the ladder tries for o, in order: "no" and
// the lines the switch prints for it, then "no" and the lines typed for it
// and their prefixes down to its key. typed is the model of the lines
// typed, which knows the secrets the switch prints masked.
func (r *runner) removalForms(o madeObject, own [][]session.Line, typed conf.Tree, cur observed) []removalForm {
	var out []removalForm
	add := func(line string) {
		f := removalForm{context: o.context, line: line}
		if !slices.ContainsFunc(out, func(g removalForm) bool { return g.key() == f.key() }) {
			out = append(out, f)
		}
	}
	if o.node == nil {
		add(negated(o.unparsed))
		return out
	}
	printed := r.objectLines(o, typed, cur)
	for _, l := range printed {
		add(negated(l))
	}
	templates := lineTemplates(o.node, o.path)
	for _, l := range typedFor(own, printed, templates) {
		words := strings.Fields(l)
		for n := len(words); n >= keyWords(words, templates) && n > 0; n-- {
			add(negated(strings.Join(words[:n], " ")))
		}
	}
	return out
}

func negated(line string) string { return "no " + strings.TrimSpace(line) }

// objectLines are the lines the switch prints for o at its own level, the
// secrets it masks as typed (typed) or left out where none was.
func (r *runner) objectLines(o madeObject, typed conf.Tree, cur observed) []string {
	with, without := minimalTrees(r.root, cur.tree, o.path)
	if o.node.Kind == conf.KContainer || o.node.Kind == conf.KList {
		unmask(o.node, objectIn(with, o.path), objectIn(typed, o.path))
	} else if h, ok := lookupHolder(with, o.path[:len(o.path)-1]); ok {
		t, _ := lookupHolder(typed, o.path[:len(o.path)-1])
		unmaskLeaf(o.node, h, t)
	}
	// Rendered without what printing adds, the secrets the switch masks
	// and the entries it keeps by itself.
	text := func(t conf.Tree) []string { return strings.Split(conf.Render(r.root, conf.Normalize(r.root, t)), "\n") }
	gone := map[string]int{}
	for _, l := range text(without) {
		gone[l]++
	}
	var lines []string
	for _, l := range text(with) {
		if gone[l] > 0 {
			gone[l]--
			continue
		}
		if t := strings.TrimSpace(l); t != "" && t != "!" && !slices.Contains(o.context, t) {
			lines = append(lines, l)
		}
	}
	top := -1
	for _, l := range lines {
		if in := indentOf(l); top < 0 || in < top {
			top = in
		}
	}
	var out []string
	for _, l := range lines {
		if indentOf(l) == top {
			out = append(out, strings.TrimSpace(l))
		}
	}
	return out
}

func indentOf(l string) int { return len(l) - len(strings.TrimLeft(l, " ")) }

// unmask gives each secret of t below n that holds the mask the value of
// typed, the same object as the lines typed made it; where typed has none,
// it takes the secret away.
func unmask(n *conf.Node, t, typed conf.Tree) {
	if t == nil {
		return
	}
	for _, c := range n.Children {
		switch v := t[c.Name].(type) {
		case conf.Tree:
			sub, _ := typed[c.Name].(conf.Tree)
			unmask(c, v, sub)
		case []conf.Tree:
			held, _ := typed[c.Name].([]conf.Tree)
			for _, e := range v {
				unmask(c, e, c.Entry(held, e))
			}
		case string:
			unmaskLeaf(c, t, typed)
		}
	}
}

// unmaskLeaf gives leaf n in t, where it is a secret that holds the mask,
// its value in typed, or takes it away.
func unmaskLeaf(n *conf.Node, t, typed conf.Tree) {
	if v, _ := t[n.Name].(string); !n.Secret || v != n.Mask {
		return
	}
	if s, ok := typed[n.Name].(string); ok && s != n.Mask {
		t[n.Name] = s
	} else {
		delete(t, n.Name)
	}
}

// lineTemplate is the start of a line of the grammar: the words before
// the first value, and how many words name what the line is for, up to
// the last key in it, the words before the first value where it has none.
type lineTemplate struct {
	words []string
	key   int
}

// lineTemplates are the starts of the lines of n: its own, or those of its
// children where it has none.
func lineTemplates(n *conf.Node, path []conf.PathElem) []lineTemplate {
	var keys []string
	switch {
	case n.Kind == conf.KList:
		keys = n.Keys
	case len(path) > 1:
		keys = slices.Collect(maps.Keys(path[len(path)-2].Keys))
	}
	var cmds []string
	if n.Cmd != "" {
		cmds = []string{n.Cmd}
	} else {
		for _, c := range n.Children {
			if c.Cmd != "" {
				cmds = append(cmds, c.Cmd)
			}
		}
	}
	var out []lineTemplate
	for _, cmd := range cmds {
		var t lineTemplate
		literal := true
		for i, w := range strings.Fields(cmd) {
			if strings.HasPrefix(w, "[") {
				break
			}
			if strings.HasPrefix(w, "{") {
				literal = false
				if slices.Contains(keys, strings.Trim(w, "{}*")) {
					t.key = i + 1
				}
				continue
			}
			if literal {
				t.words = append(t.words, w)
			}
		}
		t.key = max(t.key, len(t.words))
		out = append(out, t)
	}
	return out
}

// keyWords is how many words of a line name what it is for (lineTemplate),
// by the template it starts with; the whole line where none fits.
func keyWords(words []string, templates []lineTemplate) int {
	for _, t := range templates {
		if len(t.words) > 0 && len(words) >= len(t.words) && slices.Equal(words[:len(t.words)], t.words) {
			return min(t.key, len(words))
		}
	}
	return len(words)
}

// typedFor are the lines of own typed for an object whose lines the switch
// prints as printed: those, their "no" taken off, that begin with the key
// words of one of them.
func typedFor(own [][]session.Line, printed []string, templates []lineTemplate) []string {
	var out []string
	for _, batch := range own {
		for _, l := range batch {
			text := strings.Join(strings.Fields(l.Text), " ")
			text = strings.TrimPrefix(text, "no ")
			words := strings.Fields(text)
			for _, p := range printed {
				pw := strings.Fields(p)
				n := keyWords(pw, templates)
				if len(words) >= n && slices.Equal(words[:n], pw[:n]) && !slices.Contains(out, text) {
					out = append(out, text)
				}
			}
		}
	}
	return out
}

// startHolds reports whether f could take away what the starting
// configuration holds: its words without "no" begin a line the starting
// configuration prints in the same block.
func (r *runner) startHolds(f removalForm) bool {
	body := strings.Fields(strings.TrimPrefix(f.line, "no "))
	for _, l := range textBlocks(r.base.text) {
		words := strings.Fields(l.text)
		if len(words) >= len(body) && slices.Equal(words[:len(body)], body) && sameContext(l.context, f.context) {
			return true
		}
	}
	return false
}

func sameContext(a, b []string) bool {
	return slices.EqualFunc(a, b, func(x, y string) bool {
		return strings.Join(strings.Fields(x), " ") == strings.Join(strings.Fields(y), " ")
	})
}

// textLine is a line of a configuration text and the lines of the blocks
// it stands in, by indentation.
type textLine struct {
	text    string
	context []string
}

// textBlocks are the lines of text, one for each.
func textBlocks(text string) []textLine {
	lines := strings.Split(text, "\n")
	out := make([]textLine, len(lines))
	type open struct {
		text   string
		indent int
	}
	var stack []open
	for i, raw := range lines {
		raw = strings.TrimRight(raw, " \r")
		t := strings.TrimSpace(raw)
		in := indentOf(raw)
		if t == "" || t == "!" {
			if in == 0 {
				stack = nil
			}
			out[i] = textLine{text: t}
			continue
		}
		for len(stack) > 0 && stack[len(stack)-1].indent >= in {
			stack = stack[:len(stack)-1]
		}
		context := make([]string, len(stack))
		for j, s := range stack {
			context[j] = s.text
		}
		out[i] = textLine{text: t, context: context}
		stack = append(stack, open{text: t, indent: in})
	}
	return out
}

// nodeAt is the node of the grammar at path, nil where there is none.
func nodeAt(root *conf.Node, path []conf.PathElem) *conf.Node {
	n := root
	for _, e := range path {
		if n = n.Child(e.Name); n == nil {
			return nil
		}
	}
	return n
}

// contextOf are the lines that enter the blocks around path in t; false
// where one of them cannot be told.
func contextOf(root *conf.Node, t conf.Tree, path []conf.PathElem) ([]string, bool) {
	var out []string
	n, cur := root, t
	for _, e := range path[:len(path)-1] {
		n = n.Child(e.Name)
		sub, ok := step(cur, e)
		if n == nil || !ok {
			return nil, false
		}
		if n.Block() {
			line, ok := n.Line(sub, nil, false)
			if !ok {
				return nil, false
			}
			out = append(out, line)
		}
		cur = sub
	}
	return out, true
}

// step is the tree that e names in t.
func step(t conf.Tree, e conf.PathElem) (conf.Tree, bool) {
	return lookupHolder(t, []conf.PathElem{e})
}

// objectIn is the tree of the object at path in t: a block or entry, or
// the tree that holds a leaf; nil where t has none.
func objectIn(t conf.Tree, path []conf.PathElem) conf.Tree {
	if len(path) == 0 {
		return t
	}
	last := path[len(path)-1]
	if last.Keys == nil {
		h, ok := lookupHolder(t, path[:len(path)-1])
		if !ok {
			return nil
		}
		if sub, ok := h[last.Name].(conf.Tree); ok {
			return sub
		}
		return h
	}
	o, _ := lookupHolder(t, path)
	return o
}

// objTree is what Command takes for an object: its tree and own value.
type objTree struct {
	tree conf.Tree
	own  any
}

// objectTree is the object at path in t as Command takes it.
func objectTree(root *conf.Node, t conf.Tree, path []conf.PathElem) (objTree, bool) {
	n := nodeAt(root, path)
	if n == nil {
		return objTree{}, false
	}
	last := path[len(path)-1]
	if n.Kind == conf.KList || n.Kind == conf.KContainer {
		o, ok := lookupHolder(t, path)
		return objTree{tree: o}, ok
	}
	h, ok := lookupHolder(t, path[:len(path)-1])
	return objTree{tree: h, own: h[last.Name]}, ok
}

// minimalTrees are two configurations: the blocks around path in t with
// the values of their lines alone, with the object at path and without.
func minimalTrees(root *conf.Node, t conf.Tree, path []conf.PathElem) (with, without conf.Tree) {
	with, without = conf.Tree{}, conf.Tree{}
	n, src := root, t
	w, wo := with, without
	for i, e := range path {
		c := n.Child(e.Name)
		last := i == len(path)-1
		var sub conf.Tree
		if e.Keys == nil {
			if last {
				w[e.Name] = conf.Clone(conf.Tree{e.Name: src[e.Name]})[e.Name]
				return with, without
			}
			sub, _ = src[e.Name].(conf.Tree)
		} else {
			sub, _ = step(src, e)
			if last {
				w[e.Name] = []conf.Tree{conf.Clone(sub)}
				return with, without
			}
		}
		lw, lwo := lineValues(c, sub), lineValues(c, sub)
		if e.Keys == nil {
			w[e.Name], wo[e.Name] = lw, lwo
		} else {
			w[e.Name], wo[e.Name] = []conf.Tree{lw}, []conf.Tree{lwo}
		}
		n, src, w, wo = c, sub, lw, lwo
	}
	return with, without
}

// lineValues are the values of block t of n that its own line states.
func lineValues(n *conf.Node, t conf.Tree) conf.Tree {
	out := conf.Tree{}
	for _, c := range n.Children {
		if v, ok := t[c.Name]; ok && c.Cmd == "" && c.Kind != conf.KContainer && c.Kind != conf.KList {
			out[c.Name] = conf.Clone(conf.Tree{c.Name: v})[c.Name]
		}
	}
	return out
}
