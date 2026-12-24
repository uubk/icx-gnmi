package gateway

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"log/slog"
	"math/big"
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
	apb "github.com/openconfig/gnsi/acctz"
	azpb "github.com/openconfig/gnsi/authz"
	cpb "github.com/openconfig/gnsi/certz"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/prototext"
	"google.golang.org/protobuf/types/known/timestamppb"

	kitaccess "github.com/uubk/gnxi-kit/v2/access"
	"github.com/uubk/gnxi-kit/v2/auth"
	"github.com/uubk/gnxi-kit/v2/cli/reach"
	"github.com/uubk/gnxi-kit/v2/gnmitest"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

// presented is what the gateway at addr presents in a new handshake: its
// certificate and the subjects of the CAs it trusts for client
// certificates.
func presented(t *testing.T, addr string) (*x509.Certificate, [][]byte) {
	t.Helper()
	var cas [][]byte
	conn, err := tls.Dial("tcp", addr, &tls.Config{InsecureSkipVerify: true, //nolint:gosec // the test reads what is presented
		GetClientCertificate: func(r *tls.CertificateRequestInfo) (*tls.Certificate, error) {
			cas = r.AcceptableCAs
			return &tls.Certificate{}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	return conn.ConnectionState().PeerCertificates[0], cas
}

// sign is a server certificate for the loopback address the authority
// issues for the PEM of a CSR.
func sign(t *testing.T, a testkit.Authority, csrPEM []byte) ([]byte, *x509.Certificate) {
	t.Helper()
	b, _ := pem.Decode(csrPEM)
	if b == nil {
		t.Fatalf("no PEM in %q", csrPEM)
	}
	csr, err := x509.ParseCertificateRequest(b.Bytes)
	if err != nil || csr.CheckSignature() != nil {
		t.Fatalf("the CSR: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: csr.Subject, IPAddresses: csr.IPAddresses,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, a.Cert, csr.PublicKey, a.Key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), cert
}

// fileGateway serves the capture file over the TLS of p.TLSCA, with client
// certificates of the role read-only, the credentials of credentialsFile and
// gNSI, its secrets and settings in dir, and returns its address. clientCA
// false serves the TLS of p.TLS, which starts without client CAs.
func fileGateway(t *testing.T, p testkit.PKI, dir string, clientCA ...bool) string {
	t.Helper()
	secrets := filepath.Join(dir, "secrets")
	if _, err := os.Stat(secrets); err != nil {
		if err := os.Rename(credentialsFile(t, "token root admin "+tokenAdmin), secrets); err != nil {
			t.Fatal(err)
		}
	}
	settings := filepath.Join(dir, "settings")
	if err := os.MkdirAll(settings, 0700); err != nil {
		t.Fatal(err)
	}
	writeSecret(t, settings, gatewayKey, `{"gateway":{"target":[{"name":"lab","config":"`+captureFile+`"}]}}`)
	args := []string{"-tls", p.TLSCA, "-client-cert-role", "read-only"}
	if len(clientCA) > 0 && !clientCA[0] {
		args = []string{"-tls", p.TLS, "-client-cert-role", "read-only"}
	}
	o, err := kit.ParseFlags(t.Context(), Kind(), append(args, "-secrets", secrets, "-settings", filepath.Join(dir, "settings")), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	serving(t, o, kit.Listeners{GNMI: lis}, slog.New(slog.DiscardHandler))
	return lis.Addr().String()
}

// An unauthenticated loopback gateway still serves gNSI over TLS.
func TestGNSILoopback(t *testing.T) {
	p := testkit.NewPKI(t)
	dir := t.TempDir()
	settings, secrets := filepath.Join(dir, "settings"), filepath.Join(dir, "secrets")
	for _, d := range []string{settings, secrets} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeSecret(t, settings, gatewayKey, `{"gateway":{"target":[{"name":"lab","config":"`+captureFile+`"}]}}`)
	o, err := kit.ParseFlags(t.Context(), Kind(), []string{"-tls", p.TLS, "-settings", settings, "-secrets", secrets}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	serving(t, o, kit.Listeners{GNMI: lis}, slog.New(slog.DiscardHandler))
	conn, err := grpc.NewClient(lis.Addr().String(), testkit.TLSDial(p.CA.Pool()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	if _, err := azpb.NewAuthzClient(conn).Get(t.Context(), &azpb.GetRequest{}); err != nil {
		t.Errorf("Authz Get: %v", err)
	}
	profiles, err := cpb.NewCertzClient(conn).GetProfileList(t.Context(), &cpb.GetProfileListRequest{})
	if err != nil || len(profiles.GetSslProfileIds()) != 1 || profiles.GetSslProfileIds()[0] != "system_default_profile" {
		t.Errorf("Certz profiles: %v, %v", profiles, err)
	}
}

// A rotation is served at once, taken back without a Finalize, and kept
// over a restart with one: the server certificate from a CSR the gateway
// made, and the CAs it trusts for client certificates.
func TestCertz(t *testing.T) {
	const profile = "system_default_profile"
	p := testkit.NewPKI(t)
	dir := t.TempDir()
	addr := fileGateway(t, p, dir)
	conn, err := grpc.NewClient(addr, append(gnmitest.Targeted(captureName, auth.TargetKey), grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{RootCAs: p.CA.Pool()})))...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	c := cpb.NewCertzClient(conn)
	admin := by(t.Context(), tokenAdmin)
	original, _ := presented(t, addr)

	if got, err := c.GetProfileList(by(t.Context(), tokenRead), &cpb.GetProfileListRequest{}); err != nil || len(got.GetSslProfileIds()) != 1 || got.GetSslProfileIds()[0] != profile {
		t.Errorf("GetProfileList: %v, %v", got, err)
	}
	for suite, want := range map[cpb.CSRSuite]bool{
		cpb.CSRSuite_CSRSUITE_X509_KEY_TYPE_ECDSA_PRIME256V1_SIGNATURE_ALGORITHM_SHA_2_256: true,
		cpb.CSRSuite_CSRSUITE_X509_KEY_TYPE_EDDSA_ED25519:                                  true,
		cpb.CSRSuite_CSRSUITE_CIPHER_UNSPECIFIED:                                           false,
	} {
		got, err := c.CanGenerateCSR(admin, &cpb.CanGenerateCSRRequest{Params: &cpb.CSRParams{CsrSuite: suite, CommonName: "gateway"}})
		if err != nil || got.GetCanGenerate() != want {
			t.Errorf("CanGenerateCSR(%v) = %v, %v; want %t", suite, got, err, want)
		}
	}
	if _, err := c.DeleteProfile(admin, &cpb.DeleteProfileRequest{SslProfileId: profile}); status.Code(err) != codes.FailedPrecondition {
		t.Errorf("DeleteProfile of the server's profile: %v", err)
	}
	if s, err := c.Rotate(by(t.Context(), tokenRead)); err == nil {
		if _, err := s.Recv(); status.Code(err) != codes.PermissionDenied {
			t.Errorf("Rotate by read-only: %v", err)
		}
	}

	// exchange sends req for the profile and returns the answer.
	exchange := func(s cpb.Certz_RotateClient, req *cpb.RotateCertificateRequest) (*cpb.RotateCertificateResponse, error) {
		req.SslProfileId = profile
		if err := s.Send(req); err != nil {
			return nil, err
		}
		return s.Recv()
	}
	csr := &cpb.RotateCertificateRequest{RotateRequest: &cpb.RotateCertificateRequest_GenerateCsr{GenerateCsr: &cpb.GenerateCSRRequest{
		Params: &cpb.CSRParams{CsrSuite: cpb.CSRSuite_CSRSUITE_X509_KEY_TYPE_ECDSA_PRIME256V1_SIGNATURE_ALGORITHM_SHA_2_256,
			CommonName: "gateway", San: &cpb.V3ExtensionSAN{Ips: []string{"127.0.0.1"}}}}}}
	upload := func(force bool, entities ...*cpb.Entity) *cpb.RotateCertificateRequest {
		return &cpb.RotateCertificateRequest{ForceOverwrite: force, RotateRequest: &cpb.RotateCertificateRequest_Certificates{
			Certificates: &cpb.UploadRequest{Entities: entities}}}
	}
	finalize := &cpb.RotateCertificateRequest{RotateRequest: &cpb.RotateCertificateRequest_FinalizeRotation{FinalizeRotation: &cpb.FinalizeRequest{}}}
	// rotated uploads a certificate of version from a CSR the gateway makes,
	// and returns the certificate.
	rotated := func(s cpb.Certz_RotateClient, version string) *x509.Certificate {
		t.Helper()
		resp, err := exchange(s, csr)
		if err != nil {
			t.Fatalf("GenerateCSR: %v", err)
		}
		certPEM, cert := sign(t, p.CA, resp.GetGeneratedCsr().GetCertificateSigningRequest().GetCertificateSigningRequest())
		chain := &cpb.Entity{Version: version, CreatedOn: uint64(time.Now().Unix()), Entity: &cpb.Entity_CertificateChain{CertificateChain: &cpb.CertificateChain{
			Certificate: &cpb.Certificate{Type: cpb.CertificateType_CERTIFICATE_TYPE_X509, Encoding: cpb.CertificateEncoding_CERTIFICATE_ENCODING_PEM,
				CertificateType: &cpb.Certificate_RawCertificate{RawCertificate: certPEM},
				PrivateKeyType:  &cpb.Certificate_KeySource_{KeySource: cpb.Certificate_KEY_SOURCE_GENERATED}}}}}
		if _, err := exchange(s, upload(false, chain)); err != nil {
			t.Fatalf("upload: %v", err)
		}
		return cert
	}

	// Without a Finalize the upload is served, then taken back.
	s, err := c.Rotate(admin)
	if err != nil {
		t.Fatal(err)
	}
	tried := rotated(s, "v2")
	if got, _ := presented(t, addr); !got.Equal(tried) {
		t.Error("an upload is not served before the Finalize")
	}
	// One rotation runs at a time.
	other, err := c.Rotate(admin)
	if err == nil {
		_, err = exchange(other, csr)
	}
	if status.Code(err) != codes.Unavailable {
		t.Errorf("a second rotation: %v; want Unavailable", err)
	}
	if err := s.CloseSend(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Recv(); status.Code(err) != codes.Aborted {
		t.Errorf("a rotation without Finalize: %v; want Aborted", err)
	}
	if got, _ := presented(t, addr); !got.Equal(original) {
		t.Error("an upload without Finalize stays served")
	}
	if _, err := os.Stat(filepath.Join(dir, "secrets", "certz.json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("an upload without Finalize is kept: %v", err)
	}

	// With a Finalize it stays, and a version is not taken twice.
	s, err = c.Rotate(admin)
	if err != nil {
		t.Fatal(err)
	}
	kept := rotated(s, "v2")
	if _, err := exchange(s, finalize); !errors.Is(err, io.EOF) {
		t.Fatalf("Finalize: %v", err)
	}
	if got, _ := presented(t, addr); !got.Equal(kept) {
		t.Error("the finalized certificate is not served")
	}
	if fi, err := os.Stat(filepath.Join(dir, "secrets", "certz.json")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("the kept file: %v, %v", fi, err)
	}
	s, err = c.Rotate(admin)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := exchange(s, csr)
	if err != nil {
		t.Fatal(err)
	}
	certPEM, _ := sign(t, p.CA, resp.GetGeneratedCsr().GetCertificateSigningRequest().GetCertificateSigningRequest())
	again := &cpb.Entity{Version: "v2", Entity: &cpb.Entity_CertificateChain{CertificateChain: &cpb.CertificateChain{
		Certificate: &cpb.Certificate{Type: cpb.CertificateType_CERTIFICATE_TYPE_X509, Encoding: cpb.CertificateEncoding_CERTIFICATE_ENCODING_PEM,
			CertificateType: &cpb.Certificate_RawCertificate{RawCertificate: certPEM},
			PrivateKeyType:  &cpb.Certificate_KeySource_{KeySource: cpb.Certificate_KEY_SOURCE_GENERATED}}}}}
	if _, err := exchange(s, upload(false, again)); status.Code(err) != codes.AlreadyExists {
		t.Errorf("an upload of the version served: %v; want AlreadyExists", err)
	}

	// A trust bundle replaces the CAs of client certificates.
	s, err = c.Rotate(admin)
	if err != nil {
		t.Fatal(err)
	}
	bundle := &cpb.Entity{Version: "ca2", Entity: &cpb.Entity_TrustBundle{TrustBundle: &cpb.CertificateChain{
		Certificate: &cpb.Certificate{Type: cpb.CertificateType_CERTIFICATE_TYPE_X509, Encoding: cpb.CertificateEncoding_CERTIFICATE_ENCODING_DER,
			CertificateType: &cpb.Certificate_RawCertificate{RawCertificate: p.Other.Cert.Raw}}}}}
	if _, err := exchange(s, upload(false, bundle)); err != nil {
		t.Fatalf("upload of a trust bundle: %v", err)
	}
	if _, err := exchange(s, finalize); !errors.Is(err, io.EOF) {
		t.Fatalf("Finalize: %v", err)
	}
	trusts := func(cas [][]byte, a testkit.Authority) bool {
		for _, ca := range cas {
			if bytes.Equal(ca, a.Cert.RawSubject) {
				return true
			}
		}
		return false
	}
	if got, cas := presented(t, addr); !got.Equal(kept) || !trusts(cas, p.Other) || trusts(cas, p.CA) {
		t.Errorf("after the trust bundle: certificate kept %t, CAs %q", got.Equal(kept), cas)
	}

	// A restart serves what was finalized.
	if got, cas := presented(t, fileGateway(t, p, dir)); !got.Equal(kept) || !trusts(cas, p.Other) {
		t.Errorf("after a restart: certificate kept %t, CAs %q", got.Equal(kept), cas)
	}

	// Refused: a certificate not valid now, one not for a server, and a
	// trust bundle of no CA.
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	expiredDER, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{SerialNumber: big.NewInt(7), IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
		NotBefore: time.Now().Add(-2 * time.Hour), NotAfter: time.Now().Add(-time.Hour), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}},
		p.CA.Cert, &key.PublicKey, p.CA.Key)
	if err != nil {
		t.Fatal(err)
	}
	weak, err := rsa.GenerateKey(rand.Reader, 1024) //nolint:gosec // the weak key a rotation refuses
	if err != nil {
		t.Fatal(err)
	}
	weakKey, err := x509.MarshalPKCS8PrivateKey(weak)
	if err != nil {
		t.Fatal(err)
	}
	weakDER, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{SerialNumber: big.NewInt(8), IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}},
		p.CA.Cert, &weak.PublicKey, p.CA.Key)
	if err != nil {
		t.Fatal(err)
	}
	clientCert := p.CA.Issue(t, "client", false)
	clientKey, err := x509.MarshalPKCS8PrivateKey(clientCert.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	withKey := func(version string, der, key []byte) *cpb.Entity {
		return &cpb.Entity{Version: version, Entity: &cpb.Entity_CertificateChain{CertificateChain: &cpb.CertificateChain{
			Certificate: &cpb.Certificate{Type: cpb.CertificateType_CERTIFICATE_TYPE_X509, Encoding: cpb.CertificateEncoding_CERTIFICATE_ENCODING_DER,
				CertificateType: &cpb.Certificate_RawCertificate{RawCertificate: der},
				PrivateKeyType:  &cpb.Certificate_RawPrivateKey{RawPrivateKey: pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key})}}}}}
	}
	leafBundle := &cpb.Entity{Version: "ca3", Entity: &cpb.Entity_TrustBundle{TrustBundle: &cpb.CertificateChain{
		Certificate: &cpb.Certificate{Type: cpb.CertificateType_CERTIFICATE_TYPE_X509, Encoding: cpb.CertificateEncoding_CERTIFICATE_ENCODING_DER,
			CertificateType: &cpb.Certificate_RawCertificate{RawCertificate: clientCert.Certificate[0]}}}}}
	for name, e := range map[string]*cpb.Entity{
		"an expired certificate":  withKey("v8", expiredDER, keyDER),
		"a client certificate":    withKey("v9", clientCert.Certificate[0], clientKey),
		"an RSA key of 1024 bits": withKey("v10", weakDER, weakKey),
		"a trust bundle of no CA": leafBundle,
	} {
		s, err := c.Rotate(admin)
		if err == nil {
			_, err = exchange(s, upload(false, e))
		}
		if status.Code(err) != codes.InvalidArgument {
			t.Errorf("%s: %v; want InvalidArgument", name, err)
		}
	}

	// An admin token can install the first client CA. The certificate
	// cannot authenticate until the upload adds its CA to new handshakes.
	q := testkit.NewPKI(t)
	bootstrap := fileGateway(t, q, t.TempDir(), false)
	plain, err := grpc.NewClient(bootstrap, testkit.TLSDial(q.CA.Pool()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { plain.Close() })
	viewer := p.Other.Issue(t, "viewer", false)
	checkViewer := func(want codes.Code) {
		t.Helper()
		client := dial(t, bootstrap, captureName, q.CA.Pool(), client{cert: &viewer})
		if _, err := client.Capabilities(t.Context(), &gpb.CapabilityRequest{}); status.Code(err) != want {
			t.Fatalf("client certificate: %v; want %v", err, want)
		}
	}
	checkViewer(codes.Unauthenticated)
	s, err = cpb.NewCertzClient(plain).Rotate(admin)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := exchange(s, upload(false, bundle)); err != nil {
		t.Fatalf("install first client CA: %v", err)
	}
	if _, err := exchange(s, finalize); !errors.Is(err, io.EOF) {
		t.Fatalf("finalize first client CA: %v", err)
	}
	checkViewer(codes.OK)
}

// Acctz records each call, admitted or refused, with its caller and the
// request of a Set without its values, and each line a Set types on the
// switch under the task of the Set, with no secret anywhere.
func TestAcctz(t *testing.T) {
	const (
		secret     = "radius-key-a04c"
		community  = "community-7d2e"
		union      = "union-key-31f9"
		deprecated = "deprecated-key-c55a"
	)
	text, err := os.ReadFile(captureFile)
	if err != nil {
		t.Fatal(err)
	}
	sw := &sim.Switch{Hostname: "sw", RunningConfig: string(text), Grammar: fastiron.Grammar(), Notes: true}
	conn, _ := gnsiGateway(t, sw, "admin")
	c, a := gpb.NewGNMIClient(conn), apb.NewAcctzStreamClient(conn)
	admin, read := by(t.Context(), tokenAdmin), by(t.Context(), tokenRead)

	set := &gpb.SetRequest{Update: []*gpb.Update{{Path: gnmitest.Path("/fastiron/radius-server/key"),
		Val: &gpb.TypedValue{Value: &gpb.TypedValue_StringVal{StringVal: secret}}}}}
	if _, err := c.Set(admin, set); err != nil {
		t.Fatalf("Set: %v", err)
	}
	// What a record would hold of these: a secret list key in a path, and
	// values in union_replace and the deprecated field.
	communityPath := gnmitest.Path("/fastiron/snmp-server/community[name=" + community + "]")
	if _, err := c.Set(admin, &gpb.SetRequest{Delete: []*gpb.Path{communityPath}}); err != nil {
		t.Fatalf("Delete of a community: %v", err)
	}
	if _, err := c.Get(admin, &gpb.GetRequest{Path: []*gpb.Path{communityPath}, Encoding: gpb.Encoding_JSON_IETF}); status.Code(err) != codes.NotFound {
		t.Fatalf("Get of a community: %v", err)
	}
	if _, err := c.Set(admin, &gpb.SetRequest{UnionReplace: []*gpb.Update{{Path: gnmitest.Path("/"),
		Val: &gpb.TypedValue{Value: &gpb.TypedValue_AsciiVal{AsciiVal: "radius-server key " + union}}}}}); status.Code(err) != codes.Unimplemented {
		t.Fatalf("Set of union_replace: %v", err)
	}
	c.Set(admin, &gpb.SetRequest{Update: []*gpb.Update{{Path: gnmitest.Path("/fastiron/radius-server/key"), //nolint:errcheck // only its record matters
		Value: &gpb.Value{Value: []byte(deprecated), Type: gpb.Encoding_JSON}}}}) //nolint:staticcheck // the deprecated field is what is tested
	if _, err := c.Set(read, set); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("Set by read-only: %v", err)
	}
	if _, err := c.Get(by(t.Context(), "unknown-token"), &gpb.GetRequest{}); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("Get by an unknown token: %v", err)
	}
	if s, err := a.RecordSubscribe(read, &apb.RecordRequest{}); err == nil {
		if _, err := s.Recv(); status.Code(err) != codes.PermissionDenied {
			t.Errorf("RecordSubscribe by read-only: %v", err)
		}
	}

	ctx, cancel := context.WithTimeout(admin, 5*time.Second)
	defer cancel()
	s, err := a.RecordSubscribe(ctx, &apb.RecordRequest{Timestamp: timestamppb.New(time.Unix(0, 0))})
	if err != nil {
		t.Fatal(err)
	}
	var setTask string
	var lines []string
	var setTasks []string
	var deniedSet, unknown, masked bool
	for !unknown {
		r, err := s.Recv()
		if err != nil {
			t.Fatalf("Recv: %v", err)
		}
		text := prototext.Format(r)
		if g := r.GetGrpcService().GetProtoVal(); g != nil {
			text += g.String()
		}
		for _, s := range []string{secret, community, union, deprecated, switchPassword} {
			if strings.Contains(text, s) {
				t.Errorf("a record holds the secret %q: %s", s, text)
			}
		}
		g, info := r.GetGrpcService(), r.GetSessionInfo()
		switch {
		case r.GetHistoryIstruncated():
			t.Errorf("the history of a zero time is marked truncated: %v", r)
		case g.GetRpcName() == gpb.GNMI_Set_FullMethodName && info.GetUser().GetIdentity() == "root" && setTask != "":
			setTasks = append(setTasks, r.GetTaskIds()[0])
			var req gpb.SetRequest
			if err := g.GetProtoVal().UnmarshalTo(&req); err == nil && len(req.GetDelete()) == 1 {
				masked = gnmitest.Text(req.GetDelete()[0]) == "/fastiron/snmp-server/community[name=.....]"
			}
		case g.GetRpcName() == gpb.GNMI_Set_FullMethodName && info.GetUser().GetIdentity() == "root":
			setTask = r.GetTaskIds()[0]
			setTasks = append(setTasks, setTask)
			var req gpb.SetRequest
			if err := g.GetProtoVal().UnmarshalTo(&req); err != nil || len(req.GetUpdate()) != 1 || req.GetUpdate()[0].GetVal() != nil ||
				gnmitest.Text(req.GetUpdate()[0].GetPath()) != "/fastiron/radius-server/key" {
				t.Errorf("the payload of the Set: %v, %v", &req, err)
			}
			if info.GetUser().GetRole() != "admin" || g.GetAuthz().GetStatus() != apb.AuthzDetail_AUTHZ_STATUS_PERMIT || info.GetRemoteAddress() != "127.0.0.1" {
				t.Errorf("the record of the Set: %v", r)
			}
		case r.GetCmdService() != nil:
			if !slices.Contains(setTasks, r.GetTaskIds()[0]) || r.GetComponentName() != "sw1" || info.GetUser().GetIdentity() != "root" {
				t.Errorf("the record of a line: %v; want the task of a Set on sw1, of %q", r, setTasks)
			}
			if r.GetTaskIds()[0] == setTask {
				lines = append(lines, r.GetCmdService().GetCmd())
			}
		case g.GetRpcName() == gpb.GNMI_Set_FullMethodName:
			deniedSet = info.GetUser().GetIdentity() == "telegraf" && g.GetAuthz().GetStatus() == apb.AuthzDetail_AUTHZ_STATUS_DENY
		case g.GetRpcName() == gpb.GNMI_Get_FullMethodName && info.GetAuthn().GetStatus() == apb.AuthnDetail_AUTHN_STATUS_FAIL:
			unknown = true
		}
	}
	if setTask == "" || len(lines) == 0 || !deniedSet || !masked {
		t.Errorf("the Set has task %q, lines %q; the refused Set is recorded %t; the community is masked %t", setTask, lines, deniedSet, masked)
	}

	// A subscriber is sent what is recorded after it subscribed.
	if _, err := c.Get(admin, &gpb.GetRequest{Path: []*gpb.Path{gnmitest.Path("/fastiron/hostname")}}); err != nil {
		t.Fatal(err)
	}
	for {
		r, err := s.Recv()
		if err != nil {
			t.Fatalf("Recv: %v", err)
		}
		if r.GetGrpcService().GetRpcName() == gpb.GNMI_Get_FullMethodName && r.GetSessionInfo().GetAuthn().GetStatus() == apb.AuthnDetail_AUTHN_STATUS_SUCCESS {
			break
		}
	}
}

// switchPassword is the password the gateway of gnsiGateway logs in with.
const switchPassword = "gnsi-pw-5e21"

// gnsiGateway serves sw as the target sw1 with TLS, the credentials of
// credentialsFile and gNSI, logging in as user, and returns a connection
// to it, once it serves the configuration, and the SSH server of sw.
func gnsiGateway(t *testing.T, sw *sim.Switch, user string) (*grpc.ClientConn, *sim.Server) {
	t.Helper()
	target := listen(t, sw, sim.SSHOptions{User: user, Password: switchPassword})
	secrets := credentialsFile(t, "token root admin "+tokenAdmin)
	writeSecret(t, secrets, switchPasswordKey, switchPassword+"\n")
	p := testkit.NewPKI(t)
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	serving(t, kit.Options{
		Name: "sw1", Places: kitaccess.Flags{TLS: p.TLS, Secrets: secrets, Settings: t.TempDir()},
		Reach:  reach.Flags{Target: reach.Hop{Addr: target.Addr(), User: user, Password: switchPasswordKey, HostKey: authorizedKey(target.HostKey())}, CommandTimeout: 5 * time.Second},
		Reread: time.Hour,
	}, kit.Listeners{GNMI: lis}, slog.New(slog.DiscardHandler))
	conn, err := grpc.NewClient(lis.Addr().String(), append(gnmitest.Targeted("sw1", auth.TargetKey), grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{RootCAs: p.CA.Pool()})))...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	get(t, gnmiAs{gpb.NewGNMIClient(conn), by(t.Context(), tokenAdmin)}, "/fastiron/hostname")
	return conn, target
}

// gnmiAs is a gNMI client whose calls carry the credentials of ctx.
type gnmiAs struct {
	gpb.GNMIClient
	ctx context.Context
}

func (g gnmiAs) Get(_ context.Context, req *gpb.GetRequest, opts ...grpc.CallOption) (*gpb.GetResponse, error) {
	return g.GNMIClient.Get(g.ctx, req, opts...)
}
