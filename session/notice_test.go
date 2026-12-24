package session_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

// What an ICX6430 printed on its console for a port that was disabled: the
// notice, and the log message that repeats it.
const (
	poeNotice = "PoE: Power disabled on port 1/1/4 because of admin off."
	poeLog    = "SYSLOG: <14>Nov 28 17:59:45 " + hostname + " System: " + poeNotice + " "
	portLog   = "SYSLOG: <14>Nov 28 17:59:45 " + hostname + " System: Interface ethernet 1/1/5, state up "
	outOfSync = "reply does not follow the command"
)

// warnings keeps the texts of the warnings a session logs.
type warnings struct {
	mu    sync.Mutex
	texts []string
}

func (w *warnings) Enabled(_ context.Context, l slog.Level) bool { return l >= slog.LevelWarn }
func (w *warnings) WithAttrs([]slog.Attr) slog.Handler           { return w }
func (w *warnings) WithGroup(string) slog.Handler                { return w }

func (w *warnings) Handle(_ context.Context, r slog.Record) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	r.Attrs(func(a slog.Attr) bool {
		w.texts = append(w.texts, a.Value.String())
		return true
	})
	return nil
}

func (w *warnings) hold(text string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return strings.Contains(strings.Join(w.texts, "\n"), text)
}

// typist is a line that keeps what is typed on it, and types each line
// other than it was meant where garble says so.
type typist struct {
	io.ReadWriteCloser
	garble func(string) string
	mu     sync.Mutex
	typed  strings.Builder
}

func (y *typist) Write(b []byte) (int, error) {
	text := string(b)
	if y.garble != nil {
		text = y.garble(text)
	}
	y.mu.Lock()
	y.typed.WriteString(text)
	y.mu.Unlock()
	if _, err := io.WriteString(y.ReadWriteCloser, text); err != nil {
		return 0, err
	}
	return len(b), nil
}

// Quiet tells silence where the line does.
func (y *typist) Quiet() <-chan struct{} {
	if q, ok := y.ReadWriteCloser.(interface{ Quiet() <-chan struct{} }); ok {
		return q.Quiet()
	}
	return nil
}

// since is what was typed from the last text on.
func (y *typist) since(text string) string {
	y.mu.Lock()
	defer y.mu.Unlock()
	typed := y.typed.String()
	return typed[max(strings.LastIndex(typed, text), 0):]
}

func (y *typist) count(text string) int {
	y.mu.Lock()
	defer y.mu.Unlock()
	return strings.Count(y.typed.String(), text)
}

// noticeSettle and noticeLag are the Settle of the sessions below and how
// late the console's output arrives on their line, which cannot tell
// silence.
const (
	noticeSettle = 500 * time.Millisecond
	noticeLag    = 30 * time.Millisecond
)

