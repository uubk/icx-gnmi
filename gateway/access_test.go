package gateway

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	gpb "github.com/openconfig/gnmi/proto/gnmi"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	kitaccess "github.com/uubk/gnxi-kit/access"
	"github.com/uubk/gnxi-kit/auth"
	"github.com/uubk/gnxi-kit/gnmitest"
	"github.com/uubk/gnxi-kit/store"
	"github.com/uubk/icx-gnmi/fastiron"
	"github.com/uubk/icx-gnmi/reach"
	"github.com/uubk/icx-gnmi/sim"
)

// Secrets of the tests; none may appear in a log or an error.
const (
	tokenRead    = "tok-read-1c9e44b0"
	tokenWrite   = "tok-write-8a03f6d2"
	tokenHashed  = "tok-hashed-55e1a7c9"
	tokenExpired = "tok-expired-2b7d90ee"
	tokenUnknown = "tok-unknown-6f4c1d38"
	passAlice    = "alice-pw-93ab"
	passWrong    = "wrong-pw-17cd"
)

var accessSecrets = []string{tokenRead, tokenWrite, tokenHashed, tokenExpired, tokenUnknown, passAlice, passWrong}

// credentialsFile writes a secrets directory whose credentials are those of
// credentialsText.
func credentialsFile(t *testing.T, lines ...string) string {
	t.Helper()
	return secretsWith(t, credentialsText(lines...))
}

// credentialsText is credentials with a caller of each kind, and the lines.
func credentialsText(lines ...string) string {
	sum := sha256.Sum256([]byte(tokenHashed))
	all := append([]string{
		"# kind name role secret",
		"token telegraf read-only " + tokenRead,
		"token ansible read-write " + tokenWrite,
		"token hashed read-only sha256:" + hex.EncodeToString(sum[:]),
		"token old read-write " + tokenExpired + " expires=2020-01-01T00:00:00Z",
		"password alice read-write " + passAlice,
	}, lines...)
	return strings.Join(all, "\n") + "\n"
}

// secretsWith writes a secrets directory whose credentials are text.
func secretsWith(t *testing.T, text string) string {
	t.Helper()
	dir := t.TempDir()
	writeSecret(t, dir, kitaccess.CredentialsKey, text)
	return dir
}

// switchPasswordKey names the password of the switches of the tests in
// their secrets.
const switchPasswordKey = "password"

// switchSecrets writes a secrets directory with the password of the
// switches.
func switchSecrets(t *testing.T, password string) string {
	t.Helper()
	dir := t.TempDir()
	writeSecret(t, dir, switchPasswordKey, password)
	return dir
}

// writeSecret writes the secret of the name to the secrets directory dir.
func writeSecret(t *testing.T, dir, name, value string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0o600); err != nil {
		t.Fatal(err)
	}
}

// metadataCreds sends its pairs as the metadata of each call.
type metadataCreds map[string]string

func (m metadataCreds) GetRequestMetadata(context.Context, ...string) (map[string]string, error) {
	return m, nil
}

func (metadataCreds) RequireTransportSecurity() bool { return false }

func bearerToken(token string) metadataCreds {
	return metadataCreds{"authorization": "Bearer " + token}
}

func userPassword(user, password string) metadataCreds {
	return metadataCreds{"username": user, "password": password}
}

// client is how a client of a test calls: with a certificate, with
// metadata, with both or with neither.
type client struct {
	name string
	cert *tls.Certificate
	md   metadataCreds
	// want are the codes of Capabilities, Get, a STREAM Subscribe and Set.
	want [4]codes.Code
}

// What a caller gets by its role. The gateway of these tests serves a file,
// which a Set that is let in finds read-only.
var (
	readWrite  = [4]codes.Code{codes.OK, codes.OK, codes.OK, codes.Unimplemented}
	readOnly   = [4]codes.Code{codes.OK, codes.OK, codes.OK, codes.PermissionDenied}
	noRole     = [4]codes.Code{codes.PermissionDenied, codes.PermissionDenied, codes.PermissionDenied, codes.PermissionDenied}
	unknown    = [4]codes.Code{codes.Unauthenticated, codes.Unauthenticated, codes.Unauthenticated, codes.Unauthenticated}
	noTLS      = [4]codes.Code{codes.Unavailable, codes.Unavailable, codes.Unavailable, codes.Unavailable}
	rpcNames   = [4]string{"Capabilities", "Get", "Subscribe", "Set"}
	lldpDelete = &gpb.SetRequest{Delete: []*gpb.Path{gnmitest.Path("/fastiron/lldp")}}
)

