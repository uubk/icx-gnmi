// Package apply brings a switch to a given configuration over a session on
// its CLI: over SSH or over its serial console, as
// package reach opens them. It is what a tool that restores a switch links.
//
// Read reads the configuration a switch runs as a tree of the YANG module,
// Plan tells the lines that lead from it to the tree wanted, and Apply types
// them, reads the switch back and checks that it holds what was wanted. It
// saves only where Options say so. Where the configuration changes a setting
// that takes effect after a reload only, Apply can type those settings
// first, save, reload the switch and wait for it, so that the rest is typed
// with them in effect.
package apply

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/cli/plan"
	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/fastiron"
)

// Switch is how to reach a switch: Dial opens a stream to its CLI, and
// Session holds the options of the sessions on it, which speak FastIron
// whatever dialect it names. reach.Flags.Open returns both.
type Switch struct {
	Dial    func(context.Context) (io.ReadWriteCloser, error)
	Session session.Options
}

// SavePolicy says what becomes of the configuration the switch boots. It has no
// default: Apply refuses Options that do not state it.
type SavePolicy int

const (
	// LeaveUnsaved leaves saving to the operator: a reload boots the
	// configuration saved before.
	LeaveUnsaved SavePolicy = iota + 1
	// WriteMemory runs "write memory" once the switch holds the
	// configuration wanted, and checks what it saved.
	WriteMemory
)

// ReloadPolicy says what to do where the configuration changes settings that
// take effect after a reload only (jumbo, system-max, stacking).
type ReloadPolicy int

const (
	// RefuseReload types no line of such a configuration; Apply returns
	// ErrReloadUnstated.
	RefuseReload ReloadPolicy = iota
	// ReloadFirst types those settings first, saves, reloads the switch,
	// waits for it and types the rest. It needs WriteMemory: a reload boots
	// the saved configuration.
	ReloadFirst
	// ReloadLater types everything at once and leaves the reload to the
	// operator.
	ReloadLater
)

// Defaults of Options.
const (
	DefaultReloadWait = 10 * time.Minute
	DefaultRetry      = 5 * time.Second
)

// Options say how Apply goes about a change.
type Options struct {
	Save   SavePolicy
	Reload ReloadPolicy
	// ReloadWait is how long the switch may take to come back from a reload
	// of ReloadFirst, Retry how long to wait between two attempts to reach
	// it; zero for the defaults.
	ReloadWait time.Duration
	Retry      time.Duration
	// Progress is told what Apply does as it does it; nil for nobody.
	Progress Progress
}

var (
	// ErrSaveUnstated refuses Options without a SavePolicy.
	ErrSaveUnstated = errors.New("apply: Options.Save must state LeaveUnsaved or WriteMemory")
	// ErrReloadUnsaved refuses ReloadFirst without WriteMemory.
	ErrReloadUnsaved = errors.New("apply: ReloadFirst needs WriteMemory: a reload boots the saved configuration")
	// ErrReloadUnstated refuses, before a line is typed, a configuration
	// that changes settings that take effect after a reload only, where
	// Options.Reload is RefuseReload. Result.Change holds them.
	ErrReloadUnstated = errors.New("apply: the configuration changes settings that take effect after a reload only")
)

// UnparsedError reports the lines of a configuration text that the grammar
// has no command for.
type UnparsedError struct {
	Lines []conf.Unparsed
}

func (e *UnparsedError) Error() string {
	return "the configuration wanted has lines without a command in the grammar"
}

// Desired reads a configuration wanted: JSON of the YANG module, as a gNMI
// Get of /fastiron in JSON_IETF or "icxconf parse" gives it, where data
// starts with a brace, which no configuration text does; else configuration
// text as the switch prints it, every line of which the grammar must know
// (UnparsedError).
func Desired(data []byte) (conf.Tree, error) {
	root := fastiron.Grammar()
	if bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) {
		return conf.UnmarshalJSON(fastiron.YANGModule(), root, data)
	}
	tree, unparsed := conf.Parse(root, string(data))
	if len(unparsed) > 0 {
		return nil, &UnparsedError{Lines: unparsed}
	}
	return tree, nil
}

