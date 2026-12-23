package session_test

import (
	"bufio"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

func TestParseUptime(t *testing.T) {
	cases := []struct {
		text string
		want time.Duration
		ok   bool
	}{
		{"STACKID 1  system uptime is 2 minute(s) 35 second(s)\n", 2*time.Minute + 35*time.Second, true},
		{"STACKID 1  system uptime is 3 day(s) 4 hour(s) 5 minute(s) 6 second(s)\nSTACKID 2  system uptime is 7 minute(s)\n",
			3*24*time.Hour + 4*time.Hour + 5*time.Minute + 6*time.Second, true},
		{"STACKID 1  system uptime is 83 day(s) 16 hour(s) 31 second(s) \n", 83*24*time.Hour + 16*time.Hour + 31*time.Second, true},
		{"The system uptime is 10 days 1 hour 2 minutes 3 seconds\n", 10*24*time.Hour + time.Hour + 2*time.Minute + 3*time.Second, true},
		{"SW: Version 08.0.30uT7f3\n", 0, false},
		{"system uptime is unknown\n", 0, false},
	}
	for _, c := range cases {
		got, ok := session.ParseUptime(c.text)
		if got != c.want || ok != c.ok {
			t.Errorf("ParseUptime(%q) = %v, %t; want %v, %t", c.text, got, ok, c.want, c.ok)
		}
	}
}

func TestParseReload(t *testing.T) {
	cases := []struct {
		text string
		want session.Reload
		ok   bool
	}{
		{"No scheduled reload\n", session.Reload{}, true},
		{"Reload will start 0 days 0 hours 29 minutes 56 seconds from now\n", session.Reload{Scheduled: true, In: 29*time.Minute + 56*time.Second}, true},
		{"No reload is scheduled.\n", session.Reload{}, true},
		{"There is no scheduled reload\n", session.Reload{}, true},
		{"Reload scheduled in 9 minutes.\n", session.Reload{Scheduled: true, In: 9 * time.Minute}, true},
		{"Reload is scheduled after 1 day(s) 2 hour(s) 3 minute(s)\n", session.Reload{Scheduled: true, In: 26*time.Hour + 3*time.Minute}, true},
		{"Scheduled for 10:00\n", session.Reload{}, false},
		{"\n", session.Reload{}, false},
	}
	for _, c := range cases {
		got, ok := session.ParseReload(c.text)
		if got != c.want || ok != c.ok {
			t.Errorf("ParseReload(%q) = %+v, %t; want %+v, %t", c.text, got, ok, c.want, c.ok)
		}
	}
}

func TestParseEngineID(t *testing.T) {
	cases := []struct {
		text, want string
		ok         bool
	}{
		{"Local SNMP Engine ID: 800007c70300e05290ab60\nEngine Boots: 3\nEngine time: 5\n", "800007c70300e05290ab60", true},
		{"  Local SNMP Engine ID:800007C70300E05290AB60\n", "800007c70300e05290ab60", true},
		{"Local SNMP Engine ID: 800007c70300e05290ab6\n", "", false},
		{"Local SNMP Engine ID: 8000\n", "", false},
		{"Engine Boots: 3\n", "", false},
	}
	for _, c := range cases {
		id, ok := fastiron.ParseEngineID(c.text)
		if got := hex.EncodeToString(id); ok != c.ok || ok && got != c.want {
			t.Errorf("ParseEngineID(%q) = %s, %t; want %s, %t", c.text, got, ok, c.want, c.ok)
		}
	}
}

// A switch renamed by others shows a prompt the session does not know; the
// session takes it, from silence told by the stream or after Settle, and
// goes on at the new prompt without typing an empty line to find it again.
func TestRenamedByOthers(t *testing.T) {
	cases := []struct {
		name string
		run  func(t *testing.T, s *session.Session) error
	}{
		{"exec", func(t *testing.T, s *session.Session) error {
			_, err := s.Exec(t.Context(), "skip-page-display")
			return err
		}},
		{"running config", func(t *testing.T, s *session.Session) error {
			cfg, err := s.RunningConfig(t.Context())
			if err == nil && !strings.Contains(cfg, "hostname renamed\n") {
				t.Errorf("running config without the new name:\n%s", cfg)
			}
			return err
		}},
		{"config", func(t *testing.T, s *session.Session) error {
			if err := s.EnterConfig(t.Context()); err != nil {
				return err
			}
			if _, err := s.Configure(t.Context(), []session.Line{line("interface ve 10", "config-vif-10"), line("exit", session.ModeConfig)}); err != nil {
				return err
			}
			return s.ExitConfig(t.Context())
		}},
	}
	for _, c := range cases {
		for _, tells := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, silence told %t", c.name, tells), func(t *testing.T) {
				sw := newSwitch(t)
				sw.Grammar = fastiron.Grammar()
				rw := sw.Conn(sim.PrefixSSH)
				if !tells {
					rw = opaque{rw}
				}
				l := &logged{ReadWriteCloser: rw}
				s, err := session.New(t.Context(), l, fast)
				if err != nil {
					t.Fatal(err)
				}
				defer s.Close()
				other := open(t, sw, sim.PrefixSSH, fast)
				if err := other.EnterConfig(t.Context()); err != nil {
					t.Fatal(err)
				}
				if _, err := other.Configure(t.Context(), []session.Line{{Text: "hostname renamed", Renames: true, Host: "renamed"}}); err != nil {
					t.Fatal(err)
				}
				if err := c.run(t, s); err != nil {
					t.Fatal(err)
				}
				before := len(l.lines())
				if _, err := s.Exec(t.Context(), "skip-page-display"); err != nil {
					t.Fatal(err)
				}
				if typed := l.lines()[before:]; !slices.Equal(typed, []string{"skip-page-display\r"}) {
					t.Errorf("typed %q for the command after: the session lost the prompt", typed)
				}
			})
		}
	}
}

