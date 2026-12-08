package gateway

import (
	"cmp"
	"context"
	"flag"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	gpb "github.com/openconfig/gnmi/proto/gnmi"
	"golang.org/x/crypto/ssh"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	kitaccess "github.com/uubk/gnxi-kit/access"
	"github.com/uubk/gnxi-kit/auth"
	"github.com/uubk/gnxi-kit/gnmitest"
	"github.com/uubk/icx-gnmi/fastiron"
	"github.com/uubk/icx-gnmi/internal/transcript"
	"github.com/uubk/icx-gnmi/reach"
	"github.com/uubk/icx-gnmi/session"
	"github.com/uubk/icx-gnmi/sim"
)

const captureFile = "../fastiron/testdata/icx6610-stack-vrf-bgp.conf"

func TestProcessFlags(t *testing.T) {
	var got []string
	newFlagSet(&options{}, io.Discard).VisitAll(func(f *flag.Flag) { got = append(got, f.Name) })
	want := "allow-cleartext-credentials client-cert-role insecure listen metrics-listen require-client-cert secrets settings syslog-listen tls tls-san"
	if strings.Join(got, " ") != want {
		t.Errorf("process flags: %v", got)
	}
	if _, err := parseFlags(t.Context(), nil, io.Discard); err == nil || !strings.Contains(err.Error(), "-settings is required") {
		t.Errorf("missing settings: %v", err)
	}
	file := targetsFile(t, nil, object{flagName: captureName, flagConfig: captureFile})
	if _, err := parseFlags(t.Context(), []string{"-insecure", "-settings", filepath.Dir(file)}, io.Discard); err == nil || !strings.Contains(err.Error(), "-secrets is required") {
		t.Errorf("missing secrets: %v", err)
	}
}

const captureName = "lab"

func fixtureName(o options) string { return cmp.Or(o.name, o.reach.Target.Addr, captureName) }

func singleFixture(o options) options {
	o.name = fixtureName(o)
	o.reach.Secrets = o.at.Secrets
	o.targets = []options{o}
	o.doc.targets = [][]member{{{name: flagName, value: jsonString(o.name)}}}
	return o
}

// start serves o on a port of its own until the test ends, with the syslog
// messages of the switch arriving on messages, if not nil, and logs to
// discard.
func start(t *testing.T, o options, messages net.PacketConn) gpb.GNMIClient {
	t.Helper()
	return startLogged(t, o, messages, slog.New(slog.DiscardHandler))
}

// startLogged is start with the gateway logging to log.
func startLogged(t *testing.T, o options, messages net.PacketConn, log *slog.Logger) gpb.GNMIClient {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	serving(t, o, listeners{gnmi: lis, syslog: messages}, log)
	conn, err := grpc.NewClient(lis.Addr().String(), append(gnmitest.Targeted(fixtureName(o), auth.TargetKey), grpc.WithTransportCredentials(insecure.NewCredentials()))...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return gpb.NewGNMIClient(conn)
}

// serving serves o on l until the test ends.
func serving(t *testing.T, o options, l listeners, log *slog.Logger) {
	t.Helper()
	if o.places.Settings == "" {
		o.places.Settings = t.TempDir()
	}
	if o.places.Secrets == "" {
		o.places.Secrets = t.TempDir()
	}
	var err error
	if o.at, err = o.places.Open(); err != nil {
		t.Fatal(err)
	}
	if len(o.targets) == 0 {
		o = singleFixture(o)
	}
	o.places.Listen = cmp.Or(o.places.Listen, l.gnmi.Addr().String())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serve(ctx, l, o, log) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("serve: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("serve does not stop")
		}
	})
}

// getHostname waits for a configuration to be served and returns its
// hostname.
func getHostname(t *testing.T, c gpb.GNMIClient) string {
	t.Helper()
	return get(t, c, "/fastiron/hostname")
}

// get waits for a configuration to be served and returns the JSON of path.
func get(t *testing.T, c gpb.GNMIClient, path string) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		resp, err := c.Get(t.Context(), &gpb.GetRequest{Path: []*gpb.Path{gnmitest.Path(path)}, Encoding: gpb.Encoding_JSON_IETF})
		if err == nil {
			return string(resp.GetNotification()[0].GetUpdate()[0].GetVal().GetJsonIetfVal())
		}
		if status.Code(err) != codes.Unavailable || time.Now().After(deadline) {
			t.Fatalf("Get: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func listen(t *testing.T, sw *sim.Switch, opts sim.SSHOptions) *sim.Server {
	t.Helper()
	srv, err := sw.ListenSSH(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	return srv
}

func authorizedKey(k ssh.PublicKey) string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k)))
}