// Config is the configuration a switch runs, and what the switch tells of
// itself.
type Config struct {
	Tree conf.Tree
	// Unparsed are the lines the grammar has no command for. A change
	// leaves them as they are.
	Unparsed []conf.Unparsed
	// Label names the software image as "show version" does, empty where it
	// tells none; Image is its kind. Uptime is how long the switch has run.
	Label  string
	Image  conf.Image
	Uptime time.Duration
}

// Change is the lines that lead from the configuration of a switch to the
// one wanted.
type Change struct {
	// All leads there at once.
	All plan.Plan
	// ReloadFirst sets what takes effect after a reload only, and
	// AfterReload leads from there to the configuration wanted once the
	// switch has reloaded. Both are empty where no such setting changes.
	ReloadFirst, AfterReload plan.Plan
}

// NeedsReload reports whether the change sets what takes effect after a
// reload only.
func (c Change) NeedsReload() bool { return len(c.ReloadFirst.Steps) > 0 }

// ReloadOnly labels the lines of p that set what takes effect after a
// reload only. A label shows no secret.
func ReloadOnly(p plan.Plan) []string {
	var out []string
	for _, s := range p.Steps {
		if s.Reload && s.Kind == plan.Command {
			out = append(out, s.Label())
		}
	}
	return out
}

// Result is what Apply did. It is valid beside an error too.
type Result struct {
	// Change is the change as planned from the configuration first read.
	Change Change
	// Lines counts the config lines typed.
	Lines int
	// SavedReloadFirst tells that the settings of Change.ReloadFirst were
	// saved, and Reloaded that the switch came back from its reload.
	SavedReloadFirst bool
	Reloaded         bool
	// Held tells that the switch was read back to hold the configuration
	// wanted, and Saved that "write memory" ran after that.
	Held  bool
	Saved bool
	// Pending labels the lines typed that take effect after "write memory"
	// and a reload only.
	Pending []string
}

// Read opens a session on sw and reads the configuration it runs.
func Read(ctx context.Context, sw Switch) (Config, error) {
	a := &applier{sw: sw, root: fastiron.Grammar()}
	defer a.close()
	if err := a.open(ctx); err != nil {
		return Config{}, err
	}
	cfg, err := a.identify(ctx)
	if err != nil {
		return cfg, err
	}
	err = a.running(ctx, &cfg)
	return cfg, err
}

// Plan tells the change from cur to want. It refuses what the image of the
// switch lacks. What want holds beyond what a switch can be set to, as the
// version line, is left out.
func Plan(cur Config, want conf.Tree) (Change, error) {
	return change(fastiron.Grammar(), cur, plan.Settable(fastiron.Grammar(), want))
}

func change(root *conf.Node, cur Config, want conf.Tree) (Change, error) {
	if missing := conf.Missing(root, want, cur.Image); len(missing) > 0 {
		return Change{}, fmt.Errorf("the switch runs the %s image %s, which has no %s", cur.Image, cur.Label, strings.Join(missing, ", "))
	}
	var c Change
	var err error
	first := plan.ReloadFirst(root, cur.Tree, want)
	if c.ReloadFirst, err = plan.New(root, cur.Tree, first); err != nil {
		return c, fmt.Errorf("no plan for the settings that take effect after a reload only: %w", err)
	}
	if c.All, err = plan.New(root, cur.Tree, want); err != nil {
		return c, fmt.Errorf("no plan: %w", err)
	}
	if c.NeedsReload() {
		if c.AfterReload, err = plan.New(root, first, want); err != nil {
			return c, fmt.Errorf("no plan after the reload: %w", err)
		}
	}
	return c, nil
}

