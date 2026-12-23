package gateway

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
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
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	kitaccess "github.com/uubk/gnxi-kit/v2/access"
	"github.com/uubk/gnxi-kit/v2/auth"
	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/gnxi-kit/v2/gnmitest"
	"github.com/uubk/gnxi-kit/v2/metrics"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

// versionICX6430 is "show version" of an ICX6430 on 08.0.30u, without its
// uptime.
const versionICX6430 = `  Copyright (c) 1996-2016 Brocade Communications Systems, Inc. All rights reserved.
    UNIT 1: compiled on Apr 23 2020 at 10:57:26 labeled as ICX64S08030u
		(8563580 bytes) from Primary ICX64S08030u.bin
        SW: Version 08.0.30uT311
  Boot-Monitor Image size = 512, Version:10.1.05T310 (u-boot-fox_98dx)
  HW: Stackable ICX6430-C12
`

// The software of a fake switch, and the image the tests install.
const (
	labelRunning = "ICX64S08030u"
	labelStandby = "ICX64S08030r"
	labelNew     = "ICX64S08030v"
	versionNew   = "08.0.30vT311"
	imageSize    = 8192
	tokenAdmin   = "admin-token-5f3c"
	// tokenOfA is an admin of the switch a and of those whose names begin
	// with x, which are not served.
	tokenOfA = "a-token-1d93"
)

// flashed is a fake switch that started an hour ago, runs labelRunning from
// its primary flash and has room for an image of imageSize in the other.
func flashed(name string) *sim.Switch {
	sw := fake(name)
	sw.Version = versionICX6430
	sw.Booted = time.Now().Add(-time.Hour)
	sw.Ports = []string{"1/1/1", "1/1/2"}
	sw.Oper = &sim.Oper{Model: "ICX6430-C12"}
	sw.Flash = &sim.Flash{
		Primary:   sim.FlashImage{Label: labelRunning, Version: "08.0.30uT311", Size: 4096},
		Secondary: sim.FlashImage{Label: labelStandby, Version: "08.0.30rT311", Size: 4000},
		Free:      6000,
	}
	return sw
}

// operated is a gateway that serves targets, and its clients.
type operated struct {
	gnmi    gpb.GNMIClient
	system  spb.SystemClient
	os      ospb.OSClient
	metrics string
	log     *lockedBuffer
	// file is the targets file.
	file string
}

// serveOperated serves the targets of a targets file with defaults; with
// authed, callers are known by the tokens of credentialsFile and tokenAdmin.
func serveOperated(t *testing.T, authed bool, defaults object, targets ...object) operated {
	t.Helper()
	file := targetsFile(t, defaults, targets...)
	p := testkit.NewPKI(t)
	args := append([]string{"-tls", p.TLS}, targetsArgs(file)...)
	if authed {
		writeSecret(t, args[len(args)-1], kitaccess.CredentialsKey, credentialsText("token root admin "+tokenAdmin, "token ops-a admin "+tokenOfA+" targets=a,x*"))
	}
	o, err := kit.ParseFlags(t.Context(), Kind(), args, os.Stderr)
	if err != nil {
		t.Fatal(err)
	}
	l := kit.Listeners{}
	if l.GNMI, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	if l.Metrics, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	log := &lockedBuffer{}
	serving(t, o, l, slog.New(slog.NewTextHandler(log, nil)))
	opts := []grpc.DialOption{testkit.TLSDial(p.CA.Pool())}
	if s := o.Targets; len(s) == 1 {
		opts = append(opts, gnmitest.Targeted(s[0].Name, auth.TargetKey)...)
	}
	conn, err := grpc.NewClient(l.GNMI.Addr().String(), opts...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return operated{gnmi: gpb.NewGNMIClient(conn), system: spb.NewSystemClient(conn), os: ospb.NewOSClient(conn), metrics: l.Metrics.Addr().String(), log: log, file: file}
}

// by is ctx with a bearer token, and on with the target of a gNOI call.
func by(ctx context.Context, token string) context.Context {
	return metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token)
}

