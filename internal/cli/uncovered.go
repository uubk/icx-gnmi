package cli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
)

// inventoryEntry is a command of the command reference, one JSON object per
// line: its name, the page it stands on and the modes it is typed in.
type inventoryEntry struct {
	Name  string   `json:"name"`
	Page  int      `json:"page"`
	Modes []string `json:"modes"`
}

// qualifier is the "(OSPF)" after a name the command reference gives
// several commands.
var qualifier = regexp.MustCompile(`\s*\([^)]*\)`)

// twoWordFeatures are the first words whose commands are grouped by their
// first two words.
var twoWordFeatures = []string{"ip", "ipv6"}

// execWords start the names of commands that show or clear state; the
// command reference lists configuration modes for some of them.
var execWords = []string{"show", "clear", "debug"}

// portsKeyword is how the command reference names a port list.
const portsKeyword = "ethernet"

// uncovered is the report of the uncovered command: the configuration
// commands of an inventory no command of the grammar starts with, a count
// per feature, then a line per command with its feature and page.
func uncovered(root *conf.Node, inventory []byte) (string, error) {
	var templates []template
	collectTemplates(root, &templates)
	byFeature := map[string][]string{}
	var features []string
	sc := bufio.NewScanner(bytes.NewReader(inventory))
	sc.Buffer(make([]byte, 0, 1<<20), 1<<24)
	for line := 1; sc.Scan(); line++ {
		if strings.TrimSpace(sc.Text()) == "" {
			continue
		}
		var e inventoryEntry
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			return "", fmt.Errorf("inventory line %d: %w", line, err)
		}
		words := strings.Fields(strings.ToLower(qualifier.ReplaceAllString(e.Name, "")))
		if len(words) == 0 || slices.Contains(execWords, words[0]) || !configCommand(e) {
			continue
		}
		if slices.ContainsFunc(templates, func(t template) bool { return t.covers(words) }) {
			continue
		}
		f := words[0]
		if len(words) > 1 && slices.Contains(twoWordFeatures, f) {
			f += " " + words[1]
		}
		if byFeature[f] == nil {
			features = append(features, f)
		}
		byFeature[f] = append(byFeature[f], fmt.Sprintf("%s\t%s\tp%d", f, e.Name, e.Page))
	}
	if err := sc.Err(); err != nil {
		return "", fmt.Errorf("inventory: %w", err)
	}
	slices.SortStableFunc(features, func(a, b string) int { return len(byFeature[b]) - len(byFeature[a]) })
	var counts, lines []string
	total := 0
	for _, f := range features {
		counts = append(counts, fmt.Sprintf("%s %d", f, len(byFeature[f])))
		lines = append(lines, byFeature[f]...)
		total += len(byFeature[f])
	}
	head := fmt.Sprintf("%d commands: %s", total, strings.Join(counts, ", "))
	return strings.Join(append([]string{head}, lines...), "\n") + "\n", nil
}

// configCommand reports whether e is typed in a configuration mode.
func configCommand(e inventoryEntry) bool {
	return slices.ContainsFunc(e.Modes, func(m string) bool {
		return strings.Contains(strings.ToLower(m), "config")
	})
}

// template is a command of the grammar as words: a literal, a placeholder
// with the leaf it stands for, or an optional group.
type template []templateWord

type templateWord struct {
	lit   string
	leaf  *conf.Node
	rest  bool
	group template
}

func collectTemplates(n *conf.Node, out *[]template) {
	for _, c := range n.Children {
		if c.Cmd != "" {
			*out = append(*out, parseTemplate(n, c, c.Cmd))
		}
		collectTemplates(c, out)
	}
}

// parseTemplate reads the command of c, a child of parent.
func parseTemplate(parent, c *conf.Node, cmd string) template {
	words := strings.Fields(strings.NewReplacer("[", " [ ", "]", " ] ").Replace(cmd))
	var read func() template
	read = func() template {
		var t template
		for len(words) > 0 {
			w := words[0]
			words = words[1:]
			switch {
			case w == "[":
				t = append(t, templateWord{group: read()})
			case w == "]":
				return t
			case strings.HasPrefix(w, "{"):
				name := strings.Trim(w, "{}")
				rest := strings.HasSuffix(name, "*")
				t = append(t, templateWord{leaf: placeholderLeaf(parent, c, strings.TrimSuffix(name, "*")), rest: rest})
			default:
				t = append(t, templateWord{lit: w})
			}
		}
		return t
	}
	return read()
}

// placeholderLeaf is the leaf a placeholder of c's command names.
func placeholderLeaf(parent, c *conf.Node, name string) *conf.Node {
	switch {
	case c.Kind == conf.KContainer || c.Kind == conf.KList:
		return c.Child(name)
	case name == "":
		return c
	}
	return parent.Child(name)
}

// covers reports whether the command starts with words, a placeholder
// standing for a word its leaf takes as a value.
func (t template) covers(words []string) bool {
	if len(words) == 0 {
		return true
	}
	if len(t) == 0 {
		return false
	}
	w, rest := t[0], t[1:]
	switch {
	case w.group != nil:
		return append(slices.Clone(w.group), rest...).covers(words) || rest.covers(words)
	case w.leaf != nil && w.leaf.Kind == conf.KFlag:
		return rest.covers(words)
	case w.leaf != nil:
		// A name leaves the values out, or names the keywords a value is
		// made of.
		if rest.covers(words) {
			return true
		}
		for n := 1; n <= len(words); n++ {
			if takes(w.leaf, words[:n]) && (w.rest || rest.covers(words[n:])) {
				return true
			}
		}
		return false
	case w.lit != words[0]:
		return false
	}
	return rest.covers(words[1:])
}

// takes reports whether words can stand for leaf in a command name: a
// value of its type or the first words of one, or the keyword before the
// ports of a port list.
func takes(leaf *conf.Node, words []string) bool {
	if r, ok := leaf.Ranges.(conf.KeywordRanges); ok && len(words) == 1 && (words[0] == r.Print || words[0] == portsKeyword) {
		return true
	}
	for _, v := range leaf.Type.Values() {
		if f := strings.Fields(v); len(f) >= len(words) && slices.Equal(f[:len(words)], words) {
			return true
		}
	}
	_, err := leaf.Type.Canonical(strings.Join(words, " "))
	return err == nil
}
