// Package conformance is the icx-conformance command: it runs checks
// against a lab switch to find out which of the assumptions the grammar,
// the planner and the fake switch make about FastIron hold, records every
// byte exchanged, and writes a report.
//
// A run reads the starting configuration (running and saved), derives what
// the management session depends on and excludes it (over the serial
// console, only what decides how the console logs in), then runs the checks
// one unit at a time. After each unit it plans the switch back to the
// starting configuration and checks that it is there; it stops when it
// cannot get back. It never saves the configuration. A reload, renewed
// before each unit, reboots a switch the run loses into its saved
// configuration.
package conformance

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/gnxi-kit/v2/cli/transcript"
	"github.com/uubk/icx-gnmi/v2/fastiron"
)

const tool = "icx-conformance"

// EXEC commands the run types besides those of the session.
const (
	showVersion = "show version"
	showPorts   = "show interfaces brief"
	showStartup = "show configuration"
)

// Main runs the command until it ends or SIGINT or SIGTERM stops it; the
// switch is taken back to its starting configuration either way.
func Main(args []string, stdout, stderr io.Writer) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	o, err := parseFlags(args, stderr)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	if err != nil {
		return err
	}
	if o.compare != "" {
		return compareSim(o.compare, stdout)
	}
	if len(o.merge) > 0 {
		return merge(o.merge, o.out, stdout)
	}
	dial, sopts, err := o.reach.Open(ctx, fastiron.Dialect())
	if err != nil {
		return err
	}
	sopts.Logger = slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	_, err = run(ctx, o, dial, sopts, stdout)
	return err
}

// run runs the checks against the switch dial reaches.
func run(ctx context.Context, o options, dial func(context.Context) (io.ReadWriteCloser, error), sopts session.Options, out io.Writer) (*Report, error) {
	rep := &Report{Tool: tool, Started: time.Now().UTC(), Settings: o.set}
	if o.resume {
		old, err := loadReport(o.out)
		if err != nil {
			return nil, fmt.Errorf("-resume: %w", err)
		}
		sel := old.Settings.Select
		if !emptySelection(o.set.Select) {
			sel = o.set.Select
		}
		rep = old
		rep.Settings.Select = sel
	}
	set := rep.Settings
	if set.Serial != "" {
		fmt.Fprintf(out, "%s: target %s (the serial console of the switch)\n", tool, set.Switch)
	} else {
		fmt.Fprintf(out, "%s: target %s (switch addresses %s, session from %s)\n", tool, set.Switch, strings.Join(set.Addresses, ","), strings.Join(set.Peers, ","))
	}
	what := "reads the switch and lists what a run would do; changes nothing"
	if !o.dryRun {
		what = "configures and removes test configuration on it, checks it is back at its starting configuration after each check, never saves the configuration"
		if set.Guard > 0 {
			what += fmt.Sprintf(", and keeps a reload %v ahead (renewed before each check, cancelled at the end) so that a lost session ends in a reboot into the saved configuration", set.Guard)
		}
	}
	fmt.Fprintf(out, "%s: it %s; results and transcripts go to %s\n", tool, what, o.out)
	if err := os.MkdirAll(o.out, 0o700); err != nil {
		return nil, err
	}
	dir, err := transcript.OpenDir(filepath.Join(o.out, transcriptsDir))
	if err != nil {
		return nil, err
	}
	root := o.root
	if root == nil {
		root = fastiron.Grammar()
	}
	r := &runner{root: root, dial: dial, sopts: sopts, dir: dir, set: set, pause: o.pause, unitDone: o.unitDone, scratch: o.scratch,
		planOnly: o.planOnly, skip: o.skip}
	defer r.drop()
	readAt, startup, err := r.start(ctx, o, rep)
	if err != nil {
		return notStarted(rep, o.out, err)
	}
	rep.put(r.readOnly(readAt, startup)...)

	units := r.units(rep)
	if o.preview {
		if units, err = r.previewUnits(ctx, units, rep, out); err != nil {
			return notStarted(rep, o.out, fmt.Errorf("preview: %w", err))
		}
	}
	fmt.Fprintf(out, "%s: %d units to run with %d checks, %d excluded objects\n", tool, len(units), countChecks(units), len(r.excl))
	if o.dryRun {
		// What would not run is known before the run: it is reported.
		var image, other []*unit
		for _, u := range units {
			switch {
			case strings.HasPrefix(u.reason, notOnImage):
				image = append(image, u)
				rep.put(u.notRun(u.reason)...)
			case u.reason != "":
				other = append(other, u)
				rep.put(u.notRun(u.reason)...)
			default:
				fmt.Fprintf(out, "  %s\n", u.id)
			}
		}
		fmt.Fprintf(out, "%s: of these, %d units with %d checks are not on this image and %d units with %d checks excluded or read-only; %d units with %d checks would run\n",
			tool, len(image), countChecks(image), len(other), countChecks(other),
			len(units)-len(image)-len(other), countChecks(units)-countChecks(image)-countChecks(other))
		rep.Outcome = "dry run: nothing changed"
		rep.Finished = time.Now().UTC()
		return rep, rep.save(o.out)
	}
	if set.Guard > 0 && !r.restoredText(startup) {
		return notStarted(rep, o.out, errors.New("the running configuration differs from the saved one, so the guard reload would lose it: save it by hand, or run with -reload-guard 0"))
	}
	err = r.loop(ctx, units, rep, o, out)
	r.finish(rep, err)
	if errors.As(err, new(errStopBefore)) {
		err = nil
	}
	if serr := rep.save(o.out); err == nil {
		err = serr
	}
	rep.summaryText(out)
	return rep, err
}

