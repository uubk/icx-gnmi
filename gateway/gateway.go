// Package gateway is the icx-gnmi command, a gNMI server over switches
// reached over SSH and over configuration files, with the gNOI services
// System and OS for the switches, and what it is made of: a
// Target serves one switch or one file, and a gnmi.Router serves several by
// their names. Main is the command; a program that serves switches its own
// way builds Targets and registers their Servers, or a Router of them, on
// its gRPC server.
package gateway

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	gpb "github.com/openconfig/gnmi/proto/gnmi"
	apb "github.com/openconfig/gnsi/acctz"
	azpb "github.com/openconfig/gnsi/authz"
	cpb "github.com/openconfig/gnsi/certz"
	crpb "github.com/openconfig/gnsi/credentialz"
	"golang.org/x/crypto/ssh"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/status"

	"github.com/uubk/gnxi-kit/auth"
	kitgnsi "github.com/uubk/gnxi-kit/gnsi"
	"github.com/uubk/gnxi-kit/metrics"
	"github.com/uubk/gnxi-kit/rpcguard"
	"github.com/uubk/icx-gnmi/conf"
	"github.com/uubk/icx-gnmi/fastiron"
	"github.com/uubk/icx-gnmi/gnmi"
	"github.com/uubk/icx-gnmi/gnoi"
	"github.com/uubk/icx-gnmi/gnsi"
	"github.com/uubk/icx-gnmi/internal/syslog"
	"github.com/uubk/icx-gnmi/state"
)

// shutdownGrace is how long open calls may run on after a stop signal.
// STREAM subscriptions never end on their own and are cut after it.
const shutdownGrace = 2 * time.Second

// Main runs the command until SIGINT or SIGTERM. Logs go to stderr.
func Main(args []string, stderr io.Writer) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	opts, err := parseFlags(ctx, args, stderr)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	if err != nil {
		return err
	}
	return run(ctx, opts, slog.New(slog.NewTextHandler(stderr, nil)))
}

func run(ctx context.Context, o options, log *slog.Logger) error {
	lc := &net.ListenConfig{}
	lis, err := lc.Listen(ctx, "tcp", o.places.Listen)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	l := listeners{gnmi: lis}
	if o.syslogListen != "" {
		if l.syslog, err = lc.ListenPacket(ctx, "udp", o.syslogListen); err != nil {
			l.close()
			return fmt.Errorf("listen for syslog messages: %w", err)
		}
	}
	if o.metricsListen != "" {
		if l.metrics, err = lc.Listen(ctx, "tcp", o.metricsListen); err != nil {
			l.close()
			return fmt.Errorf("listen for metrics: %w", err)
		}
	}
	return serve(ctx, l, o, log)
}

// listeners are where the gateway listens: for gNMI, and where not nil for
// the syslog messages of the switches and for scrapes of the metrics.
type listeners struct {
	gnmi    net.Listener
	syslog  net.PacketConn
	metrics net.Listener
}

func (l listeners) close() {
	l.gnmi.Close()
	if l.syslog != nil {
		l.syslog.Close()
	}
	if l.metrics != nil {
		l.metrics.Close()
	}
}

// localGNSI leaves Acctz and Authz to the implementations that account for
// CLI commands and narrow the roles; the kit server supplies the rest.
type localGNSI struct{ grpc.ServiceRegistrar }

func (r localGNSI) RegisterService(desc *grpc.ServiceDesc, impl any) {
	switch desc.ServiceName {
	case apb.Acctz_ServiceDesc.ServiceName, apb.AcctzStream_ServiceDesc.ServiceName, azpb.Authz_ServiceDesc.ServiceName:
		return
	}
	r.ServiceRegistrar.RegisterService(desc, impl)
}