// calls makes the four calls of gNMI and returns the error of each.
func calls(t *testing.T, c gpb.GNMIClient) [4]error {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var errs [4]error
	_, errs[0] = c.Capabilities(ctx, &gpb.CapabilityRequest{})
	// The configuration file is read within a moment of the start.
	for {
		_, errs[1] = c.Get(ctx, &gpb.GetRequest{Path: []*gpb.Path{gnmitest.Path("/fastiron/hostname")}, Encoding: gpb.Encoding_JSON_IETF})
		if !strings.Contains(status.Convert(errs[1]).Message(), "no configuration is loaded") || ctx.Err() != nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	sub, err := c.Subscribe(ctx)
	if err == nil {
		err = sub.Send(&gpb.SubscribeRequest{Request: &gpb.SubscribeRequest_Subscribe{Subscribe: &gpb.SubscriptionList{
			Mode:         gpb.SubscriptionList_STREAM,
			Subscription: []*gpb.Subscription{{Path: gnmitest.Path("/fastiron/hostname")}},
		}}})
	}
	if err == nil || err == io.EOF {
		// The initial value, then the end of the initial data.
		for range 2 {
			if _, err = sub.Recv(); err != nil {
				break
			}
		}
	}
	errs[2] = err
	_, errs[3] = c.Set(ctx, lldpDelete)
	return errs
}

// dial returns a client of the target of the gateway at addr that trusts
// roots, nil for a gateway without TLS.
func dial(t *testing.T, addr, target string, roots *x509.CertPool, c client) gpb.GNMIClient {
	t.Helper()
	creds := insecure.NewCredentials()
	if roots != nil {
		cfg := &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
		if c.cert != nil {
			cfg.Certificates = []tls.Certificate{*c.cert}
		}
		creds = credentials.NewTLS(cfg)
	}
	opts := append(gnmitest.Targeted(target, auth.TargetKey), grpc.WithTransportCredentials(creds))
	if c.md != nil {
		opts = append(opts, grpc.WithPerRPCCredentials(c.md))
	}
	conn, err := grpc.NewClient(addr, opts...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return gpb.NewGNMIClient(conn)
}

func debugLog(w io.Writer) *slog.Logger {
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

// Each way to authenticate alone, both together, and none: who is let in to
// which call, and that no secret is logged or sent back.
func TestAccess(t *testing.T) {
	p := newPKI(t)
	ops, viewer := p.ca.issue(t, "ops", false), p.ca.issue(t, "viewer", false)
	stranger := p.other.issue(t, "ops", false)
	secure := options{config: captureFile, poll: time.Hour, places: kitaccess.Flags{TLS: p.tls, Settings: t.TempDir(), Secrets: t.TempDir()}}
	with := func(change func(o *options)) options {
		o := secure
		change(&o)
		return o
	}
	certs := secretsWith(t, "cert ops read-write\n")
	cases := []struct {
		name    string
		o       options
		clients []client
		// logged is part of what the gateway logs at its start.
		logged string
	}{
		{
			name: "certificates named in a file",
			o:    with(func(o *options) { o.places.TLS, o.places.CertRole, o.places.Secrets = p.tlsCA, auth.ReadOnly, certs }),
			clients: []client{
				{name: "a named certificate", cert: &ops, want: readWrite},
				{name: "a certificate of the default role", cert: &viewer, want: readOnly},
				{name: "no certificate", want: unknown},
				// A client sends no certificate of a CA the gateway does not
				// name where none is required.
				{name: "a certificate of another CA", cert: &stranger, want: unknown},
				{name: "a token without a certificate", md: bearerToken(tokenWrite), want: unknown},
				{name: "a token beside a certificate", cert: &ops, md: bearerToken(tokenWrite), want: unknown},
			},
		},
		{
			name: "certificates without a file",
			o:    with(func(o *options) { o.places.TLS, o.places.CertRole = p.tlsCA, auth.ReadWrite }),
			clients: []client{
				{name: "a certificate", cert: &viewer, want: readWrite},
				{name: "a certificate and a token nobody asks for", cert: &viewer, md: bearerToken(tokenUnknown), want: readWrite},
				{name: "no certificate", want: noTLS},
				{name: "a certificate of another CA", cert: &stranger, want: noTLS},
			},
		},
		{
			name: "tokens",
			o:    with(func(o *options) { o.places.Secrets = credentialsFile(t) }),
			clients: []client{
				{name: "no token", want: unknown},
				{name: "a read-only token", md: bearerToken(tokenRead), want: readOnly},
				{name: "a read-write token", md: bearerToken(tokenWrite), want: readWrite},
				{name: "a token kept as its hash", md: bearerToken(tokenHashed), want: readOnly},
				{name: "an unknown token", md: bearerToken(tokenUnknown), want: unknown},
				{name: "an expired token", md: bearerToken(tokenExpired), want: unknown},
				{name: "a user and password", md: userPassword("alice", passAlice), want: readWrite},
				{name: "a wrong password", md: userPassword("alice", passWrong), want: unknown},
				{name: "a token as a password", md: userPassword("ansible", tokenWrite), want: unknown},
				{name: "a certificate nobody asks for", cert: &ops, want: unknown},
			},
		},
		{
			name: "certificates and tokens",
			o: with(func(o *options) {
				o.places.TLS, o.places.Secrets = p.tlsCA, credentialsFile(t, "cert ops read-write")
			}),
			clients: []client{
				{name: "a named certificate", cert: &ops, want: readWrite},
				{name: "a certificate no line names", cert: &viewer, want: noRole},
				{name: "a token", md: bearerToken(tokenRead), want: readOnly},
				{name: "a token beside a certificate no line names", cert: &viewer, md: bearerToken(tokenWrite), want: readWrite},
				{name: "a read-only token beside a read-write certificate", cert: &ops, md: bearerToken(tokenRead), want: readOnly},
				{name: "an unknown token beside a named certificate", cert: &ops, md: bearerToken(tokenUnknown), want: unknown},
				{name: "neither", want: unknown},
				{name: "a certificate of another CA", cert: &stranger, want: unknown},
				{name: "a token beside a certificate of another CA", cert: &stranger, md: bearerToken(tokenWrite), want: readWrite},
			},
		},
		{
			name: "tokens over certificates that are required",
			o: with(func(o *options) {
				o.places.TLS, o.places.CertRole, o.places.Secrets, o.places.RequireCert = p.tlsCA, auth.ReadOnly, credentialsFile(t), true
			}),
			clients: []client{
				{name: "a token without a certificate", md: bearerToken(tokenWrite), want: noTLS},
				{name: "a token beside a certificate of another CA", cert: &stranger, md: bearerToken(tokenWrite), want: noTLS},
				{name: "a token beside a certificate", cert: &viewer, md: bearerToken(tokenWrite), want: readWrite},
				{name: "a certificate alone", cert: &viewer, want: readOnly},
			},
		},
		{
			name: "tokens without TLS",
			o:    options{config: captureFile, poll: time.Hour, places: kitaccess.Flags{Insecure: true, Secrets: credentialsFile(t)}},
			clients: []client{
				{name: "no token", want: unknown},
				{name: "a read-only token", md: bearerToken(tokenRead), want: readOnly},
				{name: "a user and password", md: userPassword("alice", passAlice), want: readWrite},
			},
			logged: "tokens and passwords cross in clear text",
		},
		{
			name:    "no authentication",
			o:       options{config: captureFile, poll: time.Hour, places: kitaccess.Flags{Insecure: true}},
			clients: []client{{name: "anyone", want: readWrite}, {name: "a token nobody asks for", md: bearerToken(tokenUnknown), want: readWrite}},
			logged:  "serving without authentication",
		},
		{
			name:    "TLS without authentication",
			o:       secure,
			clients: []client{{name: "anyone", want: readWrite}},
			logged:  "serving without authentication",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var log syncLog
			lis, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			serving(t, c.o, listeners{gnmi: lis}, debugLog(&log))
			var roots *x509.CertPool
			if !c.o.places.Insecure {
				roots = p.ca.pool()
			}
			for _, cl := range c.clients {
				errs := calls(t, dial(t, lis.Addr().String(), fixtureName(c.o), roots, cl))
				for i, err := range errs {
					if status.Code(err) != cl.want[i] {
						t.Errorf("%s, %s: %v; want %v", cl.name, rpcNames[i], err, cl.want[i])
					}
					for _, s := range accessSecrets {
						if err != nil && strings.Contains(err.Error(), s) {
							t.Errorf("%s, %s: the error holds a secret: %v", cl.name, rpcNames[i], err)
						}
					}
				}
			}
			if !strings.Contains(log.String(), c.logged) {
				t.Errorf("the log lacks %q:\n%s", c.logged, log.String())
			}
			if c.logged == "" && strings.Contains(log.String(), "without authentication") {
				t.Errorf("the log warns of no authentication:\n%s", log.String())
			}
			for _, s := range accessSecrets {
				if strings.Contains(log.String(), s) {
					t.Errorf("the log holds the secret %q", s)
				}
			}
		})
	}
}

// A TLS handshake refused for the client certificate is counted and
// logged: one without the certificate the gateway requires, and one with a
// certificate of another CA.
func TestHandshakeRefused(t *testing.T) {
	p := newPKI(t)
	stranger := p.other.issue(t, "ops", false)
	l := listeners{}
	var err error
	if l.gnmi, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	if l.metrics, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	var log syncLog
	serving(t, options{config: captureFile, poll: time.Hour, places: kitaccess.Flags{TLS: p.tlsCA, CertRole: auth.ReadOnly}},
		l, debugLog(&log))
	for _, cert := range []*tls.Certificate{nil, &stranger} {
		cfg := &tls.Config{RootCAs: p.ca.pool(), MinVersion: tls.VersionTLS12, NextProtos: []string{"h2"},
			GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
				if cert == nil {
					return &tls.Certificate{}, nil
				}
				return cert, nil
			}}
		conn, err := tls.Dial("tcp", l.gnmi.Addr().String(), cfg)
		if err == nil {
			// Under TLS 1.3 the server refuses the certificate after the
			// client's handshake ends: the refusal is the first read.
			_, err = conn.Read(make([]byte, 1))
			conn.Close()
		}
		if err == nil {
			t.Fatalf("a handshake with the certificate %v was taken", cert != nil)
		}
	}
	await(t, l.metrics.Addr().String(), "the refusals are not counted", func(text string) bool {
		none, _ := sample(text, `icx_gnmi_auth_failures_total{target="",method="none",reason="unauthenticated"}`)
		bad, _ := sample(text, `icx_gnmi_auth_failures_total{target="",method="certificate",reason="unauthenticated"}`)
		return none == 1 && bad == 1
	})
	if got := strings.Count(log.String(), "TLS handshake refused for the client certificate"); got != 2 {
		t.Errorf("%d handshakes refused in the log; want 2:\n%s", got, log.String())
	}
}

// What the gateway refuses to start with.
func TestAccessRefused(t *testing.T) {
	tlsDir, tlsCA := t.TempDir(), newPKI(t).tlsCA
	creds := credentialsFile(t)
	settings := filepath.Dir(targetsFile(t, nil, object{flagName: captureName, flagConfig: captureFile}))
	secured := "-tls " + tlsDir + " "
	withCA := "-tls " + tlsCA + " "
	secrets := "-secrets " + creds + " "
	flags := []struct{ args, err string }{
		{withCA + "-client-cert-role read-only", ""},
		{withCA + secrets + "-client-cert-role read-only -require-client-cert -metrics-listen :9100", ""},
		{secured + secrets, ""},
		{"-insecure -tls " + tlsCA, "-insecure excludes"},
		{"", "TLS needs -tls"},
		{secured + "-client-cert-role read-only", "-client-cert-role needs the CAs"},
		{withCA + "-client-cert-role root", "the roles are read-only, read-write and admin"},
		{withCA + "-client-cert-role read-only -require-client-cert", "-require-client-cert is for"},
		{secured + secrets + "-require-client-cert", "-require-client-cert is for"},
		{"-insecure " + secrets, ""},
		{"-insecure " + secrets + "-listen :9339", "in clear text"},
		{"-insecure " + secrets + "-listen 0.0.0.0:9339", "in clear text"},
		{"-insecure " + secrets + "-listen 192.0.2.1:9339", "in clear text"},
		{"-insecure " + secrets + "-listen localhost:9339", "in clear text"},
		{"-insecure " + secrets + "-listen 127.0.0.1:9339", ""},
		{"-insecure " + secrets + "-listen [::1]:9339", ""},
		{"-insecure " + secrets + "-allow-cleartext-credentials", ""},
		{"-insecure -allow-cleartext-credentials", "-allow-cleartext-credentials is for"},
		{secured + secrets + "-allow-cleartext-credentials", "-allow-cleartext-credentials is for"},
		{secured + "-secrets configmap:gw", "a ConfigMap"},
		{"-tls configmap:gw", "a ConfigMap"},
		// Without authentication the gateway serves the host alone.
		{"-insecure", ""},
		{secured, ""},
		{"-insecure -listen 127.0.0.1:9339", ""},
		{secured + "-listen [::1]:9339", ""},
		{secured + "-listen 127.9.9.9:1", ""},
		{"-insecure -listen :9339", "without authentication"},
		{secured + "-listen :9339", "without authentication"},
		{secured + "-listen 0.0.0.0:9339", "without authentication"},
		{secured + "-listen [::]:9339", "without authentication"},
		{secured + "-listen 192.0.2.1:9339", "without authentication"},
		{secured + "-listen localhost:9339", "without authentication"},
		{secured + "-listen 9339", "without authentication"},
		{secured + "-listen :9339 " + secrets, ""},
		{withCA + "-listen :9339 -client-cert-role admin", ""},
		{withCA + "-listen 192.0.2.1:9339 -client-cert-role read-only " + secrets, ""},
	}
	for _, c := range flags {
		args := c.args
		if !strings.Contains(args, "-secrets ") {
			args += " -secrets " + t.TempDir()
		}
		o, err := parseFlags(t.Context(), append([]string{"-settings", settings}, strings.Fields(args)...), io.Discard)
		if err == nil {
			_, err = newAccess(t.Context(), o, nil, func(context.Context, auth.Call) {}, slog.New(slog.DiscardHandler))
		}
		if c.err == "" && err != nil || c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)) {
			t.Errorf("%q: %v; want %q", c.args, err, c.err)
		}
	}
	// Where no address is given the gateway listens on the host alone.
	if o, err := parseFlags(t.Context(), []string{"-settings", settings, "-secrets", t.TempDir(), "-insecure"}, io.Discard); err != nil || !kitaccess.Loopback(o.places.Listen) || o.metricsListen != "" {
		t.Errorf("without -listen the gateway listens on %q and serves metrics on %q, %v", o.places.Listen, o.metricsListen, err)
	}

	p := newPKI(t)
	// file is a TLS directory with the key of the name alone.
	file := func(name, text string) string {
		dir := t.TempDir()
		writeSecret(t, dir, name, text)
		return dir
	}
	secure := options{config: captureFile, poll: time.Hour, places: kitaccess.Flags{TLS: p.tls, Settings: t.TempDir(), Secrets: t.TempDir()}}
	files := []struct {
		name   string
		change func(o *options)
		err    string
	}{
		{"credentials without a line", func(o *options) { o.places.Secrets = secretsWith(t, "# nobody\n") }, "hold no line"},
		{"a line in error", func(o *options) { o.places.Secrets = secretsWith(t, "token a read-only\n") }, "line 1"},
		{"cert lines without a CA", func(o *options) { o.places.Secrets = secretsWith(t, "cert ops read-write\n") }, "need the CAs ca.crt"},
		{"a CA and no role for a certificate", func(o *options) { o.places.TLS = p.tlsCA }, "no certificate has a role"},
		{"a CA, tokens and no role for a certificate", func(o *options) { o.places.TLS, o.places.Secrets = p.tlsCA, credentialsFile(t) }, "no certificate has a role"},
		{"a CA without a certificate", func(o *options) { o.places.TLS, o.places.CertRole = file(store.CAKey, "nothing\n"), auth.ReadOnly }, "ca.crt"},
		{"a certificate without its key", func(o *options) { o.places.TLS = file(store.TLSCertKey, "nothing\n") }, "go together"},
	}
	for _, c := range files {
		o := secure
		c.change(&o)
		lis, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		o.places.Listen = lis.Addr().String()
		if o.at, err = o.places.Open(); err == nil {
			err = serve(t.Context(), listeners{gnmi: lis}, o, slog.New(slog.DiscardHandler))
		}
		if err == nil || !strings.Contains(err.Error(), c.err) {
			t.Errorf("%s: %v; want %q", c.name, err, c.err)
		}
		if _, err := net.Dial("tcp", lis.Addr().String()); err == nil {
			t.Errorf("%s: the gateway still listens", c.name)
		}
	}
}