// notStarted ends a run that changed nothing.
func notStarted(rep *Report, dir string, err error) (*Report, error) {
	rep.Outcome = "not started: " + err.Error()
	rep.Finished = time.Now().UTC()
	_ = rep.save(dir)
	return rep, err
}

func emptySelection(s selection) bool {
	return len(s.Patterns)+len(s.Paths)+len(s.Evidence)+len(s.Kinds) == 0 && !s.NewOnly && !s.Risky
}

func countChecks(units []*unit) int {
	n := 0
	for _, u := range units {
		n += len(u.checks)
	}
	return n
}

// start reads the switch: what it is, its starting configuration and the
// saved one; derives the exclusions and checks the test ports. It returns
// where in the transcripts each read check's data stands.
func (r *runner) start(ctx context.Context, o options, rep *Report) (map[string]string, string, error) {
	if _, err := r.session(ctx); err != nil {
		return nil, "", err
	}
	r.loginAt = filepath.Base(r.rec.Path()) + ":1"
	login, err := transcript.Read(r.rec.Path())
	if err != nil {
		return nil, "", err
	}
	r.login = login
	at := map[string]string{"target": r.note("show version"), "login": r.loginAt}
	version, verr := r.exec(ctx, showVersion)
	ports, perr := r.exec(ctx, showPorts)
	at["parse"] = r.note("the starting configuration")
	base, err := r.read(ctx)
	if err != nil {
		return nil, "", err
	}
	for _, k := range []string{"render", "order", "evidence", "framing-running"} {
		at[k] = base.at
	}
	at["framing-startup"] = r.note("the saved configuration")
	at["saved"] = at["framing-startup"]
	startup, serr := r.startup(ctx)
	if serr != nil {
		return nil, "", fmt.Errorf("%s: %w", showStartup, serr)
	}
	r.base = base
	if o.resume {
		if err := r.resumeBase(ctx, o); err != nil {
			return nil, "", err
		}
	} else {
		for file, text := range map[string]string{runningFile: base.text, startupFile: startup, versionFile: version, portsFile: ports} {
			if err := os.WriteFile(filepath.Join(o.out, file), []byte(text), 0o600); err != nil {
				return nil, "", err
			}
		}
	}
	r.target = target{Address: r.set.Switch}
	if verr == nil {
		r.version = version
		r.target.learnVersion(version)
	} else {
		rep.Notes = append(rep.Notes, fmt.Sprintf("%s: %v", showVersion, verr))
	}
	if perr == nil {
		r.target.learnPorts(ports)
	} else {
		rep.Notes = append(rep.Notes, fmt.Sprintf("%s: %v; the link of a port is unknown, so no test port is taken", showPorts, perr))
	}
	rep.Target = r.target
	m := mgmt{console: r.console()}
	for _, a := range r.set.Addresses {
		m.switches = append(m.switches, netip.MustParseAddr(a))
	}
	for _, a := range r.set.Peers {
		m.peers = append(m.peers, netip.MustParseAddr(a))
	}
	var notes []string
	r.excl, notes = exclusions(r.root, r.base.tree, m, r.set.Allow)
	r.excl = append(r.excl, chosen(r.set.Exclude)...)
	rep.Notes = append(rep.Notes, notes...)
	if err := r.checkPorts(); err != nil {
		return nil, "", err
	}
	px, notes := portExclusions(r.root, r.base.tree, r.set.TestPorts, r.set.Allow)
	r.excl = append(r.excl, px...)
	rep.Excluded, rep.Notes = r.excl, append(rep.Notes, notes...)
	if r.b, err = newBuilder(r.root, r.base.tree, r.set.TestPorts, append(m.switches, m.peers...), r.target.image()); err != nil {
		return nil, "", err
	}
	return at, startup, nil
}

