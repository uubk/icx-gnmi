package gateway

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"testing"

	gpb "github.com/openconfig/gnmi/proto/gnmi"
	crpb "github.com/openconfig/gnsi/credentialz"
	"golang.org/x/crypto/ssh"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/gnxi-kit/v2/gnmitest"
	"github.com/uubk/icx-gnmi/v2/device"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

// rsaKey is a new RSA public key of bits.
func rsaKey(t *testing.T, bits int) ssh.PublicKey {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, bits)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := ssh.NewPublicKey(&k.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	return pub
}

// Credentialz copies client keys at once and takes them back without a
// Finalize, sets passwords at the Finalize, refuses the account the gateway
// logs in with, and removes the DSA host key over SSH but replaces no RSA
// key there.
func TestCredentialz(t *testing.T) {
	const login = "root"
	text, err := os.ReadFile(captureFile)
	if err != nil {
		t.Fatal(err)
	}
	const comment = "2048-bit RSA, converted by root@terra from OpenSSH"
	original := rsaKey(t, 2048)
	sw := &sim.Switch{Hostname: "sw", RunningConfig: string(text), Grammar: fastiron.Grammar(), Notes: true,
		ClientKeys: string(device.FormatRFC4716([]device.ClientKey{{Key: original, Comment: comment}})), HostKeys: sim.HostKeys{RSA: true, DSA: true}}
	conn, target := gnsiGateway(t, sw, login)
	c := crpb.NewCredentialzClient(conn)
	admin, read := by(t.Context(), tokenAdmin), by(t.Context(), tokenRead)
	// The account lab is made on the CLI, after the gateway read the
	// configuration: a rotation reads the accounts anew.
	if _, err := gpb.NewGNMIClient(conn).Get(admin, &gpb.GetRequest{Path: []*gpb.Path{gnmitest.Path("/fastiron/hostname")}}); err != nil {
		t.Fatalf("Get: %v", err)
	}
	cli, err := session.New(t.Context(), sw.Conn(sim.PrefixSSH), session.Options{Dialect: fastiron.Dialect()})
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close()
	if err := cli.EnterConfig(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := cli.Configure(t.Context(), []session.Line{{Text: "username lab password lab-pw-1"}}); err != nil {
		t.Fatal(err)
	}
	clientKeys := func() []device.ClientKey {
		text, _ := sw.Keys()
		keys, err := device.ParseRFC4716(text)
		if err != nil {
			t.Fatal(err)
		}
		return keys
	}
	same := func(a []device.ClientKey, b ...ssh.PublicKey) bool {
		return len(a) == len(b) && !slices.ContainsFunc(a, func(k device.ClientKey) bool {
			return !slices.ContainsFunc(b, func(o ssh.PublicKey) bool { return bytes.Equal(k.Key.Marshal(), o.Marshal()) })
		})
	}
	// restored tells whether the switch holds the key it held at the
	// start, with its comment.
	restored := func() bool {
		got := clientKeys()
		return same(got, original) && got[0].Comment == comment
	}

	if got, err := c.GetPublicKeys(read, &crpb.GetPublicKeysRequest{}); err != nil || len(got.GetPublicKeys()) != 1 ||
		string(got.GetPublicKeys()[0].GetPublicKey()) != authorizedKey(target.HostKey()) {
		t.Errorf("GetPublicKeys: %v, %v", got, err)
	}
	if got, err := c.CanGenerateKey(read, &crpb.CanGenerateKeyRequest{KeyParams: crpb.KeyGen_KEY_GEN_SSH_KEY_TYPE_RSA_2048}); err != nil || got.GetCanGenerate() {
		t.Errorf("CanGenerateKey of a switch reached over SSH: %v, %v; want false", got, err)
	}

	// exchange sends req and returns the answer.
	exchange := func(s crpb.Credentialz_RotateAccountCredentialsClient, req *crpb.RotateAccountCredentialsRequest) error {
		if err := s.Send(req); err != nil {
			return err
		}
		_, err := s.Recv()
		return err
	}
	keysOf := func(account string, keys ...ssh.PublicKey) *crpb.AccountCredentials {
		cred := &crpb.AccountCredentials{Account: account}
		for _, k := range keys {
			cred.AuthorizedKeys = append(cred.AuthorizedKeys, &crpb.AccountCredentials_AuthorizedKey{
				AuthorizedKey: []byte(base64.StdEncoding.EncodeToString(k.Marshal())), KeyType: crpb.KeyType_KEY_TYPE_RSA_2048})
		}
		return cred
	}
	keys := func(creds ...*crpb.AccountCredentials) *crpb.RotateAccountCredentialsRequest {
		return &crpb.RotateAccountCredentialsRequest{Request: &crpb.RotateAccountCredentialsRequest_Credential{
			Credential: &crpb.AuthorizedKeysRequest{Credentials: creds}}}
	}
	password := func(account, pw string) *crpb.RotateAccountCredentialsRequest {
		return &crpb.RotateAccountCredentialsRequest{Request: &crpb.RotateAccountCredentialsRequest_Password{Password: &crpb.PasswordRequest{
			Accounts: []*crpb.PasswordRequest_Account{{Account: account, Password: &crpb.PasswordRequest_Password{
				Value: &crpb.PasswordRequest_Password_Plaintext{Plaintext: pw}}}}}}}
	}
	finalize := &crpb.RotateAccountCredentialsRequest{Request: &crpb.RotateAccountCredentialsRequest_Finalize{Finalize: &crpb.FinalizeRequest{}}}
	passwordTyped := func(pw string) bool { return strings.Contains(typedText(sw.Lines()), "username lab password "+pw) }

	// Without a Finalize the keys are taken back and no password is set.
	first, second := rsaKey(t, 2048), rsaKey(t, 2048)
	s, err := c.RotateAccountCredentials(admin)
	if err != nil {
		t.Fatal(err)
	}
	if err := exchange(s, keys(keysOf("lab", first), keysOf(login, second, first))); err != nil {
		t.Fatalf("keys: %v", err)
	}
	if got := clientKeys(); !same(got, first, second) {
		t.Errorf("the switch holds %d keys, not the two sent", len(got))
	}
	if err := exchange(s, password("lab", "lab-pw-2")); err != nil {
		t.Fatalf("password: %v", err)
	}
	if other, err := c.RotateAccountCredentials(admin); err == nil {
		if err := exchange(other, finalize); status.Code(err) != codes.Unavailable {
			t.Errorf("a second rotation: %v; want Unavailable", err)
		}
	}
	if err := s.CloseSend(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Recv(); status.Code(err) != codes.Aborted {
		t.Errorf("a rotation without Finalize: %v; want Aborted", err)
	}
	if !restored() || passwordTyped("lab-pw-2") {
		t.Errorf("after a rotation without Finalize: keys %v, the password typed %t", clientKeys(), passwordTyped("lab-pw-2"))
	}

	// No keys removes them all, and they come back without a Finalize.
	s, err = c.RotateAccountCredentials(admin)
	if err != nil {
		t.Fatal(err)
	}
	if err := exchange(s, keys(keysOf("lab"))); err != nil {
		t.Fatalf("no keys: %v", err)
	}
	if got := clientKeys(); len(got) != 0 {
		t.Errorf("the switch holds %d keys, not none", len(got))
	}
	if err := s.CloseSend(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Recv(); status.Code(err) != codes.Aborted || !restored() {
		t.Errorf("a removal without Finalize: %v; keys %v", err, clientKeys())
	}

	// With a Finalize they stay, and the password is set.
	s, err = c.RotateAccountCredentials(admin)
	if err != nil {
		t.Fatal(err)
	}
	for _, req := range []*crpb.RotateAccountCredentialsRequest{keys(keysOf("lab", first)), password("lab", "lab-pw-3")} {
		if err := exchange(s, req); err != nil {
			t.Fatal(err)
		}
	}
	if err := exchange(s, finalize); !errors.Is(err, io.EOF) {
		t.Fatalf("Finalize: %v", err)
	}
	if got := clientKeys(); !same(got, first) || !passwordTyped("lab-pw-3") {
		t.Errorf("after a Finalize: %d keys, the password typed %t", len(got), passwordTyped("lab-pw-3"))
	}

	ed, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	edKey, err := ssh.NewPublicKey(ed)
	if err != nil {
		t.Fatal(err)
	}
	optioned := keysOf("lab", second)
	var tooMany []ssh.PublicKey
	for range device.MaxClientKeys + 1 {
		tooMany = append(tooMany, rsaKey(t, 2048))
	}
	optioned.AuthorizedKeys[0].Options = []*crpb.Option{{Key: &crpb.Option_Id{Id: crpb.Option_STANDARD_OPTION_NO_PTY}}}
	for _, c2 := range []struct {
		name string
		req  *crpb.RotateAccountCredentialsRequest
		want codes.Code
	}{
		{"keys of an unknown account", keys(keysOf("nobody", second)), codes.NotFound},
		{"an Ed25519 key", keys(&crpb.AccountCredentials{Account: "lab", AuthorizedKeys: []*crpb.AccountCredentials_AuthorizedKey{{
			AuthorizedKey: []byte(base64.StdEncoding.EncodeToString(edKey.Marshal())), KeyType: crpb.KeyType_KEY_TYPE_ED25519}}}), codes.InvalidArgument},
		{"a key with an option", keys(optioned), codes.InvalidArgument},
		{"an RSA key of 4096 bits", keys(&crpb.AccountCredentials{Account: "lab", AuthorizedKeys: []*crpb.AccountCredentials_AuthorizedKey{{
			AuthorizedKey: []byte(base64.StdEncoding.EncodeToString(rsaKey(t, 4096).Marshal())), KeyType: crpb.KeyType_KEY_TYPE_RSA_4096}}}), codes.InvalidArgument},
		{"the password of the gateway's account", password(login, "root-pw-2"), codes.FailedPrecondition},
		{"a password with a blank", password("lab", "two words"), codes.InvalidArgument},
		{"a password with a question mark", password("lab", "why?"), codes.InvalidArgument},
		{"the mask as a password", password("lab", fastiron.Grammar().Child("username").Child("password").Mask), codes.InvalidArgument},
		{"more keys than the switch holds", keys(keysOf("lab", tooMany...)), codes.InvalidArgument},
	} {
		s, err := c.RotateAccountCredentials(admin)
		if err == nil {
			err = exchange(s, c2.req)
		}
		if status.Code(err) != c2.want || strings.HasPrefix(status.Convert(err).Message(), "rpc error") {
			t.Errorf("%s: %v; want %v", c2.name, err, c2.want)
		}
	}
	if got := clientKeys(); !same(got, first) {
		t.Errorf("a refused rotation changed the keys: %d", len(got))
	}

	// Host keys: over SSH the DSA key is removed, the RSA key stays.
	generate := func(params ...crpb.KeyGen) error {
		s, err := c.RotateHostParameters(admin)
		if err != nil {
			return err
		}
		if err := s.Send(&crpb.RotateHostParametersRequest{Request: &crpb.RotateHostParametersRequest_GenerateKeys{
			GenerateKeys: &crpb.GenerateKeysRequest{KeyParams: params}}}); err != nil {
			return err
		}
		resp, err := s.Recv()
		if err != nil {
			return err
		}
		if got := resp.GetGenerateKeys().GetPublicKeys(); len(got) != 1 || string(got[0].GetPublicKey()) != authorizedKey(target.HostKey()) {
			t.Errorf("the host keys after a generate: %v", got)
		}
		if err := s.Send(&crpb.RotateHostParametersRequest{Request: &crpb.RotateHostParametersRequest_Finalize{Finalize: &crpb.FinalizeRequest{}}}); err != nil {
			return err
		}
		_, err = s.Recv()
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}
	if err := generate(crpb.KeyGen_KEY_GEN_SSH_KEY_TYPE_RSA_2048); status.Code(err) != codes.FailedPrecondition {
		t.Errorf("an RSA key over SSH: %v; want FailedPrecondition", err)
	}
	if err := generate(crpb.KeyGen_KEY_GEN_SSH_KEY_TYPE_EDDSA_ED25519); status.Code(err) != codes.InvalidArgument {
		t.Errorf("an Ed25519 key: %v; want InvalidArgument", err)
	}
	if _, host := sw.Keys(); !host.DSA || host.Generated != 0 {
		t.Errorf("a refused generate changed the host keys: %+v", host)
	}
	if err := generate(); err != nil {
		t.Errorf("removing the DSA key: %v", err)
	}
	if _, host := sw.Keys(); host.DSA || !host.RSA || host.Generated != 0 {
		t.Errorf("after removing the DSA key: %+v", host)
	}
}
