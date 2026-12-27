package session_test

import (
	"context"
	"errors"
	"net"
	"reflect"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/sim"
)

const (
	sshUser     = "root"
	sshPassword = "switchpw"
)

func listen(t *testing.T, sw *sim.Switch, opts sim.SSHOptions) *sim.Server {
	t.Helper()
	srv, err := sw.ListenSSH(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	return srv
}

func TestSSH(t *testing.T) {
	sw := newSwitch(t)
	target := listen(t, sw, sim.SSHOptions{User: sshUser, Password: sshPassword})
	other := listen(t, &sim.Switch{Hostname: "other"}, sim.SSHOptions{})

	direct := func() session.SSH {
		return session.SSH{
			Addr: target.Addr(), User: sshUser, Auth: session.PasswordAuth(sshPassword),
			HostKey: ssh.FixedHostKey(target.HostKey()),
		}
	}
	cases := []struct {
		name string
		cfg  func() session.SSH
		ok   bool
	}{
		{name: "direct", cfg: direct, ok: true},
		{name: "chosen algorithms", ok: true, cfg: func() session.SSH {
			cfg := direct()
			cfg.KeyExchanges = []string{"curve25519-sha256"}
			cfg.Ciphers = []string{"aes128-ctr"}
			cfg.MACs = []string{"hmac-sha2-256"}
			cfg.HostKeyAlgorithms = []string{ssh.KeyAlgoED25519}
			return cfg
		}},
		{name: "cipher the server lacks", cfg: func() session.SSH {
			cfg := direct()
			cfg.Ciphers = []string{"3des-cbc"}
			return cfg
		}},
		{name: "wrong host key", cfg: func() session.SSH {
			cfg := direct()
			cfg.HostKey = ssh.FixedHostKey(other.HostKey())
			return cfg
		}},
		{name: "no host key check", cfg: func() session.SSH {
			cfg := direct()
			cfg.HostKey = nil
			return cfg
		}},
		{name: "wrong password", cfg: func() session.SSH {
			cfg := direct()
			cfg.Auth = session.PasswordAuth("nope")
			return cfg
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			before0 := len(sw.Lines())
			rw, err := session.DialSSH(t.Context(), c.cfg())
			if !c.ok {
				if err == nil {
					rw.Close()
					t.Fatal("DialSSH succeeded")
				}
				return
			}
			if err != nil {
				t.Fatalf("DialSSH: %v", err)
			}
			s, err := session.New(t.Context(), rw, fast)
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			defer s.Close()
			cfg, err := s.RunningConfig(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if cfg != sw.RunningConfig {
				t.Errorf("running config differs:\n%s", cfg)
			}
			if err := s.EnterConfig(t.Context()); err != nil {
				t.Fatal(err)
			}
			lines := []session.Line{{Text: "interface ve 10", Mode: "config-vif-10"}, {Text: "disable"}}
			if _, err := s.Configure(t.Context(), lines); err != nil {
				t.Fatal(err)
			}
			if err := s.ExitConfig(t.Context()); err != nil {
				t.Fatal(err)
			}
			want := []sim.Line{{Mode: "config", Text: "interface ve 10"}, {Mode: "config-vif-10", Text: "disable"}, {Mode: "config-vif-10", Text: "end"}}
			if got := sw.Lines()[before0:]; !reflect.DeepEqual(got, want) {
				t.Errorf("switch received %+v; want %+v", got, want)
			}
		})
	}
}

// TestSSHDialectKeyExchanges dials a switch that offers only the key
// exchange of an ICX6430 on 08.0.30u: the dialect's default reaches it,
// x/crypto's alone does not.
func TestSSHDialectKeyExchanges(t *testing.T) {
	target := listen(t, newSwitch(t), sim.SSHOptions{User: sshUser, Password: sshPassword, KeyExchanges: []string{ssh.InsecureKeyExchangeDH1SHA1}})
	for _, c := range []struct {
		name string
		kex  []string
		ok   bool
	}{
		{name: "dialect", kex: fast.Dialect.KeyExchanges, ok: true},
		{name: "x/crypto defaults"},
	} {
		t.Run(c.name, func(t *testing.T) {
			rw, err := session.DialSSH(t.Context(), session.SSH{
				Addr: target.Addr(), User: sshUser, Auth: session.PasswordAuth(sshPassword),
				HostKey: ssh.FixedHostKey(target.HostKey()), KeyExchanges: c.kex,
			})
			if err == nil {
				rw.Close()
			}
			if (err == nil) != c.ok {
				t.Fatalf("DialSSH: %v, want success %v", err, c.ok)
			}
		})
	}
}

// TestSSHCancel dials a server that accepts and never speaks SSH.
func TestSSHCancel(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			defer c.Close()
		}
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	_, err = session.DialSSH(ctx, session.SSH{Addr: ln.Addr().String(), HostKey: ssh.InsecureIgnoreHostKey()})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("DialSSH: %v; want %v", err, context.DeadlineExceeded)
	}
}