// Apply brings sw to want: it reads the switch, types the lines of the
// change, reads the switch back and checks that it holds want, then saves
// where o says so. It ends early when ctx does; a line being typed then may
// or may not have been taken.
func Apply(ctx context.Context, sw Switch, want conf.Tree, o Options) (Result, error) {
	switch {
	case o.Save != LeaveUnsaved && o.Save != WriteMemory:
		return Result{}, ErrSaveUnstated
	case o.Reload < RefuseReload || o.Reload > ReloadLater:
		return Result{}, fmt.Errorf("apply: unknown Options.Reload %d", o.Reload)
	case o.Reload == ReloadFirst && o.Save != WriteMemory:
		return Result{}, ErrReloadUnsaved
	case o.ReloadWait < 0 || o.Retry < 0:
		return Result{}, errors.New("apply: Options.ReloadWait and Options.Retry must not be negative")
	}
	if o.ReloadWait == 0 {
		o.ReloadWait = DefaultReloadWait
	}
	if o.Retry == 0 {
		o.Retry = DefaultRetry
	}
	a := &applier{sw: sw, o: o, root: fastiron.Grammar()}
	defer a.close()
	err := a.apply(ctx, plan.Settable(a.root, want))
	return a.res, err
}

// applier brings one switch to a configuration.
type applier struct {
	sw   Switch
	o    Options
	root *conf.Node
	sess *session.Session
	res  Result
}

func (a *applier) tell(e Event) {
	if a.o.Progress != nil {
		a.o.Progress.Event(e)
	}
}

func (a *applier) open(ctx context.Context) error {
	rw, err := a.sw.Dial(ctx)
	if err != nil {
		return fmt.Errorf("dial: %w", err)
	}
	opts := a.sw.Session
	opts.Dialect = fastiron.Dialect()
	a.sess, err = session.New(ctx, rw, opts)
	return err
}

func (a *applier) close() {
	if a.sess != nil {
		a.sess.Close()
		a.sess = nil
	}
}

func (a *applier) apply(ctx context.Context, want conf.Tree) error {
	if err := a.open(ctx); err != nil {
		return err
	}
	cur, err := a.identify(ctx)
	if err != nil {
		return err
	}
	a.tell(Event{Step: Identified, Config: cur})
	if err := a.running(ctx, &cur); err != nil {
		return err
	}
	a.tell(Event{Step: ReadRunning, Config: cur})
	c, err := change(a.root, cur, want)
	a.res.Change = c
	if err != nil {
		return err
	}
	all := c.All
	switch {
	case !c.NeedsReload():
	case a.o.Reload == RefuseReload:
		return fmt.Errorf("%w (%s); no line was typed", ErrReloadUnstated, strings.Join(ReloadOnly(c.ReloadFirst), ", "))
	case a.o.Reload == ReloadFirst:
		a.tell(Event{Step: TypingReloadFirst})
		first := plan.ReloadFirst(a.root, cur.Tree, want)
		if _, err := a.change(ctx, c.ReloadFirst, first); err != nil {
			return err
		}
		if err := a.save(ctx, first); err != nil {
			return err
		}
		a.res.SavedReloadFirst = true
		if err := a.reboot(ctx, cur.Uptime); err != nil {
			return err
		}
		a.res.Reloaded = true
		if err := a.running(ctx, &cur); err != nil {
			return err
		}
		if all, err = plan.New(a.root, cur.Tree, want); err != nil {
			return fmt.Errorf("no plan after the reload: %w", err)
		}
	}
	got, err := a.change(ctx, all, want)
	if err != nil {
		return err
	}
	a.res.Held = true
	if all.Reload {
		a.res.Pending = ReloadOnly(all)
	}
	a.tell(Event{Step: Held, Pending: a.res.Pending})
	if a.o.Save != WriteMemory {
		return nil
	}
	if err := a.save(ctx, got); err != nil {
		return err
	}
	a.res.Saved = true
	return nil
}

// identify reads "show version": the image the switch runs and how long it
// has run.
func (a *applier) identify(ctx context.Context) (Config, error) {
	text, up, err := a.sess.Version(ctx)
	if err != nil && !errors.Is(err, session.ErrUnknownOutput) && !errors.Is(err, session.ErrRejected) {
		return Config{}, err
	}
	label, img := fastiron.ImageOf(text)
	return Config{Label: label, Image: img, Uptime: up}, nil
}

