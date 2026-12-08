package state

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/uubk/icx-gnmi/session"
)

// redialAfter is the least time between two attempts to open the session.
const redialAfter = 30 * time.Second

// Conn is a CLI session of its own for show commands, opened when the first
// is asked and again after it is lost. It is a Shower for several pollers,
// which take turns.
type Conn struct {
	dial func(ctx context.Context) (io.ReadWriteCloser, error)
	opts session.Options
	log  *slog.Logger
	now  func() time.Time

	// turn holds a token while no command runs.
	turn chan struct{}
	// The rest is owned by who holds the token.
	s *session.Session
	// failed is why the session could not be opened last, at the time tried.
	failed error
	tried  time.Time
	// stale tells that the session is to be opened anew before its next
	// command.
	stale atomic.Bool

	stats connStats
}

// NewConn returns a Conn that opens its sessions with dial and opts, whose
// Timeout bounds one show command.
func NewConn(dial func(ctx context.Context) (io.ReadWriteCloser, error), opts session.Options, log *slog.Logger, now func() time.Time) *Conn {
	c := &Conn{dial: dial, opts: opts, log: log, now: now, turn: make(chan struct{}, 1)}
	c.turn <- struct{}{}
	c.opts.OnTyped = func() { c.stats.typed.Add(1) }
	return c
}

// Show runs a show command. After a failure the session is closed, and the
// next call opens another one.
func (c *Conn) Show(ctx context.Context, command string) (string, error) {
	return c.run(ctx, func(s *session.Session) (string, error) { return s.Show(ctx, command) })
}

// Probe runs a probe as session.Probe does, in a turn as Show does: the
// pollers wait for it. A probe whose ctx ends is stopped with Ctrl-C, and
// the session is kept; where Ctrl-C does not stop it, the session is
// closed, which ends it on the switch.
func (c *Conn) Probe(ctx context.Context, command string, timeout time.Duration) (string, error) {
	return c.run(ctx, func(s *session.Session) (string, error) { return s.Probe(ctx, command, timeout) })
}

// run runs do on the session, opened for it when there is none.
func (c *Conn) run(ctx context.Context, do func(*session.Session) (string, error)) (string, error) {
	select {
	case <-c.turn:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	defer func() { c.turn <- struct{}{} }()
	if c.stale.Swap(false) {
		// The switch is back: a session it refused before says nothing.
		c.failed = nil
		if c.s != nil {
			c.s.Close()
			c.s = nil
			c.stats.up.Store(false)
		}
	}
	if c.s == nil {
		if err := c.open(ctx); err != nil {
			return "", err
		}
	}
	text, err := do(c.s)
	if errors.Is(err, session.ErrInterrupted) {
		return "", err
	}
	if err != nil {
		c.s.Close()
		c.s = nil
		c.stats.up.Store(false)
		if ctx.Err() == nil {
			c.log.Warn("the session for state is lost; the next read opens another one", "error", err)
		}
		return "", err
	}
	return text, nil
}

// Reopen makes the next command open a new session, also within
// redialAfter of one that failed: the switch restarted, and the session
// there is one of before. It waits for nothing.
func (c *Conn) Reopen() { c.stale.Store(true) }

// open opens the session, at most once every redialAfter.
func (c *Conn) open(ctx context.Context) error {
	if c.failed != nil && c.now().Sub(c.tried) < redialAfter {
		return c.failed
	}
	c.tried = c.now()
	rw, err := c.dial(ctx)
	if err == nil {
		c.s, err = session.New(ctx, rw, c.opts)
	}
	if err != nil {
		c.failed = fmt.Errorf("session for state: %w", err)
		return c.failed
	}
	c.failed = nil
	c.stats.up.Store(true)
	c.stats.connects.Add(1)
	c.log.Info("session for state opened")
	return nil
}

// Close closes the session. No Show may run.
func (c *Conn) Close() {
	<-c.turn
	defer func() { c.turn <- struct{}{} }()
	if c.s != nil {
		c.s.Close()
		c.s = nil
		c.stats.up.Store(false)
	}
}
