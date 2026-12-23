package gateway

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	core "github.com/uubk/gnxi-kit/v2/cli/device"

	"golang.org/x/crypto/ssh"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/cli/gnmi"
	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/device"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/gnoi"
	"github.com/uubk/icx-gnmi/v2/internal/syslog"
	"github.com/uubk/icx-gnmi/v2/state"
)

// Target is one switch, or one configuration file, as the gateway serves
// it under a name: its configuration, what the gateway tells of it
// (/gateway) and saves when a Set asks, and its operational state. A Target has its own sessions on
// the switch, its own cache, pollers and turn for changes, and shares none
// of them: one that cannot be reached, or answers slowly, delays no other.
//
// Its Server serves it alone; a gnmi.Router serves several by their names.
// What else a gateway does for one switch, it does on its Switch.
type Target struct {
	name   string
	log    *slog.Logger
	source source
	server *gnmi.Server
	// sw is nil for a file, oper without state, syslog without a listener.
	sw     *device.Switch
	oper   *operState
	syslog *syslog.Route
	// senders are the addresses its syslog messages come from, with a
	// listener.
	senders []netip.Addr
	// At most one extra CLI session, held only for the probe.
	probing atomic.Bool
	// login and hostKey are those of SwitchOptions.
	login   string
	hostKey ssh.PublicKey
}

// source is what a target serves, kept up to date by Run.
type source interface {
	gnmi.Source
	Run(ctx context.Context)
}

// SwitchOptions say how a switch is served.
type SwitchOptions struct {
	// Dial opens a stream to the CLI of the switch, and Session holds the
	// options of the sessions on it, as reach.Flags.Open returns them. The
	// sessions speak FastIron whatever dialect it names. A Session without
	// a Logger logs to Logger.
	Dial    func(context.Context) (io.ReadWriteCloser, error)
	Session session.Options
	// Reread is how often the configuration is read again; zero for the
	// default of device.Options.
	Reread time.Duration
	// Save runs "write memory" after each Set the switch holds. Without
	// it nothing is saved.
	Save bool
	// ReloadGuard, when set, guards each Set with a reload, as
	// device.Options.Guard says.
	ReloadGuard time.Duration
	// State names the areas of operational state to read, of state.Areas,
	// each with the time between two reads, zero for the area's own. They
	// are read over a session of their own, whose commands may take
	// StateTimeout each, zero for that of Session.
	State        map[string]time.Duration
	StateOptions state.Options
	StateTimeout time.Duration
	// Changed, when set, is told of each Set that had its turn.
	Changed func(core.ChangeReport)
	// Typed, when set, is told of the config lines typed for a call, as
	// device.Options.Typed says.
	Typed func(ctx context.Context, lines []string)
	// Upload copies a file to the switch over a connection of its own, as
	// session.SCP does to the host Dial reaches; without it Install of
	// gNOI OS is refused.
	Upload func(context.Context, session.Upload) error
	// Operated, when set, is told of each save a Set asked for.
	Operated func(core.Operation)
	// Login is the account the gateway logs in to the switch with, and
	// HostKey the host key it checks the switch against, nil where none is
	// given as one.
	Login   string
	HostKey ssh.PublicKey
	// Logger takes the log of the target, with its name added; nil for
	// none.
	Logger           *slog.Logger
	preparePasswords func(context.Context, conf.Tree, conf.Tree) (context.Context, func() error, func(), error)
}

