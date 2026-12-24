// Command recovery is an example of a tool built on this module from
// outside it: it brings a switch, over SSH or over its serial console, to a
// configuration kept as the JSON a gNMI Get of /fastiron gave, or as
// configuration text. It imports no internal package.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"

	"github.com/uubk/gnxi-kit/v2/cli/reach"
	"github.com/uubk/icx-gnmi/v2/apply"
	"github.com/uubk/icx-gnmi/v2/fastiron"
)

func main() {
	var to reach.Flags
	fs := flag.NewFlagSet("recovery", flag.ExitOnError)
	to.Register(fs, "the switch at this host[:port], over SSH")
	to.RegisterSerial(fs)
	to.RegisterSecrets(fs)
	save := fs.Bool("save", false, "run \"write memory\" once the switch holds the configuration")
	_ = fs.Parse(os.Args[1:])
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if err := run(&to, set, fs.Arg(0), *save); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(to *reach.Flags, set map[string]bool, file string, save bool) error {
	if err := to.Check(set); err != nil {
		return err
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	dial, session, err := to.Open(ctx, fastiron.Dialect())
	if err != nil {
		return err
	}
	return restore(ctx, apply.Switch{Dial: dial, Session: session}, data, save, os.Stdout)
}

// restore brings sw to the configuration data holds, and tells out how far
// it got. A setting that takes effect after a reload only is typed with the
// rest, and the reload left to the operator.
func restore(ctx context.Context, sw apply.Switch, data []byte, save bool, out io.Writer) error {
	want, err := apply.Desired(data)
	if err != nil {
		return err
	}
	o := apply.Options{Save: apply.LeaveUnsaved, Reload: apply.ReloadLater, Progress: apply.ProgressFunc(func(e apply.Event) {
		switch e.Step {
		case apply.Typed:
			fmt.Fprintf(out, "%d lines typed\n", e.Lines)
		case apply.Held:
			fmt.Fprintln(out, "the switch holds the configuration")
		case apply.Saved:
			fmt.Fprintln(out, "saved")
		}
	})}
	if save {
		o.Save = apply.WriteMemory
	}
	res, err := apply.Apply(ctx, sw, want, o)
	if err != nil {
		return err
	}
	for _, line := range res.Pending {
		fmt.Fprintf(out, "in effect after a reload only: %s\n", line)
	}
	return nil
}
