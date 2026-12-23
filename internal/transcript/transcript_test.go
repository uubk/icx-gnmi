package transcript_test

import (
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/gnxi-kit/v2/cli/transcript"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

const (
	enablePass = "en4ble-pw"
	secret     = "hunter2"
	secretLine = "username lab password " + secret
	running    = "vlan 10 by port\n!\nhostname sw\n!\nend\n"
)

var fast = session.Options{Dialect: fastiron.Dialect(), EnablePassword: enablePass}

func newSwitch() *sim.Switch {
	return &sim.Switch{Hostname: "sw", EnablePassword: enablePass, RunningConfig: running, Grammar: fastiron.Grammar()}
}

// exchange is what the tests type: a read, a secret and a change.
func exchange(t *testing.T, s *session.Session, lines ...string) {
	t.Helper()
	ctx := t.Context()
	if _, err := s.RunningConfig(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.EnterConfig(ctx); err != nil {
		t.Fatal(err)
	}
	var typed []session.Line
	for _, l := range lines {
		typed = append(typed, session.Line{Text: l, Secrets: secrets(l)})
	}
	if _, err := s.Configure(ctx, typed); err != nil {
		t.Fatal(err)
	}
	if err := s.ExitConfig(ctx); err != nil {
		t.Fatal(err)
	}
}

// secrets are the secret values of a line the tests type: the password of
// a username line.
func secrets(line string) []string {
	if pw, ok := strings.CutPrefix(line, "username lab password "); ok {
		return []string{pw}
	}
	return nil
}

func record(t *testing.T, sw *sim.Switch, lines ...string) string {
	t.Helper()
	tmp := t.TempDir()
	dir, err := transcript.OpenDir(tmp)
	if err != nil {
		t.Fatal(err)
	}
	rec, err := dir.Record(sw.Conn(sim.PrefixSSH))
	if err != nil {
		t.Fatal(err)
	}
	s, err := session.New(t.Context(), rec, fast)
	if err != nil {
		t.Fatal(err)
	}
	exchange(t, s, lines...)
	rec.Note("done")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	files, err := transcript.Files(tmp)
	if err != nil || len(files) != 1 {
		t.Fatalf("files %v, %v", files, err)
	}
	return files[0]
}

func TestRecordMasksSecrets(t *testing.T) {
	file := record(t, newSwitch(), secretLine, "vlan 20 by port")
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, secret := range []string{enablePass, secret} {
		if strings.Contains(text, secret) {
			t.Errorf("the transcript holds %q:\n%s", secret, text)
		}
	}
	for _, want := range []string{`"show running-config\r"`, `"` + transcript.Mask + `\r"`, `"username lab password ` + transcript.Mask + `\r"`, `"vlan 20 by port\r"`, "# done"} {
		if !strings.Contains(text, want) {
			t.Errorf("the transcript lacks %s:\n%s", want, text)
		}
	}
	events, err := transcript.Read(file)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i < len(events); i++ {
		if events[i].At < events[i-1].At {
			t.Errorf("event %d goes back in time", i)
		}
	}
}

func TestReplay(t *testing.T) {
	file := record(t, newSwitch(), secretLine, "vlan 20 by port")
	cases := []struct {
		name  string
		lines []string
		// mismatch is part of the mismatch reported; empty for none.
		mismatch string
	}{
		{"the same lines", []string{secretLine, "vlan 20 by port"}, ""},
		{"another secret", []string{"username lab password other", "vlan 20 by port"}, ""},
		{"another line", []string{secretLine, "vlan 30 by port"}, `"vlan 30 by port\r"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r, err := transcript.Open(file)
			if err != nil {
				t.Fatal(err)
			}
			s, err := session.New(t.Context(), r, fast)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			ctx := t.Context()
			if _, err := s.RunningConfig(ctx); err != nil {
				t.Fatal(err)
			}
			if err := s.EnterConfig(ctx); err != nil {
				t.Fatal(err)
			}
			var typed []session.Line
			for _, l := range c.lines {
				typed = append(typed, session.Line{Text: l, Secrets: secrets(l)})
			}
			_, err = s.Configure(ctx, typed)
			var m *transcript.Mismatch
			switch {
			case c.mismatch == "" && err != nil:
				t.Fatalf("Configure: %v", err)
			case c.mismatch == "":
				if err := s.ExitConfig(ctx); err != nil || !r.Done() {
					t.Errorf("ExitConfig: %v, done %t", err, r.Done())
				}
			case !errors.As(r.Err(), &m) || !strings.Contains(m.Error(), c.mismatch):
				t.Errorf("mismatch %v; want one with %s", r.Err(), c.mismatch)
			}
		})
	}
}

// A recording played to a switch that prints otherwise shows where.
func TestCompare(t *testing.T) {
	file := record(t, newSwitch(), "ipv6 unicast-routing", "interface ve 10", "ipv6 address 2001:db8::1/64")
	rec, err := transcript.Load(file)
	if err != nil || rec.Opened.IsZero() {
		t.Fatalf("load: %v, opened %v", err, rec.Opened)
	}
	cases := []struct {
		name string
		dev  sim.Deviations
		// edit changes the recording before it is played.
		edit func([]transcript.Event) []transcript.Event
		// pause holds the switch's output up after this many reads, for
		// longer than the quiet time.
		pause int
		// want is part of the first difference; empty for none.
		want string
	}{
		{name: "the same switch"},
		{name: "another prompt", dev: sim.Deviations{Prompts: map[string]string{"/interface/ve": "config-ve-{id}"}}, want: "config-ve-10"},
		{name: "a greeting that came after the first line typed", edit: greetingLate},
		// The fake switch goes on printing after the answer is taken; it
		// must not hold up the next line.
		{name: "an answer that ends early", edit: cutAnswer("show running-config", "hostname sw"), want: "end"},
		{name: "a switch that pauses in the middle of an answer", pause: 8},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sw := newSwitch()
			sw.Deviate = c.dev
			sw.EnablePassword = transcript.MaskedSecret
			played := rec
			if c.edit != nil {
				played.Events = c.edit(slices.Clone(rec.Events))
			}
			const quiet = 200 * time.Millisecond
			open := func() io.ReadWriteCloser {
				if c.pause == 0 {
					return sw.Conn(sim.PrefixSSH)
				}
				return &pausing{ReadWriteCloser: sw.Conn(sim.PrefixSSH), after: c.pause, pause: 3 * quiet}
			}
			diffs, err := transcript.Compare([]transcript.Recording{played}, open, quiet)
			if err != nil {
				t.Fatal(err)
			}
			switch {
			case c.want == "" && len(diffs) > 0:
				t.Errorf("differences %+v", diffs)
			case c.want != "" && (len(diffs) == 0 || !strings.Contains(diffs[0].Got, c.want)):
				t.Errorf("differences %+v; want one showing %s", diffs, c.want)
			}
		})
	}
}

// pausing is a stream whose reads stop for pause once, after a number of
// reads.
type pausing struct {
	io.ReadWriteCloser
	after int
	pause time.Duration
	reads int
}

func (p *pausing) Read(b []byte) (int, error) {
	if p.reads++; p.reads == p.after {
		time.Sleep(p.pause)
	}
	return p.ReadWriteCloser.Read(b)
}

// greetingLate moves what the switch sent before the first line typed to
// after it, as a recording shows it when the session typed before the
// greeting came.
func greetingLate(events []transcript.Event) []transcript.Event {
	first := slices.IndexFunc(events, func(e transcript.Event) bool { return e.Dir == transcript.ToSwitch })
	return slices.Concat(events[first:first+1], events[:first], events[first+1:])
}

// cutAnswer makes the recorded answer to the line that starts with cmd end
// with the line last.
func cutAnswer(cmd, last string) func([]transcript.Event) []transcript.Event {
	return func(events []transcript.Event) []transcript.Event {
		i := slices.IndexFunc(events, func(e transcript.Event) bool {
			return e.Dir == transcript.ToSwitch && strings.HasPrefix(e.Data, cmd)
		})
		j := i + 1
		var answer strings.Builder
		for ; j < len(events) && events[j].Dir == transcript.FromSwitch; j++ {
			answer.WriteString(events[j].Data)
		}
		text := answer.String()
		cut := events[i+1]
		cut.Data = text[:strings.Index(text, last)+len(last)]
		return slices.Concat(events[:i+1], []transcript.Event{cut}, events[j:])
	}
}
