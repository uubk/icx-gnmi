// Package applycli is the icx-apply command: it brings a switch, reached
// over SSH or over its serial console, to a given configuration, with
// package apply, and prints what that does.
package applycli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/cli/plan"
	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/gnxi-kit/v2/cli/transcript"
	"github.com/uubk/icx-gnmi/v2/apply"
	"github.com/uubk/icx-gnmi/v2/fastiron"
)

const tool = "icx-apply"

// maxListed is how many lines a message lists.
const maxListed = 10

// Main runs the command until it ends or SIGINT or SIGTERM stops it.
func Main(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	o, err := parseFlags(args, stderr)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	if err != nil {
		return err
	}
	data, err := input(o.file, stdin)
	if err != nil {
		return err
	}
	desired, err := wanted(data, stderr)
	if err != nil {
		return err
	}
	dial, sopts, err := o.reach.Open(ctx, fastiron.Dialect())
	if err != nil {
		return err
	}
	sopts.Logger = slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	return run(ctx, o, desired, dial, sopts, stdout)
}

func input(file string, stdin io.Reader) ([]byte, error) {
	if file == "" {
		return io.ReadAll(stdin)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("read: %w", err)
	}
	return data, nil
}

// wanted reads the configuration wanted, and writes the lines of a text
// that the grammar has no command for to stderr.
func wanted(data []byte, stderr io.Writer) (conf.Tree, error) {
	tree, err := apply.Desired(data)
	var unparsed *apply.UnparsedError
	if errors.As(err, &unparsed) {
		for _, u := range unparsed.Lines {
			fmt.Fprintf(stderr, "line %d, in %s: %s\n", u.Line, u.Mode, u.Text)
		}
	}
	return tree, err
}

// printer prints what the command does.
type printer struct {
	o   options
	out io.Writer
}

func (p printer) say(format string, args ...any) {
	fmt.Fprintf(p.out, tool+": "+format+"\n", args...)
}

// Event prints a step of apply.Apply.
func (p printer) Event(e apply.Event) {
	switch e.Step {
	case apply.Identified:
		p.say("%s: image %s (%s), up %v", p.o.reach.Name(), cmpOr(e.Config.Label, "unknown"), e.Config.Image, e.Config.Uptime)
	case apply.ReadRunning:
		p.unparsed(e.Config.Unparsed)
	case apply.TypingReloadFirst:
		p.say("first the settings that take effect after a reload only")
	case apply.Typed:
		p.say("lines typed: %d", e.Lines)
	case apply.Saved:
		p.say("saved (write memory)")
	case apply.Reloading:
		p.say("reloading; waiting up to %v for the switch", e.Wait)
	case apply.Back:
		if e.Trusted {
			p.say("the switch answers after %v; it tells no uptime, so that it has restarted is taken on trust", e.Wait.Round(time.Second))
		} else {
			p.say("the switch is back after %v", e.Wait.Round(time.Second))
		}
	case apply.Held:
		p.say("the switch holds the configuration wanted")
		if len(e.Pending) > 0 {
			p.say("in effect after write memory and a reload only: %s", labels(e.Pending))
		}
	}
}

// unparsed says what of the running configuration the grammar does not
// know.
func (p printer) unparsed(lines []conf.Unparsed) {
	if len(lines) == 0 {
		return
	}
	p.say("lines of the running configuration without a command in the grammar, which stay as they are: %d", len(lines))
	for i, u := range lines {
		if i == maxListed {
			p.say("  and %d more", len(lines)-i)
			break
		}
		p.say("  in %s: %s", u.Mode, strings.TrimSpace(u.Text))
	}
}

