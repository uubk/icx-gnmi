package device_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"io"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/device"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

// Over the console the RSA host key is replaced and the DSA key removed;
// over SSH the RSA key is not touched. A line the switch refuses is
// FailedPrecondition, a session that fails Unavailable.
func TestHostKeys(t *testing.T) {
	for _, c := range []struct {
		name      string
		console   bool
		responses map[string]sim.Response
		want      codes.Code
		host      sim.HostKeys
	}{
		{"the console", true, nil, codes.OK, sim.HostKeys{RSA: true, Generated: 1}},
		{"SSH", false, nil, codes.FailedPrecondition, sim.HostKeys{RSA: true, DSA: true}},
		{"a line refused", true, map[string]sim.Response{"crypto key zeroize dsa": {Output: "Error - not allowed", Reject: true}},
			codes.FailedPrecondition, sim.HostKeys{RSA: true, DSA: true, Generated: 1}},
		{"a switch that stops answering", true, map[string]sim.Response{"crypto key zeroize dsa": {Hang: true}},
			codes.Unavailable, sim.HostKeys{RSA: true, DSA: true, Generated: 1}},
	} {
		t.Run(c.name, func(t *testing.T) {
			sw := &sim.Switch{Hostname: "sw", Grammar: fastiron.Grammar(), HostKeys: sim.HostKeys{RSA: true, DSA: true}, Responses: c.responses}
			opts := device.Options{Session: fast, Dial: func(context.Context) (io.ReadWriteCloser, error) { return sw.Conn(sim.PrefixSSH), nil }}
			if c.console {
				t.Cleanup(func() { sw.Console().Close() })
				opts.Session.Console = &session.Console{}
				opts.Dial = func(context.Context) (io.ReadWriteCloser, error) { return sw.Console().Attach(), nil }
			}
			err := device.New(fastiron.Grammar(), opts).HostKeys(t.Context(), true)
			if status.Code(err) != c.want {
				t.Errorf("HostKeys: %v; want %v", err, c.want)
			}
			if _, host := sw.Keys(); host != c.host {
				t.Errorf("host keys %+v; want %+v", host, c.host)
			}
		})
	}
}

// Keys and their comments read back as written, a long comment over
// several header lines, and as an ICX6430 prints them: base64 of 70
// columns and its own comment. A key without a comment gets its type.
func TestRFC4716(t *testing.T) {
	rk, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	r, _ := ssh.NewPublicKey(&rk.PublicKey)
	ek, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	e, _ := ssh.NewPublicKey(ek)
	// The first header line ends before a blank of the comment.
	long := strings.Repeat("x", 60) + " of " + strings.Repeat("the operator ", 6) + "end"
	written := string(device.FormatRFC4716([]device.ClientKey{{Key: r, Comment: long}, {Key: e}}))
	for _, line := range strings.Split(written, "\n") {
		if len(line) > 72 {
			t.Errorf("a line of %d bytes: %q", len(line), line)
		}
	}
	const deimos = "2048-bit RSA, converted by root@terra from OpenSSH"
	printed := strings.Replace(written, `Comment: "xxxx`, `x-other: header`+"\n"+`Comment: "xxxx`, 1)
	printed = strings.Replace(printed, `Comment: "ssh-ed25519"`, `Comment: "`+deimos+`"`, 1)
	for name, c := range map[string]struct {
		text     string
		comments []string
	}{
		"written": {written, []string{long, "ssh-ed25519"}},
		"printed": {"SSH@sw#show ip client-pub-key\n" + printed + "SSH@sw#", []string{long, deimos}},
	} {
		keys, err := device.ParseRFC4716(c.text)
		if err != nil || len(keys) != 2 || !bytes.Equal(keys[0].Key.Marshal(), r.Marshal()) || !bytes.Equal(keys[1].Key.Marshal(), e.Marshal()) {
			t.Errorf("%s: %d keys, %v", name, len(keys), err)
			continue
		}
		if keys[0].Comment != c.comments[0] || keys[1].Comment != c.comments[1] {
			t.Errorf("%s: comments %q, %q; want %q", name, keys[0].Comment, keys[1].Comment, c.comments)
		}
	}
	if _, err := device.ParseRFC4716(strings.TrimSuffix(written, "---- END SSH2 PUBLIC KEY ----\n")); err == nil {
		t.Error("a key without an end is taken")
	}
}