func on(ctx context.Context, target string) context.Context {
	return metadata.AppendToOutgoingContext(ctx, auth.TargetKey, target)
}

// value waits for the configuration of the only target and returns the JSON
// at path.
func (g operated) value(t *testing.T, path string) string {
	t.Helper()
	return get(t, g.gnmi, path)
}

// until polls cond for ten seconds.
func until(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !cond(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s", what)
		}
	}
}

// restarted waits until the gateway has seen the switch restart count times
// and serves its configuration again.
func (g operated) restarted(t *testing.T, ctx context.Context, count uint32) *spb.RebootStatusResponse {
	t.Helper()
	var st *spb.RebootStatusResponse
	until(t, "the gateway does not see the switch restarted", func() bool {
		var err error
		st, err = g.system.RebootStatus(ctx, &spb.RebootStatusRequest{})
		return err == nil && !st.GetActive() && st.GetCount() == count
	})
	until(t, "no configuration is served after the restart", func() bool {
		_, err := g.gnmi.Get(ctx, &gpb.GetRequest{Path: []*gpb.Path{gnmitest.Path("/fastiron/hostname")}})
		return err == nil
	})
	return st
}

func setHostname(name string) *gpb.SetRequest { return rename("", name) }

// saveNow is the update that asks for the configuration to be saved.
func saveNow() *gpb.Update {
	return &gpb.Update{Path: gnmitest.Path("/gateway/control/save"), Val: &gpb.TypedValue{Value: &gpb.TypedValue_BoolVal{BoolVal: true}}}
}

func typedCommand(sw *sim.Switch, command string) int {
	n := 0
	for _, c := range sw.Commands() {
		if c == command {
			n++
		}
	}
	return n
}

// A reboot restarts the switch at once, and the gateway serves it again:
// its sessions, its cache and its state. A configuration that is not saved
// keeps the switch from restarting unless the reboot is forced.
func TestRebootNow(t *testing.T) {
	sw := flashed("sw")
	g := serveOperated(t, false, object{"state": "hardware=1h"}, simTarget(t, "lab", sw, nil))
	ctx := t.Context()
	if got := g.value(t, "/fastiron/hostname"); got != `"sw"` {
		t.Fatalf("hostname %s", got)
	}
	until(t, "no state is served", func() bool {
		_, err := g.gnmi.Get(ctx, &gpb.GetRequest{Path: []*gpb.Path{gnmitest.Path("/hardware-oper")}})
		return err == nil
	})
	for _, method := range []spb.RebootMethod{spb.RebootMethod_UNKNOWN, spb.RebootMethod_WARM, spb.RebootMethod_POWERDOWN, spb.RebootMethod_NSF} {
		if _, err := g.system.Reboot(ctx, &spb.RebootRequest{Method: method}); status.Code(err) != codes.InvalidArgument {
			t.Errorf("Reboot %v: %v; want InvalidArgument", method, err)
		}
	}
	if _, err := g.gnmi.Set(ctx, setHostname("changed")); err != nil {
		t.Fatal(err)
	}
	_, err := g.system.Reboot(ctx, &spb.RebootRequest{Method: spb.RebootMethod_COLD, Message: "maintenance"})
	if status.Code(err) != codes.FailedPrecondition || !strings.Contains(err.Error(), "differs from the saved one") {
		t.Fatalf("Reboot of a switch with changes that are not saved: %v; want FailedPrecondition", err)
	}
	if typedCommand(sw, "reload") != 0 {
		t.Fatal("the switch was told to reload")
	}
	if st, err := g.system.RebootStatus(ctx, &spb.RebootStatusRequest{}); err != nil || st.GetActive() || st.GetCount() != 0 {
		t.Fatalf("RebootStatus before a reboot: %v, %v", st, err)
	}
	connects := func() float64 {
		_, text := scrape(t, g.metrics, metrics.PathMetrics)
		v, _ := sample(text, `icx_gnmi_session_connects_total{target="lab",session="state"}`)
		return v
	}
	before := connects()

	if _, err := g.system.Reboot(ctx, &spb.RebootRequest{Method: spb.RebootMethod_COLD, Message: "maintenance", Force: true}); err != nil {
		t.Fatalf("Reboot forced: %v", err)
	}
	st := g.restarted(t, ctx, 1)
	if st.GetStatus().GetStatus() != spb.RebootStatus_STATUS_SUCCESS || st.GetMethod() != spb.RebootMethod_COLD {
		t.Errorf("RebootStatus after the reboot: %v", st)
	}
	if typedCommand(sw, "reload") != 1 {
		t.Errorf("the switch was told %v", sw.Commands())
	}
	// The switch runs its saved configuration, and the gateway serves it.
	until(t, "the configuration of before the reboot is served", func() bool { return g.value(t, "/fastiron/hostname") == `"sw"` })
	if got := g.value(t, "/gateway/saved/differs"); got != "false" {
		t.Errorf("the saved configuration differs after the reboot: %s", got)
	}
	until(t, "the state session is not opened again", func() bool { return connects() > before })
	if _, err := g.gnmi.Set(ctx, setHostname("again")); err != nil {
		t.Errorf("Set after the reboot: %v", err)
	}
	_, text := scrape(t, g.metrics, metrics.PathMetrics)
	for series, want := range map[string]float64{
		`icx_gnmi_operations_total{target="lab",operation="reboot",outcome="ok"}`:      1,
		`icx_gnmi_operations_total{target="lab",operation="reboot",outcome="refused"}`: 5,
		`icx_gnmi_restarts_seen_total{target="lab"}`:                                   1,
	} {
		if got, ok := sample(text, series); !ok || got != want {
			t.Errorf("%s = %v, %t; want %v", series, got, ok, want)
		}
	}
	for _, want := range []string{`msg="the switch reloads on request" target=lab message=maintenance force=true`, `msg="the switch has restarted"`} {
		if !strings.Contains(g.log.String(), want) {
			t.Errorf("the log lacks %q:\n%s", want, g.log.String())
		}
	}
}

