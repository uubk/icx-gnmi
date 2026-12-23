package session_test

import (
	"context"
	"errors"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

const (
	hostname   = "sw-exampleCo-cx"
	configFile = "../fastiron/testdata/icx6610-stack-vrf-bgp.conf"
	enablePass = "s3cret"
)

// fast keeps tests quick where the stream does not tell when the switch
// waits for input; the fakes answer at once.
var fast = session.Options{Dialect: fastiron.Dialect(), Timeout: 5 * time.Second, Settle: 100 * time.Millisecond}

func runningConfig(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(configFile)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func newSwitch(t *testing.T) *sim.Switch {
	return &sim.Switch{Hostname: hostname, RunningConfig: runningConfig(t)}
}

func open(t *testing.T, sw *sim.Switch, prefix string, opts session.Options) *session.Session {
	t.Helper()
	s, err := session.New(t.Context(), sw.Conn(prefix), opts)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestLogin(t *testing.T) {
	cases := []struct {
		name   string
		prefix string
		setup  func(*sim.Switch)
		opts   session.Options
	}{
		{name: "ssh", prefix: sim.PrefixSSH},
		{name: "telnet", prefix: sim.PrefixTelnet},
		{name: "console", prefix: sim.PrefixConsole},
		{
			name: "enable password", prefix: sim.PrefixSSH,
			setup: func(sw *sim.Switch) { sw.EnablePassword = enablePass },
			opts:  session.Options{Dialect: fastiron.Dialect(), EnablePassword: enablePass},
		},
		{
			name: "hostname with a space", prefix: sim.PrefixSSH,
			setup: func(sw *sim.Switch) { sw.Hostname = "ICX6610-48 Router" },
		},
		{
			name: "banner that looks like prompts", prefix: sim.PrefixSSH,
			setup: func(sw *sim.Switch) {
				sw.Banner = "#####\nSSH@sw-exampleCo-cx#\nSSH@decoy>\nwelcome to sw-exampleCo-cx>\n"
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sw := newSwitch(t)
			if c.setup != nil {
				c.setup(sw)
			}
			opts := fast
			opts.EnablePassword = c.opts.EnablePassword
			s := open(t, sw, c.prefix, opts)
			if s.Mode() != session.ModePrivileged {
				t.Fatalf("mode %q; want %q", s.Mode(), session.ModePrivileged)
			}
			got, err := s.RunningConfig(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if got != sw.RunningConfig {
				t.Errorf("running config differs:\n%s", got)
			}
		})
	}
}

func TestLoginFails(t *testing.T) {
	cases := []struct {
		name     string
		password string
		want     error
	}{
		{"wrong enable password", "wrong", session.ErrMode},
		{"no enable password set", "", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sw := newSwitch(t)
			sw.EnablePassword = enablePass
			opts := fast
			opts.EnablePassword = c.password
			_, err := session.New(t.Context(), sw.Conn(sim.PrefixSSH), opts)
			if err == nil || c.want != nil && !errors.Is(err, c.want) {
				t.Fatalf("New: %v; want %v", err, c.want)
			}
		})
	}
}

// recv is a line the switch received.
func recv(mode, text string) sim.Line { return sim.Line{Mode: mode, Text: text} }

// line is a line to configure.
func line(text string, mode session.Mode) session.Line { return session.Line{Text: text, Mode: mode} }

func TestConfigure(t *testing.T) {
	const (
		ve10      = "interface ve 10"
		addr      = "ip address 192.0.2.1 255.255.255.0"
		vrf       = "vrf forwarding blue"
		vlan5     = "vlan 5 by port"
		eth       = "interface ethernet 1/3/1"
		disable   = "disable"
		modeVif   = "config-vif-10"
		modeVlan  = "config-vlan-5"
		modeEth   = "config-if-e1000-1/3/1"
		subnetErr = "Error: can only assign one primary ip address per subnet"
		trunkErr  = "Error - cannot configure secondary ports of a trunk"
		vrfWarn   = "Warning: All IPv4 and IPv6 addresses (including link-local) on this interface have been removed"
	)
	ok := func(line string, mode session.Mode) session.Result {
		return session.Result{Line: line, Mode: mode, Status: session.StatusOK}
	}
	cases := []struct {
		name      string
		responses map[string]sim.Response
		lines     []session.Line
		results   []session.Result
		// err and index describe the line Configure stops at.
		err   error
		index int
		sent  []sim.Line
	}{
		{
			name:  "all taken",
			lines: []session.Line{line(ve10, modeVif), line(addr, ""), line("exit", session.ModeConfig), line(vlan5, modeVlan), line(eth, modeEth)},
			results: []session.Result{
				ok(ve10, modeVif), ok(addr, modeVif), ok("exit", session.ModeConfig), ok(vlan5, modeVlan), ok(eth, modeEth),
			},
			sent: []sim.Line{recv("config", ve10), recv(modeVif, addr), recv(modeVif, "exit"), recv("config", vlan5), recv(modeVlan, eth)},
		},
		{
			name:      "error stops the run",
			responses: map[string]sim.Response{addr: {Output: subnetErr}},
			lines:     []session.Line{line(ve10, modeVif), line(addr, ""), line("ipv6 enable", "")},
			results: []session.Result{
				ok(ve10, modeVif), {Line: addr, Output: subnetErr + "\n", Mode: modeVif, Status: session.StatusError},
			},
			err: session.ErrRejected, index: 1,
			sent: []sim.Line{recv("config", ve10), recv(modeVif, addr)},
		},
		{
			name:      "error with a dash",
			responses: map[string]sim.Response{disable: {Output: trunkErr}},
			lines:     []session.Line{line(eth, modeEth), line(disable, ""), line("exit", "")},
			results: []session.Result{
				ok(eth, modeEth), {Line: disable, Output: trunkErr + "\n", Mode: modeEth, Status: session.StatusError},
			},
			err: session.ErrRejected, index: 1,
			sent: []sim.Line{recv("config", eth), recv(modeEth, disable)},
		},
		{
			name:      "unknown output is an error",
			responses: map[string]sim.Response{addr: {Output: "something happened"}},
			lines:     []session.Line{line(addr, ""), line(vlan5, "")},
			results:   []session.Result{{Line: addr, Output: "something happened\n", Mode: session.ModeConfig, Status: session.StatusError}},
			err:       session.ErrRejected, index: 0,
			sent: []sim.Line{recv("config", addr)},
		},
		{
			name:      "silent rejection of a mode-entering command",
			responses: map[string]sim.Response{ve10: {Reject: true}},
			lines:     []session.Line{line(ve10, modeVif), line(addr, "")},
			results:   []session.Result{ok(ve10, session.ModeConfig)},
			err:       session.ErrMode, index: 0,
			sent: []sim.Line{recv("config", ve10)},
		},
		{
			name:      "rejected mode-entering command with an error",
			responses: map[string]sim.Response{ve10: {Output: "Invalid input -> 10", Reject: true}},
			lines:     []session.Line{line(ve10, modeVif), line(addr, "")},
			results: []session.Result{
				{Line: ve10, Output: "Invalid input -> 10\n", Mode: session.ModeConfig, Status: session.StatusError},
			},
			err: session.ErrRejected, index: 0,
			sent: []sim.Line{recv("config", ve10)},
		},
		{
			// Without a mode to check, the result still shows where the line left the CLI.
			name:      "reported mode without a check",
			responses: map[string]sim.Response{ve10: {Reject: true}},
			lines:     []session.Line{line(ve10, "")},
			results:   []session.Result{ok(ve10, session.ModeConfig)},
			sent:      []sim.Line{recv("config", ve10)},
		},
		{
			name:      "warning goes on",
			responses: map[string]sim.Response{vrf: {Output: vrfWarn}},
			lines:     []session.Line{line(ve10, modeVif), line(vrf, ""), line(addr, "")},
			results: []session.Result{
				ok(ve10, modeVif), {Line: vrf, Output: vrfWarn + "\n", Mode: modeVif, Status: session.StatusWarning}, ok(addr, modeVif),
			},
			sent: []sim.Line{recv("config", ve10), recv(modeVif, vrf), recv(modeVif, addr)},
		},
		{
			name: "moves as required",
			lines: []session.Line{
				{Text: ve10, Move: session.MoveChange}, {Text: addr, Move: session.MoveStay}, {Text: "exit", Move: session.MoveChange},
			},
			results: []session.Result{ok(ve10, modeVif), ok(addr, modeVif), ok("exit", session.ModeConfig)},
			sent:    []sim.Line{recv("config", ve10), recv(modeVif, addr), recv(modeVif, "exit")},
		},
		{
			name:      "a line that must change the mode and does not",
			responses: map[string]sim.Response{ve10: {Reject: true}},
			lines:     []session.Line{{Text: ve10, Move: session.MoveChange}, line(addr, "")},
			results:   []session.Result{ok(ve10, session.ModeConfig)},
			err:       session.ErrMode, index: 0,
			sent: []sim.Line{recv("config", ve10)},
		},
		{
			name:    "a line that must keep the mode and does not",
			lines:   []session.Line{{Text: ve10, Move: session.MoveStay}, line(addr, "")},
			results: []session.Result{ok(ve10, modeVif)},
			err:     session.ErrMode, index: 0,
			sent: []sim.Line{recv("config", ve10)},
		},
		{
			name:    "leaving config mode",
			lines:   []session.Line{line("end", ""), line(addr, "")},
			results: []session.Result{ok("end", session.ModePrivileged)},
			err:     session.ErrMode, index: 0,
			sent: []sim.Line{recv("config", "end")},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sw := newSwitch(t)
			sw.Responses = c.responses
			s := open(t, sw, sim.PrefixSSH, fast)
			if err := s.EnterConfig(t.Context()); err != nil {
				t.Fatal(err)
			}
			results, err := s.Configure(t.Context(), c.lines)
			if !reflect.DeepEqual(results, c.results) {
				t.Errorf("results:\n got %+v\nwant %+v", results, c.results)
			}
			if !reflect.DeepEqual(sw.Lines(), c.sent) {
				t.Errorf("switch received:\n got %+v\nwant %+v", sw.Lines(), c.sent)
			}
			if c.err == nil {
				if err != nil {
					t.Fatalf("Configure: %v", err)
				}
				if err := s.ExitConfig(t.Context()); err != nil {
					t.Fatal(err)
				}
				if err := s.WriteMemory(t.Context()); err != nil {
					t.Fatal(err)
				}
				if sw.Saves() != 1 {
					t.Errorf("saves %d; want 1", sw.Saves())
				}
				return
			}
			var lineErr *session.LineError
			if !errors.As(err, &lineErr) || !errors.Is(err, c.err) || lineErr.Index != c.index {
				t.Fatalf("Configure: %v; want %v at line %d", err, c.err, c.index)
			}
		})
	}
}

func TestPromptLikeOutput(t *testing.T) {
	// Lines that end in "#" or ">", or hold the prompt with something else.
	const flash = "sw-exampleCo-cx#\nSSH@sw-exampleCo-cx\n#\nSSH@other#\nSSH@sw-exampleCo-cx(config)\n  SSH@sw-exampleCo-cx#\n>\n"
	// A banner holding the exact prompt as a line of the configuration.
	const banner = "banner motd $\nSSH@sw-exampleCo-cx#\nhostname#$\n"
	sw := newSwitch(t)
	sw.Responses = map[string]sim.Response{"show flash": {Output: flash}}
	sw.RunningConfig = strings.Replace(sw.RunningConfig, "hostname sw-exampleCo-cx\n", "hostname sw-exampleCo-cx\n"+banner, 1)
	s := open(t, sw, sim.PrefixSSH, fast)
	got, err := s.Exec(t.Context(), "show flash")
	if err != nil {
		t.Fatal(err)
	}
	if got != flash {
		t.Errorf("Exec output:\n%q\nwant\n%q", got, flash)
	}
	cfg, err := s.RunningConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if cfg != sw.RunningConfig {
		t.Errorf("running config differs:\n%s", cfg)
	}
}

func TestExecRejected(t *testing.T) {
	s := open(t, newSwitch(t), sim.PrefixSSH, fast)
	out, err := s.Exec(t.Context(), "show nothing")
	if !errors.Is(err, session.ErrRejected) {
		t.Fatalf("Exec: %q, %v; want %v", out, err, session.ErrRejected)
	}
	// The session goes on after a rejected command.
	if _, err := s.Exec(t.Context(), "skip-page-display"); err != nil {
		t.Fatal(err)
	}
}

// A command the switch does not answer fails after Timeout, or when its
// context ends; at once where the stream tells that the switch waits.
func TestStop(t *testing.T) {
	const hang = "show tech-support"
	cases := []struct {
		name    string
		timeout time.Duration
		cancel  time.Duration
		// tells uses the fake switch's own stream, which tells when the
		// switch waits for input.
		tells bool
		run   func(context.Context, *session.Session) error
		want  error
	}{
		{
			name: "timeout", timeout: 500 * time.Millisecond,
			run:  func(ctx context.Context, s *session.Session) error { _, err := s.Exec(ctx, hang); return err },
			want: context.DeadlineExceeded,
		},
		{
			name: "cancel", cancel: 50 * time.Millisecond,
			run:  func(ctx context.Context, s *session.Session) error { _, err := s.Exec(ctx, hang); return err },
			want: context.Canceled,
		},
		{
			name: "cancel during config", cancel: 300 * time.Millisecond,
			run: func(ctx context.Context, s *session.Session) error {
				if err := s.EnterConfig(ctx); err != nil {
					return err
				}
				_, err := s.Configure(ctx, []session.Line{line("interface ve 10", ""), line(hang, ""), line("exit", "")})
				var lineErr *session.LineError
				if !errors.As(err, &lineErr) || lineErr.Index != 1 {
					t.Errorf("Configure: %v; want an error at line 1", err)
				}
				return err
			},
			want: context.Canceled,
		},
		{
			name: "silence told", tells: true, timeout: time.Hour,
			run:  func(ctx context.Context, s *session.Session) error { _, err := s.Exec(ctx, hang); return err },
			want: session.ErrSilent,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sw := newSwitch(t)
			sw.Responses = map[string]sim.Response{hang: {Hang: true}}
			opts := fast
			if c.timeout != 0 {
				opts.Timeout = c.timeout
			}
			rw := sw.Conn(sim.PrefixSSH)
			if !c.tells {
				rw = opaque{rw}
			}
			s, err := session.New(t.Context(), rw, opts)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			ctx := t.Context()
			if c.cancel != 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				defer cancel()
				time.AfterFunc(c.cancel, cancel)
			}
			start := time.Now()
			if err := c.run(ctx, s); !errors.Is(err, c.want) {
				t.Fatalf("got %v; want %v", err, c.want)
			}
			if d := time.Since(start); d > 2*time.Second {
				t.Errorf("stopped after %v", d)
			}
			// The switch may still answer, so the session takes no more commands.
			if _, err := s.Exec(t.Context(), "skip-page-display"); err == nil {
				t.Error("Exec after a stopped command succeeded")
			}
		})
	}
}