// serve serves on l until ctx is done, and closes its listeners.
func serve(ctx context.Context, l listeners, o options, log *slog.Logger) (err error) {
	started := false
	defer func() {
		if !started {
			l.close()
		}
	}()
	m := newInstruments()
	config := []gnmi.Model{{Root: fastiron.Grammar(), Module: fastiron.YANGModule()}}
	acct := kitgnsi.NewAccounting(func(prefix, path *gpb.Path) { gnmi.MaskKeys(config, prefix, path) }, nil)
	// The resolver runs only once the server takes calls, after f is loaded.
	var f *fleet
	deviceCredentials, rotating := gnsi.Credentials(func(ctx context.Context, name string) (string, *gnoi.Target, error) {
		return f.operations(ctx, name)
	})
	const unauthenticated = "unauthenticated"
	acc, err := newAccess(ctx, o, deviceCredentials, func(ctx context.Context, r auth.Call) {
		reason := "permission_denied"
		if status.Code(r.Err) == codes.Unauthenticated {
			reason = unauthenticated
		}
		m.calls.AuthFailures.Inc(m.calls.Served(r.Target), r.Identity.Method, reason)
		acct.Refused(ctx, r)
	}, log)
	if err != nil {
		return err
	}
	var listener *syslog.Listener
	if l.syslog != nil {
		listener = syslog.New(l.syslog, log)
		m.listens(listener)
	}
	router := gnmi.NewRouter(acc.gate)
	f = newFleet(o, m, listener, acct, router, log)
	f.rotating = rotating
	if err := f.load(ctx); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// The metrics count a call the gate refuses too.
	rec := rpcguard.Recovery{Log: log}
	unary := []grpc.UnaryServerInterceptor{m.calls.Unary, acc.gate.Unary(), acct.Unary()}
	stream := []grpc.StreamServerInterceptor{m.calls.Stream, acc.gate.Stream(), acct.Stream()}
	// Stop waits for the handlers it cancels: a rotation of client keys
	// copies the keys before back as it ends.
	creds := acc.creds
	if !o.places.Insecure {
		creds = refusing{TransportCredentials: creds, refused: func(addr net.Addr, method string, err error) {
			m.calls.AuthFailures.Inc(metrics.GatewayLabel, method, unauthenticated)
			log.Info("TLS handshake refused for the client certificate", "from", addr.String(), "method", method, "error", err)
		}}
	}
	srv := grpc.NewServer(grpc.Creds(creds), grpc.WaitForHandlers(true),
		grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{MinTime: 30 * time.Second}),
		grpc.ChainUnaryInterceptor(append(unary, rec.Unary)...),
		grpc.ChainStreamInterceptor(append(stream, rec.Stream)...))
	gpb.RegisterGNMIServer(srv, router)
	gnoi.Register(srv, f.operations, m.operated)
	acct.Register(srv)
	azpb.RegisterAuthzServer(srv, acc.authz)
	if acc.certz != nil {
		cpb.RegisterCertzServer(srv, acc.certz)
		crpb.RegisterCredentialzServer(srv, deviceCredentials)
	} else {
		acc.gnsi.Register(localGNSI{ServiceRegistrar: srv})
	}

	var wg sync.WaitGroup
	started = true
	if acc.store != nil {
		wg.Go(func() { acc.store.Watch(ctx, credentialsPoll) })
	}
	said := []any{"address", l.gnmi.Addr().String(), "targets", f.count()}
	if l.metrics != nil {
		wg.Go(func() { _ = metrics.Serve(ctx, l.metrics, metrics.Handler(m.reg, m.status), log) })
		said = append(said, "metrics", l.metrics.Addr().String())
	}
	if listener != nil {
		wg.Go(func() { listener.Run(ctx) })
		said = append(said, "syslog", l.syslog.LocalAddr().String())
	}
	served := make(chan error, 1)
	acc.warn(o, log)
	log.Info("serving gNMI", said...)
	// The targets run before a call comes, a Set of the gateway included.
	f.start(ctx)
	go func() { served <- srv.Serve(l.gnmi) }()

	select {
	case err = <-served:
	case <-ctx.Done():
		log.Info("stopping")
		stop(srv)
		err = <-served
	}
	// A change to a switch in progress runs to its end first.
	cancel()
	f.stop()
	wg.Wait()
	if err != nil {
		return fmt.Errorf("serve: %w", err)
	}
	return nil
}

// built is a target newTarget made, what describes it, or why it failed.
type built struct {
	t    *Target
	what []any
	err  error
}

// newTargets makes a target of each of opts, side by side: each may wait
// up to resolveTimeout for the name of its switch.
func (f *fleet) newTargets(ctx context.Context, opts []options) []built {
	out := make([]built, len(opts))
	var wg sync.WaitGroup
	for i, o := range opts {
		wg.Go(func() {
			out[i].t, out[i].what, out[i].err = f.newTarget(ctx, o)
		})
	}
	wg.Wait()
	return out
}

// newTarget returns the target o describes, and what the log says of it.
// m is told of its Sets, acct of the lines typed on it, and where routed
// its senders are those of its syslog messages, which
// the fleet routes to it.
func (f *fleet) newTarget(ctx context.Context, o options) (*Target, []any, error) {
	name := o.name
	if o.config != "" {
		t, err := NewFile(name, o.config, o.poll, f.log)
		return t, []any{"config", o.config}, err
	}
	d, err := newDialer(ctx, o)
	if err != nil {
		return nil, nil, err
	}
	areas := map[string]time.Duration{}
	for _, a := range o.state {
		areas[a.name] = a.interval
		if a.interval == 0 {
			areas[a.name] = o.statePoll
		}
	}
	var hostKey ssh.PublicKey
	if o.reach.Target.HostKey != "" {
		if hostKey, _, _, _, err = ssh.ParseAuthorizedKey([]byte(o.reach.Target.HostKey)); err != nil {
			return nil, nil, fmt.Errorf("host key: %w", err)
		}
	}
	typed := func(ctx context.Context, lines []string) { f.acct.Command(ctx, name, lines) }
	t, err := NewSwitch(name, SwitchOptions{
		Dial:         d.dial,
		Session:      d.opts,
		Reread:       o.reread,
		Save:         o.save,
		ReloadGuard:  o.guard,
		State:        areas,
		StateOptions: state.Options{DetailEvery: o.stateDetail, MaxMACs: o.stateMaxMACs, MaxRoutes: o.stateMaxRoutes},
		StateTimeout: o.stateTimeout,
		Changed:      f.m.changed(name),
		Typed:        typed,
		Upload:       d.upload,
		Operated:     f.m.operated,
		Login:        o.reach.Target.User,
		HostKey:      hostKey,
		Logger:       f.log,
		preparePasswords: func(ctx context.Context, before, desired conf.Tree) (context.Context, func() error, func(), error) {
			return f.preparePasswords(ctx, o, d, before, desired)
		},
	})
	if err != nil {
		return nil, nil, err
	}
	what := []any{"switch", o.reach.Target.Addr, "save", o.save, "reload-guard", o.guard, "state", o.state.String()}
	if f.listener != nil {
		if t.senders, err = senders(ctx, o, net.DefaultResolver, resolveTimeout); err != nil {
			return nil, nil, err
		}
		what = append(what, "syslog-senders", t.senders)
	}
	return t, what, nil
}

// stop lets open calls finish for shutdownGrace, then closes the rest. A
// Set cut off this way still runs to its end on the switch.
func stop(srv *grpc.Server) {
	done := make(chan struct{})
	go func() {
		srv.GracefulStop()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(shutdownGrace):
		srv.Stop()
		<-done
	}
}
