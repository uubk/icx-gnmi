package session_test

import (
	"context"
	"io"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/fastiron"
)

// farEnd is a switch the test plays step by step. Its writes and reads wait
// for the other side, as over a pipe that does not buffer, and it is quiet
// (Quiet) only when the test says so, once the session has read all it
// sent, until the session types: that stands for Settle passing at that
// point, as late as the test wants.
type farEnd struct {
	out   chan string
	typed chan string
	done  chan struct{}

	mu   sync.Mutex
	cond *sync.Cond
	// sent counts what the test sent, entered the reads begun, typing the
	// writes begun.
	sent, entered, typing int
	quiet                 chan struct{}
	silent                bool
	closeOnce             sync.Once
}

func newFarEnd() *farEnd {
	f := &farEnd{out: make(chan string), typed: make(chan string), done: make(chan struct{}), quiet: make(chan struct{})}
	f.cond = sync.NewCond(&f.mu)
	return f
}

func (f *farEnd) Read(p []byte) (int, error) {
	f.mu.Lock()
	f.entered++
	f.cond.Broadcast()
	f.mu.Unlock()
	select {
	case c := <-f.out:
		return copy(p, c), nil
	case <-f.done:
		return 0, io.EOF
	}
}

func (f *farEnd) Write(p []byte) (int, error) {
	f.mu.Lock()
	f.typing++
	f.cond.Broadcast()
	f.mu.Unlock()
	f.busy()
	select {
	case f.typed <- string(p):
		return len(p), nil
	case <-f.done:
		return 0, io.ErrClosedPipe
	}
}

func (f *farEnd) Close() error {
	f.closeOnce.Do(func() { close(f.done) })
	return nil
}

func (f *farEnd) Quiet() <-chan struct{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.quiet
}

// busy ends the quiet.
func (f *farEnd) busy() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.silent {
		f.quiet, f.silent = make(chan struct{}), false
	}
}

// say sends each chunk as a read of its own.
func (f *farEnd) say(chunks ...string) bool {
	for _, c := range chunks {
		f.busy()
		select {
		case f.out <- c:
		case <-f.done:
			return false
		}
		f.mu.Lock()
		f.sent++
		f.mu.Unlock()
	}
	return true
}

// hush makes the switch quiet once the session has taken all it sent (a
// read begun after the last chunk shows that) and waits until the session
// types.
func (f *farEnd) hush() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for f.entered <= f.sent {
		f.cond.Wait()
	}
	close(f.quiet)
	f.silent = true
	for typing := f.typing; f.typing == typing; {
		f.cond.Wait()
	}
}

// expect takes what the session types next.
func (f *farEnd) expect(t *testing.T, want string) bool {
	select {
	case got := <-f.typed:
		if got != want {
			t.Errorf("typed %q; want %q", got, want)
			return false
		}
		return true
	case <-f.done:
		t.Errorf("closed; want %q typed", want)
		return false
	}
}

// step is what the switch does next: say chunks, go quiet, or expect a
// line typed.
type step struct {
	say    []string
	hush   bool
	expect string
}

func say(chunks ...string) step { return step{say: chunks} }

var hush = step{hush: true}

func expect(typed string) step { return step{expect: typed} }

// The session logs in whenever the greeting comes: before it would type an
// empty line, after, or split around it; the switch's answer to the empty
// line may come after the session took the prompt, before the echo of the
// first command.
func TestLoginGreetingLate(t *testing.T) {
	const (
		prompt     = "SSH@sw#"
		user       = "SSH@sw>"
		skipPage   = "skip-page-display\r"
		skipAnswer = "skip-page-display\r\nDisable page display mode\r\n"
	)
	cases := []struct {
		name  string
		steps []step
	}{
		{
			name:  "on time",
			steps: []step{say("Welcome\r\n", prompt), hush, expect(skipPage), say(skipAnswer, prompt)},
		},
		{
			name: "after the empty line",
			steps: []step{
				hush, expect("\r"), say("Welcome\r\n", prompt, "\r\n", prompt), hush,
				expect(skipPage), say(skipAnswer, prompt),
			},
		},
		{
			name: "split around the empty line",
			steps: []step{
				say("Wel"), hush, expect("\r"), say("come\r\nSSH@", "sw#", "\r\n", prompt), hush,
				expect(skipPage), say(skipAnswer, prompt),
			},
		},
		{
			name: "answer to the empty line after the login",
			steps: []step{
				hush, expect("\r"), say("Welcome\r\n", prompt), hush,
				say("\r\n", prompt), expect(skipPage), say(skipAnswer, prompt),
			},
		},
		{
			name: "answer to the empty line after the login, in user EXEC",
			steps: []step{
				hush, expect("\r"), say("Welcome\r\n", user), hush,
				say("\r\n", user), expect("enable\r"), say("enable\r\nNo password has been assigned yet...\r\n", prompt),
				expect(skipPage), say(skipAnswer, prompt),
			},
		},
		{
			name: "answer to the empty line while the first command is typed",
			steps: []step{
				hush, expect("\r"), say("Welcome\r\n", prompt), hush,
				expect(skipPage), say("\r\n", prompt, skipAnswer, prompt),
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFarEnd()
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			var wg sync.WaitGroup
			wg.Add(1)
			go func() {
				defer wg.Done()
				steps := slices.Concat(c.steps, []step{expect("show clock\r"), say("show clock\r\n12:00:00\r\n", prompt)})
				for _, s := range steps {
					switch {
					case s.hush:
						f.hush()
					case s.expect != "":
						if !f.expect(t, s.expect) {
							return
						}
					case !f.say(s.say...):
						return
					}
				}
			}()
			s, err := session.New(ctx, f, session.Options{Dialect: fastiron.Dialect()})
			if err != nil {
				f.Close()
				wg.Wait()
				t.Fatal(err)
			}
			defer s.Close()
			out, err := s.Exec(ctx, "show clock")
			if err != nil || out != "12:00:00\n" {
				t.Errorf("show clock: %q, %v", out, err)
			}
			s.Close()
			wg.Wait()
		})
	}
}
