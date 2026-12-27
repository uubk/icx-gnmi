package sim

import (
	"io"
	"strings"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/fake"

	"github.com/uubk/icx-gnmi/v2/fastiron"
)

// SSHOptions configure a Server.
type SSHOptions struct {
	// User and Password are the one account, for password and
	// keyboard-interactive authentication.
	User     string
	Password string
	// IdleTimeout, when set, closes a connection that sends nothing for
	// that long, as "ip ssh idle-time" does (command reference p576).
	IdleTimeout time.Duration
	// KeyExchanges, when set, are the only key exchanges offered, as an
	// ICX6430 on 08.0.30u offers diffie-hellman-group1-sha1 alone.
	KeyExchanges []string
}

// Server serves a Switch over SSH on a local port.
type Server = fake.Server

// ListenSSH serves the switch over SSH on a free port of 127.0.0.1, with a
// new host key. Close stops it.
func (s *Switch) ListenSSH(opts SSHOptions) (*Server, error) {
	return fake.Listen(fake.Options{
		Login:        func(user, password string) error { return s.check(opts, user, password) },
		Shell:        func(rw io.ReadWriteCloser) error { return s.serve(rw, PrefixSSH) },
		IdleTimeout:  opts.IdleTimeout,
		KeyExchanges: opts.KeyExchanges,
		Exec: func(command string) func(io.ReadWriter) (uint32, bool) {
			remote, ok := strings.CutPrefix(command, scpSinkCmd)
			if !ok {
				return nil
			}
			return func(rw io.ReadWriter) (uint32, bool) { return s.sink(rw, remote) }
		},
	})
}

// check checks the login of the one account, with the password the
// configuration holds for it where passwords are tracked.
func (s *Switch) check(opts SSHOptions, user, password string) error {
	if user != opts.User {
		return fake.ErrBadLogin
	}
	want := opts.Password
	if s.TrackPasswords {
		s.config()
		s.mu.Lock()
		configured := fastiron.LoginPassword(s.cfg.Tree(), user)
		s.mu.Unlock()
		if configured != "" {
			clear, ok := fastiron.ClearPassword(configured)
			if !ok {
				return fake.ErrBadLogin
			}
			want = clear
		}
	}
	if password != want {
		return fake.ErrBadLogin
	}
	return nil
}