// A delayed reboot is a reload scheduled on the switch: it shows as one a
// client asked for, keeps Sets out, lets the configuration be saved, is
// cancelled by CancelReboot alone, and is seen when it has run.
func TestRebootDelayed(t *testing.T) {
	sw := flashed("sw")
	g := serveOperated(t, false, object{"reload-guard": "10m"}, simTarget(t, "lab", sw, nil))
	ctx := t.Context()
	g.value(t, "/fastiron/hostname")
	// A Set under its guard leaves no reload behind.
	if _, err := g.gnmi.Set(ctx, setHostname("guarded")); err != nil {
		t.Fatal(err)
	}
	if _, pending := sw.Reload(); pending {
		t.Fatal("the guard reload stays scheduled")
	}
	if _, err := g.gnmi.Set(ctx, &gpb.SetRequest{Update: []*gpb.Update{saveNow()}}); err != nil {
		t.Fatal(err)
	}

	asked := time.Now()
	if _, err := g.system.Reboot(ctx, &spb.RebootRequest{Method: spb.RebootMethod_COLD, Delay: uint64(90 * time.Second), Message: "tonight"}); err != nil {
		t.Fatalf("Reboot delayed: %v", err)
	}
	// The switch counts in minutes, and is told the flash it prefers.
	if after, pending := sw.Reload(); !pending || after != 2*time.Minute {
		t.Fatalf("the switch has a reload after %v, %t; want one after 2m", after, pending)
	}
	if typedCommand(sw, "reload after 00:00:02 primary") != 1 {
		t.Errorf("the switch was told %v", sw.Commands())
	}
	st, err := g.system.RebootStatus(ctx, &spb.RebootStatusRequest{})
	when := time.Unix(0, int64(st.GetWhen()))
	if err != nil || !st.GetActive() || st.GetReason() != "tonight" || when.Before(asked.Add(2*time.Minute)) || when.After(time.Now().Add(2*time.Minute)) ||
		time.Duration(st.GetWait()) > 2*time.Minute || time.Duration(st.GetWait()) < time.Minute {
		t.Errorf("RebootStatus: %v, %v", st, err)
	}
	if got := g.value(t, "/gateway/reload/guard/status"); got != `"requested"` {
		t.Errorf("the reload shows as %s", got)
	}
	// Neither a Set nor its guard touches the reboot.
	_, err = g.gnmi.Set(ctx, setHostname("x"))
	if status.Code(err) != codes.FailedPrecondition || !strings.Contains(err.Error(), "CancelReboot") {
		t.Errorf("Set while a reboot is scheduled: %v", err)
	}
	if _, err := g.system.Reboot(ctx, &spb.RebootRequest{Method: spb.RebootMethod_COLD}); status.Code(err) != codes.FailedPrecondition {
		t.Errorf("a second Reboot: %v; want FailedPrecondition", err)
	}
	if after, pending := sw.Reload(); !pending || after != 2*time.Minute || typedCommand(sw, "reload cancel") != 1 {
		t.Fatalf("the reboot was touched: after %v, %t; %v", after, pending, sw.Commands())
	}
	// Saving before the reboot is what keeps the changes.
	saves := sw.Saves()
	if _, err := g.gnmi.Set(ctx, &gpb.SetRequest{Update: []*gpb.Update{saveNow()}}); err != nil || sw.Saves() != saves+1 {
		t.Errorf("saving before the reboot: %v, %d saves", err, sw.Saves()-saves)
	}

	if _, err := g.system.CancelReboot(ctx, &spb.CancelRebootRequest{Message: "not tonight"}); err != nil {
		t.Fatalf("CancelReboot: %v", err)
	}
	if _, pending := sw.Reload(); pending {
		t.Fatal("the reload is still scheduled")
	}
	if st, err := g.system.RebootStatus(ctx, &spb.RebootStatusRequest{}); err != nil || st.GetActive() || st.GetStatus().GetStatus() != spb.RebootStatus_STATUS_UNKNOWN {
		t.Errorf("RebootStatus after the cancel: %v, %v", st, err)
	}
	if _, err := g.system.CancelReboot(ctx, &spb.CancelRebootRequest{}); err != nil {
		t.Errorf("CancelReboot with none scheduled: %v", err)
	}
	if _, err := g.gnmi.Set(ctx, setHostname("free")); err != nil {
		t.Errorf("Set after the cancel: %v", err)
	}
	if _, err := g.gnmi.Set(ctx, &gpb.SetRequest{Update: []*gpb.Update{saveNow()}}); err != nil {
		t.Fatal(err)
	}

	// One that runs is seen by the restart.
	if _, err := g.system.Reboot(ctx, &spb.RebootRequest{Method: spb.RebootMethod_COLD, Delay: uint64(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if !sw.Fire() {
		t.Fatal("no reload is scheduled")
	}
	if st := g.restarted(t, ctx, 1); st.GetStatus().GetStatus() != spb.RebootStatus_STATUS_SUCCESS {
		t.Errorf("RebootStatus after the reload ran: %v", st)
	}
	if got := g.value(t, "/gateway/reload/guard/status"); got != `"none"` {
		t.Errorf("the reload shows as %s after it ran", got)
	}
	if got := g.value(t, "/fastiron/hostname"); got != `"free"` {
		t.Errorf("hostname %s after the reload", got)
	}
}

// A reload others scheduled on the switch is told of, keeps a reboot and a
// save out, and is cancelled by CancelReboot.
func TestRebootForeignReload(t *testing.T) {
	sw := flashed("sw")
	g := serveOperated(t, false, nil, simTarget(t, "lab", sw, nil))
	ctx := t.Context()
	g.value(t, "/fastiron/hostname")
	other, err := session.New(ctx, sw.Conn(sim.PrefixSSH), session.Options{Dialect: fastiron.Dialect()})
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err := other.ScheduleReload(ctx, 20*time.Minute); err != nil {
		t.Fatal(err)
	}
	st, err := g.system.RebootStatus(ctx, &spb.RebootStatusRequest{})
	if err != nil || !st.GetActive() || !strings.Contains(st.GetReason(), "did not schedule") || time.Duration(st.GetWait()) > 20*time.Minute {
		t.Errorf("RebootStatus: %v, %v", st, err)
	}
	if _, err := g.system.Reboot(ctx, &spb.RebootRequest{Method: spb.RebootMethod_COLD}); status.Code(err) != codes.FailedPrecondition {
		t.Errorf("Reboot: %v; want FailedPrecondition", err)
	}
	_, err = g.gnmi.Set(ctx, &gpb.SetRequest{Update: []*gpb.Update{saveNow()}})
	if status.Code(err) != codes.FailedPrecondition || !strings.Contains(err.Error(), "nothing is saved") || sw.Saves() != 0 {
		t.Errorf("saving while a reload of others is scheduled: %v, %d saves", err, sw.Saves())
	}
	if after, pending := sw.Reload(); !pending || after != 20*time.Minute {
		t.Fatalf("the reload was touched: %v, %t", after, pending)
	}
	if _, err := g.system.CancelReboot(ctx, &spb.CancelRebootRequest{Message: "the configuration is right"}); err != nil {
		t.Fatalf("CancelReboot: %v", err)
	}
	if _, pending := sw.Reload(); pending {
		t.Error("the reload is still scheduled")
	}
	if _, err := g.gnmi.Set(ctx, setHostname("free")); err != nil {
		t.Errorf("Set after the cancel: %v", err)
	}
}

// A Set that writes true to /gateway/control/save saves the configuration,
// alone or after its changes, for the caller the log names.
func TestSaveOnRequest(t *testing.T) {
	sw := flashed("sw")
	g := serveOperated(t, true, nil, simTarget(t, "lab", sw, nil))
	ctx := by(t.Context(), tokenWrite)
	until(t, "no configuration is served", func() bool {
		_, err := g.gnmi.Get(ctx, &gpb.GetRequest{Path: []*gpb.Path{gnmitest.Path("/fastiron/hostname")}})
		return err == nil
	})
	differs := func() string {
		resp, err := g.gnmi.Get(ctx, &gpb.GetRequest{Path: []*gpb.Path{gnmitest.Path("/gateway/saved/differs")}, Encoding: gpb.Encoding_JSON_IETF})
		if err != nil {
			t.Fatal(err)
		}
		return string(resp.GetNotification()[0].GetUpdate()[0].GetVal().GetJsonIetfVal())
	}
	if _, err := g.gnmi.Set(ctx, setHostname("changed")); err != nil {
		t.Fatal(err)
	}
	if sw.Saves() != 0 || differs() != "true" {
		t.Fatalf("after a Set without -save: %d saves, differs %s", sw.Saves(), differs())
	}
	resp, err := g.gnmi.Set(ctx, &gpb.SetRequest{Update: []*gpb.Update{saveNow()}})
	if err != nil || len(resp.GetResponse()) != 1 || gnmitest.Text(resp.GetResponse()[0].GetPath()) != "/gateway/control/save" {
		t.Fatalf("Set of the save: %v, %v", resp, err)
	}
	if sw.Saves() != 1 || differs() != "false" || !strings.Contains(sw.Saved(), "hostname changed") {
		t.Errorf("after the save: %d saves, differs %s, saved %q", sw.Saves(), differs(), sw.Saved())
	}
	if want := `msg="configuration saved on request" target=lab by=ansible auth=token`; !strings.Contains(g.log.String(), want) {
		t.Errorf("the log lacks %q:\n%s", want, g.log.String())
	}
	// With changes, the save follows them.
	req := setHostname("both")
	req.Replace = []*gpb.Update{{Path: gnmitest.Path("/gateway/control/save"), Val: &gpb.TypedValue{Value: &gpb.TypedValue_JsonIetfVal{JsonIetfVal: []byte("true")}}}}
	if resp, err := g.gnmi.Set(ctx, req); err != nil || len(resp.GetResponse()) != 2 {
		t.Fatalf("Set of a change and the save: %v, %v", resp, err)
	}
	if sw.Saves() != 2 || !strings.Contains(sw.Saved(), "hostname both") {
		t.Errorf("after the change and the save: %d saves, saved %q", sw.Saves(), sw.Saved())
	}
	// A change that fails is not followed by the save.
	req = &gpb.SetRequest{Update: []*gpb.Update{saveNow(), {Path: gnmitest.Path("/fastiron/no-such-node"), Val: &gpb.TypedValue{Value: &gpb.TypedValue_BoolVal{BoolVal: true}}}}}
	if _, err := g.gnmi.Set(ctx, req); status.Code(err) != codes.NotFound || sw.Saves() != 2 {
		t.Errorf("Set of the save and a path that is not there: %v, %d saves", err, sw.Saves())
	}
	refused := map[string]*gpb.SetRequest{
		"false":    {Update: []*gpb.Update{{Path: gnmitest.Path("/gateway/control/save"), Val: &gpb.TypedValue{Value: &gpb.TypedValue_BoolVal{}}}}},
		"a delete": {Delete: []*gpb.Path{gnmitest.Path("/gateway/control/save")}},
		"state":    {Update: []*gpb.Update{{Path: gnmitest.Path("/gateway/saved/save"), Val: &gpb.TypedValue{Value: &gpb.TypedValue_BoolVal{BoolVal: true}}}}},
	}
	for name, req := range refused {
		if _, err := g.gnmi.Set(ctx, req); status.Code(err) != codes.InvalidArgument {
			t.Errorf("%s: %v; want InvalidArgument", name, err)
		}
	}
	if _, err := g.gnmi.Set(by(t.Context(), tokenRead), &gpb.SetRequest{Update: []*gpb.Update{saveNow()}}); status.Code(err) != codes.PermissionDenied {
		t.Errorf("a save by a caller that only reads: %v; want PermissionDenied", err)
	}
	if sw.Saves() != 2 {
		t.Errorf("%d saves", sw.Saves())
	}
	// The leaf holds no data.
	if got, err := g.gnmi.Get(ctx, &gpb.GetRequest{Path: []*gpb.Path{gnmitest.Path("/gateway/control/save")}}); status.Code(err) != codes.NotFound {
		t.Errorf("Get of the leaf: %v, %v; want NotFound", got, err)
	}
	_, text := scrape(t, g.metrics, metrics.PathMetrics)
	if got, ok := sample(text, `icx_gnmi_operations_total{target="lab",operation="save",outcome="ok"}`); !ok || got != 2 {
		t.Errorf("saves counted: %v, %t; want 2", got, ok)
	}
}

// With -save, a Set of a change and the save saves once.
func TestSaveOnRequestAfterSavedChange(t *testing.T) {
	sw := flashed("sw")
	g := serveOperated(t, true, nil, simTarget(t, "lab", sw, object{"save": true}))
	ctx := by(t.Context(), tokenWrite)
	until(t, "no configuration is served", func() bool {
		_, err := g.gnmi.Get(ctx, &gpb.GetRequest{Path: []*gpb.Path{gnmitest.Path("/fastiron/hostname")}})
		return err == nil
	})
	req := setHostname("both")
	req.Update = append(req.Update, saveNow())
	if resp, err := g.gnmi.Set(ctx, req); err != nil || len(resp.GetResponse()) != 2 {
		t.Fatalf("Set of a change and the save: %v, %v", resp, err)
	}
	if sw.Saves() != 1 || !strings.Contains(sw.Saved(), "hostname both") {
		t.Errorf("%d saves, saved %q; want one save of the change", sw.Saves(), sw.Saved())
	}
}

// The state handshake excludes a probe dial. A probe leaves no idle CLI.
func TestProbeDial(t *testing.T) {
	const cmd = "ping 10.1.2.3"
	sw := flashed("sw")
	sw.Responses = map[string]sim.Response{cmd: {Output: "Ping self done.\n"}}
	started, release := make(chan struct{}), make(chan struct{})
	dials := make(chan io.ReadWriteCloser, 4)
	target, err := kit.NewSwitch(Kind(), "lab", kit.SwitchOptions{
		State: map[string]time.Duration{"hardware": time.Hour},
		Dial: func(ctx context.Context) (io.ReadWriteCloser, error) {
			rw := sw.Conn(sim.PrefixSSH)
			dials <- rw
			if len(dials) == 2 {
				close(started)
				select {
				case <-release:
				case <-ctx.Done():
					rw.Close()
					return nil, ctx.Err()
				}
			}
			return rw, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		target.Run(ctx)
	}()
	defer func() { stop(); <-done }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("state dial did not start")
	}
	probe := target.Operations().Probe
	short, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	if _, err := probe(short, cmd, time.Second); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("probe during state handshake: %v", err)
	}
	close(release)
	if _, err := probe(ctx, cmd, time.Second); err != nil {
		t.Fatal(err)
	}
	if len(dials) != 3 {
		t.Fatalf("%d dials; want configuration, state and one probe", len(dials))
	}
	for _, name := range []string{"configuration", "state", "probe"} {
		if _, err := (<-dials).Write(nil); (err != nil) != (name == "probe") {
			t.Errorf("%s session: %v; only the probe should be closed", name, err)
		}
	}
}

// A probe excludes another probe, but not a poll.
func TestProbes(t *testing.T) {
	const ping, trace = "ping 10.1.2.3 count 2 timeout 1000", "traceroute 10.1.2.3 minttl 1 maxttl 2 timeout 2"
	sw := flashed("sw")
	sw.Responses = map[string]sim.Response{
		ping: {Output: "Sending 2, 16-byte ICMP Echo to 10.1.2.3, timeout 1000 msec, TTL 64\n" +
			"Type Control-c to abort\nReply from 10.1.2.3        : bytes=16 time=3ms TTL=64\nRequest timed out.\n" +
			"Success rate is 50 percent (1/2), round-trip min/avg/max=3/3/3 ms.\n"},
		trace: {Output: "Type Control-c to abort\nTracing the route to IP node (10.1.2.3) from 1 to 2 hops\n\n" +
			"1     *       *       *     ?\n2     4 ms    4 ms    5 ms  10.1.2.3\n"},
		"ping 10.1.2.4 count 2 timeout 1000": {Running: true},
	}
	// A router image takes a VRF and a source.
	router := flashed("router")
	router.Flash.Primary.Label = "ICX64R08030u"
	router.Responses = map[string]sim.Response{"traceroute vrf mgmt 10.1.2.3 minttl 1 maxttl 2 timeout 2 source-ip 10.1.2.9": {
		Output: "Type Control-c to abort\nTracing the route to IP node (10.1.2.3) from 1 to 2 hops\n\n  1     4 ms    4 ms    5 ms  10.1.2.3\n"}}
	g := serveOperated(t, false, nil, simTarget(t, "lab", sw, object{"state": "hardware=1s"}), simTarget(t, "plain", fake("plain"), nil),
		simTarget(t, "router", router, object{"state": "hardware=1h"}))
	pings := func(target string) ([]*spb.PingResponse, error) {
		stream, err := g.system.Ping(on(t.Context(), target), &spb.PingRequest{Destination: "10.1.2.3", Count: 2, Wait: int64(time.Second)})
		if err != nil {
			return nil, err
		}
		return received(stream)
	}
	traces := func(target string, req *spb.TracerouteRequest) ([]*spb.TracerouteResponse, error) {
		stream, err := g.system.Traceroute(on(t.Context(), target), req)
		if err != nil {
			return nil, err
		}
		return received(stream)
	}
	var got []*spb.PingResponse
	until(t, "the configuration is not read", func() bool {
		var err error
		got, err = pings("lab")
		return status.Code(err) != codes.Unavailable
	})
	if len(got) != 2 || got[0].GetSource() != "10.1.2.3" || got[0].GetTime() != int64(3*time.Millisecond) ||
		got[1].GetSent() != 2 || got[1].GetReceived() != 1 {
		t.Errorf("Ping: %v", got)
	}
	// A second probe is refused while one holds the session.
	hung, cancel := context.WithCancel(on(t.Context(), "lab"))
	defer cancel()
	hang := func() chan struct{} {
		done := make(chan struct{})
		go func() {
			defer close(done)
			if stream, err := g.system.Ping(hung, &spb.PingRequest{Destination: "10.1.2.4", Count: 2, Wait: int64(time.Second)}); err == nil {
				_, _ = received(stream)
			}
		}()
		return done
	}
	// The hung ping starts again where the other took the session first.
	first := hang()
	until(t, "a second probe is not refused", func() bool {
		select {
		case <-first:
			first = hang()
			return false
		default:
		}
		_, err := pings("lab")
		return status.Code(err) == codes.ResourceExhausted && slices.Contains(sw.Commands(), "ping 10.1.2.4 count 2 timeout 1000")
	})
	before := typedCommand(sw, "show chassis")
	until(t, "the hung ping blocks hardware polls", func() bool {
		return typedCommand(sw, "show chassis") >= before+2
	})
	cancel()
	<-first
	// The cancelled ping ends on the server after it does for the client.
	var hops []*spb.TracerouteResponse
	var err error
	until(t, "the cancelled ping does not end", func() bool {
		hops, err = traces("lab", &spb.TracerouteRequest{Destination: "10.1.2.3", MaxTtl: 2})
		return status.Code(err) != codes.ResourceExhausted
	})
	// The cancelled ping is stopped with Ctrl-C, on the session it ran on.
	if sw.Breaks() != 1 {
		t.Errorf("%d pings stopped with Ctrl-C; want the cancelled one", sw.Breaks())
	}
	if err != nil || len(hops) != 7 || hops[0].GetDestinationAddress() != "10.1.2.3" ||
		hops[1].GetState() != spb.TracerouteResponse_NONE || hops[6].GetAddress() != "10.1.2.3" || hops[6].GetRtt() != int64(5*time.Millisecond) {
		t.Errorf("Traceroute: %v, %v", hops, err)
	}
	vrf := &spb.TracerouteRequest{Destination: "10.1.2.3", MaxTtl: 2, Source: "10.1.2.9", NetworkInstance: "mgmt"}
	var routed []*spb.TracerouteResponse
	until(t, "the router image is not read", func() bool {
		var err error
		routed, err = traces("router", vrf)
		return status.Code(err) != codes.Unavailable && status.Code(err) != codes.InvalidArgument
	})
	if len(routed) != 4 || routed[3].GetAddress() != "10.1.2.3" {
		t.Errorf("Traceroute in a VRF on a router image: %v", routed)
	}
	if _, err := traces("lab", vrf); status.Code(err) != codes.InvalidArgument {
		t.Errorf("Traceroute in a VRF on a switch image: %v; want InvalidArgument", err)
	}
	if _, err := pings("plain"); status.Code(err) != codes.FailedPrecondition {
		t.Errorf("Ping of a target without state: %v; want FailedPrecondition", err)
	}
	if _, err := traces("plain", &spb.TracerouteRequest{Destination: "10.1.2.3", MaxTtl: 2}); status.Code(err) != codes.FailedPrecondition {
		t.Errorf("Traceroute of a target without state: %v; want FailedPrecondition", err)
	}
}

// received is what stream sends until it ends.
func received[T any](stream grpc.ServerStreamingClient[T]) ([]*T, error) {
	var out []*T
	for {
		r, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return out, err
		}
		out = append(out, r)
	}
}