// run brings the switch dial reaches to desired, or with -dry-run prints
// the lines that would.
func run(ctx context.Context, o options, desired conf.Tree, dial func(context.Context) (io.ReadWriteCloser, error), sopts session.Options, out io.Writer) error {
	if o.record != "" {
		dir, err := transcript.OpenDir(o.record)
		if err != nil {
			return err
		}
		dial = recorded(dial, dir)
	}
	p := printer{o: o, out: out}
	sw := apply.Switch{Dial: dial, Session: sopts}
	if o.dryRun {
		return p.dryRun(ctx, sw, desired)
	}
	opts := apply.Options{Save: apply.LeaveUnsaved, ReloadWait: o.wait, Retry: o.retry, Progress: p}
	if o.save {
		opts.Save = apply.WriteMemory
	}
	switch {
	case !o.reloadSet:
	case o.reload:
		opts.Reload = apply.ReloadFirst
	default:
		opts.Reload = apply.ReloadLater
	}
	res, err := apply.Apply(ctx, sw, desired, opts)
	switch {
	case errors.Is(err, apply.ErrReloadUnstated):
		return fmt.Errorf("the configuration changes settings that take effect after a reload only (%s): state -%s=true to save and reload the switch for them before the rest is typed, "+
			"or -%[2]s=false to type everything now and reload later; no line was typed; nothing was saved", labels(apply.ReloadOnly(res.Change.ReloadFirst)), flagReload)
	case err != nil && res.SavedReloadFirst:
		return fmt.Errorf("%w; the settings that take effect after a reload only were saved, nothing after them", err)
	case err != nil:
		return fmt.Errorf("%w; nothing was saved", err)
	case !res.Saved:
		p.say("not saved (-%s=false): a reload boots the configuration saved before", flagSave)
	}
	return nil
}

// recorded is dial with every session it opens recorded in dir.
func recorded(dial func(context.Context) (io.ReadWriteCloser, error), dir *transcript.Dir) func(context.Context) (io.ReadWriteCloser, error) {
	return func(ctx context.Context) (io.ReadWriteCloser, error) {
		rw, err := dial(ctx)
		if err != nil {
			return nil, err
		}
		rec, err := dir.Record(rw)
		if err != nil {
			rw.Close()
			return nil, err
		}
		return rec, nil
	}
}

// dryRun reads the switch and prints the lines that lead to desired:
// staged around a reload where one is needed, unless -reload=false says
// otherwise.
func (p printer) dryRun(ctx context.Context, sw apply.Switch, desired conf.Tree) error {
	cur, err := apply.Read(ctx, sw)
	if err != nil {
		return err
	}
	p.Event(apply.Event{Step: apply.Identified, Config: cur})
	p.Event(apply.Event{Step: apply.ReadRunning, Config: cur})
	c, err := apply.Plan(cur, desired)
	if err != nil {
		return err
	}
	if !c.NeedsReload() || p.o.reloadSet && !p.o.reload {
		p.list("lines", c.All)
		return nil
	}
	p.list("lines that take effect after a reload only, typed first with -"+flagReload+"=true", c.ReloadFirst)
	p.say("then write memory, reload, and after it:")
	p.list("lines", c.AfterReload)
	return nil
}

func cmpOr(s, other string) string {
	if s == "" {
		return other
	}
	return s
}

// list prints the lines of pl.
func (p printer) list(what string, pl plan.Plan) {
	p.say("%s: %d", what, len(pl.Steps))
	for _, s := range pl.Steps {
		fmt.Fprintf(p.out, "  %s%s\n", strings.Repeat(" ", max(s.Depth-kindDepth(s), 0)), s.Label())
		if len(s.Secrets) == 0 {
			for _, l := range s.Continuation {
				fmt.Fprintf(p.out, "  %s\n", l)
			}
		}
	}
}

// kindDepth is 1 for a line that opens a block, which stands a level
// further out than the lines inside.
func kindDepth(s plan.Step) int {
	if s.Kind == plan.Enter {
		return 1
	}
	return 0
}

// labels quotes the first of the labels given.
func labels(all []string) string {
	var out []string
	for i, l := range all {
		if i == maxListed {
			out = append(out, "...")
			break
		}
		out = append(out, fmt.Sprintf("%q", l))
	}
	return strings.Join(out, ", ")
}
