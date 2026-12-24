package conformance

import (
	"context"
	"slices"
	"strings"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
)

// unit is a piece of work of a run: one or more checks run together, and
// restored after as one.
type unit struct {
	id   string
	kind string
	// path, chain and evidence are those of the node of a node unit.
	path     string
	chain    []*conf.Node
	evidence conf.Evidence
	// checks are the IDs of the results the unit gives.
	checks []string
	run    func(ctx context.Context, r *runner, u *unit) []Result
	// reason, when set, is why the unit is not run.
	reason string
	// console tells that the unit runs over the serial console only.
	console bool
}

func (u *unit) node() *conf.Node { return u.chain[len(u.chain)-1] }

func (u *unit) evidenceName() string {
	if u.evidence == 0 {
		return ""
	}
	return u.evidence.String()
}

// notRun is the results of a unit that is not run.
func (u *unit) notRun(reason string) []Result {
	out := make([]Result, len(u.checks))
	for i, id := range u.checks {
		out[i] = notRun(id, u.kind, u.path, u.evidenceName(), reason)
	}
	return out
}

func grammarPath(chain []*conf.Node) string {
	var b strings.Builder
	for _, n := range chain {
		b.WriteString("/" + n.Name)
	}
	return b.String()
}

// catalogue is every unit there is for the grammar below root, in the
// order they run: the read-only checks, the named checks, then a node unit
// for every node in grammar order.
func catalogue(root *conf.Node) []*unit {
	var out []*unit
	for _, k := range knownChecks {
		u := &unit{id: checkID(kindKnown, k.name), kind: kindKnown, run: k.run, console: k.console}
		for _, id := range k.ids {
			u.checks = append(u.checks, checkID(kindKnown, id))
		}
		if len(u.checks) == 0 {
			u.checks = []string{u.id}
		}
		if k.never != "" {
			u.reason = k.never
		}
		out = append(out, u)
	}
	var walk func(chain []*conf.Node)
	walk = func(chain []*conf.Node) {
		n := chain[len(chain)-1]
		if aspects := nodeAspects(chain); len(aspects) > 0 {
			u := &unit{kind: kindNode, path: grammarPath(chain), chain: slices.Clone(chain), evidence: n.Evidence, run: runNode}
			u.id = checkID(kindNode, u.path)
			for _, a := range aspects {
				u.checks = append(u.checks, nodeCheckID(u.path, a))
			}
			out = append(out, u)
		}
		for _, c := range n.Children {
			walk(append(slices.Clip(chain), c))
		}
	}
	for _, c := range root.Children {
		walk([]*conf.Node{c})
	}
	return out
}

// readChecks are the IDs of the read-only checks, which every run makes.
var readChecks = []string{
	checkID(kindRead, "target"),
	checkID(kindRead, "parse"),
	checkID(kindRead, "render"),
	checkID(kindRead, "order"),
	checkID(kindRead, "evidence"),
	checkID(kindRead, "framing-running"),
	checkID(kindRead, "framing-startup"),
	checkID(kindRead, "saved"),
	checkID(kindRead, "residue"),
}

// nodeAspects are the aspects checked of the last node of chain; none for
// a node that has no line of its own to check.
func nodeAspects(chain []*conf.Node) []string {
	n := chain[len(chain)-1]
	var parent *conf.Node
	if len(chain) > 1 {
		parent = chain[len(chain)-2]
	}
	base := []string{aspectAccept, aspectMode, aspectOutput, aspectReadback}
	switch {
	case n.Kind == conf.KList && n.Cmd == "":
		// A list without a line of its own: its entries' order only.
		return []string{aspectOrder}
	case n.Cmd == "" && (n.Kind == conf.KContainer || n.Kind == conf.KList):
		return nil
	case n.Cmd == "" && !optional(parent, n):
		// A key or a value the line of the parent needs: checked with it.
		return nil
	}
	out := base
	// A new value of a key makes another entry.
	if valued(n) && (parent == nil || !slices.Contains(parent.Keys, n.Name)) {
		out = append(out, aspectChange)
	}
	if n.Cmd != "" && !n.Block() {
		out = append(out, aspectDuplicate)
	}
	if n.Kind == conf.KList || (n.Kind == conf.KLeafList && (n.PerLine || n.Ranges != nil) && !n.Ordered) {
		out = append(out, aspectOrder)
	}
	return out
}

// valued reports whether n holds one value that a new one replaces.
func valued(n *conf.Node) bool {
	switch n.Kind {
	case conf.KLeaf:
		return true
	case conf.KLeafList:
		return n.Cmd != "" && !n.PerLine && n.Ranges == nil
	}
	return false
}

// optional reports whether leaf c, which has no line of its own, can be
// left out of the line of parent.
func optional(parent, c *conf.Node) bool {
	if parent == nil || parent.Cmd == "" || slices.Contains(parent.Keys, c.Name) {
		return false
	}
	probe := conf.Tree{}
	for _, l := range parent.Children {
		switch l.Kind {
		case conf.KFlag:
			probe[l.Name] = true
		case conf.KLeaf:
			probe[l.Name] = "x"
		case conf.KLeafList:
			probe[l.Name] = []string{"x"}
		}
	}
	delete(probe, c.Name)
	_, ok := parent.Line(probe, nil, false)
	return ok
}

// selection says which units a run makes.
type selection struct {
	// Patterns match check IDs; "*" stands for any text.
	Patterns []string `json:"patterns,omitempty"`
	// Paths are prefixes of grammar paths, for node units only.
	Paths    []string `json:"paths,omitempty"`
	Evidence []string `json:"evidence,omitempty"`
	Kinds    []string `json:"kinds,omitempty"`
	// NewOnly keeps to the units that, played on a fake switch first,
	// change nothing of the starting configuration but the test ports.
	NewOnly bool `json:"new_only,omitempty"`
	// Risky runs, last, the units that change a list whose entries hold
	// secrets and of which the starting configuration holds entries.
	Risky bool `json:"risky,omitempty"`
}

func (s selection) selects(u *unit) bool {
	switch {
	case len(s.Kinds) > 0 && !slices.Contains(s.Kinds, u.kind):
		return false
	case len(s.Paths) > 0 && (u.kind != kindNode || !slices.ContainsFunc(s.Paths, func(p string) bool { return under(u.path, p) })):
		return false
	case len(s.Evidence) > 0 && (u.kind != kindNode || !slices.Contains(s.Evidence, u.evidence.String())):
		return false
	case len(s.Patterns) > 0:
		return slices.ContainsFunc(u.checks, func(id string) bool {
			return slices.ContainsFunc(s.Patterns, func(p string) bool { return globMatch(p, id) })
		})
	}
	return true
}

// under reports whether a grammar path is prefix or below it.
func under(path, prefix string) bool {
	prefix = strings.TrimSuffix(prefix, "/")
	return path == prefix || strings.HasPrefix(path, prefix+"/")
}

// globMatch matches s against a pattern in which "*" stands for any text.
// Each part between stars is taken at its first place after the one
// before, which finds a match if there is one.
func globMatch(pattern, s string) bool {
	parts := strings.Split(pattern, "*")
	first, last := parts[0], parts[len(parts)-1]
	if len(parts) == 1 {
		return s == pattern
	}
	rest, ok := strings.CutPrefix(s, first)
	if !ok {
		return false
	}
	for _, p := range parts[1 : len(parts)-1] {
		i := strings.Index(rest, p)
		if i < 0 {
			return false
		}
		rest = rest[i+len(p):]
	}
	return strings.HasSuffix(rest, last)
}
