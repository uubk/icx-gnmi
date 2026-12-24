package session_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/sim"
)

// A file goes to the code flash of the switch as "scp file
// user@switch:flash:secondary" sends it, and what the switch refuses, or
// cuts off, is an error that tells why.
func TestSCP(t *testing.T) {
	const size = 100_000
	image := sim.Image("ICX64S08030v", "08.0.30vT311", size)
	old := sim.FlashImage{Label: "ICX64S08030r", Version: "08.0.30rT311", Size: 4000}
	cases := []struct {
		name   string
		remote string
		data   []byte
		flash  func(*sim.Flash)
		cancel bool
		err    string
		// want is what the secondary flash holds afterwards.
		want sim.FlashImage
	}{
		{name: "taken", remote: "flash:secondary", data: image, want: sim.FlashImage{Label: "ICX64S08030v", Version: "08.0.30vT311", Size: size}},
		{name: "taken under a name", remote: "flash:sec:ICX64S08030v.bin", data: image, want: sim.FlashImage{Label: "ICX64S08030v", Version: "08.0.30vT311", Size: size}},
		{name: "no such place", remote: "flash:tertiary", data: image, err: "Invalid file name", want: old},
		{name: "no room", remote: "flash:secondary", data: image, flash: func(f *sim.Flash) { f.Free = size - 4001 }, err: "larger than the free space", want: old},
		{name: "not an image", remote: "flash:secondary", data: bytes.Repeat([]byte("x"), size), err: "File type check failed"},
		{name: "an image of another platform", remote: "flash:secondary", data: sim.Image("FCXR08030u", "08.0.30uT7f3", size), err: "File type check failed"},
		{name: "the connection drops", remote: "flash:secondary", data: image, flash: func(f *sim.Flash) { f.DropAfter = size / 2 }, err: "scp to"},
		{name: "cancelled", remote: "flash:secondary", data: image, cancel: true, err: "canceled", want: old},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sw := &sim.Switch{Hostname: "sw", Flash: &sim.Flash{
				Primary: sim.FlashImage{Label: "ICX64S08030u", Version: "08.0.30uT311", Size: 4096}, Secondary: old, Free: 2 * size,
			}}
			if c.flash != nil {
				c.flash(sw.Flash)
			}
			srv := listen(t, sw, sim.SSHOptions{User: sshUser, Password: sshPassword})
			target := session.SSH{Addr: srv.Addr(), User: sshUser, Auth: session.PasswordAuth(sshPassword), HostKey: ssh.FixedHostKey(srv.HostKey())}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if c.cancel {
				cancel()
			}
			var told []int64
			started := time.Now()
			err := session.SCP(ctx, target, session.Upload{Remote: c.remote, Name: "ICX64S08030v.bin", Size: int64(len(c.data)), Data: bytes.NewReader(c.data),
				Progress: func(sent int64) { told = append(told, sent) }})
			if c.err == "" && err != nil || c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)) {
				t.Fatalf("SCP: %v; want %q", err, c.err)
			}
			if took := time.Since(started); took > 5*time.Second {
				t.Errorf("SCP took %v", took)
			}
			if c.err == "" && (len(told) < 2 || told[len(told)-1] != size) {
				t.Errorf("progress %v", told)
			}
			if _, got, _ := sw.FlashState(); got != c.want {
				t.Errorf("the secondary flash holds %+v; want %+v", got, c.want)
			}
		})
	}
}

// What cannot be told to the host on a line is refused before a connection
// is made.
func TestSCPNames(t *testing.T) {
	target := session.SSH{Addr: "192.0.2.1:22", HostKey: ssh.InsecureIgnoreHostKey()}
	for _, u := range []session.Upload{
		{Remote: "flash:secondary", Name: "a.bin"},
		{Remote: "flash:secondary", Name: "a\nb", Size: 1},
		{Remote: "flash:secondary; reload", Name: "a.bin", Size: 1},
		{Remote: "flash:secondary", Name: "dir/a.bin", Size: 1},
	} {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		err := session.SCP(ctx, target, u)
		cancel()
		if err == nil || errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("SCP of %+v: %v; want it refused at once", u, err)
		}
	}
}