// A console prints notices and log messages wherever they fall in the
// answer to a line. Whole lines before an echo that is whole are no part of
// the answer, nor are a notice and the log message that repeats it within
// the answer; an echo that is cut in two, or misses a character, fails the
// session within Settle of the prompt, and a line of output no log message
// repeats fails the config line.
func TestConsoleNotices(t *testing.T) {
	const typed, garbled = "vlan 8 by port", "vlan 8 by prt"
	garble := func(text string) string { return strings.Replace(text, typed, garbled, 1) }
	type print struct {
		place sim.Place
		text  string
	}
	cases := []struct {
		name   string
		prints []print
		garble func(string) string
		// logged is what the session logs as printed unasked.
		logged []string
		// rejected and broken tell how the line fails: refused by the
		// switch, or with a session that cannot go on.
		rejected, broken bool
		output           string
	}{
		{name: "before the echo", prints: []print{{sim.BeforeEcho, poeNotice + "\n\n" + poeLog + "\n"}},
			logged: []string{poeNotice, poeLog}},
		{name: "before the echo, without a log message", prints: []print{{sim.BeforeEcho, poeNotice + "\n"}},
			logged: []string{poeNotice}},
		{name: "before the echo, ending like a prompt", prints: []print{{sim.BeforeEcho, poeNotice + "\n" + hostname + "(config)#"}},
			logged: []string{poeNotice}},
		{name: "in the echo", prints: []print{{sim.InEcho, poeNotice + "\n"}}, broken: true},
		{name: "log messages in the echo", prints: []print{{sim.InEcho, "\n" + poeLog + "\n\n" + portLog + "\n"}},
			logged: []string{poeLog, portLog}},
		{name: "log messages in an echo that misses a character", prints: []print{{sim.InEcho, "\n" + poeLog + "\n\n" + portLog + "\n"}},
			garble: garble, broken: true},
		{name: "a log message without its line end in the echo", prints: []print{{sim.InEcho, poeLog + "\n"}}, broken: true},
		{name: "before an echo that misses a character", prints: []print{{sim.BeforeEcho, poeNotice + "\n\n" + poeLog + "\n"}},
			garble: garble, broken: true},
		{name: "an echo that misses a character", garble: garble, broken: true},
		{name: "after the echo", prints: []print{{sim.AfterEcho, poeNotice + "\n\n" + poeLog + "\n"}},
			logged: []string{poeNotice, poeLog}},
		{name: "after the echo, its log message after the prompt",
			prints: []print{{sim.AfterEcho, poeNotice + "\n"}, {sim.AfterPrompt, "\n" + poeLog + "\n"}},
			logged: []string{poeNotice, poeLog}},
		{name: "after the echo, without a log message", prints: []print{{sim.AfterEcho, poeNotice + "\n"}},
			rejected: true, output: poeNotice + "\n"},
		{name: "after the echo, the log message of another notice",
			prints:   []print{{sim.AfterEcho, poeNotice + "\n\n" + strings.Replace(poeLog, "1/1/4", "1/1/5", 1) + "\n"}},
			rejected: true, output: poeNotice + "\n"},
		{name: "an error with a log message", prints: []print{{sim.AfterEcho, "Error - no such VLAN\n\nSYSLOG: <14>Nov 28 17:59:45 " + hostname + " System: Error - no such VLAN\n"}},
			rejected: true, output: "Error - no such VLAN\n"},
		{name: "a log message after the prompt", prints: []print{{sim.AfterPrompt, "\n" + poeLog + "\n"}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				sw := consoleSwitch(t)
				console := sw.Console()
				logs := &warnings{}
				line := &typist{ReadWriteCloser: newLate(console.Attach(), noticeLag), garble: c.garble}
				s, err := session.New(t.Context(), line, session.Options{Dialect: fastiron.Dialect(),
					Console: &session.Console{}, Settle: noticeSettle, Timeout: time.Minute, Logger: slog.New(logs),
				})
				if err != nil {
					t.Fatalf("New: %v", err)
				}
				defer s.Close()
				if err := s.EnterConfig(t.Context()); err != nil {
					t.Fatal(err)
				}
				for _, p := range c.prints {
					console.PrintAt(p.place, p.text)
				}
				start := time.Now()
				results, err := s.Configure(t.Context(), []session.Line{{Text: typed}})
				took := time.Since(start)
				switch {
				case c.broken:
					if err == nil || !strings.Contains(err.Error(), outOfSync) {
						t.Fatalf("Configure: %v, want %q", err, outOfSync)
					}
					if took > 2*noticeSettle {
						t.Errorf("the session failed after %v, want it within Settle of the prompt", took)
					}
					if _, err := s.Configure(t.Context(), []session.Line{{Text: "vlan 9 by port"}}); err == nil {
						t.Error("the session goes on after an echo it could not follow")
					}
					return
				case c.rejected:
					if !errors.Is(err, session.ErrRejected) {
						t.Fatalf("Configure: %v, want %v", err, session.ErrRejected)
					}
				case err != nil:
					t.Fatalf("Configure: %v", err)
				case results[0].Status != session.StatusOK:
					t.Errorf("the line is %s", results[0].Status)
				}
				if results[0].Output != c.output {
					t.Errorf("output %q, want %q", results[0].Output, c.output)
				}
				// The session goes on in step with the console.
				results, err = s.Configure(t.Context(), []session.Line{{Text: "vlan 9 by port", Mode: "config-vlan-9"}})
				if err != nil || results[0].Output != "" {
					t.Fatalf("the next line: %+v, %v", results, err)
				}
				for _, text := range c.logged {
					if !logs.hold(strings.TrimSpace(text)) {
						t.Errorf("no warning holds %q", text)
					}
				}
			})
		})
	}
}

