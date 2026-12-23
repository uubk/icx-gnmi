// Package cli is the icxconf command: the configuration engine without a switch.
package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	kit "github.com/uubk/gnxi-kit/v2/cli/gateway"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/gateway"
	"github.com/uubk/icx-gnmi/v2/state"
)

const usage = `usage: icxconf <command> [file]

  parse  [file]   configuration text to JSON; fails on lines without a command
  render [file]   JSON to configuration text
  script [file]   JSON to the commands that configure a switch without
                  configuration, from privileged EXEC. Settings that need a
                  reload come first, as a block of their own: reload the
                  switch after it, then send the second block.
  yang [module]   the YANG module of the configuration, or the module of
                  operational state named, like icx-interfaces-oper
  evidence        how well each command of the grammar is known: the count
                  of commands per level, then a line per command
  uncovered [file]
                  the configuration commands of a command inventory (JSON
                  lines with name, page and modes, as extracted from the
                  command reference) that no command of the grammar starts
                  with: the count per feature, then a line per command

Without a file, parse, render, script and uncovered read standard input.`

// errUsage reports a command line Run cannot act on; Run has printed the usage.
var errUsage = errors.New("bad command line")

// errUnparsed reports configuration lines the grammar has no command for.
var errUnparsed = errors.New("configuration has lines without a command in the grammar")

// Run executes the command in args and writes its result to stdout.
func Run(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		fmt.Fprintln(stderr, usage)
		return errUsage
	}
	root := fastiron.Grammar()
	switch args[0] {
	case "yang":
		if len(args) > 1 {
			return stateYANG(args[1], stdout)
		}
		_, err := io.WriteString(stdout, conf.YANG(fastiron.YANGModule(), root))
		return err
	case "evidence":
		_, err := io.WriteString(stdout, evidence(root))
		return err
	case "uncovered":
		data, err := input(args[1:], stdin)
		if err != nil {
			return err
		}
		text, err := uncovered(root, data)
		if err != nil {
			return err
		}
		_, err = io.WriteString(stdout, text)
		return err
	case "parse":
		text, err := input(args[1:], stdin)
		if err != nil {
			return err
		}
		tree, unparsed := conf.Parse(root, string(text))
		for _, u := range unparsed {
			fmt.Fprintf(stderr, "line %d, in %s: %s\n", u.Line, u.Mode, u.Text)
		}
		out, err := conf.MarshalJSON(fastiron.YANGModule(), root, tree)
		if err != nil {
			return fmt.Errorf("encode: %w", err)
		}
		if _, err := fmt.Fprintf(stdout, "%s\n", out); err != nil {
			return err
		}
		if len(unparsed) > 0 {
			return errUnparsed
		}
		return nil
	case "render":
		data, err := input(args[1:], stdin)
		if err != nil {
			return err
		}
		tree, err := conf.UnmarshalJSON(fastiron.YANGModule(), root, data)
		if err != nil {
			return err
		}
		_, err = io.WriteString(stdout, conf.Render(root, tree))
		return err
	case "script":
		data, err := input(args[1:], stdin)
		if err != nil {
			return err
		}
		tree, err := conf.UnmarshalJSON(fastiron.YANGModule(), root, data)
		if err != nil {
			return err
		}
		text, err := script(root, tree)
		if err != nil {
			return err
		}
		_, err = io.WriteString(stdout, text)
		return err
	default:
		fmt.Fprintln(stderr, usage)
		return errUsage
	}
}

func input(args []string, stdin io.Reader) ([]byte, error) {
	if len(args) == 0 {
		return io.ReadAll(stdin)
	}
	data, err := os.ReadFile(args[0])
	if err != nil {
		return nil, fmt.Errorf("read: %w", err)
	}
	return data, nil
}

// stateYANG writes the module of operational state called name.
func stateYANG(name string, stdout io.Writer) error {
	for _, a := range state.Areas(state.Options{}) {
		if a.Module == name {
			return a.YANG(stdout)
		}
	}
	return fmt.Errorf("no module of operational state is called %q", name)
}

// Generate writes the YANG modules into dir, each as <module>.yang: the
// configuration's from the grammar, those of state from the state package,
// and the gateway's own from its flags. It refuses a module that changed
// under a revision revisionsFile holds for it, and then writes nothing.
// With release it writes revisionsFile anew, with the modules as they are.
func Generate(dir string, release bool) error {
	k := gateway.Kind()
	modules := []generated{
		{fastiron.YANGModule(), conf.YANG(fastiron.YANGModule(), fastiron.Grammar())},
		{k.OwnModule(), conf.DataYANG(k.OwnModule(), k.OwnGrammar())},
		{k.StatusModule(), conf.StateYANG(k.StatusModule(), kit.StatusGrammar())},
	}
	for _, a := range state.Areas(state.Options{}) {
		var text strings.Builder
		if err := a.YANG(&text); err != nil {
			return err
		}
		modules = append(modules, generated{conf.Module{Name: a.Module, Revision: a.Revision}, text.String()})
	}
	released, err := readRevisions(filepath.Join(dir, revisionsFile))
	if err != nil {
		return fmt.Errorf("generate: %w", err)
	}
	var stale []string
	lines := make([]string, len(modules))
	for i, m := range modules {
		r := revision{m.module.Revision, m.hash()}
		if b, ok := released[m.module.Name]; ok && b.date == r.date && b.hash != r.hash {
			stale = append(stale, m.module.Name)
		}
		lines[i] = m.module.Name + " " + r.date + " " + r.hash
	}
	if len(stale) > 0 {
		return fmt.Errorf("generate: %s changed since the release %s records under the same revision; give each a new Revision",
			strings.Join(stale, ", "), revisionsFile)
	}
	for _, m := range modules {
		if err := os.WriteFile(filepath.Join(dir, m.module.Name+".yang"), []byte(m.text), 0o644); err != nil {
			return fmt.Errorf("generate: %w", err)
		}
	}
	if !release {
		return nil
	}
	slices.Sort(lines)
	if err := os.WriteFile(filepath.Join(dir, revisionsFile), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		return fmt.Errorf("generate: %w", err)
	}
	return nil
}

// revisionsFile names, per module, its revision and the hash of its text as
// they were released.
const revisionsFile = "revisions.txt"

// generated is a module and its text.
type generated struct {
	module conf.Module
	text   string
}

// hash is the SHA-256 of the text of g, in hex.
func (g generated) hash() string {
	sum := sha256.Sum256([]byte(g.text))
	return hex.EncodeToString(sum[:])
}

// revision is what revisionsFile holds of a module.
type revision struct{ date, hash string }

// readRevisions reads path; a file that is not there holds no module.
func readRevisions(path string) (map[string]revision, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := map[string]revision{}
	for _, l := range strings.Split(string(data), "\n") {
		f := strings.Fields(l)
		switch len(f) {
		case 0:
		case 3:
			out[f[0]] = revision{f[1], f[2]}
		default:
			return nil, fmt.Errorf("%s: %q is no line of a module, its revision and its hash", path, l)
		}
	}
	return out, nil
}
