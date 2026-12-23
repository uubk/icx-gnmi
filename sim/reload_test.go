package sim_test

import (
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

// The commands of the scheduled reload answer as an ICX6430 does; with
// "enable aaa console" configured, after a warning.
func TestReloadCommands(t *testing.T) {
	const warning = "Warning: Console login authentication is enabled, Please make sure users are configured\n"
	cases := []struct {
		name string
		// console configures "enable aaa console".
		console bool
		// commands are typed in privileged EXEC in order; the last answers
		// with what out matches, or is rejected.
		commands []string
		out      string
		rejected bool
		// after is the reload scheduled afterwards, 0 for none.
		after time.Duration
	}{
		{name: "nothing scheduled", commands: []string{"show reload"}, out: "No scheduled reload\n"},
		{name: "schedule", commands: []string{"reload after 01:02:03"}, after: 26*time.Hour + 3*time.Minute},
		{name: "schedule with console login", console: true, commands: []string{"reload after 01:02:03"}, out: warning, after: 26*time.Hour + 3*time.Minute},
		{name: "schedule from a flash", commands: []string{"reload after 00:00:10 secondary"}, after: 10 * time.Minute},
		{name: "show", commands: []string{"reload after 01:02:10", "show reload"},
			out: "Reload will start 1 days 2 hours 10 minutes 0 seconds from now\n", after: 26*time.Hour + 10*time.Minute},
		{name: "schedule again", commands: []string{"reload after 00:00:10", "reload after 00:01:00"}, after: time.Hour},
		{name: "cancel", commands: []string{"reload after 00:00:10", "reload cancel"}, out: "Scheduled reload cancelled\n"},
		{name: "cancel with console login", console: true, commands: []string{"reload after 00:00:10", "reload cancel"}, out: warning + "Scheduled reload cancelled\n"},
		{name: "cancel nothing", commands: []string{"reload cancel"}, out: "No scheduled reload\n"},
		{name: "no time", commands: []string{"reload after 00:00:00"}, rejected: true},
		{name: "minutes only", commands: []string{"reload after 10"}, rejected: true},
		{name: "hours too many", commands: []string{"reload after 00:24:00"}, rejected: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// The switch's clock stands still.
			now := time.Now()
			sw := &sim.Switch{Hostname: "sw", Now: func() time.Time { return now }}
			if c.console {
				sw.Grammar, sw.RunningConfig = fastiron.Grammar(), "enable aaa console\n!\nend\n"
			}
			s, err := session.New(t.Context(), sw.Conn(sim.PrefixSSH), session.Options{Dialect: fastiron.Dialect()})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			var out string
			for _, cmd := range c.commands {
				out, err = s.Exec(t.Context(), cmd)
			}
			if c.rejected != errors.Is(err, session.ErrRejected) || !c.rejected && !regexp.MustCompile("^"+c.out+"$").MatchString(out) {
				t.Errorf("%q, %v; want %q, rejected %t", out, err, c.out, c.rejected)
			}
			if after, pending := sw.Reload(); pending != (c.after > 0) || after != c.after && pending {
				t.Errorf("reload %v, %t; want %v", after, pending, c.after)
			}
		})
	}
}

// A reload closes the connections and runs the saved configuration.
func TestFire(t *testing.T) {
	const (
		start = "hostname sw-a\n!\nend\n"
		saved = "hostname sw-b\n!\nend\n"
	)
	sw := &sim.Switch{Hostname: "sw", RunningConfig: start, Grammar: fastiron.Grammar()}
	if sw.Fire() {
		t.Error("a reload fired without one scheduled")
	}
	opts := session.Options{Dialect: fastiron.Dialect()}
	s, err := session.New(t.Context(), sw.Conn(sim.PrefixSSH), opts)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	configure := func(text string) {
		t.Helper()
		if err := s.EnterConfig(t.Context()); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Configure(t.Context(), []session.Line{{Text: text, Renames: true}}); err != nil {
			t.Fatal(err)
		}
		if err := s.ExitConfig(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	configure("hostname sw-b")
	if err := s.WriteMemory(t.Context()); err != nil {
		t.Fatal(err)
	}
	configure("hostname sw-c")
	if _, err := s.ScheduleReload(t.Context(), time.Minute); err != nil {
		t.Fatal(err)
	}
	if sw.Saved() != saved {
		t.Errorf("saved:\n%s\nwant:\n%s", sw.Saved(), saved)
	}
	if !sw.Fire() {
		t.Fatal("no reload fired")
	}
	if _, err := s.RunningConfig(t.Context()); err == nil {
		t.Error("the session outlives the reload")
	}
	if _, pending := sw.Reload(); pending {
		t.Error("the reload is still scheduled")
	}
	again, err := session.New(t.Context(), sw.Conn(sim.PrefixSSH), opts)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	running, err := again.RunningConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if running != saved {
		t.Errorf("running after the reload:\n%s\nwant:\n%s", running, saved)
	}
}

// The uptime leaves out a unit whose count is zero, as an ICX6430 prints it.
func TestUptimeLine(t *testing.T) {
	cases := []struct {
		up   time.Duration
		want string
	}{
		{83*24*time.Hour + 16*time.Hour + 31*time.Second, "uptime is 83 day(s) 16 hour(s) 31 second(s)\n"},
		{2*time.Minute + 35*time.Second, "uptime is 2 minute(s) 35 second(s)\n"},
		{24 * time.Hour, "uptime is 1 day(s)\n"},
	}
	for _, c := range cases {
		now := time.Now()
		sw := &sim.Switch{Hostname: "sw", Version: "SW: Version 08.0.30uT311\n", Booted: now.Add(-c.up), Now: func() time.Time { return now }}
		s, err := session.New(t.Context(), sw.Conn(sim.PrefixSSH), session.Options{Dialect: fastiron.Dialect()})
		if err != nil {
			t.Fatal(err)
		}
		text, up, err := s.Version(t.Context())
		s.Close()
		if err != nil || up != c.up || !strings.HasSuffix(text, c.want) {
			t.Errorf("%v: %v, %v\n%s", c.up, err, up, text)
		}
	}
}
