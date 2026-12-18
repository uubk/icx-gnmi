package sim

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/uubk/icx-gnmi/v2/fastiron"
)

// Errors answering a client are dropped here: they mean the client is gone,
// and the next read ends the handler.

const (
	channelSession = "session"
	requestPty     = "pty-req"
	requestShell   = "shell"
	requestExec    = "exec"
	requestStatus  = "exit-status"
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
}

// Server serves a Switch over SSH on a local port.
type Server struct {
	sw      *Switch
	opts    SSHOptions
	ln      net.Listener
	config  *ssh.ServerConfig
	hostKey ssh.PublicKey
	wg      sync.WaitGroup

	mu    sync.Mutex
	conns map[io.Closer]struct{}
}

// ListenSSH serves the switch over SSH on a free port of 127.0.0.1, with a
// new host key. Close stops it.
func (s *Switch) ListenSSH(opts SSHOptions) (*Server, error) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("host key: %w", err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		return nil, fmt.Errorf("host key: %w", err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen: %w", err)
	}
	srv := &Server{sw: s, opts: opts, ln: ln, hostKey: signer.PublicKey(), conns: map[io.Closer]struct{}{}}
	srv.config = &ssh.ServerConfig{
		PasswordCallback: func(meta ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
			return nil, srv.check(meta.User(), string(password))
		},
		KeyboardInteractiveCallback: func(meta ssh.ConnMetadata, challenge ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
			answers, err := challenge(meta.User(), "", []string{"Password: "}, []bool{false})
			if err != nil {
				return nil, err
			}
			if len(answers) != 1 {
				return nil, errBadLogin
			}
			return nil, srv.check(meta.User(), answers[0])
		},
	}
	srv.config.AddHostKey(signer)
	srv.wg.Add(1)
	go srv.accept()
	return srv, nil
}

var errBadLogin = errors.New("wrong user or password")

func (srv *Server) check(user, password string) error {
	if user != srv.opts.User {
		return errBadLogin
	}
	want := srv.opts.Password
	if s := srv.sw; s.TrackPasswords {
		s.config()
		s.mu.Lock()
		configured := fastiron.LoginPassword(s.cfg.Tree(), user)
		s.mu.Unlock()
		if configured != "" {
			clear, ok := fastiron.ClearPassword(configured)
			if !ok {
				return errBadLogin
			}
			want = clear
		}
	}
	if password != want {
		return errBadLogin
	}
	return nil
}

// Addr is the host:port the server listens on.
func (srv *Server) Addr() string { return srv.ln.Addr().String() }

// HostKey is the server's host key.
func (srv *Server) HostKey() ssh.PublicKey { return srv.hostKey }

// Close stops listening, closes every connection and waits for them to end.
func (srv *Server) Close() error {
	err := srv.ln.Close()
	srv.mu.Lock()
	for c := range srv.conns {
		c.Close()
	}
	srv.conns = nil
	srv.mu.Unlock()
	srv.wg.Wait()
	return err
}

// track registers c to be closed by Close; it reports false once the server
// is closed, and closes c then.
func (srv *Server) track(c io.Closer) bool {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if srv.conns == nil {
		c.Close()
		return false
	}
	srv.conns[c] = struct{}{}
	return true
}

func (srv *Server) untrack(c io.Closer) {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	delete(srv.conns, c)
}

func (srv *Server) accept() {
	defer srv.wg.Done()
	for {
		nc, err := srv.ln.Accept()
		if err != nil {
			return
		}
		if !srv.track(nc) {
			continue
		}
		srv.wg.Add(1)
		go func() {
			defer srv.wg.Done()
			defer srv.untrack(nc)
			defer nc.Close()
			srv.handle(nc)
		}()
	}
}

func (srv *Server) handle(nc net.Conn) {
	if srv.opts.IdleTimeout > 0 {
		nc = idleConn{Conn: nc, idle: srv.opts.IdleTimeout}
	}
	conn, chans, reqs, err := ssh.NewServerConn(nc, srv.config)
	if err != nil {
		return
	}
	defer conn.Close()
	srv.wg.Add(1)
	go func() {
		defer srv.wg.Done()
		ssh.DiscardRequests(reqs)
	}()
	for nch := range chans {
		switch {
		case nch.ChannelType() == channelSession:
			srv.goChannel(nch, func(ch ssh.Channel, reqs <-chan *ssh.Request) { srv.session(conn, ch, reqs) })
		default:
			_ = nch.Reject(ssh.UnknownChannelType, nch.ChannelType())
		}
	}
}

// idleConn fails a read that waits longer than idle.
type idleConn struct {
	net.Conn
	idle time.Duration
}

func (c idleConn) Read(p []byte) (int, error) {
	if err := c.SetReadDeadline(time.Now().Add(c.idle)); err != nil {
		return 0, err
	}
	return c.Conn.Read(p)
}

// goChannel accepts nch and runs serve on it in a goroutine.
func (srv *Server) goChannel(nch ssh.NewChannel, serve func(ssh.Channel, <-chan *ssh.Request)) {
	ch, reqs, err := nch.Accept()
	if err != nil {
		return
	}
	srv.wg.Add(1)
	go func() {
		defer srv.wg.Done()
		defer ch.Close()
		serve(ch, reqs)
	}()
}

// session answers pty requests and runs the CLI on the shell.
func (srv *Server) session(conn io.Closer, ch ssh.Channel, reqs <-chan *ssh.Request) {
	for req := range reqs {
		switch req.Type {
		case requestPty:
			_ = req.Reply(true, nil)
		case requestShell:
			_ = req.Reply(true, nil)
			srv.wg.Add(1)
			go func() {
				defer srv.wg.Done()
				ssh.DiscardRequests(reqs)
			}()
			// An error only ends the session.
			_ = srv.sw.serve(ch, PrefixSSH)
			return
		case requestExec:
			var msg struct{ Command string }
			_ = ssh.Unmarshal(req.Payload, &msg)
			remote, ok := strings.CutPrefix(msg.Command, scpSinkCmd)
			_ = req.Reply(ok, nil)
			if !ok {
				continue
			}
			status, drop := srv.sw.sink(ch, remote)
			if drop {
				conn.Close()
				return
			}
			_, _ = ch.SendRequest(requestStatus, false, ssh.Marshal(struct{ Status uint32 }{status}))
			return
		default:
			_ = req.Reply(false, nil)
		}
	}
}
