// Command serve is an example of a gateway built from the public packages
// of this module: it serves one switch, reached over SSH, as the gNMI
// target of its name, with TLS and no client authentication, so it
// listens on a loopback address. It imports no internal package.
package main

import (
	"context"
	"crypto/tls"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"sync"

	kit "github.com/uubk/gnxi-kit/v2/cli/gateway"

	gpb "github.com/openconfig/gnmi/proto/gnmi"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"

	"github.com/uubk/gnxi-kit/v2/access"
	"github.com/uubk/gnxi-kit/v2/cli/gnmi"
	"github.com/uubk/gnxi-kit/v2/cli/reach"
	"github.com/uubk/gnxi-kit/v2/store"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/gateway"
)

func main() {
	var to reach.Flags
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	to.Register(fs, "the switch at this host[:port], over SSH")
	to.RegisterSecrets(fs)
	name := fs.String("name", "switch", "the name of the target")
	tlsDir := fs.String(access.FlagTLS, "", "the TLS directory (required; an empty directory generates a self-signed certificate)")
	_ = fs.Parse(os.Args[1:])
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if err := run(&to, set, *name, *tlsDir); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(to *reach.Flags, set map[string]bool, name, tlsDir string) error {
	if err := to.Check(set); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	const listen = "127.0.0.1:9339"
	config, err := serverTLS(ctx, tlsDir, listen)
	if err != nil {
		return err
	}
	dial, session, err := to.Open(ctx, fastiron.Dialect())
	if err != nil {
		return err
	}
	// Without Save, no Set is saved on the switch.
	target, err := kit.NewSwitch(gateway.Kind(), name, kit.SwitchOptions{Dial: dial, Session: session})
	if err != nil {
		return err
	}
	lis, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	return serve(ctx, lis, config, target)
}

func serverTLS(ctx context.Context, dir, listen string) (*tls.Config, error) {
	if dir == "" {
		return nil, fmt.Errorf("TLS needs -%s", access.FlagTLS)
	}
	loc, err := store.OpenTLS(dir)
	if err != nil {
		return nil, fmt.Errorf("opening TLS: %w", err)
	}
	loaded, err := access.LoadTLS(ctx, loc, access.TLSOptions{Listen: listen, Log: slog.Default()})
	return loaded.Config, err
}

// serve serves targets on lis, each under its name, until ctx is done.
func serve(ctx context.Context, lis net.Listener, config *tls.Config, targets ...*kit.Target) error {
	router := gnmi.NewRouter(nil)
	for _, t := range targets {
		if err := router.Add(t.Name(), t.Server()); err != nil {
			return err
		}
	}
	srv := grpc.NewServer(grpc.Creds(credentials.NewTLS(config)))
	gpb.RegisterGNMIServer(srv, router)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	for _, t := range targets {
		wg.Go(func() { t.Run(ctx) })
	}
	stop := context.AfterFunc(ctx, srv.Stop)
	defer stop()
	err := srv.Serve(lis)
	cancel()
	wg.Wait()
	if ctx.Err() != nil {
		return nil
	}
	return err
}
