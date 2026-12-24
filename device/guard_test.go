package device_test

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	gpb "github.com/openconfig/gnmi/proto/gnmi"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/cli/gnmi"
	"github.com/uubk/gnxi-kit/v2/cli/plan"
	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/device"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

func TestGuard(t *testing.T) {
	const (
		guard    = 10 * time.Minute
		schedule = "reload after 00:00:10"
		cancel   = "reload cancel"
		refusal  = "Error - not allowed"
	)
	changed := func(t *testing.T) string {
		return edited(t, capture(t), vlan1242, vlan100+vlan1242, sysmax, sysmax3000)
	}
	cases := []struct {
		name      string
		responses map[string]sim.Response
		// cut makes dialling fail once the device has read the switch.
		cut bool
		// timeout is that of a command, when not the default.
		timeout time.Duration
		code    codes.Code
		msg     []string
		// want is the configuration the switch holds afterwards.
		want func(t *testing.T) string
		// pending tells that the guard reload stays scheduled, and refused
		// that the device refuses changes since it may be.
		pending, refused bool
		// lines counts the config lines typed, -1 for any.
		lines int
	}{
		{name: "the change holds", want: changed, lines: -1},
		{
			name: "the switch refuses the guard", responses: map[string]sim.Response{schedule: {Output: refusal, Reject: true}},
			code: codes.FailedPrecondition, msg: []string{"no line was typed", refusal}, want: capture,
		},
		{
			// The cancel that follows finds no reload, which the ICX6430
			// answers as a cancel; nothing stays scheduled.
			name: "the guard without an answer", responses: map[string]sim.Response{schedule: {Hang: true}}, timeout: 300 * time.Millisecond,
			code: codes.Unavailable, msg: []string{"no line was typed"}, want: capture,
		},
		{
			name: "a line rejected and taken back", responses: map[string]sim.Response{sysmax3000: {Output: refusal, Reject: true}},
			code: codes.Aborted, msg: []string{"taken back with", "the guard reload is cancelled"}, want: capture, lines: -1,
		},
		{
			name:      "a line rejected and the way back too",
			responses: map[string]sim.Response{sysmax3000: {Output: refusal, Reject: true}, "no vlan 100": {Output: refusal, Reject: true}},
			code:      codes.Internal, msg: []string{"differs from before the change", "stays scheduled"}, pending: true, refused: true, lines: -1,
			want: func(t *testing.T) string { return edited(t, capture(t), vlan1242, vlan100+vlan1242) },
		},
		{
			name: "the switch lost during the change", responses: map[string]sim.Response{sysmax3000: {Hang: true}}, timeout: 300 * time.Millisecond, cut: true,
			code: codes.Unavailable, msg: []string{"cannot be read back", "stays scheduled"}, pending: true, refused: true, lines: -1,
			want: func(t *testing.T) string { return edited(t, capture(t), vlan1242, vlan100+vlan1242) },
		},
		{
			// The switch answers as if it took the reload, and shows none.
			name: "the guard not shown", responses: map[string]sim.Response{schedule: {Reject: true}},
			code: codes.FailedPrecondition, msg: []string{"no line was typed", "shows no reload"}, want: capture,
		},
		{
			// The switch answers as if it cancelled the reload, and still
			// shows it.
			name: "the guard shown after its cancel", responses: map[string]sim.Response{cancel: {Output: "Scheduled reload cancelled", Reject: true}},
			code: codes.Internal, msg: []string{"the switch holds the change", "still shows a reload", "stays scheduled"}, want: changed, pending: true, refused: true, lines: -1,
		},
		{
			name: "the guard cannot be cancelled", responses: map[string]sim.Response{cancel: {Output: refusal, Reject: true}},
			code: codes.Internal, msg: []string{"the switch holds the change", "stays scheduled", "without the change"}, want: changed, pending: true, refused: true, lines: -1,
		},
	}
	root := fastiron.Grammar()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			opts := device.Options{Save: true, Guard: guard}
			if c.timeout != 0 {
				opts.Session = fast
				opts.Session.Timeout = c.timeout
			}
			b := newBench(t, capture(t), opts, func(b *bench) { b.sw.Responses = c.responses })
			b.wait(loaded)
			if c.cut {
				b.limit.Store(b.dials.Load())
			}
			_, err := b.c.Set(t.Context(), whole(t, changed(t)))
			if status.Code(err) != c.code {
				t.Errorf("Set: %v; want %v", err, c.code)
			}
			for _, m := range c.msg {
				if !strings.Contains(status.Convert(err).Message(), m) {
					t.Errorf("the message lacks %q: %s", m, status.Convert(err).Message())
				}
			}
			if after, pending := b.sw.Reload(); pending != c.pending || pending && after != guard {
				t.Errorf("reload %v, pending %t; want %v, pending %t", after, pending, guard, c.pending)
			}
			if n := len(b.sw.Lines()); c.lines >= 0 && n != c.lines || c.lines < 0 && n == 0 {
				t.Errorf("%d config lines; want %d", n, c.lines)
			}
			saves := 0
			if c.code == codes.OK {
				saves = 1
			}
			if b.sw.Saves() != saves {
				t.Errorf("%d saves; want %d", b.sw.Saves(), saves)
			}
			b.limit.Store(0)
			for _, d := range plan.Verify(root, parse(t, c.want(t)), b.fake()) {
				t.Errorf("the switch differs: %s", d)
			}
			// No change is made while the reload may be pending.
			_, err = b.c.Set(t.Context(), &gpb.SetRequest{Update: []*gpb.Update{update("/fastiron/vlan[id=1242]/name", `"servers"`)}})
			if refused := status.Code(err) == codes.FailedPrecondition && strings.Contains(err.Error(), "no change before the guard reload"); refused != c.refused {
				t.Errorf("Set after: %v; want it refused %t", err, c.refused)
			}
			if !c.pending {
				return
			}
			// The reload brings the switch back to its saved configuration,
			// which the device reads again.
			if !b.sw.Fire() {
				t.Fatal("no reload fired")
			}
			b.dev.Stale()
			b.wait(func(s *gnmi.Snapshot) bool {
				return s != nil && len(plan.Verify(root, parse(t, capture(t)), s.Tree)) == 0
			})
		})
	}
}

