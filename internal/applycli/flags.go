package applycli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/reach"
	"github.com/uubk/icx-gnmi/v2/apply"
)

type options struct {
	reach reach.Flags
	// file holds the configuration wanted; standard input when empty.
	file string
	// save runs "write memory" once the switch holds the configuration.
	save bool
	// reload saves and reloads the switch for the settings that take
	// effect after a reload only, before the rest is typed; reloadSet
	// tells that the flag was given.
	reload    bool
	reloadSet bool
	// wait is how long the switch may take to come back from a reload,
	// retry how long to wait between two attempts to reach it, zero for
	// the default.
	wait   time.Duration
	retry  time.Duration
	dryRun bool
	record string
}

// Flag names that the checks and messages refer to.
const (
	flagSave   = "save"
	flagReload = "reload"
	flagDryRun = "dry-run"
)

const usage = `Usage: icx-apply (-switch <host> | -serial <device>) -save=true|false [flags] [file]

Brings a switch to the configuration in file (standard input without one):
JSON of the YANG module, as "icxconf parse" prints it, or configuration
text. It reads the running configuration, types the lines that lead from it
to the one wanted, removals included, reads the switch back and checks that
it holds what was wanted. Over the console (-serial) it works on a switch
without an address: one with the factory defaults, or with a configuration
nobody remembers.

Settings that take effect after a reload only (jumbo, system-max, stacking)
have to be in effect before the rest: with -reload=true the command types
them first, saves, reloads the switch, waits for it and goes on.
`

func parseFlags(args []string, stderr io.Writer) (options, error) {
	o := options{}
	fs := flag.NewFlagSet("icx-apply", flag.ContinueOnError)
	fs.SetOutput(stderr)
	o.reach.Register(fs, "the switch at this host[:port], over SSH")
	o.reach.RegisterSerial(fs)
	o.reach.RegisterSecrets(fs)
	fs.Var((*boolFlag)(&o.save), flagSave, "required: true runs \"write memory\" once the switch holds the configuration; "+
		"false leaves saving to the operator, and a reload then boots the configuration saved before")
	fs.Var((*boolFlag)(&o.reload), flagReload, "required where the configuration changes a setting that takes effect after a reload only: "+
		"true types those settings first, saves, reloads the switch, waits for it and types the rest (needs -"+flagSave+"=true); "+
		"false types everything at once and leaves the reload to the operator")
	fs.DurationVar(&o.wait, "reload-wait", apply.DefaultReloadWait, "with -"+flagReload+"=true: how long the switch may take to come back")
	fs.BoolVar(&o.dryRun, flagDryRun, false, "read the switch, print the lines the command would type, and change nothing")
	fs.StringVar(&o.record, "record", "", "record every byte exchanged with the switch, with its timing, to numbered transcript files in this directory")
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), usage, "\n")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	o.reloadSet = set[flagReload]
	switch fs.NArg() {
	case 0:
	case 1:
		o.file = fs.Arg(0)
	default:
		return o, fmt.Errorf("unexpected arguments: %v", fs.Args()[1:])
	}
	if err := o.reach.Check(set); err != nil {
		return o, err
	}
	switch {
	case !set[flagSave] && !o.dryRun:
		return o, fmt.Errorf("-%s is required: -%[1]s=true runs write memory once the switch holds the configuration, -%[1]s=false leaves it to the operator; -%s changes nothing",
			flagSave, flagDryRun)
	case o.reload && !o.save && !o.dryRun:
		return o, fmt.Errorf("-%s=true needs -%s=true: a reload boots the saved configuration", flagReload, flagSave)
	case o.wait <= 0:
		return o, errors.New("-reload-wait must be positive")
	}
	return o, nil
}

// boolFlag is a boolean flag without a default, which "-name" alone sets.
type boolFlag bool

func (b *boolFlag) String() string { return strconv.FormatBool(bool(*b)) }

func (b *boolFlag) Set(s string) error {
	v, err := strconv.ParseBool(s)
	if err != nil {
		return err
	}
	*b = boolFlag(v)
	return nil
}

func (b *boolFlag) IsBoolFlag() bool { return true }