// NewSwitch returns the target name for the switch o describes. Nothing
// reaches the switch before Run.
func NewSwitch(name string, o SwitchOptions) (*Target, error) {
	switch {
	case name == "":
		return nil, errors.New("a target needs a name")
	case o.Dial == nil:
		return nil, fmt.Errorf("target %q: no way to dial the switch", name)
	}
	t := &Target{name: name, log: targetLog(o.Logger, name), login: o.Login, hostKey: o.HostKey}
	o.Session.Dialect = fastiron.Dialect()
	if o.Session.Logger == nil {
		o.Session.Logger = t.log
	}
	// The ICX6430 rejects overlapping SSH handshakes. Share the turn
	// across configuration, state and probes, but only for the dial.
	dial := o.Dial
	handshake := make(chan struct{}, 1)
	o.Dial = func(ctx context.Context) (io.ReadWriteCloser, error) {
		select {
		case handshake <- struct{}{}:
			defer func() { <-handshake }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return dial(ctx)
	}
	root := fastiron.Grammar()
	t.sw = device.New(root, device.Options{
		Dial:             o.Dial,
		Session:          o.Session,
		Interval:         o.Reread,
		Save:             o.Save,
		Guard:            o.ReloadGuard,
		Image:            fastiron.ImageOf,
		Logger:           t.log,
		Changed:          o.Changed,
		Typed:            o.Typed,
		Upload:           o.Upload,
		Restarted:        t.restarted,
		PreparePasswords: o.preparePasswords,
	})
	t.source = t.sw
	save := gnmi.Action{Path: core.SavePath(), Run: func(ctx context.Context) error {
		started := time.Now()
		err := t.sw.Save(ctx)
		if o.Operated != nil {
			o.Operated(core.Operation{Target: name, Kind: core.KindSave, Outcome: core.OutcomeOf(err), Took: time.Since(started)})
		}
		return err
	}}
	models := []gnmi.Model{{Root: core.StateGrammar(), Module: device.StateModule(), Source: t.sw.State(), Actions: []gnmi.Action{save}}}
	if len(o.State) > 0 {
		var areas stateAreas
		for name, every := range o.State {
			areas = append(areas, stateArea{name: name, interval: every})
		}
		slices.SortFunc(areas, func(a, b stateArea) int { return strings.Compare(a.name, b.name) })
		if err := areas.check(); err != nil {
			return nil, fmt.Errorf("target %q: %w", name, err)
		}
		sopts := o.Session
		if o.StateTimeout > 0 {
			sopts.Timeout = o.StateTimeout
		}
		t.oper = newOperState(areas, o.StateOptions, o.Dial, sopts, t.log)
		models = append(models, t.oper.models...)
	}
	t.server = gnmi.NewServer(gnmi.Model{Root: root, Module: fastiron.YANGModule(), Source: t.sw}, t.log, models...)
	return t, nil
}

// NewFile returns the target name for the file at path, which holds a
// configuration as a switch prints it and is read again when it changes,
// checked every poll. It is read-only and has no state.
func NewFile(name, path string, poll time.Duration, log *slog.Logger) (*Target, error) {
	switch {
	case name == "":
		return nil, errors.New("a target needs a name")
	case poll <= 0:
		return nil, fmt.Errorf("target %q: the time between two checks of the file must be positive", name)
	}
	t := &Target{name: name, log: targetLog(log, name)}
	root := fastiron.Grammar()
	t.source = gnmi.NewFileSource(root, path, poll, t.log)
	t.server = gnmi.NewServer(gnmi.Model{Root: root, Module: fastiron.YANGModule(), Source: t.source}, t.log)
	return t, nil
}

// targetLog is log with the name of a target on every line.
func targetLog(log *slog.Logger, name string) *slog.Logger {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return log.With(labelTarget, name)
}

// Name is the name the target is served under.
func (t *Target) Name() string { return t.name }

// Server is the gNMI service of the target.
func (t *Target) Server() *gnmi.Server { return t.server }

// Switch is the switch of the target, nil for a file.
func (t *Target) Switch() *device.Switch { return t.sw }

// Operations is the target as the gNOI services work on it, nil for a
// file.
func (t *Target) Operations() *gnoi.Target {
	if t.sw == nil {
		return nil
	}
	o := &gnoi.Target{Switch: t.sw, Refresh: t.refresh, Login: t.login, HostKey: t.hostKey, Log: t.log}
	if t.oper != nil {
		o.Probe = func(ctx context.Context, command string, timeout time.Duration) (string, error) {
			if !t.ready() {
				return "", errors.New("the configuration of the switch is not read yet")
			}
			if !t.probing.CompareAndSwap(false, true) {
				return "", status.Errorf(codes.ResourceExhausted, "another ping or traceroute runs on %s; one runs at a time", t.name)
			}
			defer t.probing.Store(false)
			// A switch retired meanwhile sees probing set, or this sees it
			// retired.
			if t.sw.Retired() {
				return "", gone(t.name).Err()
			}
			return t.oper.conn.Probe(ctx, command, timeout)
		}
	}
	return o
}

// restarted has the state read again over a new session: what is served
// is from before the restart.
func (t *Target) restarted() {
	if t.oper != nil {
		t.oper.conn.Reopen()
	}
	t.refresh()
}

// refresh has the state read again now: the switch holds other software.
func (t *Target) refresh() {
	if t.oper == nil {
		return
	}
	for _, p := range t.oper.pollers {
		p.Poke()
	}
}

// Run keeps the target current until ctx is done: it reads the
// configuration, and reads it again, and polls the state.
func (t *Target) Run(ctx context.Context) {
	var wg sync.WaitGroup
	wg.Go(func() { t.source.Run(ctx) })
	if t.oper != nil {
		// Give the configuration the first login.
		wg.Go(func() {
			if loaded(ctx, t.source) {
				t.oper.run(ctx)
			}
		})
	}
	wg.Wait()
}

// loaded waits until src holds a configuration, and is false when ctx ends
// before that.
func loaded(ctx context.Context, src gnmi.Source) bool {
	for {
		snap, changed := src.Current()
		if snap != nil {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-changed:
		}
	}
}

// ready tells whether the target has a configuration to serve.
func (t *Target) ready() bool {
	snap, _ := t.source.Current()
	return snap != nil
}