// A Set is logged with who made it.
func TestSetNamesCaller(t *testing.T) {
	text, err := os.ReadFile(captureFile)
	if err != nil {
		t.Fatal(err)
	}
	sw := &sim.Switch{Hostname: "sw", RunningConfig: string(text), Grammar: fastiron.Grammar(), Notes: true}
	target := listen(t, sw, sim.SSHOptions{User: "admin", Password: "pw"})
	secrets := credentialsFile(t)
	writeSecret(t, secrets, switchPasswordKey, "pw\n")
	var log syncLog
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	serving(t, options{
		places: kitaccess.Flags{Insecure: true, Secrets: secrets},
		reach: reach.Flags{
			Target:         reach.Hop{Addr: target.Addr(), User: "admin", Password: switchPasswordKey, HostKey: authorizedKey(target.HostKey())},
			CommandTimeout: 5 * time.Second,
		},
		reread: time.Hour,
	}, listeners{gnmi: lis}, debugLog(&log))
	ansible := dial(t, lis.Addr().String(), target.Addr(), nil, client{md: bearerToken(tokenWrite)})
	alice := dial(t, lis.Addr().String(), target.Addr(), nil, client{md: userPassword("alice", passAlice)})
	telegraf := dial(t, lis.Addr().String(), target.Addr(), nil, client{md: bearerToken(tokenRead)})
	getHostname(t, ansible)

	if _, err := telegraf.Set(t.Context(), lldpDelete); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("Set with a read-only token: %v", err)
	}
	if len(sw.Lines()) != 0 {
		t.Fatalf("a Set that was refused typed %v", sw.Lines())
	}
	if _, err := ansible.Set(t.Context(), lldpDelete); err != nil {
		t.Fatal(err)
	}
	if _, err := alice.Set(t.Context(), &gpb.SetRequest{Update: []*gpb.Update{{Path: gnmitest.Path("/fastiron/lldp/run"),
		Val: &gpb.TypedValue{Value: &gpb.TypedValue_BoolVal{BoolVal: true}}}}}); err != nil {
		t.Fatal(err)
	}
	var applying, holds []string
	for _, line := range strings.Split(log.String(), "\n") {
		switch {
		case strings.Contains(line, "applying a change"):
			applying = append(applying, line)
		case strings.Contains(line, "the switch holds the change"):
			holds = append(holds, line)
		}
	}
	for _, lines := range [][]string{applying, holds} {
		if len(lines) != 2 || !strings.Contains(lines[0], "by=ansible auth=token") || !strings.Contains(lines[1], "by=alice auth=password") {
			t.Errorf("the Sets are logged as %q; want one by ansible, then one by alice", lines)
		}
	}
	if !strings.Contains(log.String(), `msg="call refused" rpc=/gnmi.gNMI/Set by=telegraf method=token`) {
		t.Errorf("the refused Set is not logged with its caller:\n%s", log.String())
	}
	for _, s := range accessSecrets {
		if strings.Contains(log.String(), s) {
			t.Errorf("the log holds the secret %q", s)
		}
	}
}