// logged is a stream that keeps what the session types. It tells when the
// switch waits for input where the stream it wraps does.
type logged struct {
	io.ReadWriteCloser
	mu    sync.Mutex
	typed []string
}

func (l *logged) Write(p []byte) (int, error) {
	l.mu.Lock()
	l.typed = append(l.typed, string(p))
	l.mu.Unlock()
	return l.ReadWriteCloser.Write(p)
}

func (l *logged) Quiet() <-chan struct{} {
	if q, ok := l.ReadWriteCloser.(interface{ Quiet() <-chan struct{} }); ok {
		return q.Quiet()
	}
	return nil
}

func (l *logged) lines() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.typed)
}

// pausing is a switch at the prompt "SSH@sw#" that answers "show slow" with
// a line shaped like another prompt, then pauses before the rest.
func pausing(pause time.Duration) io.ReadWriteCloser {
	client, server := net.Pipe()
	go func() {
		defer server.Close()
		r := bufio.NewReader(server)
		write := func(s string) bool {
			_, err := io.WriteString(server, s)
			return err == nil
		}
		if !write("SSH@sw#") {
			return
		}
		for {
			line, err := r.ReadString('\r')
			if err != nil {
				return
			}
			line = strings.TrimSuffix(line, "\r")
			if !write(line + "\r\n") {
				return
			}
			if line == "show slow" {
				write("first\r\nSSH@decoy#")
				time.Sleep(pause)
				write("\r\nlast\r\n")
			}
			if !write("SSH@sw#") {
				return
			}
		}
	}()
	return client
}

// Output that stops for a while at a line shaped like a prompt is not taken
// for the prompt of a renamed switch: the next command finds the prompt
// without an empty line typed.
func TestPausedPromptLikeOutput(t *testing.T) {
	const want = "first\nSSH@decoy#\nlast\n"
	l := &logged{ReadWriteCloser: pausing(5 * fast.Settle)}
	s, err := session.New(t.Context(), l, fast)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.Exec(t.Context(), "show slow")
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("output %q; want %q", got, want)
	}
	before := len(l.lines())
	if _, err := s.Exec(t.Context(), "skip-page-display"); err != nil {
		t.Fatal(err)
	}
	if typed := l.lines()[before:]; !slices.Equal(typed, []string{"skip-page-display\r"}) {
		t.Errorf("typed %q for the next command: the session lost the prompt", typed)
	}
}
