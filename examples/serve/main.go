// Command serve is an example of a gateway built from the public packages
// of this module: it serves one switch, reached over SSH, as the gNMI
// target of its name, without TLS or authentication, which is why it
// listens on a loopback address. It imports no internal package.
package main

import (
	"context"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"sync"

	gpb "github.com/openconfig/gnmi/proto/gnmi"
	"google.golang.org/grpc"

	"github.com/uubk/icx-gnmi/gateway"
	"github.com/uubk/icx-gnmi/gnmi"
	"github.com/uubk/icx-gnmi/reach"
)

func main() {
	var to reach.Flags
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	to.Register(fs, "the switch at this host[:port], over SSH")
	to.RegisterSecrets(fs)
	name := fs.String("name", "switch", "the name of the target")
	_ = fs.Parse(os.Args[1:])
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if err := run(&to, set, *name); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(to *reach.Flags, set map[string]bool, name string) error {
	if err := to.Check(set); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	dial, session, err := to.Open(ctx)
	if err != nil {
		return err
	}
	// Without Save, no Set is saved on the switch.
	target, err := gateway.NewSwitch(name, gateway.SwitchOptions{Dial: dial, Session: session})
	if err != nil {
		return err
	}
	lis, err := net.Listen("tcp", "127.0.0.1:9339")
	if err != nil {
		return err
	}
	return serve(ctx, lis, target)
}

// serve serves targets on lis, each under its name, until ctx is done.
func serve(ctx context.Context, lis net.Listener, targets ...*gateway.Target) error {
	router := gnmi.NewRouter(nil)
	for _, t := range targets {
		if err := router.Add(t.Name(), t.Server()); err != nil {
			return err
		}
	}
	srv := grpc.NewServer()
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
