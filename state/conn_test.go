package state

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/oper"

	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

const memoryText = "Stack unit 1:\nTotal DRAM: 100 bytes\n"

// The session for state types show commands only, is opened at the first,
// and after a command that hangs or a session that is lost another one is
// opened, at most every half minute.
func TestConn(t *testing.T) {
	sw := &sim.Switch{Hostname: "sw", Responses: map[string]sim.Response{
		"show memory": {Output: memoryText},
		"show hang":   {Hang: true},
	}}
	now := time.Unix(1_800_000_000, 0)
	dials := 0
	var refuse error
	c := oper.NewConn(func(context.Context) (io.ReadWriteCloser, error) {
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

	// A switch that takes no session is not asked again at once.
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
	now = now.Add(time.Hour)
	refuse = nil
	if _, err := c.Show(t.Context(), "show memory"); err != nil || dials != 5 {
		t.Errorf("after an hour: %v, %d sessions", err, dials)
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
	held := make(chan struct{})
	go func() {
		defer close(held)
		_, _ = c.Show(t.Context(), "show hang")
	}()
	for !slices.Contains(sw.Commands()[len(sw.Commands())-1:], "show hang") {
		time.Sleep(time.Millisecond)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.Show(ctx, "show memory"); !errors.Is(err, context.Canceled) {
		t.Errorf("Show with the session taken: %v", err)
	}
	<-held
}

func TestCancelledProbeDialDoesNotBlockPoll(t *testing.T) {
	sw := &sim.Switch{Hostname: "sw", Responses: map[string]sim.Response{"show memory": {Output: memoryText}}}
	probe, cancel := context.WithCancel(t.Context())
	defer cancel()
	c := oper.NewConn(func(ctx context.Context) (io.ReadWriteCloser, error) {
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