// opaque is a stream that cannot tell when the switch waits for input.
type opaque struct{ io.ReadWriteCloser }

func TestSecretLine(t *testing.T) {
	const secretLine = "username root password hunter2"
	sw := newSwitch(t)
	sw.Responses = map[string]sim.Response{secretLine: {Output: "Error: refused " + secretLine, Reject: true}}
	s := open(t, sw, sim.PrefixSSH, fast)
	if err := s.EnterConfig(t.Context()); err != nil {
		t.Fatal(err)
	}
	results, err := s.Configure(t.Context(), []session.Line{{Text: secretLine, Secrets: []string{"hunter2"}}})
	var lineErr *session.LineError
	if !errors.As(err, &lineErr) || !errors.Is(err, session.ErrRejected) {
		t.Fatalf("Configure: %v; want a rejection", err)
	}
	if r := results[0]; strings.Contains(err.Error(), "hunter2") || strings.Contains(r.Line, "hunter2") || strings.Contains(r.Output, "hunter2") {
		t.Errorf("the secret is in %q, %q or %q", err, r.Line, r.Output)
	}
	if got := sw.Lines(); len(got) != 1 || got[0].Text != secretLine {
		t.Errorf("switch received %v", got)
	}
}

// keeper is a stream that notes the secrets it is told of.
type keeper struct {
	io.ReadWriteCloser
	told []string
}

