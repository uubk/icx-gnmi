package cli

import (
	"strings"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/cli/plan"
)

// Lines around the config lines of a script.
const (
	cmdConfigure   = "configure terminal"
	cmdEnd         = "end"
	cmdWriteMemory = "write memory"
)

// script is the text that configures a switch without configuration as
// tree says: one block of lines per part of the plan, each from privileged
// EXEC into config mode and back, saved, with an empty line between them.
func script(root *conf.Node, tree conf.Tree) (string, error) {
	reload, rest, err := plan.Script(root, tree)
	if err != nil {
		return "", err
	}
	var blocks []string
	for _, p := range []plan.Plan{reload, rest} {
		if len(p.Steps) == 0 {
			continue
		}
		lines := []string{cmdConfigure}
		for _, s := range p.Steps {
			lines = append(append(lines, s.Line), s.Continuation...)
		}
		lines = append(lines, cmdEnd, cmdWriteMemory)
		blocks = append(blocks, strings.Join(lines, "\n")+"\n")
	}
	return strings.Join(blocks, "\n"), nil
}
