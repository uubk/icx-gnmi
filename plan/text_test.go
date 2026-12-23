package plan_test

import (
	"reflect"
	"testing"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/cli/plan"
	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/apply"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

// A text of several lines is one step: its line with a delimiter, which
// the switch answers by asking for the text, then the text line by line
// without a prompt. A fake switch takes it so and prints it back.
func TestText(t *testing.T) {
	const text = "Welcome\nto the lab\n\nend"
	root := fastiron.Grammar()
	desired := parse(t, base)
	desired["banner"] = conf.Tree{"motd": text}
	p, err := plan.New(root, parse(t, base), desired)
	if err != nil {
		t.Fatal(err)
	}
	want := []plan.Step{{
		Line: "banner motd $", Continuation: []string{"Welcome", "to the lab", "", "end$"}, Mode: plan.TopMode,
		Notes: root.Child("banner").Child("motd").OpenNotes.Lines,
	}}
	if !reflect.DeepEqual(p.Steps, want) {
		t.Fatalf("steps:\n got %+v\nwant %+v", p.Steps, want)
	}

	sw := &sim.Switch{Hostname: "sw", RunningConfig: base, Grammar: root}
	s, err := session.New(t.Context(), sw.Conn(sim.PrefixSSH), session.Options{Dialect: fastiron.Dialect()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.EnterConfig(t.Context()); err != nil {
		t.Fatal(err)
	}
	results, err := s.Configure(t.Context(), apply.Lines(p))
	if err != nil {
		t.Fatal(err)
	}
	if r := results[0]; r.Status != session.StatusOK || r.Output != "Enter TEXT message, End with the character '$'.\n" || r.Mode != session.ModeConfig {
		t.Errorf("result %+v", r)
	}
	if err := s.ExitConfig(t.Context()); err != nil {
		t.Fatal(err)
	}
	running, err := s.RunningConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if left := plan.Verify(root, desired, parse(t, running)); len(left) > 0 {
		t.Errorf("the switch differs at %s:\n%s", left, running)
	}
}
