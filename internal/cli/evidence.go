package cli

import (
	"fmt"
	"strings"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
)

// evidence is the report of the evidence command: a line with the count of
// commands per level, then level, path and template of each command in
// grammar order.
func evidence(root *conf.Node) string {
	var lines []string
	counts := map[conf.Evidence]int{}
	var walk func(n *conf.Node, path string)
	walk = func(n *conf.Node, path string) {
		for _, c := range n.Children {
			at := path + "/" + c.Name
			if c.Cmd != "" {
				counts[c.Evidence]++
				lines = append(lines, fmt.Sprintf("%s\t%s\t%s", c.Evidence, at, c.Cmd))
			}
			walk(c, at)
		}
	}
	walk(root, "")
	var total []string
	for _, e := range conf.Evidences() {
		total = append(total, fmt.Sprintf("%s %d", e, counts[e]))
	}
	return strings.Join(append([]string{strings.Join(total, ", ")}, lines...), "\n") + "\n"
}
