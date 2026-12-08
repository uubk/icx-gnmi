package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	gpb "github.com/openconfig/gnmi/proto/gnmi"
	spb "github.com/openconfig/gnoi/system"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	kitaccess "github.com/uubk/gnxi-kit/access"
	"github.com/uubk/gnxi-kit/auth"
	"github.com/uubk/gnxi-kit/gnmitest"
	"github.com/uubk/gnxi-kit/metrics"
	"github.com/uubk/icx-gnmi/fastiron"
	"github.com/uubk/icx-gnmi/reach"
	"github.com/uubk/icx-gnmi/sim"
)

// object is a JSON object of a targets file.
type object = map[string]any

// fake is a fake switch with the hostname name.
func fake(name string) *sim.Switch {
	return &sim.Switch{Hostname: name, RunningConfig: "hostname " + name + "\n!\nend\n", Grammar: fastiron.Grammar(), Notes: true}
}

// simTarget is the target name of a targets file for sw, with more, its
// further members.
func simTarget(t *testing.T, name string, sw *sim.Switch, more object) object {
	t.Helper()
	srv := listen(t, sw, sim.SSHOptions{User: "admin", Password: "pw"})
	out := object{"name": name, "switch": srv.Addr(), "host-key": authorizedKey(srv.HostKey())}
	for k, v := range more {
		out[k] = v
	}
	return out
}

// deadTarget is a target for a switch nothing listens at, and silentTarget
// one for a switch that takes the connection and says nothing.
func deadTarget(t *testing.T, name string) object {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	lis.Close()
	return object{"name": name, "switch": lis.Addr().String(), "host-key": "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIFvQkqsDhvLVdDVBeFUYVjFlPRgWzZRvpDCT0kYtKQCq"}
}

func silentTarget(t *testing.T, name string) object {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var held []net.Conn
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			c, err := lis.Accept()
			if err != nil {
				return
			}
			held = append(held, c)
		}
	}()
	t.Cleanup(func() {
		lis.Close()
		<-done
		for _, c := range held {
			c.Close()
		}
	})
	out := deadTarget(t, name)
	out["switch"] = lis.Addr().String()
	return out
}

