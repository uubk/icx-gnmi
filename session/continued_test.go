package session_test

import (
	"errors"
	"reflect"
	"regexp"
	"testing"

	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

// A line with continuation lines is typed, then its lines once the switch
// asks for them, each without a prompt; a switch that shows a prompt
// instead gets none of them.
func TestContinuation(t *testing.T) {
	const opener = "banner motd $"
	text := []string{"Welcome", "  to the lab", "", "end$"}
	cases := []struct {
		name string
		// grammar makes the switch ask for the text; without one it takes
		// the line as any other.
		grammar bool
		err     error
		sent    []string
	}{
		{"asked", true, nil, append([]string{opener}, text...)},
		{"not asked", false, session.ErrRejected, []string{opener}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sw := newSwitch(t)
			if c.grammar {
				sw.Grammar = fastiron.Grammar()
			}
			s := open(t, sw, sim.PrefixSSH, fast)
			if err := s.EnterConfig(t.Context()); err != nil {
				t.Fatal(err)
			}
			notes := []*regexp.Regexp{regexp.MustCompile(`^Enter TEXT message, End with the character '.'\.$`)}
			results, err := s.Configure(t.Context(), []session.Line{{Text: opener, Continuation: text, Notes: notes, Move: session.MoveStay}})
			if !errors.Is(err, c.err) || (c.err == nil) != (len(results) == 1) {
				t.Fatalf("Configure: %v, %+v; want %v", err, results, c.err)
			}
			var sent []string
			for _, l := range sw.Lines() {
				sent = append(sent, l.Text)
			}
			if !reflect.DeepEqual(sent, c.sent) {
				t.Errorf("the switch got %q; want %q", sent, c.sent)
			}
			if s.Mode() != session.ModeConfig {
				t.Errorf("mode %s", s.Mode())
			}
		})
	}
}