// A log message cuts a line of a configuration the console prints in two:
// framed in line ends, as the switch prints it, it is taken out and the
// line is whole again. Without the line end before it the line it stands
// in is not known to be the switch's, and the read fails; a notice, which
// has no mark, stays.
func TestConsoleLogMessageInOutput(t *testing.T) {
	cases := []struct {
		name, text string
		// broken tells that the read fails, kept what the configuration
		// read holds besides the switch's.
		broken bool
		kept   string
	}{
		{name: "a log message", text: "\n" + poeLog + "\n"},
		{name: "two log messages", text: "\n" + poeLog + "\n\n" + portLog + "\n"},
		{name: "a log message without its line end", text: poeLog + "\n", broken: true},
		{name: "a notice", text: poeNotice + "\n", kept: poeNotice},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sw := consoleSwitch(t)
			console := sw.Console()
			s, err := session.New(t.Context(), console.Attach(), session.Options{Dialect: fastiron.Dialect(), Console: &session.Console{}})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			want, err := s.RunningConfig(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			for _, read := range []func(context.Context) (string, error){s.RunningConfig, s.StartupConfig} {
				console.PrintAt(sim.InOutput, c.text)
				got, err := read(t.Context())
				switch {
				case c.broken:
					if err == nil || !strings.Contains(err.Error(), outOfSync) {
						t.Errorf("the read: %v, want %q", err, outOfSync)
					}
				case err != nil:
					t.Errorf("the read: %v", err)
				case c.kept != "":
					if !strings.Contains(got, c.kept) {
						t.Errorf("the configuration read holds no %q", c.kept)
					}
				case got != want:
					t.Errorf("the configuration read differs: %q", got)
				}
			}
		})
	}
}

// The console of an ICX6430 prints a log message in the answer to "disable"
// in a port, and the notice of the PoE controller before the echo of the
// line typed next.
func TestConsoleDisableNotice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sw := consoleSwitch(t)
		sw.ConsoleNotices = true
		logs := &warnings{}
		s, err := session.New(t.Context(), newLate(sw.Console().Attach(), noticeLag), session.Options{Dialect: fastiron.Dialect(),
			Console: &session.Console{}, Settle: noticeSettle, Timeout: time.Minute, Logger: slog.New(logs),
		})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		defer s.Close()
		if err := s.EnterConfig(t.Context()); err != nil {
			t.Fatal(err)
		}
		results, err := s.Configure(t.Context(), []session.Line{
			{Text: "interface ethernet 1/1/4", Mode: "config-if-e*-1/1/4"}, {Text: "disable"}, {Text: "exit", Mode: session.ModeConfig},
		})
		if err != nil {
			t.Fatalf("Configure: %v", err)
		}
		for _, r := range results {
			if r.Status != session.StatusOK || strings.TrimSpace(r.Output) != "" {
				t.Errorf("%q: %s, output %q", r.Line, r.Status, r.Output)
			}
		}
		for _, text := range []string{"PORT: 1/1/4 disabled by", poeNotice, "System: " + poeNotice} {
			if !logs.hold(text) {
				t.Errorf("no warning holds %q", text)
			}
		}
	})
}

// A log message the console prints after a login question is not the line
// the console waits at: the session answers the question, once.
func TestConsoleLoginBehindLogMessage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sw := consoleSwitch(t)
		sw.ConsoleUser, sw.ConsolePassword = consoleUser, consolePass
		console := sw.Console()
		console.PrintAt(sim.AfterPrompt, "\n"+poeLog+"\n")
		line := &typist{ReadWriteCloser: newLate(console.Attach(), noticeLag)}
		s, err := session.New(t.Context(), line, session.Options{Dialect: fastiron.Dialect(),
			Console: &session.Console{User: consoleUser, Password: consolePass}, Settle: noticeSettle, Timeout: time.Minute,
		})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if got := line.count(consoleUser + "\r"); got != 1 {
			t.Errorf("the session typed the user name %d times", got)
		}
		if got := line.count(consolePass + "\r"); got != 1 {
			t.Errorf("the session typed the password %d times", got)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		if got := console.State(); got != sim.LoggedOut {
			t.Errorf("after the session the console is %s", got)
		}
	})
}
