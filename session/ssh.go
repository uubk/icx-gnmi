package session

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	"golang.org/x/crypto/ssh"
)

// The terminal the SSH shell asks for. The width keeps long config lines from
// wrapping in the echo.
const (
	ptyTerm   = "vt100"
	ptyWidth  = 512
	ptyHeight = 24
)

// dialTimeout bounds connecting to a host and opening its shell, through
// every jump host: a host that takes the connection and never answers holds
// it for this long at most.
const dialTimeout = 30 * time.Second

// SSH says how to reach a host over SSH.
type SSH struct {
	// Addr is host:port.
	Addr string
	User string
	Auth []ssh.AuthMethod
	// HostKey verifies the host's key; it is required.
	HostKey ssh.HostKeyCallback
	// The algorithms offered; an empty list offers the x/crypto defaults.
	// Older firmware may need algorithms from ssh.InsecureAlgorithms.
	KeyExchanges      []string
	Ciphers           []string
	MACs              []string
	HostKeyAlgorithms []string
	// Jump is the host the connection goes through, if any.
	Jump *SSH
}

// DialSSH opens a shell on target and returns it as a stream for New.
// Closing the stream closes the connections to target and its jump hosts.
func DialSSH(ctx context.Context, target SSH) (io.ReadWriteCloser, error) {
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	clients, err := dial(ctx, target)
	if err != nil {
		return nil, err
	}
	conn := &shell{clients: clients}
	stop := context.AfterFunc(ctx, func() { closeClients(clients) })
	err = conn.open(clients[len(clients)-1])
	if !stop() {
		err = errors.Join(ctx.Err(), err)
	}
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("ssh %s: %w", target.Addr, err)
	}
	return conn, nil
}

// PasswordAuth offers password for password and keyboard-interactive
// authentication, answering every keyboard-interactive question with it.
func PasswordAuth(password string) []ssh.AuthMethod {
	return []ssh.AuthMethod{
		ssh.Password(password),
		ssh.KeyboardInteractive(func(_, _ string, questions []string, _ []bool) ([]string, error) {
			answers := make([]string, len(questions))
			for i := range answers {
				answers[i] = password
			}
			return answers, nil
		}),
	}
}

// dial connects to hop through its jump hosts and returns the clients, the
// one for hop last.
func dial(ctx context.Context, hop SSH) ([]*ssh.Client, error) {
	if hop.HostKey == nil {
		return nil, fmt.Errorf("ssh %s: no host key check", hop.Addr)
	}
	var clients []*ssh.Client
	var conn net.Conn
	var err error
	if hop.Jump != nil {
		if clients, err = dial(ctx, *hop.Jump); err != nil {
			return nil, err
		}
		conn, err = clients[len(clients)-1].DialContext(ctx, "tcp", hop.Addr)
	} else {
		var d net.Dialer
		conn, err = d.DialContext(ctx, "tcp", hop.Addr)
	}
	if err != nil {
		closeClients(clients)
		return nil, fmt.Errorf("ssh %s: %w", hop.Addr, err)
	}
	cfg := &ssh.ClientConfig{
		Config: ssh.Config{
			KeyExchanges: hop.KeyExchanges,
			Ciphers:      hop.Ciphers,
			MACs:         hop.MACs,
		},
		User:              hop.User,
		Auth:              hop.Auth,
		HostKeyCallback:   hop.HostKey,
		HostKeyAlgorithms: hop.HostKeyAlgorithms,
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	c, chans, reqs, err := ssh.NewClientConn(conn, hop.Addr, cfg)
	if !stop() {
		err = errors.Join(ctx.Err(), err)
	}
	if err != nil {
		conn.Close()
		closeClients(clients)
		return nil, fmt.Errorf("ssh %s: %w", hop.Addr, err)
	}
	return append(clients, ssh.NewClient(c, chans, reqs)), nil
}

func closeClients(clients []*ssh.Client) {
	for i := len(clients) - 1; i >= 0; i-- {
		clients[i].Close()
	}
}

// shell is an interactive shell on an SSH connection.
type shell struct {
	clients []*ssh.Client
	session *ssh.Session
	stdin   io.WriteCloser
	stdout  io.Reader
}

func (c *shell) open(client *ssh.Client) error {
	var err error
	if c.session, err = client.NewSession(); err != nil {
		return err
	}
	if c.stdin, err = c.session.StdinPipe(); err != nil {
		return err
	}
	if c.stdout, err = c.session.StdoutPipe(); err != nil {
		return err
	}
	if err := c.session.RequestPty(ptyTerm, ptyHeight, ptyWidth, ssh.TerminalModes{ssh.ECHO: 1}); err != nil {
		return fmt.Errorf("pty: %w", err)
	}
	if err := c.session.Shell(); err != nil {
		return fmt.Errorf("shell: %w", err)
	}
	return nil
}

func (c *shell) Read(p []byte) (int, error)  { return c.stdout.Read(p) }
func (c *shell) Write(p []byte) (int, error) { return c.stdin.Write(p) }

func (c *shell) Close() error {
	if c.session != nil {
		c.session.Close()
	}
	closeClients(c.clients)
	return nil
}