// resumeBase makes the starting configuration of a resumed run that of the
// run it resumes; with -resume-restore it takes the switch back there.
func (r *runner) resumeBase(ctx context.Context, o options) error {
	data, err := os.ReadFile(filepath.Join(o.out, runningFile))
	if err != nil {
		return fmt.Errorf("-resume: %w", err)
	}
	now := r.base
	r.base = r.parse(string(data), "")
	if r.restored(now) {
		r.base = now
		return nil
	}
	if !o.restore {
		return fmt.Errorf("-resume: the switch no longer holds the starting configuration of the run: %s; -resume-restore takes it back there",
			strings.Join(r.residue(now), "; "))
	}
	return r.restore(ctx, "resuming")
}

// restoredText reports whether text, the saved configuration, is the
// starting configuration.
func (r *runner) restoredText(text string) bool {
	return slices.Equal(significant(text, nil), significant(r.base.text, nil))
}

// units are the units the run makes, in order, with the reasons why some
// are not run.
func (r *runner) units(rep *Report) []*unit {
	var out []*unit
	var last *unit
	for _, u := range catalogue(r.root) {
		if !r.set.Select.selects(u) {
			continue
		}
		r.prepare(u)
		if why := r.skip[u.id]; why != "" && u.reason == "" {
			u.reason = why
		}
		if u.id == knownID("unsolicited-output") {
			last = u
			continue
		}
		out = append(out, u)
	}
	// The risky units run last, after the unsolicited-output check has
	// read the transcripts of the others.
	var risky []*unit
	out = slices.DeleteFunc(out, func(u *unit) bool {
		why := r.risky(u)
		if why == "" {
			return false
		}
		if u.reason == "" && !r.set.Select.Risky {
			u.reason = why + ": -risky runs it, last"
		}
		risky = append(risky, u)
		return true
	})
	if last != nil {
		out = append(out, last)
	}
	out = append(out, risky...)
	return slices.DeleteFunc(out, func(u *unit) bool {
		return !slices.ContainsFunc(u.checks, func(id string) bool { return !rep.has(id) })
	})
}

// errStopBefore ends a run at a unit -stop-before names.
type errStopBefore struct{ unit string }

func (e errStopBefore) Error() string { return "stopped before " + e.unit + " (-stop-before)" }

// prepare finds why a unit is not run, before it runs.
func (r *runner) prepare(u *unit) {
	if u.reason != "" {
		return
	}
	switch {
	case u.console && !r.console():
		u.reason = "needs the serial console of the switch (-serial)"
	case u.id == knownID("reload-after") && r.set.Guard == 0:
		u.reason = "needs the reload guard (-reload-guard): the reload it schedules is the guard's"
	case u.kind != kindNode:
	case slices.ContainsFunc(u.chain, func(n *conf.Node) bool { return n.ReadOnly }):
		u.reason = "read-only: the switch states it and no command sets it"
	case r.target.cannot(u.node()) != "":
		u.reason = r.target.cannot(u.node())
	default:
		for _, x := range r.excl {
			if !slices.ContainsFunc(x.elems, func(e conf.PathElem) bool { return e.Keys != nil }) && under(u.path, conf.FormatPath(x.elems)) {
				u.reason = fmt.Sprintf("%s is excluded: %s", x.Path, x.Reason)
				break
			}
		}
	}
}