func TestServeFile(t *testing.T) {
	c := start(t, options{config: captureFile, places: kitaccess.Flags{Insecure: true}, poll: time.Hour}, nil)
	if got := getHostname(t, c); got != `"sw-exampleCo-cx"` {
		t.Errorf("hostname %s", got)
	}
	_, err := c.Set(t.Context(), &gpb.SetRequest{Delete: []*gpb.Path{gnmitest.Path("/fastiron/lldp")}})
	if status.Code(err) != codes.Unimplemented || !strings.Contains(err.Error(), "configuration file") {
		t.Errorf("Set: %v; want Unimplemented for a file", err)
	}
	// A file has no state tree.
	if _, err := c.Get(t.Context(), &gpb.GetRequest{Path: []*gpb.Path{gnmitest.Path("/gateway")}}); status.Code(err) != codes.NotFound {
		t.Errorf("Get of the state tree: %v; want NotFound", err)
	}
}

func TestServeSwitch(t *testing.T) {
	const (
		user     = "admin"
		password = "switchpw"
		jumpUser = "jump"
		jumpPass = "jumppw"
	)
	text, err := os.ReadFile(captureFile)
	if err != nil {
		t.Fatal(err)
	}
	sw := &sim.Switch{Hostname: "sw", RunningConfig: string(text), Grammar: fastiron.Grammar(), Notes: true}
	target := listen(t, sw, sim.SSHOptions{User: user, Password: password})
	jump := listen(t, &sim.Switch{Hostname: "jumphost"}, sim.SSHOptions{User: jumpUser, Password: jumpPass, Forward: true})

	dir := t.TempDir()
	secrets := switchSecrets(t, password+"\n")
	knownHosts := filepath.Join(dir, "known_hosts")
	host, port, _ := net.SplitHostPort(jump.Addr())
	if err := os.WriteFile(knownHosts, []byte("["+host+"]:"+port+" "+authorizedKey(jump.HostKey())+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeSecret(t, secrets, "jump-password", jumpPass)
	record := filepath.Join(dir, "transcripts")

	// With save, a reload guards the Set; it is cancelled before the save.
	for _, save := range []bool{false, true} {
		saves := sw.Saves()
		guard := time.Duration(0)
		if save {
			guard = 10 * time.Minute
		}
		c := start(t, options{
			places: kitaccess.Flags{Insecure: true, Secrets: secrets},
			reach: reach.Flags{
				Target:         reach.Hop{Addr: target.Addr(), User: user, Password: switchPasswordKey, HostKey: authorizedKey(target.HostKey())},
				Jump:           reach.Hop{Addr: jump.Addr(), User: jumpUser, Password: "jump-password", KnownHosts: knownHosts},
				CommandTimeout: 5 * time.Second,
			},
			reread: time.Hour,
			save:   save,
			guard:  guard,
			record: record,
		}, nil)
		if got := getHostname(t, c); got != `"sw-exampleCo-cx"` {
			t.Errorf("hostname %s", got)
		}
		// The first Set takes "lldp run" away, the second puts it back.
		req := &gpb.SetRequest{Delete: []*gpb.Path{gnmitest.Path("/fastiron/lldp")}}
		if save {
			req = &gpb.SetRequest{Update: []*gpb.Update{{Path: gnmitest.Path("/fastiron/lldp/run"),
				Val: &gpb.TypedValue{Value: &gpb.TypedValue_BoolVal{BoolVal: true}}}}}
		}
		if _, err := c.Set(t.Context(), req); err != nil {
			t.Fatal(err)
		}
		want := 0
		if save {
			want = 1
		}
		if got := sw.Saves() - saves; got != want {
			t.Errorf("save %t: %d saves; want %d", save, got, want)
		}
		if after, pending := sw.Reload(); after != guard || pending {
			t.Errorf("save %t: reload after %v, pending %t; want %v, not pending", save, after, pending, guard)
		}
		if got := get(t, c, "/gateway/reload/guard/status"); got != `"none"` {
			t.Errorf("save %t: guard %s; want none", save, got)
		}
	}
	if len(jump.Forwarded()) == 0 {
		t.Error("the jump host forwarded nothing")
	}
	// Each session of the gateway is recorded, without the enable question
	// the switch does not ask.
	if files, err := transcript.Files(record); err != nil || len(files) != 2 {
		t.Errorf("transcripts %v, %v; want one per session", files, err)
	}
}

// A syslog message of the switch that tells of a configuration change makes
// the gateway read the switch again; one from another sender does not.
func TestSyslog(t *testing.T) {
	const (
		user     = "admin"
		password = "switchpw"
		message  = "<190>Nov 27 10:00:00 sw Security: running-config was changed from ssh"
		routes   = "/fastiron/ip/route"
		route    = "198.51.100.9"
	)
	cases := []struct {
		name    string
		senders reach.List
		read    bool
	}{
		{"from the switch", nil, true},
		{"from another sender", reach.List{"192.0.2.1"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			text, err := os.ReadFile(captureFile)
			if err != nil {
				t.Fatal(err)
			}
			sw := &sim.Switch{Hostname: "sw", RunningConfig: string(text), Grammar: fastiron.Grammar(), Notes: true}
			target := listen(t, sw, sim.SSHOptions{User: user, Password: password})
			secrets := switchSecrets(t, password)
			messages, err := net.ListenPacket("udp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			gw := start(t, options{
				places: kitaccess.Flags{Insecure: true, Secrets: secrets},
				reach: reach.Flags{
					Target:         reach.Hop{Addr: target.Addr(), User: user, Password: switchPasswordKey, HostKey: authorizedKey(target.HostKey())},
					CommandTimeout: 5 * time.Second,
				},
				reread:        time.Hour,
				syslogListen:  messages.LocalAddr().String(),
				syslogSenders: c.senders,
			}, messages)
			if got := get(t, gw, routes); strings.Contains(got, route) {
				t.Fatalf("routes %s", got)
			}
			s, err := session.New(t.Context(), sw.Conn(sim.PrefixSSH), session.Options{})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if err := s.EnterConfig(t.Context()); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Configure(t.Context(), []session.Line{{Text: "ip route 192.0.2.0/24 " + route}}); err != nil {
				t.Fatal(err)
			}
			conn, err := net.Dial("udp4", messages.LocalAddr().String())
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			if _, err := conn.Write([]byte(message)); err != nil {
				t.Fatal(err)
			}
			wait := 5 * time.Second
			if !c.read {
				wait = 300 * time.Millisecond
			}
			deadline := time.Now().Add(wait)
			got := get(t, gw, routes)
			for !strings.Contains(got, route) && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
				got = get(t, gw, routes)
			}
			if strings.Contains(got, route) != c.read {
				t.Errorf("routes %s; want the new one %t", got, c.read)
			}
		})
	}
}

