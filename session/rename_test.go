package session_test

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

// A line that changes the hostname changes the prompt the session waits for.
func TestRename(t *testing.T) {
	const (
		rename = "hostname sw-other"
		remove = "no hostname " + hostname
		fixed  = "sw"
	)
	cases := []struct {
		name string
		// grammar makes the fake apply the lines, and so change its prompt.
		grammar   bool
		responses map[string]sim.Response
		line      session.Line
		err       error
	}{
		{name: "to a name given", grammar: true, line: session.Line{Text: rename, Renames: true, Host: "sw-other"}},
		{name: "to a name the switch picks", grammar: true, line: session.Line{Text: remove, Renames: true}},
		{
			name: "rejected", grammar: true, responses: map[string]sim.Response{rename: {Output: "Error: no", Reject: true}},
			line: session.Line{Text: rename, Renames: true, Host: "sw-other"}, err: session.ErrRejected,
		},
		{name: "a prompt that stays", line: session.Line{Text: rename, Renames: true, Host: "sw-other"}, err: session.ErrMode},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sw := newSwitch(t)
			sw.Hostname, sw.Responses = fixed, c.responses
			if c.grammar {
				sw.Grammar = fastiron.Grammar()
			}
			s := open(t, sw, sim.PrefixSSH, fast)
			if err := s.EnterConfig(t.Context()); err != nil {
				t.Fatal(err)
			}
			_, err := s.Configure(t.Context(), []session.Line{c.line, line("interface ve 10", "")})
			if c.err == nil && err != nil || c.err != nil && !errors.Is(err, c.err) {
				t.Fatalf("Configure: %v; want %v", err, c.err)
			}
			// The session goes on, at the prompt the switch shows now.
			if err := s.ExitConfig(t.Context()); err != nil {
				t.Fatal(err)
			}
			if _, err := s.RunningConfig(t.Context()); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// The lines the hostname checks type on an ICX6430, one after the other in
// one session: the name taken away, so that the switch picks one (its
// default holds a blank, as "ICX6430-C12 Switch" is taken to), a new one,
// and the one of the starting configuration again.
func TestRenameSequence(t *testing.T) {
	const start = "sw-exampleCo-edge"
	data, err := os.ReadFile("../fastiron/testdata/icx6430-switch-image.conf")
	if err != nil {
		t.Fatal(err)
	}
	sw := &sim.Switch{Hostname: "ICX6430-C12 Switch", RunningConfig: string(data), Grammar: fastiron.Grammar()}
	s := open(t, sw, sim.PrefixSSH, fast)
	steps := []struct {
		line session.Line
		host string
	}{
		{session.Line{Text: "no hostname " + start, Renames: true}, "ICX6430-C12 Switch"},
		{session.Line{Text: "hostname conftest-sw", Renames: true, Host: "conftest-sw"}, "conftest-sw"},
		{session.Line{Text: "hostname " + start, Renames: true, Host: start}, start},
	}
	for _, step := range steps {
		if err := s.EnterConfig(t.Context()); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Configure(t.Context(), []session.Line{step.line, line("interface ethernet 1/1/4", "")}); err != nil {
			t.Fatalf("%q: %v", step.line.Text, err)
		}
		if err := s.ExitConfig(t.Context()); err != nil {
			t.Fatal(err)
		}
		text, err := s.RunningConfig(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(text, "\nhostname "+step.host+"\n"); got != (step.host != sw.Hostname) {
			t.Errorf("after %q the configuration holds the name %s: %t", step.line.Text, step.host, got)
		}
	}
}
