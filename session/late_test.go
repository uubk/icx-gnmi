package session_test

import (
	"fmt"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

// late is a line to a console that cannot tell silence and on which what
// the switch sends arrives lag after it was sent.
type late struct {
	rw     io.ReadWriteCloser
	lag    time.Duration
	chunks chan lateChunk
	rest   []byte
}

type lateChunk struct {
	data []byte
	at   time.Time
}

func newLate(rw io.ReadWriteCloser, lag time.Duration) *late {
	l := &late{rw: rw, lag: lag, chunks: make(chan lateChunk, 1024)}
	go func() {
		defer close(l.chunks)
		for {
			buf := make([]byte, 4096)
			n, err := rw.Read(buf)
			if n > 0 {
				l.chunks <- lateChunk{buf[:n], time.Now().Add(lag)}
			}
			if err != nil {
				return
			}
		}
	}()
	return l
}

func (l *late) Read(b []byte) (int, error) {
	if len(l.rest) == 0 {
		c, ok := <-l.chunks
		if !ok {
			return 0, io.EOF
		}
		time.Sleep(time.Until(c.at))
		l.rest = c.data
	}
	n := copy(b, l.rest)
	l.rest = l.rest[n:]
	return n, nil
}

func (l *late) Write(b []byte) (int, error) { return l.rw.Write(b) }
func (l *late) Close() error                { return l.rw.Close() }

// A console that answers later than Settle is typed no second empty line
// before it answered the first: the session waits for the answer, also
// for the questions of a login, and logs the console out all the same.
func TestConsoleAnswersLate(t *testing.T) {
	const settle = 500 * time.Millisecond
	states := []struct {
		name  string
		login bool
		// typed is what someone typed on the console before.
		typed string
	}{
		{"logged out", false, ""},
		{"user EXEC", false, "\r"},
		{"privileged", false, "\renable\r"},
		{"config mode", false, "\renable\rconfigure terminal\r"},
		{"a line half typed", false, "\renable\rconfigure terminal\rno vlan 2"},
		{"privileged behind a login", true, "\r" + consoleUser + "\r" + consolePass + "\renable\r"},
		{"logged out, with a login", true, ""},
	}
	type lateCase struct {
		name  string
		login bool
		typed string
		lag   time.Duration
	}
	var cases []lateCase
	for _, st := range states {
		// Later than Settle, and later than twice that. No lag is a multiple
		// of what the session waits, so no answer comes at the instant a
		// wait ends.
		for _, lag := range []time.Duration{settle*7/5 + 30*time.Millisecond, settle*12/5 + 30*time.Millisecond} {
			cases = append(cases, lateCase{fmt.Sprintf("%s, %v late", st.name, lag), st.login, st.typed, lag})
		}
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				sw := newSwitch(t)
				sw.Grammar = fastiron.Grammar()
				opts := session.Options{Dialect: fastiron.Dialect(), Console: &session.Console{}, Settle: settle, Timeout: time.Minute}
				if c.login {
					sw.ConsoleUser, sw.ConsolePassword = consoleUser, consolePass
					opts.Console = &session.Console{User: consoleUser, Password: consolePass}
				}
				console := sw.Console()
				defer console.Close()
				if c.typed != "" {
					console.Type(c.typed)
				}
				s, err := session.New(t.Context(), newLate(console.Attach(), c.lag), opts)
				if err != nil {
					t.Fatalf("New: %v", err)
				}
				if text, err := s.RunningConfig(t.Context()); err != nil || !strings.HasSuffix(text, "end\n") {
					t.Errorf("the running configuration: %d bytes, %v", len(text), err)
				}
				if err := s.Close(); err != nil {
					t.Fatal(err)
				}
				if got := console.State(); got != sim.LoggedOut {
					t.Errorf("after the session the console is %s, want %s", got, sim.LoggedOut)
				}
			})
		})
	}
}
