package gateway

import (
	"crypto/tls"
	"errors"
	"io"
	"testing"

	gpb "github.com/openconfig/gnmi/proto/gnmi"
	azpb "github.com/openconfig/gnsi/authz"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/uubk/gnxi-kit/v2/auth"
	"github.com/uubk/gnxi-kit/v2/gnmitest"
	"github.com/uubk/gnxi-kit/v2/testkit"
)

// An Authz policy narrows what the roles admit and widens nothing; an
// upload is enforced at once, taken back without a Finalize, and kept over
// a restart with one; a policy that shuts out its uploader is refused.
func TestAuthz(t *testing.T) {
	p, dir := testkit.NewPKI(t), t.TempDir()
	dial := func(addr string) (azpb.AuthzClient, gpb.GNMIClient) {
		conn, err := grpc.NewClient(addr, append(gnmitest.Targeted(captureName, auth.TargetKey), grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{RootCAs: p.CA.Pool()})))...)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close() })
		return azpb.NewAuthzClient(conn), gpb.NewGNMIClient(conn)
	}
	a, g := dial(fileGateway(t, p, dir))
	admin, read := by(t.Context(), tokenAdmin), by(t.Context(), tokenRead)
	until(t, "the configuration is loaded", func() bool {
		_, err := g.Get(read, &gpb.GetRequest{Path: []*gpb.Path{gnmitest.Path("/fastiron/hostname")}})
		return err == nil
	})
	capabilities := func(c gpb.GNMIClient) codes.Code {
		_, err := c.Capabilities(read, &gpb.CapabilityRequest{})
		return status.Code(err)
	}
	probe := func(user, rpc string) azpb.ProbeResponse_Action {
		resp, err := a.Probe(admin, &azpb.ProbeRequest{User: user, Rpc: rpc})
		if err != nil {
			t.Fatalf("Probe: %v", err)
		}
		return resp.GetAction()
	}
	if got, err := a.Get(read, &azpb.GetRequest{}); err != nil || got.GetPolicy() != "" {
		t.Errorf("Get without a policy: %v, %v", got, err)
	}
	if got := probe("telegraf", gpb.GNMI_Capabilities_FullMethodName); got != azpb.ProbeResponse_ACTION_PERMIT || capabilities(g) != codes.OK {
		t.Errorf("without a policy: probe %v", got)
	}

	const policy = `{"name": "lab", "allow_rules": [
		{"name": "root", "source": {"principals": ["root"]}},
		{"name": "telegraf", "source": {"principals": ["telegraf"]}, "request": {"paths": ["/gnmi.gNMI/Get", "/gnmi.gNMI/Set"]}}]}`
	upload := func(s azpb.Authz_RotateClient, version, policy string) error {
		if err := s.Send(&azpb.RotateAuthzRequest{RotateRequest: &azpb.RotateAuthzRequest_UploadRequest{
			UploadRequest: &azpb.UploadRequest{Version: version, Policy: policy}}}); err != nil {
			return err
		}
		_, err := s.Recv()
		return err
	}
	finalize := func(s azpb.Authz_RotateClient) error {
		if err := s.Send(&azpb.RotateAuthzRequest{RotateRequest: &azpb.RotateAuthzRequest_FinalizeRotation{FinalizeRotation: &azpb.FinalizeRequest{}}}); err != nil {
			return err
		}
		_, err := s.Recv()
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}

	// Without a Finalize the policy is enforced, then taken back.
	s, err := a.Rotate(admin)
	if err != nil {
		t.Fatal(err)
	}
	if err := upload(s, "v1", policy); err != nil {
		t.Fatalf("upload: %v", err)
	}
	if got := capabilities(g); got != codes.PermissionDenied {
		t.Errorf("Capabilities the policy denies: %v", got)
	}
	if _, err := g.Get(read, &gpb.GetRequest{Path: []*gpb.Path{gnmitest.Path("/fastiron/hostname")}}); err != nil {
		t.Errorf("Get the policy and the role allow: %v", err)
	}
	if _, err := g.Set(read, &gpb.SetRequest{}); status.Code(err) != codes.PermissionDenied {
		t.Errorf("Set the policy allows and the role denies: %v; want PermissionDenied", err)
	}
	if err := s.CloseSend(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Recv(); status.Code(err) != codes.Aborted {
		t.Errorf("a rotation without Finalize: %v; want Aborted", err)
	}
	if got := capabilities(g); got != codes.OK {
		t.Errorf("Capabilities after a rotation without Finalize: %v", got)
	}

	// A policy that denies its uploader Rotate is refused.
	s, err = a.Rotate(admin)
	if err != nil {
		t.Fatal(err)
	}
	if err := upload(s, "v0", `{"name": "lockout", "allow_rules": [{"name": "telegraf", "source": {"principals": ["telegraf"]}}]}`); status.Code(err) != codes.FailedPrecondition {
		t.Errorf("a policy that shuts out its uploader: %v; want FailedPrecondition", err)
	}

	// A policy sees the switch a call reaches under x-gnoi-target, as the
	// gateway resolved it from the prefix, never what the caller sent.
	s, err = a.Rotate(admin)
	if err != nil {
		t.Fatal(err)
	}
	if err := upload(s, "v-switch", `{"name": "switches", "allow_rules": [
		{"name": "root", "source": {"principals": ["root"]}},
		{"name": "telegraf", "source": {"principals": ["telegraf"]}, "request": {"paths": ["/gnmi.gNMI/Get"],
			"headers": [{"key": "`+auth.TargetKey+`", "values": ["`+captureName+`"]}]}}]}`); err != nil {
		t.Fatalf("upload: %v", err)
	}
	hostname := []*gpb.Path{gnmitest.Path("/fastiron/hostname")}
	if _, err := g.Get(metadata.AppendToOutgoingContext(read, auth.TargetKey, "other"), &gpb.GetRequest{Prefix: to(captureName), Path: hostname}); err != nil {
		t.Errorf("Get of the switch the policy names, sent with another: %v", err)
	}
	if _, err := g.Get(metadata.AppendToOutgoingContext(read, auth.TargetKey, captureName), &gpb.GetRequest{Prefix: to("other"), Path: hostname}); status.Code(err) != codes.PermissionDenied {
		t.Errorf("Get of another switch, sent with the one the policy names: %v; want PermissionDenied", err)
	}
	if err := s.CloseSend(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Recv(); status.Code(err) != codes.Aborted {
		t.Errorf("a rotation without Finalize: %v; want Aborted", err)
	}

	// With a Finalize it stays, over a restart too.
	s, err = a.Rotate(admin)
	if err != nil {
		t.Fatal(err)
	}
	if err := upload(s, "v1", policy); err != nil {
		t.Fatal(err)
	}
	if err := finalize(s); err != nil {
		t.Fatalf("Finalize: %v", err)
	}
	if got := probe("telegraf", gpb.GNMI_Capabilities_FullMethodName); got != azpb.ProbeResponse_ACTION_DENY {
		t.Errorf("Probe of what the policy denies: %v", got)
	}
	s, err = a.Rotate(admin)
	if err != nil {
		t.Fatal(err)
	}
	if err := upload(s, "v1", policy); status.Code(err) != codes.AlreadyExists {
		t.Errorf("an upload of the version enforced: %v; want AlreadyExists", err)
	}
	a2, g2 := dial(fileGateway(t, p, dir))
	if got := capabilities(g2); got != codes.PermissionDenied {
		t.Errorf("Capabilities after a restart: %v; want PermissionDenied", got)
	}
	if got, err := a2.Get(admin, &azpb.GetRequest{}); err != nil || got.GetVersion() != "v1" || got.GetPolicy() != policy {
		t.Errorf("Get after a restart: %v, %v", got, err)
	}
}
