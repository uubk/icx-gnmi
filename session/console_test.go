package session_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

const (
	consoleUser = "exampleCo-admin"
	consolePass = "c0nsole-pw"
)

// consoleSwitch is a fake switch that applies what it is typed.
func consoleSwitch(t *testing.T) *sim.Switch {
	sw := newSwitch(t)
	sw.Grammar = fastiron.Grammar()
	t.Cleanup(func() { sw.Console().Close() })
	return sw
}

// A console session gets a prompt from whatever the last user left, and
// leaves the console logged out.
func TestConsoleStates(t *testing.T) {
	login := &session.Console{User: consoleUser, Password: consolePass}
	cases := []struct {
		name  string
		setup func(*sim.Switch)
		// typed is what someone typed on the console before.
		typed string
		opts  session.Options
		// state is what the console is in before the session.
		state string
	}{
		{name: "factory default", state: sim.LoggedOut},
		{name: "enable password", setup: func(sw *sim.Switch) { sw.EnablePassword = enablePass },
			opts: session.Options{EnablePassword: enablePass}, state: sim.LoggedOut},
		{name: "login", setup: func(sw *sim.Switch) { sw.ConsoleUser, sw.ConsolePassword = consoleUser, consolePass },
			opts: session.Options{Console: login}, state: sim.LoggedOut},
		{name: "login with a password only", setup: func(sw *sim.Switch) { sw.ConsolePassword = consolePass },
			opts: session.Options{Console: &session.Console{Password: consolePass}}, state: sim.LoggedOut},
		{name: "login half answered", setup: func(sw *sim.Switch) { sw.ConsoleUser, sw.ConsolePassword = consoleUser, consolePass },
			typed: "\rsomeone", opts: session.Options{Console: login}, state: sim.LoggedOut},
		{name: "logged in already", setup: func(sw *sim.Switch) { sw.ConsoleUser, sw.ConsolePassword = consoleUser, consolePass },
			typed: "\r" + consoleUser + "\r" + consolePass + "\renable\r", opts: session.Options{Console: login}, state: "privileged"},
		{name: "user EXEC", typed: "\r", state: "user"},
		{name: "privileged", typed: "\renable\r", state: "privileged"},
		{name: "config mode", typed: "\renable\rconfigure terminal\r", state: "config"},
		{name: "in a VLAN", typed: "\renable\rconfigure terminal\rvlan 2 by port\r", state: "config-vlan-2"},
		{name: "a line half typed", typed: "\renable\rconfigure terminal\rno vlan 2", state: "config"},
		{name: "a paged display", typed: "\renable\rshow running-config\r", state: "privileged"},
		{name: "a paged display, second page", typed: "\renable\rshow running-config\r \r", state: "privileged"},
		{name: "an enable question", setup: func(sw *sim.Switch) { sw.EnablePassword = enablePass },
			typed: "\renable\r", opts: session.Options{EnablePassword: enablePass}, state: "user"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sw := consoleSwitch(t)
			if c.setup != nil {
				c.setup(sw)
			}
			console := sw.Console()
			if c.typed != "" {
				console.Type(c.typed)
			}
			if got := console.State(); got != c.state {
				t.Fatalf("before the session the console is %s, want %s", got, c.state)
			}
			before := sw.Lines()
			if c.opts.Console == nil {
				c.opts.Console = &session.Console{}
			}
			c.opts.Dialect = fastiron.Dialect()
			s, err := session.New(t.Context(), console.Attach(), c.opts)
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			if s.Mode() != session.ModePrivileged {
				t.Errorf("mode %s", s.Mode())
			}
			text, err := s.RunningConfig(t.Context())
			if err != nil {
				t.Fatalf("RunningConfig: %v", err)
			}
			if !strings.Contains(text, "vlan 1 name DEFAULT-VLAN") || !strings.HasSuffix(text, "end\n") {
				t.Errorf("running configuration read short: %d bytes", len(text))
			}
			if err := s.EnterConfig(t.Context()); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Configure(t.Context(), []session.Line{{Text: "vlan 3999 by port", Mode: "config-vlan-3999"}}); err != nil {
				t.Fatal(err)
			}
			// Close finds the console in a VLAN.
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			if got := console.State(); got != sim.LoggedOut {
				t.Errorf("after the session the console is %s, want %s", got, sim.LoggedOut)
			}
			for _, l := range sw.Lines()[len(before):] {
				if l.Text != "vlan 3999 by port" && l.Text != "end" {
					t.Errorf("the session ran %q in %s", l.Text, l.Mode)
				}
			}
		})
	}
}

