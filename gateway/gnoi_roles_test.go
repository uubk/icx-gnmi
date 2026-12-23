package gateway

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	kit "github.com/uubk/gnxi-kit/v2/cli/gateway"
	"github.com/uubk/gnxi-kit/v2/testkit"

	gpb "github.com/openconfig/gnmi/proto/gnmi"
	ospb "github.com/openconfig/gnoi/os"
	spb "github.com/openconfig/gnoi/system"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	kitaccess "github.com/uubk/gnxi-kit/v2/access"
	"github.com/uubk/gnxi-kit/v2/auth"
	"github.com/uubk/gnxi-kit/v2/gnmitest"
	"github.com/uubk/gnxi-kit/v2/metrics"
	"github.com/uubk/icx-gnmi/v2/sim"
)

// What restarts a switch or replaces its software takes the role admin;
// what only tells takes read-only; a method that is not implemented tells
// so to an admin alone.
func TestOperationRoles(t *testing.T) {
	sw := flashed("sw")
	g := serveOperated(t, true, nil, simTarget(t, "lab", sw, nil))
	admin := by(t.Context(), tokenAdmin)
	until(t, "no configuration is served", func() bool {
		_, err := g.gnmi.Get(admin, &gpb.GetRequest{Path: []*gpb.Path{gnmitest.Path("/fastiron/hostname")}})
		return err == nil
	})
	calls := map[string]func(ctx context.Context) error{
		"Time": func(ctx context.Context) error {
			resp, err := g.system.Time(ctx, &spb.TimeRequest{})
			if d := time.Since(time.Unix(0, int64(resp.GetTime()))); err == nil && (d < -time.Minute || d > time.Minute) {
				t.Errorf("the time of the switch is %v off", d)
			}
			return err
		},
		"RebootStatus": func(ctx context.Context) error {
			_, err := g.system.RebootStatus(ctx, &spb.RebootStatusRequest{})
			return err
		},
		"Verify": func(ctx context.Context) error {
			_, err := g.os.Verify(ctx, &ospb.VerifyRequest{})
			return err
		},
		"Reboot": func(ctx context.Context) error {
			_, err := g.system.Reboot(ctx, &spb.RebootRequest{Method: spb.RebootMethod_COLD, Delay: uint64(time.Hour)})
			return err
		},
		"CancelReboot": func(ctx context.Context) error {
			_, err := g.system.CancelReboot(ctx, &spb.CancelRebootRequest{})
			return err
		},
		"Activate": func(ctx context.Context) error {
			_, err := g.os.Activate(ctx, &ospb.ActivateRequest{Version: labelRunning, NoReboot: true})
			return err
		},
		"Install": func(ctx context.Context) error {
			stream, err := g.os.Install(ctx)
			if err != nil {
				return err
			}
			// Send returns io.EOF when the server has already ended the
			// stream; Recv then returns its status.
			if err := stream.Send(&ospb.InstallRequest{Request: &ospb.InstallRequest_TransferRequest{TransferRequest: &ospb.TransferRequest{Version: labelRunning}}}); err != nil && !errors.Is(err, io.EOF) {
				return err
			}
			_, err = stream.Recv()
			return err
		},
		"KillProcess": func(ctx context.Context) error {
			_, err := g.system.KillProcess(ctx, &spb.KillProcessRequest{})
			return err
		},
		"Ping": func(ctx context.Context) error {
			stream, err := g.system.Ping(ctx, &spb.PingRequest{Destination: "192.0.2.1"})
			if err != nil {
				return err
			}
			_, err = stream.Recv()
			return err
		},
		"Traceroute": func(ctx context.Context) error {
			stream, err := g.system.Traceroute(ctx, &spb.TracerouteRequest{Destination: "192.0.2.1"})
			if err != nil {
				return err
			}
			_, err = stream.Recv()
			return err
		},
	}
	reads := []string{"Time", "RebootStatus", "Verify"}
	writes := []string{"Ping", "Traceroute"}
	unimplemented := []string{"KillProcess"}
	for _, order := range []string{"Time", "RebootStatus", "Verify", "Reboot", "CancelReboot", "Activate", "Install", "KillProcess", "Ping", "Traceroute"} {
		call := calls[order]
		for token, role := range map[string]string{"": "nobody", tokenRead: "read-only", tokenWrite: "read-write", tokenAdmin: "admin"} {
			ctx := t.Context()
			if token != "" {
				ctx = by(ctx, token)
			}
			want := codes.PermissionDenied
			switch {
			case token == "":
				want = codes.Unauthenticated
			case role == "admin" && slices.Contains(unimplemented, order):
				want = codes.Unimplemented
			case role != "read-only" && slices.Contains(writes, order):
				// The target reads no state.
				want = codes.FailedPrecondition
			case role == "admin" || slices.Contains(reads, order):
				want = codes.OK
			}
			if err := call(ctx); status.Code(err) != want {
				t.Errorf("%s by %s: %v; want %v", order, role, err, want)
			}
		}
	}
	if _, pending := sw.Reload(); pending || typedCommand(sw, "reload after 00:01:00 primary") != 1 || typedCommand(sw, "reload cancel") != 1 {
		t.Errorf("the switch was told %v", sw.Commands())
	}
	if want := `msg="reload scheduled on request" target=lab by=root auth=token`; !strings.Contains(g.log.String(), want) {
		t.Errorf("the log lacks %q:\n%s", want, g.log.String())
	}
}