func (k *keeper) Secret(text string) { k.told = append(k.told, text) }

// A stream that keeps secrets is told the enable password and each secret
// value a line holds, and nothing else.
func TestSecretsTold(t *testing.T) {
	const secretLine = "username root password hunter2"
	sw := newSwitch(t)
	sw.EnablePassword = enablePass
	k := &keeper{ReadWriteCloser: sw.Conn(sim.PrefixSSH)}
	opts := fast
	opts.EnablePassword = enablePass
	s, err := session.New(t.Context(), k, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.EnterConfig(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Configure(t.Context(), []session.Line{{Text: "hostname sw"}, {Text: secretLine, Secrets: []string{"hunter2"}}}); err != nil {
		t.Fatal(err)
	}
	if want := []string{enablePass, "hunter2"}; !reflect.DeepEqual(k.told, want) {
		t.Errorf("told %q; want %q", k.told, want)
	}
}

func TestScheduleReload(t *testing.T) {
	cases := []struct {
		after time.Duration
		// want is the time scheduled, 0 for an error.
		want time.Duration
	}{
		{time.Minute, time.Minute},
		{90 * time.Second, 2 * time.Minute},
		{26*time.Hour + 3*time.Minute, 26*time.Hour + 3*time.Minute},
		{fastiron.MaxReload, fastiron.MaxReload},
		{0, 0},
		{fastiron.MaxReload + time.Second, 0},
	}
	for _, c := range cases {
		sw := newSwitch(t)
		s := open(t, sw, sim.PrefixSSH, fast)
		got, err := s.ScheduleReload(t.Context(), c.after)
		after, pending := sw.Reload()
		switch {
		case c.want == 0 && (err == nil || pending):
			t.Errorf("%v: %v, pending %t; want an error", c.after, err, pending)
		case c.want != 0 && (err != nil || got != c.want || after != c.want):
			t.Errorf("%v: %v, %v, the switch has %v; want %v", c.after, got, err, after, c.want)
		}
		if c.want != 0 {
			if err := s.CancelReload(t.Context()); err != nil {
				t.Fatal(err)
			}
			if _, pending := sw.Reload(); pending {
				t.Errorf("%v: the reload is still scheduled", c.after)
			}
		}
	}
}
