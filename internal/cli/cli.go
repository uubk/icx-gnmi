// Package cli is the icxconf command: the configuration engine without a switch.
package cli

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/icx-gnmi/v2/fastiron"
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
