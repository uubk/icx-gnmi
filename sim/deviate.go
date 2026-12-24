package sim

import (
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strings"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
)

// Deviations make a switch with a Grammar differ from the model the grammar
// states, so that a test can show that a comparison of switch and model
// finds the difference. Grammar paths name nodes below the root, as in
// "/vlan/router-interface".
type Deviations struct {
	// Last prints the top-level sections of these nodes after all others.
	Last []string
	// Overwrite lets the commands of these nodes replace their value where
	// the grammar takes a removal first.
	Overwrite []string
	// Keeps keeps the blocks of the nodes at these grammar paths, whose
	// lines overwrite, as they are where the function says so of a line
	// typed over one (conf.Node.Keeps), without a word.
	Keeps map[string]func(held, line conf.Tree) bool
	// Notes is printed, with Switch.Notes, after every line that sets the
	// node at a grammar path.
	Notes map[string]string
	// Prompts names the modes of the blocks of these nodes.
	Prompts map[string]string
	// Underived prints none of what the grammar says the switch keeps by
	// itself.
	Underived bool
	// FullIPv6 prints IPv6 addresses without abbreviation.
	FullIPv6 bool
	// Reprint prints each line of the running configuration equal to a key
	// as the value, which may hold several lines.
	Reprint map[string]string
	// After adds, once a config line equal to a key is typed, whatever the
	// switch answers, the reprints of its value: a side effect the model
	// does not know.
	After map[string]map[string]string
	// Refuse refuses a config line equal to a key with the value, an
	// error line, and changes nothing, where the model takes it.
	Refuse map[string]string
	// Alias takes a config line equal to a key, one Refuse does not refuse,
	// as the value: a form the model does not know.
	Alias map[string]string
}

// apply returns the grammar with the deviations, g itself when there are
// none.
func (d Deviations) apply(g *conf.Node) *conf.Node {
	if len(d.Last) == 0 && len(d.Overwrite) == 0 && len(d.Keeps) == 0 && len(d.Notes) == 0 && len(d.Prompts) == 0 && !d.Underived {
		return g
	}
	g = g.Copy()
	for _, path := range d.Last {
		n := find(g, path)
		i := slices.Index(g.Children, n)
		if i < 0 {
			panic(fmt.Sprintf("sim: %s is not a top-level node", path))
		}
		g.Children = append(slices.Delete(g.Children, i, i+1), n)
	}
	for _, path := range d.Overwrite {
		find(g, path).Overwrite = true
	}
	for path, keeps := range d.Keeps {
		find(g, path).Keeps = keeps
	}
	for path, text := range d.Notes {
		find(g, path).Notes = conf.Note{
			Lines: []*regexp.Regexp{regexp.MustCompile("^" + regexp.QuoteMeta(text) + "$")},
			Print: func(string, conf.Tree) string { return text },
		}
	}
	for path, prompt := range d.Prompts {
		find(g, path).Prompt = prompt
	}
	if d.Underived {
		underive(g)
	}
	return g
}

func find(g *conf.Node, path string) *conf.Node {
	n := g
	for _, name := range strings.Split(strings.Trim(path, "/"), "/") {
		if n = n.Child(name); n == nil {
			panic(fmt.Sprintf("sim: no node %s", path))
		}
	}
	return n
}

func underive(n *conf.Node) {
	n.Derive = nil
	for _, c := range n.Children {
		underive(c)
	}
}

// print is the running configuration text as the deviations print it,
// with the reprints the lines typed added.
func (d Deviations) print(text string, added map[string]string) string {
	if !d.FullIPv6 && len(d.Reprint)+len(added) == 0 {
		return text
	}
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if r, ok := added[line]; ok {
			lines[i] = r
			continue
		}
		if r, ok := d.Reprint[line]; ok {
			lines[i] = r
			continue
		}
		if !d.FullIPv6 {
			continue
		}
		words := strings.Split(line, " ")
		for j, w := range words {
			words[j] = expanded(w)
		}
		lines[i] = strings.Join(words, " ")
	}
	return strings.Join(lines, "\n")
}

// expanded writes an IPv6 address or prefix without abbreviation.
func expanded(word string) string {
	if !strings.Contains(word, ":") {
		return word
	}
	if p, err := netip.ParsePrefix(word); err == nil && p.Addr().Is6() {
		return fmt.Sprintf("%s/%d", p.Addr().StringExpanded(), p.Bits())
	}
	if a, err := netip.ParseAddr(word); err == nil && a.Is6() {
		return a.StringExpanded()
	}
	return word
}

// portsHeader is the head of the table "show interfaces brief" prints.
const portsHeader = "Port       Link    State   Dupl Speed Trunk Tag Pvid Pri MAC             Name"

// show runs a show command the switch answers from its fields.
func (c *conn) show(cmd string) (known bool, err error) {
	sw := c.sw
	switch {
	case cmd == cmdShowVersion && strings.Contains(sw.Version, UptimeIs):
		return true, c.print(sw.version())
	case cmd == cmdShowVersion && sw.Version != "":
		return true, c.print(strings.TrimSuffix(sw.version(), "\n") + "\n" + sw.uptime())
	case cmd == cmdShowPorts && len(sw.Ports) > 0:
		lines := []string{portsHeader}
		for _, p := range sw.Ports {
			lines = append(lines, fmt.Sprintf("%-10s Down    None    None None  None  No  1    0   0000.5e00.5301", p))
		}
		return true, c.print(strings.Join(lines, "\n"))
	}
	return false, nil
}