// A gNOI call names its switch in the metadata; without it a gateway of
// several switches restarts none.
func TestOperationsNameTheirTarget(t *testing.T) {
	a, b := flashed("sw-a"), flashed("sw-b")
	file := filepath.Join(t.TempDir(), "file.conf")
	if err := os.WriteFile(file, []byte("hostname filed\n!\nend\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	g := serveOperated(t, false, nil, simTarget(t, "a", a, nil), simTarget(t, "b", b, nil), object{"name": "f", "config": file})
	ctx := t.Context()
	hostname := func(target string) (string, error) {
		resp, err := g.gnmi.Get(ctx, &gpb.GetRequest{Prefix: to(target), Path: []*gpb.Path{gnmitest.Path("/fastiron/hostname")}, Encoding: gpb.Encoding_JSON_IETF})
		if err != nil {
			return "", err
		}
		return string(resp.GetNotification()[0].GetUpdate()[0].GetVal().GetJsonIetfVal()), nil
	}
	for _, target := range []string{"a", "b"} {
		until(t, "no configuration of "+target, func() bool {
			_, err := hostname(target)
			return err == nil
		})
	}
	reboot := &spb.RebootRequest{Method: spb.RebootMethod_COLD}
	_, err := g.system.Reboot(ctx, reboot)
	if status.Code(err) != codes.InvalidArgument || !strings.Contains(err.Error(), "name one in the metadata x-gnoi-target; the targets are a, b, f") {
		t.Errorf("Reboot without a target: %v", err)
	}
	if _, err := g.system.Reboot(on(ctx, "c"), reboot); status.Code(err) != codes.NotFound {
		t.Errorf("Reboot of a target that is not served: %v; want NotFound", err)
	}
	if _, err := g.system.Reboot(on(on(ctx, "a"), "b"), reboot); status.Code(err) != codes.InvalidArgument {
		t.Errorf("Reboot of two targets: %v; want InvalidArgument", err)
	}
	if _, err := g.system.Reboot(on(ctx, "f"), reboot); status.Code(err) != codes.Unimplemented {
		t.Errorf("Reboot of a file: %v; want Unimplemented", err)
	}
	if _, err := g.os.Verify(ctx, &ospb.VerifyRequest{}); status.Code(err) != codes.InvalidArgument {
		t.Errorf("Verify without a target: %v; want InvalidArgument", err)
	}
	if typedCommand(a, "reload")+typedCommand(b, "reload") != 0 {
		t.Fatal("a switch was told to reload")
	}
	if _, err := g.system.Reboot(on(ctx, "b"), reboot); err != nil {
		t.Fatalf("Reboot of b: %v", err)
	}
	until(t, "the gateway does not see b restarted", func() bool {
		st, err := g.system.RebootStatus(on(ctx, "b"), &spb.RebootStatusRequest{})
		return err == nil && !st.GetActive() && st.GetCount() == 1
	})
	if st, err := g.system.RebootStatus(on(ctx, "a"), &spb.RebootStatusRequest{}); err != nil || st.GetActive() || st.GetCount() != 0 {
		t.Errorf("RebootStatus of a: %v, %v", st, err)
	}
	if typedCommand(a, "reload") != 0 || typedCommand(b, "reload") != 1 {
		t.Errorf("a was told %v, b %v", a.Commands(), b.Commands())
	}
	// An image goes to the switch named, too.
	image := sim.Image(labelNew, versionNew, imageSize)
	if msgs := install(t, on(ctx, "a"), g.os, labelNew, image, 0); last(msgs).GetValidated() == nil {
		t.Fatalf("Install on a: %v", msgs)
	}
	_, onA, _ := a.FlashState()
	_, onB, _ := b.FlashState()
	if onA.Label != labelNew || onB.Label != labelStandby {
		t.Errorf("a holds %+v, b %+v", onA, onB)
	}
	_, text := scrape(t, g.metrics, metrics.PathMetrics)
	if got, ok := sample(text, `icx_gnmi_operations_total{target="b",operation="reboot",outcome="ok"}`); !ok || got != 1 {
		t.Errorf("the reboot of b is counted %v, %t", got, ok)
	}
	if strings.Contains(text, `icx_gnmi_operations_total{target="a",operation="reboot"`) {
		t.Error("a reboot of a is counted")
	}
}

// gNOI is served on every gateway.
func TestGNOIAlwaysServed(t *testing.T) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := testkit.NewPKI(t)
	serving(t, kit.Options{Config: captureFile, Places: kitaccess.Flags{TLS: p.TLS}, Poll: time.Hour}, kit.Listeners{GNMI: lis}, slog.New(slog.DiscardHandler))
	conn, err := grpc.NewClient(lis.Addr().String(), append(gnmitest.Targeted(captureName, auth.TargetKey), testkit.TLSDial(p.CA.Pool()))...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	if _, err := spb.NewSystemClient(conn).Time(t.Context(), &spb.TimeRequest{}); status.Code(err) != codes.Unimplemented || !strings.Contains(err.Error(), "configuration file") {
		t.Errorf("Time of a file target: %v; want the served gNOI service to refuse a file", err)
	}
}

// A caller limited to some switches reaches them, with every service, and
// neither another switch nor the gateway itself; a switch it may not reach
// is refused before the gateway tells whether it serves it.
func TestTargetsLimitTheCaller(t *testing.T) {
	g := serveOperated(t, true, nil, simTarget(t, "a", flashed("sw-a"), nil), simTarget(t, "b", flashed("sw-b"), nil))
	admin, limited := by(t.Context(), tokenAdmin), by(t.Context(), tokenOfA)
	get := func(ctx context.Context, target string) error {
		_, err := g.gnmi.Get(ctx, &gpb.GetRequest{Prefix: to(target), Path: []*gpb.Path{gnmitest.Path("/fastiron/hostname")}})
		return err
	}
	for _, target := range []string{"a", "b"} {
		until(t, "no configuration of "+target, func() bool { return get(admin, target) == nil })
	}
	subscribe := func(ctx context.Context, target string) error {
		stream, err := g.gnmi.Subscribe(ctx)
		if err == nil {
			err = stream.Send(&gpb.SubscribeRequest{Request: &gpb.SubscribeRequest_Subscribe{Subscribe: &gpb.SubscriptionList{
				Prefix: to(target), Mode: gpb.SubscriptionList_ONCE, Subscription: []*gpb.Subscription{{Path: gnmitest.Path("/fastiron/hostname")}}}}})
		}
		if err == nil {
			_, err = stream.Recv()
		}
		return err
	}
	timeOf := func(ctx context.Context, target string) error {
		_, err := g.system.Time(on(ctx, target), &spb.TimeRequest{})
		return err
	}
	reboot := func(ctx context.Context, target string) error {
		_, err := g.system.Reboot(on(ctx, target), &spb.RebootRequest{Method: spb.RebootMethod_COLD, Delay: uint64(time.Hour)})
		return err
	}
	cases := []struct {
		name   string
		call   func(context.Context, string) error
		target string
		code   codes.Code
	}{
		{"Get of its switch", get, "a", codes.OK},
		{"Get of another switch", get, "b", codes.PermissionDenied},
		{"Get of the gateway itself", get, "", codes.PermissionDenied},
		{"Get of a switch that is not served", get, "c", codes.PermissionDenied},
		{"Subscribe to its switch", subscribe, "a", codes.OK},
		{"Subscribe to another switch", subscribe, "b", codes.PermissionDenied},
		{"Time of its switch", timeOf, "a", codes.OK},
		{"Time of another switch", timeOf, "b", codes.PermissionDenied},
		{"Reboot of another switch", reboot, "b", codes.PermissionDenied},
		{"Time without a switch", timeOf, "", codes.PermissionDenied},
		{"Get of a switch its patterns name that is not served", get, "x1", codes.NotFound},
	}
	for _, c := range cases {
		if err := c.call(limited, c.target); status.Code(err) != c.code {
			t.Errorf("%s: %v; want %v", c.name, err, c.code)
		}
	}
	// What the gateway tells a limited caller names no switch it may not
	// reach.
	if err := get(limited, "x1"); !strings.Contains(err.Error(), "the targets are a") || strings.Contains(err.Error(), "b") {
		t.Errorf("Get of a switch that is not served: %v; want the switch a alone named", err)
	}
	// A caller of every switch reaches both.
	for _, target := range []string{"a", "b"} {
		if err := timeOf(admin, target); err != nil {
			t.Errorf("Time of %s by an admin of every switch: %v", target, err)
		}
	}
	if resp, err := g.system.RebootStatus(on(admin, "b"), &spb.RebootStatusRequest{}); err != nil || resp.GetActive() {
		t.Errorf("RebootStatus of b after the refused Reboot: %v, %v; want none active", resp, err)
	}
}
