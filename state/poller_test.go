package state

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

// script is a Shower that answers with what answer returns.
type script struct {
	mu     sync.Mutex
	asked  int
	answer func(command string) (string, error)
}

func (s *script) Show(_ context.Context, command string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked++
	return s.answer(command)
}

// logLines are the messages logged, one per line.
type logLines struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *logLines) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *logLines) count(part string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Count(l.buf.String(), part)
}

func (l *logLines) logger() *slog.Logger { return slog.New(slog.NewTextHandler(l, nil)) }

const memoryText = "Stack unit 1:\nTotal DRAM: 100 bytes\n"

// A poll publishes the tree; a failure keeps it for withdrawAfter
// intervals and is logged once; the area is read again after it.
func TestPollerFailure(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	var fail error
	q := &script{answer: func(string) (string, error) { return "0200.0000.0001  1/1/1  Dynamic  1  7\n", fail }}
	var log logLines
	p := NewPoller(areaNamed(t, "mac", Options{MaxMACs: 10}), q, time.Minute, log.logger(), func() time.Time { return now })
	if snap, _ := p.Current(); snap != nil {
		t.Fatal("data before the first poll")
	}
	_, changed := p.Current()
	if wait := p.poll(t.Context()); wait != time.Minute {
		t.Errorf("next poll in %v", wait)
	}
	select {
	case <-changed:
	default:
		t.Error("a publish does not close the channel")
	}
	first, _ := p.Current()
	if first == nil || first.Time != now || at(first.Tree, "entry", "mac=0200.0000.0001", "vlan") != "7" {
		t.Fatalf("snapshot %+v", first)
	}

	fail = errors.New("connection closed")
	for range 3 {
		now = now.Add(time.Minute)
		p.poll(t.Context())
	}
	if snap, _ := p.Current(); snap != first {
		t.Error("the data is gone within three intervals of failures")
	}
	now = now.Add(time.Minute)
	p.poll(t.Context())
	if snap, _ := p.Current(); snap != nil {
		t.Error("the data is served after more than three intervals of failures")
	}
	if n := log.count("cannot read the state"); n != 1 {
		t.Errorf("the failure is logged %d times", n)
	}
	fail = nil
	p.poll(t.Context())
	if snap, _ := p.Current(); snap == nil || log.count("read again") != 1 {
		t.Error("the area is not read again")
	}
}

// An area the switch has no command for is served empty, said once, and
// asked again much later, also when it is polled before; one the switch
// does not run is asked again at the next poll. Lines left out are said
// once while they stay the same.
func TestPollerAbsentAndSkipped(t *testing.T) {
	var log logLines
	at := time.Unix(1_800_000_000, 0)
	now := func() time.Time { return at }
	unknown := &script{answer: func(string) (string, error) { return "Invalid input -> ospf neighbor\nType ? for a list\n", nil }}
	p := NewPoller(areaNamed(t, "ospf", Options{}), unknown, time.Second, log.logger(), now)
	for range 3 {
		if wait := p.poll(t.Context()); wait != unsupportedEvery {
			t.Errorf("an area the switch lacks is asked again in %v", wait)
		}
	}
	if snap, _ := p.Current(); snap == nil || len(snap.Tree) != 0 {
		t.Errorf("snapshot %+v; want an empty tree", snap)
	}
	if n := log.count("not served: not on this switch"); n != 1 || unknown.asked != 1 {
		t.Errorf("said %d times, asked %d times", n, unknown.asked)
	}
	at = at.Add(unsupportedEvery)
	if p.poll(t.Context()); unknown.asked != 2 || log.count("not served: not on this switch") != 1 {
		t.Errorf("after %v: asked %d times", unsupportedEvery, unknown.asked)
	}

	off := &script{answer: func(string) (string, error) { return lldpOff + "\n", nil }}
	p = NewPoller(areaNamed(t, "lldp", Options{}), off, time.Second, log.logger(), now)
	for range 3 {
		if wait := p.poll(t.Context()); wait != time.Second {
			t.Errorf("an area the switch does not run is asked again in %v", wait)
		}
	}
	if snap, _ := p.Current(); snap == nil || len(snap.Tree) != 0 || log.count("not served: not configured") != 1 {
		t.Errorf("snapshot %+v, said %d times", snap, log.count("not served: not configured"))
	}

	odd := &script{answer: func(string) (string, error) { return "MAC-Address  Port\nwhat is this 17\n", nil }}
	p = NewPoller(areaNamed(t, "mac", Options{MaxMACs: 10}), odd, time.Second, log.logger(), now)
	for range 3 {
		p.poll(t.Context())
	}
	if n := log.count("left out"); n != 1 || log.count("what is this N") != 1 {
		t.Errorf("lines left out are said %d times", n)
	}
}

