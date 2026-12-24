package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"testing"
	"time"

	kit "github.com/uubk/gnxi-kit/v2/cli/gateway"

	gpb "github.com/openconfig/gnmi/proto/gnmi"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"

	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/gateway"
	"github.com/uubk/icx-gnmi/v2/sim"
)

// Two fake switches, served from the public packages alone, each under its
// name.
func TestServe(t *testing.T) {
	var targets []*kit.Target
	for _, name := range []string{"a", "b"} {
		fake := &sim.Switch{Hostname: name, RunningConfig: "hostname sw-" + name + "\n!\nend\n", Grammar: fastiron.Grammar()}
		target, err := kit.NewSwitch(gateway.Kind(), name, kit.SwitchOptions{
			Dial: func(context.Context) (io.ReadWriteCloser, error) { return fake.Conn(sim.PrefixSSH), nil },
		})
		if err != nil {
			t.Fatal(err)
		}
		targets = append(targets, target)
	}
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	config, err := serverTLS(t.Context(), t.TempDir(), lis.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(config.Certificates[0].Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- serve(ctx, lis, config, targets...) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("serve: %v", err)
		}
	}()
	conn, err := grpc.NewClient(lis.Addr().String(), grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12})))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	c := gpb.NewGNMIClient(conn)
	for _, name := range []string{"a", "b"} {
		req := &gpb.GetRequest{
			Prefix:   &gpb.Path{Target: name},
			Path:     []*gpb.Path{{Elem: []*gpb.PathElem{{Name: "fastiron"}, {Name: "hostname"}}}},
			Encoding: gpb.Encoding_JSON_IETF,
		}
		deadline := time.Now().Add(10 * time.Second)
		for {
			resp, err := c.Get(t.Context(), req)
			if err == nil {
				if got := string(resp.GetNotification()[0].GetUpdate()[0].GetVal().GetJsonIetfVal()); got != `"sw-`+name+`"` {
					t.Errorf("the hostname of %s is %s", name, got)
				}
				break
			}
			if status.Code(err) != codes.Unavailable || time.Now().After(deadline) {
				t.Fatalf("Get of %s: %v", name, err)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	if targets[0].Switch() == nil || targets[0].Name() != "a" {
		t.Errorf("the target a: %q, %v", targets[0].Name(), targets[0].Switch())
	}
}