func TestConsoleLoginRefused(t *testing.T) {
	cases := []struct {
		name    string
		console session.Console
	}{
		{name: "no user name", console: session.Console{}},
		{name: "no password", console: session.Console{User: consoleUser}},
		{name: "wrong password", console: session.Console{User: consoleUser, Password: "another"}},
		{name: "wrong user", console: session.Console{User: "another", Password: consolePass}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sw := consoleSwitch(t)
			sw.ConsoleUser, sw.ConsolePassword = consoleUser, consolePass
			_, err := session.New(t.Context(), sw.Console().Attach(), session.Options{Dialect: fastiron.Dialect(), Console: &c.console})
			if !errors.Is(err, session.ErrLogin) {
				t.Fatalf("New: %v, want %v", err, session.ErrLogin)
			}
			if got := sw.Console().State(); got != sim.LoggedOut {
				t.Errorf("the console is %s", got)
			}
		})
	}
}

// A session that fails in the middle of a command still leaves the console
// logged out.
func TestConsoleLeftAfterFailure(t *testing.T) {
	cases := []struct {
		name string
		fail func(t *testing.T, s *session.Session)
	}{
		{name: "a command cut off", fail: func(t *testing.T, s *session.Session) {
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
			defer cancel()
			if _, err := s.Exec(ctx, "show slow"); err == nil {
				t.Fatal("the command was not cut off")
			}
		}},
		{name: "a line refused in a block", fail: func(t *testing.T, s *session.Session) {
			if err := s.EnterConfig(t.Context()); err != nil {
				t.Fatal(err)
			}
			_, err := s.Configure(t.Context(), []session.Line{{Text: "vlan 7 by port"}, {Text: "no such line"}})
			if !errors.Is(err, session.ErrRejected) {
				t.Fatalf("Configure: %v", err)
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sw := consoleSwitch(t)
			sw.Responses = map[string]sim.Response{
				"show slow": {Output: "late", Delay: 200 * time.Millisecond},
			}
			s, err := session.New(t.Context(), sw.Console().Attach(), session.Options{Dialect: fastiron.Dialect(), Console: &session.Console{}})
			if err != nil {
				t.Fatal(err)
			}
			c.fail(t, s)
			s.Close()
			if got := sw.Console().State(); got != sim.LoggedOut {
				t.Errorf("after the session the console is %s, want %s", got, sim.LoggedOut)
			}
		})
	}
}

// What the console prints unasked between two commands, and a log message
// among the output of one, are no part of an answer.
func TestConsoleUnsolicited(t *testing.T) {
	const message = "SYSLOG: <14>0d00h02m18s:" + hostname + " System: Interface ethernet 1/1/5, state up"
	sw := consoleSwitch(t)
	// The switch starts a log message with a line end of its own.
	sw.Responses = map[string]sim.Response{"vlan 8 by port": {Output: "\n" + message}}
	console := sw.Console()
	s, err := session.New(t.Context(), console.Attach(), session.Options{Dialect: fastiron.Dialect(), Console: &session.Console{}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	console.Print(message)
	console.Print("PoE: Power enabled on port 1/1/8.\n" + hostname + "#")
	if _, err := s.Exec(t.Context(), "show version"); !errors.Is(err, session.ErrRejected) {
		t.Fatalf("show version after unsolicited output: %v", err)
	}
	if err := s.EnterConfig(t.Context()); err != nil {
		t.Fatal(err)
	}
	console.Print(message)
	results, err := s.Configure(t.Context(), []session.Line{{Text: "vlan 8 by port"}})
	if err != nil {
		t.Fatal(err)
	}
	if results[0].Status != session.StatusOK || results[0].Output != "" {
		t.Errorf("the line with a log message in its answer: %+v", results[0])
	}
}

// Reload answers the switch's question, and a new session waits out the
// boot on the same line.
func TestConsoleReload(t *testing.T) {
	sw := consoleSwitch(t)
	sw.Version = "SW: Version 08.0.30uT311"
	console := sw.Console()
	opts := session.Options{Dialect: fastiron.Dialect(), Console: &session.Console{}}
	s, err := session.New(t.Context(), console.Attach(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EnterConfig(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Configure(t.Context(), []session.Line{{Text: "vlan 9 by port"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.ExitConfig(t.Context()); err != nil {
		t.Fatal(err)
	}
	// Not saved: the switch asks, and the session does not go on.
	if err := s.Reload(t.Context(), false); !errors.Is(err, session.ErrRejected) {
		t.Fatalf("Reload of a configuration not saved: %v", err)
	}
	s.Close()
	if got := console.State(); got != sim.LoggedOut {
		t.Fatalf("the console is %s", got)
	}

	s, err = session.New(t.Context(), console.Attach(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.WriteMemory(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.Reload(t.Context(), false); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	if _, err := s.Exec(t.Context(), "show version"); err == nil {
		t.Error("the session goes on after the reload")
	}
	s.Close()
	if !slices.Contains(sw.Commands(), "reload") {
		t.Errorf("commands %q", sw.Commands())
	}

	s, err = session.New(t.Context(), console.Attach(), opts)
	if err != nil {
		t.Fatalf("New after the reload: %v", err)
	}
	defer s.Close()
	text, err := s.RunningConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "vlan 9 ") {
		t.Error("the switch did not boot the saved configuration")
	}
}

// "reload" on a switch whose console asks for a login prints a warning
// before its question, which is no question about the configuration; with
// changes that are not saved the switch asks a second one, on two lines.
// The session answers with y and no line end, and the second question only
// where what is not saved may be lost.
func TestConsoleReloadQuestions(t *testing.T) {
	const (
		saved   = "enable aaa console\n!\nend\n"
		unsaved = "the reload without saving the running config? (enter 'y' or 'n'):"
	)
	cases := []struct {
		name            string
		change, discard bool
		// keys is what the session types for the reload; refused tells that
		// it does not reload.
		keys    string
		refused bool
	}{
		{name: "saved", keys: "reload\ry"},
		{name: "not saved", change: true, keys: "reload\ryn", refused: true},
		{name: "not saved, and it may be lost", change: true, discard: true, keys: "reload\ryy"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sw := &sim.Switch{Hostname: hostname, Grammar: fastiron.Grammar(), RunningConfig: saved,
				ConsoleUser: consoleUser, ConsolePassword: consolePass}
			console := sw.Console()
			defer console.Close()
			opts := session.Options{Dialect: fastiron.Dialect(), Console: &session.Console{User: consoleUser, Password: consolePass}}
			line := &typist{ReadWriteCloser: console.Attach()}
			s, err := session.New(t.Context(), line, opts)
			if err != nil {
				t.Fatal(err)
			}
			if c.change {
				if err := s.EnterConfig(t.Context()); err != nil {
					t.Fatal(err)
				}
				if _, err := s.Configure(t.Context(), []session.Line{{Text: "vlan 9 by port"}}); err != nil {
					t.Fatal(err)
				}
				if err := s.ExitConfig(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			err = s.Reload(t.Context(), c.discard)
			switch {
			case c.refused:
				if !errors.Is(err, session.ErrRejected) || !strings.Contains(err.Error(), unsaved) {
					t.Errorf("Reload: %v, want the question %q refused", err, unsaved)
				}
			case err != nil:
				t.Errorf("Reload: %v", err)
			}
			if got := line.since("reload"); got != c.keys {
				t.Errorf("keys %q, want %q", got, c.keys)
			}
			s.Close()
			if got := slices.Contains(sw.Commands(), "reload") && strings.Contains(sw.Saved(), "enable aaa console"); !got {
				t.Errorf("commands %q", sw.Commands())
			}
			s, err = session.New(t.Context(), console.Attach(), opts)
			if err != nil {
				t.Fatalf("New after the reload: %v", err)
			}
			defer s.Close()
			text, err := s.RunningConfig(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Contains(text, "vlan 9 "); got != c.refused {
				t.Errorf("VLAN 9 in the running configuration: %t", got)
			}
		})
	}
}