func TestServeRefusesMissingSecrets(t *testing.T) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	o := options{places: kitaccess.Flags{Insecure: true, Listen: lis.Addr().String(), Secrets: t.TempDir(), Settings: t.TempDir()},
		reach: reach.Flags{Target: reach.Hop{Addr: "192.0.2.1", User: "u", Password: "missing-password", HostKey: "k"}}}
	if o.at, err = o.places.Open(); err != nil {
		t.Fatal(err)
	}
	if err := serve(t.Context(), listeners{gnmi: lis}, singleFixture(o), slog.New(slog.DiscardHandler)); err == nil || !strings.Contains(err.Error(), "missing-password") {
		t.Errorf("serve: %v; want an error about the password", err)
	}
}

func TestRunStops(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	o := options{places: kitaccess.Flags{Listen: "127.0.0.1:0", Insecure: true, Settings: t.TempDir(), Secrets: t.TempDir()}, config: captureFile, poll: time.Hour}
	var err error
	if o.at, err = o.places.Open(); err != nil {
		t.Fatal(err)
	}
	go func() { done <- run(ctx, singleFixture(o), slog.New(slog.DiscardHandler)) }()
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("run: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run does not stop")
	}
}

// A switch that closes an idle session: the next use dials a new one, and
// the Set goes through.
func TestServeSwitchIdle(t *testing.T) {
	t.Parallel()
	// Longer than the session waits for the switch to settle at login.
	const idle = 2 * time.Second
	text, err := os.ReadFile(captureFile)
	if err != nil {
		t.Fatal(err)
	}
	sw := &sim.Switch{Hostname: "sw", RunningConfig: string(text), Grammar: fastiron.Grammar(), Notes: true}
	target := listen(t, sw, sim.SSHOptions{User: "admin", Password: "pw", IdleTimeout: idle})
	dir := t.TempDir()
	secrets := switchSecrets(t, "pw\n")
	record := filepath.Join(dir, "transcripts")
	c := start(t, options{
		places: kitaccess.Flags{Insecure: true, Secrets: secrets},
		reach: reach.Flags{
			Target:         reach.Hop{Addr: target.Addr(), User: "admin", Password: switchPasswordKey, HostKey: authorizedKey(target.HostKey())},
			CommandTimeout: 5 * time.Second,
		},
		reread: time.Hour,
		guard:  10 * time.Minute,
		record: record,
	}, nil)
	getHostname(t, c)
	time.Sleep(2 * idle)
	if _, err := c.Set(t.Context(), &gpb.SetRequest{Delete: []*gpb.Path{gnmitest.Path("/fastiron/lldp")}}); err != nil {
		t.Fatal(err)
	}
	if files, err := transcript.Files(record); err != nil || len(files) != 2 {
		t.Errorf("transcripts %v, %v; want two sessions", files, err)
	}
	if _, pending := sw.Reload(); pending {
		t.Error("a reload is left scheduled")
	}
}