// targetsFile writes a targets file whose switches log in as the fake
// switches take it, are not saved, and are read once, and returns its path
// in the settings directory, beside which the secrets of targetsArgs hold
// the password.
func targetsFile(t *testing.T, defaults object, targets ...object) string {
	t.Helper()
	dir := t.TempDir()
	settings, secrets := filepath.Join(dir, "settings"), filepath.Join(dir, "secrets")
	for _, d := range []string{settings, secrets} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, target := range targets {
		if _, ok := target["switch"]; ok {
			writeSecret(t, secrets, "password."+target[flagName].(string), "pw\n")
		}
	}
	all := object{"user": "admin", "save": false, "state": "none", "reread": "1h", "command-timeout": "5s"}
	for k, v := range defaults {
		all[k] = v
	}
	data, err := json.Marshal(object{ownTop: object{keyDefaults: all, ownTarget: targets}})
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(settings, gatewayKey)
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

// targetsArgs are the flags of the settings and the secrets of the targets
// file of targetsFile.
func targetsArgs(file string) []string {
	settings := filepath.Dir(file)
	return []string{"-" + kitaccess.FlagSettings, settings, "-" + kitaccess.FlagSecrets, filepath.Join(filepath.Dir(settings), "secrets")}
}

// multi is a gateway that serves the targets of a file.
type multi struct {
	c       gpb.GNMIClient
	metrics string
	syslog  net.Addr
}

// serveTargets serves the targets of file as the command line does, with
// the metrics, and with syslog a syslog listener, logging to log.
func serveTargets(t *testing.T, file string, syslog bool, log *slog.Logger) multi {
	t.Helper()
	l := listeners{}
	f := multi{}
	args := append([]string{"-insecure"}, targetsArgs(file)...)
	var err error
	if l.gnmi, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	if l.metrics, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	if syslog {
		if l.syslog, err = net.ListenPacket("udp4", "127.0.0.1:0"); err != nil {
			t.Fatal(err)
		}
		f.syslog = l.syslog.LocalAddr()
		args = append(args, "-syslog-listen", f.syslog.String())
	}
	o, err := parseFlags(t.Context(), args, os.Stderr)
	if err != nil {
		t.Fatal(err)
	}
	serving(t, o, l, log)
	conn, err := grpc.NewClient(l.gnmi.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	f.c, f.metrics = gpb.NewGNMIClient(conn), l.metrics.Addr().String()
	return f
}

func to(target string) *gpb.Path { return &gpb.Path{Target: target} }

// hostname waits for the configuration of target and returns its hostname.
func (f multi) hostname(t *testing.T, target string) string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		resp, err := f.c.Get(t.Context(), &gpb.GetRequest{Prefix: to(target), Path: []*gpb.Path{gnmitest.Path("/fastiron/hostname")}, Encoding: gpb.Encoding_JSON_IETF})
		if err == nil {
			n := resp.GetNotification()[0]
			if got := n.GetPrefix().GetTarget(); got != target {
				t.Errorf("the response carries the target %q; want %q", got, target)
			}
			return string(n.GetUpdate()[0].GetVal().GetJsonIetfVal())
		}
		if status.Code(err) != codes.Unavailable || time.Now().After(deadline) {
			t.Fatalf("Get of %s: %v", target, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func rename(target, name string) *gpb.SetRequest {
	return &gpb.SetRequest{Prefix: to(target), Update: []*gpb.Update{{Path: gnmitest.Path("/fastiron/hostname"),
		Val: &gpb.TypedValue{Value: &gpb.TypedValue_StringVal{StringVal: name}}}}}
}

// Each request reaches the switch its prefix names, and tells of it alone.
func TestTargetsRouted(t *testing.T) {
	a, b := fake("sw-a"), fake("sw-b")
	log := &lockedBuffer{}
	f := serveTargets(t, targetsFile(t, nil,
		simTarget(t, "a", a, object{"save": true}),
		simTarget(t, "b", b, object{"syslog-sender": "192.0.2.7"})), true, slog.New(slog.NewTextHandler(log, nil)))
	if got := f.hostname(t, "a"); got != `"sw-a"` {
		t.Errorf("the hostname of a is %s", got)
	}
	if got := f.hostname(t, "b"); got != `"sw-b"` {
		t.Errorf("the hostname of b is %s", got)
	}
	hostname := []*gpb.Path{gnmitest.Path("/fastiron/hostname")}
	if _, err := f.c.Get(t.Context(), &gpb.GetRequest{Path: hostname}); status.Code(err) != codes.NotFound || !strings.Contains(err.Error(), "gateway") {
		t.Errorf("Get without a target: %v; want NotFound, from the gateway's own model", err)
	}
	if _, err := f.c.Get(t.Context(), &gpb.GetRequest{Prefix: to("c"), Path: hostname}); status.Code(err) != codes.NotFound {
		t.Errorf("Get of a target that is not served: %v; want NotFound", err)
	}
	if _, err := f.c.Set(t.Context(), rename("", "x")); status.Code(err) != codes.NotFound {
		t.Errorf("Set without a target: %v; want NotFound", err)
	}
	// What the gateway tells of a switch (/gateway) is that of the target.
	for target, want := range map[string]string{"a": "true", "b": "false"} {
		resp, err := f.c.Get(t.Context(), &gpb.GetRequest{Prefix: to(target), Path: []*gpb.Path{gnmitest.Path("/gateway/saved/save")}, Encoding: gpb.Encoding_JSON_IETF})
		if err != nil {
			t.Fatalf("Get of the state of %s: %v", target, err)
		}
		if got := string(resp.GetNotification()[0].GetUpdate()[0].GetVal().GetJsonIetfVal()); got != want {
			t.Errorf("the gateway saves the Sets of %s: %s; want %s", target, got, want)
		}
	}
	// A Set changes its target, saved as that target says.
	resp, err := f.c.Set(t.Context(), rename("a", "sw-a2"))
	if err != nil || resp.GetPrefix().GetTarget() != "a" {
		t.Fatalf("Set: %v, %v", resp, err)
	}
	if len(a.Lines()) == 0 || a.Saves() != 1 || len(b.Lines()) != 0 || b.Saves() != 0 {
		t.Errorf("a took %+v and saved %d times, b took %+v and saved %d times", a.Lines(), a.Saves(), b.Lines(), b.Saves())
	}
	if got := f.hostname(t, "b"); got != `"sw-b"` {
		t.Errorf("the hostname of b is %s after the Set of a", got)
	}
	// A syslog message goes to the switch that sends from its address.
	conn, err := net.Dial("udp4", f.syslog.String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte("<190>sw-a Security: running-config was changed from ssh")); err != nil {
		t.Fatal(err)
	}
	text := await(t, f.metrics, "the syslog message is not counted", func(text string) bool {
		v, _ := sample(text, `icx_gnmi_syslog_messages_total{target="a",result="config_change"}`)
		return v == 1
	})
	for series, want := range map[string]float64{
		`icx_gnmi_syslog_messages_total{target="b",result="config_change"}`: 0,
		`icx_gnmi_syslog_dropped_total`:                                     0,
		`icx_gnmi_config_loaded{target="a"}`:                                1,
		`icx_gnmi_config_loaded{target="b"}`:                                1,
		`icx_gnmi_sets_total{target="a",outcome="applied"}`:                 1,
		`icx_gnmi_session_up{target="b",session="config"}`:                  1,
	} {
		if got, ok := sample(text, series); !ok || got != want {
			t.Errorf("%s = %v, %t; want %v", series, got, ok, want)
		}
	}
	if strings.Contains(text, `icx_gnmi_sets_total{target="b"`) {
		t.Error("the metrics count a Set of b")
	}
	// What is logged of a switch names its target.
	for _, want := range []string{`msg="serving the target" target=a switch=`, "target=b"} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("the log lacks %q:\n%s", want, log.String())
		}
	}
}

// A switch that cannot be reached, and one that says nothing, leave the
// gateway to start and the other switch to be read and changed.
func TestTargetsIsolated(t *testing.T) {
	a := fake("sw-a")
	started := time.Now()
	f := serveTargets(t, targetsFile(t, object{"command-timeout": "30s"},
		deadTarget(t, "dead"), silentTarget(t, "silent"), simTarget(t, "a", a, nil)), false, slog.New(slog.DiscardHandler))
	if got := f.hostname(t, "a"); got != `"sw-a"` {
		t.Errorf("the hostname of a is %s", got)
	}
	if took := time.Since(started); took > 5*time.Second {
		t.Errorf("a was served after %v", took)
	}
	hostname := []*gpb.Path{gnmitest.Path("/fastiron/hostname")}
	for _, target := range []string{"dead", "silent"} {
		asked := time.Now()
		_, err := f.c.Get(t.Context(), &gpb.GetRequest{Prefix: to(target), Path: hostname})
		if status.Code(err) != codes.Unavailable || time.Since(asked) > 2*time.Second {
			t.Errorf("Get of %s: %v after %v; want Unavailable at once", target, err, time.Since(asked))
		}
	}
	// A Set of the silent switch waits for it; one of a does not.
	ctx, cancel := context.WithCancel(t.Context())
	waiting := make(chan error, 1)
	go func() {
		_, err := f.c.Set(ctx, rename("silent", "x"))
		waiting <- err
	}()
	time.Sleep(100 * time.Millisecond)
	asked := time.Now()
	if _, err := f.c.Set(t.Context(), rename("a", "sw-a2")); err != nil || time.Since(asked) > 3*time.Second {
		t.Errorf("Set of a: %v after %v", err, time.Since(asked))
	}
	select {
	case err := <-waiting:
		t.Errorf("the Set of the silent switch ended: %v", err)
	default:
	}
	cancel()
	if err := <-waiting; status.Code(err) != codes.Canceled {
		t.Errorf("the Set of the silent switch: %v; want Canceled", err)
	}

	// The gateway is ready with one switch to serve, and tells of each.
	for query, want := range map[string]int{"": http.StatusOK, "?target=a": http.StatusOK, "?target=dead": http.StatusServiceUnavailable, "?target=nobody": http.StatusNotFound} {
		if code, body := scrape(t, f.metrics, metrics.PathReady+query); code != want {
			t.Errorf("%s%s: %d %s; want %d", metrics.PathReady, query, code, body, want)
		}
	}
	if _, body := scrape(t, f.metrics, metrics.PathReady); body != "dead: nothing is loaded yet\nsilent: nothing is loaded yet\na: ok\n" {
		t.Errorf("%s: %q", metrics.PathReady, body)
	}
	_, text := scrape(t, f.metrics, metrics.PathMetrics)
	for series, want := range map[string]float64{
		`icx_gnmi_config_loaded{target="a"}`:                  1,
		`icx_gnmi_config_loaded{target="dead"}`:               0,
		`icx_gnmi_config_loaded{target="silent"}`:             0,
		`icx_gnmi_session_up{target="dead",session="config"}`: 0,
	} {
		if got, ok := sample(text, series); !ok || got != want {
			t.Errorf("%s = %v, %t; want %v", series, got, ok, want)
		}
	}
}

// Sets of two switches run at once, each on its own switch, and a
// subscription tells of the switch it names.
func TestTargetsInParallel(t *testing.T) {
	const slow = 2 * time.Second
	a, b := fake("sw-a"), fake("sw-b")
	a.Responses = map[string]sim.Response{"configure terminal": {Delay: slow}}
	f := serveTargets(t, targetsFile(t, nil, simTarget(t, "a", a, nil), simTarget(t, "b", b, nil)), false, slog.New(slog.DiscardHandler))
	f.hostname(t, "a")
	f.hostname(t, "b")
	subs := map[string]gpb.GNMI_SubscribeClient{}
	for _, target := range []string{"a", "b"} {
		sub := subscribe(t, f.c, &gpb.SubscriptionList{Prefix: to(target), Mode: gpb.SubscriptionList_STREAM,
			Subscription: []*gpb.Subscription{subscription("/fastiron/hostname", gpb.SubscriptionMode_ON_CHANGE, 0)}})
		if n := recv(t, sub); n.GetPrefix().GetTarget() != target || len(n.GetUpdate()) != 1 {
			t.Fatalf("the initial data of %s: %v", target, n)
		}
		recv(t, sub)
		subs[target] = sub
	}

	first := make(chan error, 1)
	go func() {
		_, err := f.c.Set(t.Context(), rename("a", "sw-a2"))
		first <- err
	}()
	time.Sleep(100 * time.Millisecond)
	asked := time.Now()
	if _, err := f.c.Set(t.Context(), rename("b", "sw-b2")); err != nil {
		t.Fatal(err)
	}
	took := time.Since(asked)
	select {
	case err := <-first:
		t.Fatalf("the Set of a, which takes %v, ended within %v of the Set of b: %v", slow, took, err)
	default:
	}
	// The stream of b tells of b while a is still being changed.
	if n := recv(t, subs["b"]); n.GetPrefix().GetTarget() != "b" || fmt.Sprint(gnmitest.Lines(n)) != `[/fastiron/hostname "sw-b2"]` {
		t.Errorf("the stream of b: %v", n)
	}
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	if n := recv(t, subs["a"]); n.GetPrefix().GetTarget() != "a" || fmt.Sprint(gnmitest.Lines(n)) != `[/fastiron/hostname "sw-a2"]` {
		t.Errorf("the stream of a: %v", n)
	}
	for name, sw := range map[string]*sim.Switch{"sw-a2": a, "sw-b2": b} {
		if got := typedText(sw.Lines()); !strings.Contains(got, "hostname "+name) || strings.Count(got, "hostname") != 1 {
			t.Errorf("the switch to be %s took %q", name, got)
		}
	}
	_, text := scrape(t, f.metrics, metrics.PathMetrics)
	for _, series := range []string{
		`icx_gnmi_subscriptions{target="a",mode="stream"}`, `icx_gnmi_subscriptions{target="b",mode="stream"}`,
		`icx_gnmi_sets_total{target="a",outcome="applied"}`, `icx_gnmi_sets_total{target="b",outcome="applied"}`,
	} {
		if got, ok := sample(text, series); !ok || got != 1 {
			t.Errorf("%s = %v, %t; want 1", series, got, ok)
		}
	}
}

// Two switches that send their syslog messages from one address cannot be
// told apart.
func TestTargetsShareNoSyslogSender(t *testing.T) {
	file := targetsFile(t, nil, simTarget(t, "a", fake("a"), nil), simTarget(t, "b", fake("b"), nil))
	l := listeners{}
	var err error
	if l.gnmi, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	if l.syslog, err = net.ListenPacket("udp4", "127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	o, err := parseFlags(t.Context(), append([]string{"-insecure", "-syslog-listen", "127.0.0.1:0"}, targetsArgs(file)...), os.Stderr)
	if err != nil {
		t.Fatal(err)
	}
	if err := serve(t.Context(), l, o, slog.New(slog.DiscardHandler)); err == nil || !strings.Contains(err.Error(), `target "b": the syslog sender 127.0.0.1`) {
		t.Errorf("serve: %v", err)
	}
}

func TestOneTargetByName(t *testing.T) {
	file := targetsFile(t, nil, object{flagName: captureName, flagConfig: captureFile})
	o, err := parseFlags(t.Context(), append([]string{"-insecure"}, targetsArgs(file)...), os.Stderr)
	if err != nil {
		t.Fatal(err)
	}
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	serving(t, o, listeners{gnmi: lis}, slog.New(slog.DiscardHandler))
	conn, err := grpc.NewClient(lis.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	client := gpb.NewGNMIClient(conn)
	hostname := []*gpb.Path{gnmitest.Path("/fastiron/hostname")}
	until(t, "nothing is loaded", func() bool {
		_, err := client.Get(t.Context(), &gpb.GetRequest{Prefix: to(captureName), Path: hostname})
		return err == nil
	})
	resp, err := client.Get(t.Context(), &gpb.GetRequest{Prefix: to(captureName), Path: hostname})
	if err != nil || resp.GetNotification()[0].GetPrefix().GetTarget() != captureName {
		t.Errorf("Get of the target by its name: %v, %v", resp, err)
	}
	if _, err := client.Get(t.Context(), &gpb.GetRequest{Prefix: to("another"), Path: hostname}); status.Code(err) != codes.NotFound {
		t.Errorf("Get of another target: %v; want NotFound", err)
	}
	if _, err := client.Get(t.Context(), &gpb.GetRequest{Path: hostname}); status.Code(err) != codes.NotFound {
		t.Errorf("Get without a target: %v; want NotFound", err)
	}
	if _, err := spb.NewSystemClient(conn).Time(t.Context(), &spb.TimeRequest{}); status.Code(err) != codes.InvalidArgument {
		t.Errorf("gNOI Time without %s: %v; want InvalidArgument", auth.TargetKey, err)
	}
}

// A resolver that does not answer delays the start by the wait at most.
func TestSendersResolverSilent(t *testing.T) {
	t.Parallel()
	silent := &net.Resolver{PreferGo: true, Dial: func(context.Context, string, string) (net.Conn, error) {
		c, other := net.Pipe()
		t.Cleanup(func() { other.Close() })
		return c, nil
	}}
	o := options{reach: reach.Flags{Target: reach.Hop{Addr: "sw.example:22"}}}
	started := time.Now()
	const wait = 200 * time.Millisecond
	if _, err := senders(context.Background(), o, silent, wait); err == nil || time.Since(started) > wait+2*time.Second {
		t.Errorf("senders: %v after %v; want an error within %v", err, time.Since(started), wait)
	}
}