// loop runs the units; after each it takes the switch back to the starting
// configuration and saves the report.
func (r *runner) loop(ctx context.Context, units []*unit, rep *Report, o options, out io.Writer) error {
	dir := o.out
	safe := context.WithoutCancel(ctx)
	if err := r.arm(safe); err != nil {
		return fmt.Errorf("%w: %v; -reload-guard 0 runs without the guard", errStop, err)
	}
	var prior earlier
	if len(o.skipHeld) > 0 {
		var err error
		if prior, err = loadEarlier(o.skipHeld); err != nil {
			return fmt.Errorf("-skip-held: %w", err)
		}
	}
	// A unit whose ancestor's line the switch refuses is not run.
	refused := map[string]string{}
	for i, u := range units {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if slices.ContainsFunc(o.stopBefore, func(p string) bool { return globMatch(p, u.id) }) {
			return errStopBefore{u.id}
		}
		var results []Result
		hash := r.unitHash(u)
		switch {
		case u.reason != "":
			results = u.notRun(u.reason)
		case blocked(u, refused) != "":
			results = u.notRun(blocked(u, refused))
		case prior.skip(u, hash) != nil:
			results = prior.skip(u, hash)
		default:
			if err := r.arm(safe); err != nil {
				return fmt.Errorf("%w: %v", errStop, err)
			}
			results = u.run(ctx, r, u)
			err := r.restore(safe, u.id)
			r.takeRemovals(results)
			if err != nil {
				rep.put(results...)
				return unitStop{unit: u.id, err: err}
			}
			if u.kind == kindNode {
				if acc := find(results, nodeCheckID(u.path, aspectAccept)); acc.Status == Differs && u.node().Block() {
					refused[u.path] = fmt.Sprintf("the switch refuses the line of %s (%s)", u.path, acc.At)
				}
			}
		}
		for i := range results {
			results[i].Hash = hash
		}
		rep.put(results...)
		if !r.scratch {
			if err := rep.save(dir); err != nil {
				return err
			}
		}
		if r.unitDone != nil {
			r.unitDone(u.id)
		}
		fmt.Fprintf(out, "[%d/%d] %s: %s\n", i+1, len(units), u.id, tally(results))
	}
	return nil
}

func blocked(u *unit, refused map[string]string) string {
	if u.kind != kindNode {
		return ""
	}
	for p, reason := range refused {
		if u.path != p && under(u.path, p) {
			return reason
		}
	}
	return ""
}

func find(results []Result, id string) Result {
	for _, res := range results {
		if res.ID == id {
			return res
		}
	}
	return Result{}
}

func tally(results []Result) string {
	n := map[Status]int{}
	for _, res := range results {
		n[res.Status]++
	}
	var parts []string
	for _, s := range []Status{Held, Differs, NotRun} {
		if n[s] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n[s], s))
		}
	}
	return strings.Join(parts, ", ")
}

// finish takes the switch back to the starting configuration, cancels the
// guard if it is there, and says in the report how the run ended.
func (r *runner) finish(rep *Report, err error) {
	safe, cancel := context.WithTimeout(context.Background(), 10*r.sopts.Timeout+time.Minute)
	defer cancel()
	var stopped errStopBefore
	switch {
	case err == nil:
		rep.Outcome = "complete"
	case errors.As(err, &stopped):
		rep.Outcome = fmt.Sprintf("complete up to %s (-stop-before)", stopped.unit)
	case errors.Is(err, context.Canceled):
		rep.Outcome = "interrupted"
	default:
		rep.Outcome = "stopped: " + err.Error()
	}
	rerr := r.restore(safe, "the run")
	if rerr == nil && r.b != nil {
		rep.put(r.residueCheck(safe))
	}
	if rerr == nil {
		// The guard is cancelled from a new login, so that a run that left
		// the switch taking none (a change of the users) keeps it.
		r.drop()
		if derr := r.disarm(safe); derr != nil {
			rep.Guard = fmt.Sprintf("could not be cancelled (%v): the switch reboots into its saved configuration by %s", derr, r.guardUntil.Format(time.RFC3339))
		} else if r.set.Guard > 0 {
			rep.Guard = "cancelled"
		}
	} else {
		if cur, err := r.read(safe); err == nil {
			rep.Residue = r.residue(cur)
		} else {
			rep.Residue = []string{err.Error()}
		}
		if !r.guardUntil.IsZero() {
			rep.Guard = "left scheduled: the switch reboots into its saved configuration by " + r.guardUntil.Format(time.RFC3339)
		}
	}
	rep.Notes = append(rep.Notes, r.notes...)
	rep.SideEffects = append(rep.SideEffects, r.effects...)
	rep.Finished = time.Now().UTC()
}