// running reads the running configuration into cfg.
func (a *applier) running(ctx context.Context, cfg *Config) error {
	text, err := a.sess.RunningConfig(ctx)
	if err != nil {
		return fmt.Errorf("reading the running configuration: %w", err)
	}
	cfg.Tree, cfg.Unparsed = conf.Parse(a.root, text)
	return nil
}

// change types p, reads the switch back and checks that it holds want.
func (a *applier) change(ctx context.Context, p plan.Plan, want conf.Tree) (conf.Tree, error) {
	if len(p.Steps) > 0 {
		if err := a.sess.EnterConfig(ctx); err != nil {
			return nil, err
		}
		results, err := a.sess.Configure(ctx, session.Planned(p))
		// A line the switch refuses leaves the session in config mode.
		if a.sess.Mode() != session.ModePrivileged {
			if xerr := a.sess.ExitConfig(ctx); xerr != nil && err == nil {
				err = xerr
			}
		}
		if err != nil {
			// The lines before the one Configure stopped at were taken; a
			// session that failed after a line returns no result for it.
			typed := len(results)
			var lineErr *session.LineError
			if errors.As(err, &lineErr) {
				typed = lineErr.Index
			}
			a.res.Lines += typed
			return nil, fmt.Errorf("after %d of %d lines: %w", typed, len(p.Steps), err)
		}
	}
	a.res.Lines += len(p.Steps)
	a.tell(Event{Step: Typed, Lines: len(p.Steps)})
	var got Config
	if err := a.running(ctx, &got); err != nil {
		return nil, err
	}
	if diffs := plan.Verify(a.root, want, got.Tree); len(diffs) > 0 {
		return nil, fmt.Errorf("the switch took all %d lines but differs from the configuration wanted at %s", len(p.Steps), diffs)
	}
	return got.Tree, nil
}

// save runs "write memory" and checks that the saved configuration is
// held, the configuration the switch was just read to hold.
func (a *applier) save(ctx context.Context, held conf.Tree) error {
	if err := a.sess.WriteMemory(ctx); err != nil {
		return fmt.Errorf("write memory: %w", err)
	}
	text, err := a.sess.StartupConfig(ctx)
	if err != nil {
		return fmt.Errorf("reading the saved configuration: %w", err)
	}
	saved, _ := conf.Parse(a.root, text)
	if diffs := plan.Verify(a.root, held, saved); len(diffs) > 0 {
		return fmt.Errorf("after write memory the saved configuration differs from the running one at %s", diffs)
	}
	a.tell(Event{Step: Saved})
	return nil
}

// uptimeSlack is how much less than the time passed an uptime may have
// grown on a switch that did not restart: it is told in whole seconds, and
// the two reads take time.
const uptimeSlack = 5 * time.Second

// reboot reloads the switch, which had run for up, and opens a session
// once it is back: one on which it tells an uptime that grew less than the
// time that passed, or none at all.
func (a *applier) reboot(ctx context.Context, up time.Duration) error {
	read := time.Now()
	if err := a.sess.Reload(ctx, false); err != nil {
		return err
	}
	sent := time.Now()
	a.close()
	a.tell(Event{Step: Reloading, Wait: a.o.ReloadWait})
	var last error
	for time.Since(sent) < a.o.ReloadWait {
		select {
		case <-time.After(a.o.Retry):
		case <-ctx.Done():
			return ctx.Err()
		}
		if last = a.open(ctx); last != nil {
			a.close()
			continue
		}
		_, now, err := a.sess.Version(ctx)
		switch {
		case errors.Is(err, session.ErrUnknownOutput), errors.Is(err, session.ErrRejected):
			a.tell(Event{Step: Back, Wait: time.Since(sent), Trusted: true})
			return nil
		case err != nil:
			last = err
		case now < up+time.Since(read)-uptimeSlack:
			a.tell(Event{Step: Back, Wait: time.Since(sent)})
			return nil
		default:
			last = fmt.Errorf("the switch still answers with an uptime of %v: it has not restarted", now)
		}
		a.close()
	}
	return fmt.Errorf("the switch did not come back within %v of the reload: %w", a.o.ReloadWait, last)
}