// A reload others scheduled since the device last read the switch is not
// replaced by a guard, nor cancelled: the change is refused.
func TestGuardLeavesOthersReload(t *testing.T) {
	b := newBench(t, capture(t), device.Options{Save: true, Guard: 10 * time.Minute}, nil)
	b.wait(loaded)
	other, err := session.New(t.Context(), b.sw.Conn(sim.PrefixSSH), fast)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err := other.ScheduleReload(t.Context(), 20*time.Minute); err != nil {
		t.Fatal(err)
	}
	_, err = b.c.Set(t.Context(), &gpb.SetRequest{Update: []*gpb.Update{update("/fastiron/vlan[id=1242]/name", `"servers"`)}})
	if status.Code(err) != codes.FailedPrecondition || !strings.Contains(err.Error(), "scheduled") {
		t.Errorf("Set: %v; want it refused while a reload is scheduled", err)
	}
	if after, pending := b.sw.Reload(); !pending || after != 20*time.Minute {
		t.Errorf("reload in %v, pending %t; want the one of the other session", after, pending)
	}
	if n := len(b.sw.Lines()); n != 0 {
		t.Errorf("%d config lines typed", n)
	}
}

// The commands a Set types around its lines, with the guard: a Set that
// types no line asks for no reload.
func TestSetCommands(t *testing.T) {
	cases := []struct {
		name string
		req  *gpb.SetRequest
		want []string
	}{
		{"a change", setSysmax, []string{"show running-config", "show reload", "reload after 00:00:10", "show reload",
			"configure terminal", "show running-config", "reload cancel", "show reload"}},
		{"a change the planner refuses", &gpb.SetRequest{Update: []*gpb.Update{update("/fastiron/mac-age-time", `5`)}},
			[]string{"show running-config"}},
		{"no change", &gpb.SetRequest{Update: []*gpb.Update{update("/fastiron/hostname", `"sw-exampleCo-cx"`)}},
			[]string{"show running-config"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := newBench(t, capture(t), device.Options{Guard: 10 * time.Minute}, nil)
			b.wait(loaded)
			b.waitState("read", func(st conf.Tree) bool { return at(st, "saved", "differs") != nil })
			from := len(b.sw.Commands())
			_, _ = b.c.Set(t.Context(), c.req)
			if got := b.sw.Commands()[from:]; !slices.Equal(got, c.want) {
				t.Errorf("typed %q; want %q", got, c.want)
			}
		})
	}
}

// msgCounter counts the log records by message.
type msgCounter struct {
	mu   sync.Mutex
	seen map[string]int
}

func (c *msgCounter) Enabled(context.Context, slog.Level) bool { return true }
func (c *msgCounter) WithAttrs([]slog.Attr) slog.Handler       { return c }
func (c *msgCounter) WithGroup(string) slog.Handler            { return c }
func (c *msgCounter) Handle(_ context.Context, r slog.Record) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.seen[r.Message]++
	return nil
}

func (c *msgCounter) count(prefix string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for m, k := range c.seen {
		if strings.HasPrefix(m, prefix) {
			n += k
		}
	}
	return n
}

// Without -save, the guard warns of the unsaved changes once, not with
// every Set.
func TestGuardWarnsUnsavedOnce(t *testing.T) {
	logs := &msgCounter{seen: map[string]int{}}
	b := newBench(t, capture(t), device.Options{Guard: 10 * time.Minute, Logger: slog.New(logs)}, nil)
	b.wait(loaded)
	b.waitState("read", func(st conf.Tree) bool { return at(st, "saved", "differs") != nil })
	for _, name := range []string{`"a"`, `"b"`, `"c"`} {
		if _, err := b.c.Set(t.Context(), &gpb.SetRequest{Update: []*gpb.Update{update("/fastiron/vlan[id=1242]/name", name)}}); err != nil {
			t.Fatal(err)
		}
	}
	if n := logs.count("the saved configuration differs"); n != 1 {
		t.Errorf("warned %d times", n)
	}
}