// A command of an area that the switch does not know, as "show stack" on
// one that cannot stack, is said once, not as output that does not fit, and
// asked again much later; the rest of the area is served.
func TestPollerUnknownCommand(t *testing.T) {
	var log logLines
	clock := time.Unix(1_800_000_000, 0)
	asked := map[string]int{}
	q := &script{answer: func(command string) (string, error) {
		asked[command]++
		if command == showMemory {
			return memoryText, nil
		}
		return unknownPrefix + " -> " + command + "\nType ? for a list\n", nil
	}}
	p := NewPoller(areaNamed(t, "hardware", Options{}), q, time.Minute, log.logger(), func() time.Time { return clock })
	for range 3 {
		if wait := p.poll(t.Context()); wait != time.Minute {
			t.Errorf("next poll in %v", wait)
		}
		clock = clock.Add(time.Minute)
	}
	snap, _ := p.Current()
	if snap == nil || at(snap.Tree, "unit", "id=1", "memory", "total") != "100" {
		t.Errorf("snapshot %+v", snap)
	}
	if asked[showStack] != 1 || asked[showMemory] != 3 {
		t.Errorf("asked %v", asked)
	}
	if n := log.count("does not know commands"); n != 1 || log.count(showStack+";") != 1 || log.count("level=WARN") != 0 {
		t.Errorf("said %d times:\n%s", n, log.buf.String())
	}
	clock = clock.Add(unsupportedEvery)
	if p.poll(t.Context()); asked[showStack] != 2 || log.count("does not know commands") != 1 {
		t.Errorf("after %v: asked %v", unsupportedEvery, asked)
	}
}

// Run polls until its context ends.
func TestPollerRun(t *testing.T) {
	q := &script{answer: func(string) (string, error) { return memoryText, nil }}
	p := NewPoller(Area{Name: "x", Schema: hardwareModule, Every: time.Millisecond,
		Read: func(ctx context.Context, q Shower, _ conf.Tree) (conf.Tree, []string, error) {
			_, err := ask(ctx, q, showMemory)
			return conf.Tree{}, nil, err
		}}, q, 0, slog.New(slog.DiscardHandler), time.Now)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { p.Run(ctx); close(done) }()
	for {
		q.mu.Lock()
		n := q.asked
		q.mu.Unlock()
		if n >= 3 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run does not stop")
	}
}

// The session for state types show commands only, is opened at the first,
// and after a command that hangs or a session that is lost another one is
// opened, at most every redialAfter.
func TestConn(t *testing.T) {
	sw := &sim.Switch{Hostname: "sw", Responses: map[string]sim.Response{
		"show memory": {Output: memoryText},
		"show hang":   {Hang: true},
	}}
	now := time.Unix(1_800_000_000, 0)
	dials := 0
	var refuse error
	c := NewConn(func(context.Context) (io.ReadWriteCloser, error) {
		dials++
		if refuse != nil {
			return nil, refuse
		}
		return sw.Conn(sim.PrefixSSH), nil
	}, session.Options{Dialect: fastiron.Dialect()}, slog.New(slog.DiscardHandler), func() time.Time { return now })
	defer c.Close()
	if dials != 0 {
		t.Error("dialled before the first command")
	}
	for range 2 {
		if text, err := c.Show(t.Context(), "show memory"); err != nil || text != memoryText {
			t.Fatalf("Show: %q, %v", text, err)
		}
	}
	if _, err := c.Show(t.Context(), "write memory"); err == nil || dials != 1 {
		t.Errorf("a command that is no show command: %v, %d sessions", err, dials)
	}
	if dials != 1 {
		t.Errorf("%d sessions for two commands", dials)
	}
	if _, err := c.Show(t.Context(), "show hang"); err == nil {
		t.Error("a command that hangs returns")
	}
	if text, err := c.Show(t.Context(), "show memory"); err != nil || text != memoryText || dials != 3 {
		t.Errorf("after a hang: %q, %v, %d sessions", text, err, dials)
	}
	for _, cmd := range sw.Commands() {
		if cmd != "skip-page-display" && !strings.HasPrefix(cmd, "show ") {
			t.Errorf("the session typed %q", cmd)
		}
	}

	// A switch that takes no session is asked once in redialAfter.
	c.Close()
	refuse = errors.New("connection refused")
	for range 3 {
		if _, err := c.Show(t.Context(), "show memory"); !errors.Is(err, refuse) {
			t.Errorf("Show: %v", err)
		}
	}
	if dials != 4 {
		t.Errorf("%d sessions tried", dials)
	}
	now = now.Add(redialAfter)
	refuse = nil
	if _, err := c.Show(t.Context(), "show memory"); err != nil || dials != 5 {
		t.Errorf("after redialAfter: %v, %d sessions", err, dials)
	}
	// A switch seen to have restarted is asked at once.
	c.Close()
	refuse = errors.New("connection refused")
	if _, err := c.Show(t.Context(), "show memory"); !errors.Is(err, refuse) || dials != 6 {
		t.Errorf("Show: %v, %d sessions", err, dials)
	}
	refuse = nil
	c.Reopen()
	if _, err := c.Show(t.Context(), "show memory"); err != nil || dials != 7 {
		t.Errorf("after Reopen: %v, %d sessions", err, dials)
	}

	// A caller that gives up while another one holds the session returns.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	<-c.turn
	if _, err := c.Show(ctx, "show memory"); !errors.Is(err, context.Canceled) {
		t.Errorf("Show with the session taken: %v", err)
	}
	c.turn <- struct{}{}
}

func TestCancelledProbeDialDoesNotBlockPoll(t *testing.T) {
	sw := &sim.Switch{Hostname: "sw", Responses: map[string]sim.Response{"show memory": {Output: memoryText}}}
	probe, cancel := context.WithCancel(t.Context())
	defer cancel()
	c := NewConn(func(ctx context.Context) (io.ReadWriteCloser, error) {
		if ctx == probe {
			cancel()
			return nil, ctx.Err()
		}
		return sw.Conn(sim.PrefixSSH), nil
	}, session.Options{Dialect: fastiron.Dialect()}, slog.New(slog.DiscardHandler), time.Now)
	defer c.Close()
	if _, err := c.Probe(probe, "ping 10.1.2.3", time.Minute); !errors.Is(err, context.Canceled) {
		t.Fatalf("Probe: %v; want canceled", err)
	}
	if text, err := c.Show(t.Context(), "show memory"); err != nil || text != memoryText {
		t.Errorf("Show after cancelled probe: %q, %v", text, err)
	}
}

// A panic in the read of an area is a failed read, logged with its stack.
func TestPollerPanic(t *testing.T) {
	var log logLines
	a := areaNamed(t, "mac", Options{MaxMACs: 10})
	a.Read = func(context.Context, Shower, conf.Tree) (conf.Tree, []string, error) {
		var w []string
		return conf.Tree{"x": w[1]}, nil, nil
	}
	p := NewPoller(a, &script{}, time.Minute, log.logger(), time.Now)
	if wait := p.poll(t.Context()); wait > redialAfter {
		t.Errorf("next poll in %v; want a retry", wait)
	}
	if snap, _ := p.Current(); snap != nil || log.count("panic reading the area") != 1 || log.count("cannot read the state") != 1 {
		t.Errorf("snapshot %+v; log:\n%s", snap, log.buf.String())
	}
}
