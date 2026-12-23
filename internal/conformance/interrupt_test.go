package conformance

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

// A run stopped part-way, or that loses its session, gets the switch back
// before it ends.
func TestAbortRestores(t *testing.T) {
	t.Parallel()
	t.Run("interrupted", func(t *testing.T) {
		t.Parallel()
		sw := newSwitch(t)
		before := running(t, sw)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go func() {
			for ctx.Err() == nil && len(sw.Lines()) < 60 {
				time.Sleep(time.Millisecond)
			}
			cancel()
		}()
		rep, err := runOn(ctx, t, sw, testOptions(t.TempDir(), subset...), nil)
		if !errors.Is(err, context.Canceled) || rep.Outcome != "interrupted" {
			t.Errorf("run: %v, outcome %q", err, rep.Outcome)
		}
		backAtStart(t, sw, before, rep)
	})
	t.Run("session lost", func(t *testing.T) {
		t.Parallel()
		sw := newSwitch(t)
		before := running(t, sw)
		// The first value the change check of the host name types; the
		// fake switch tells that it waits without having answered.
		sw.Responses = map[string]sim.Response{"hostname conftest-sw": {Hang: true}}
		o := testOptions(t.TempDir(), "node/hostname/*", "node/lldp/*")
		rep, err := run(t.Context(), o, dialer(sw), session.Options{Dialect: fastiron.Dialect()}, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		if r := result(t, rep, "node/hostname/change"); r.Status != Differs || !strings.Contains(r.Observed, "session failed") {
			t.Errorf("change: %s %s", r.Status, r.Observed)
		}
		if r := result(t, rep, "node/lldp/run/readback"); r.Status != Held {
			t.Errorf("the run does not go on after the lost session: %s", r.Status)
		}
		backAtStart(t, sw, before, rep)
	})
	t.Run("no new login at the end", func(t *testing.T) {
		t.Parallel()
		sw := newSwitch(t)
		// The switch takes the logins of the run, then no more, as after a
		// change of the users that the session outlives.
		var mu sync.Mutex
		var logins int
		var refuse bool
		dial := func(context.Context) (io.ReadWriteCloser, error) {
			mu.Lock()
			defer mu.Unlock()
			if refuse {
				return nil, errors.New("login refused")
			}
			logins++
			return sw.Conn(sim.PrefixSSH), nil
		}
		o := testOptions(t.TempDir(), "node/lldp/*")
		o.unitDone = func(string) {
			mu.Lock()
			refuse = true
			mu.Unlock()
		}
		rep, err := run(t.Context(), o, dial, session.Options{Dialect: fastiron.Dialect()}, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		if _, scheduled := sw.Reload(); !scheduled || !strings.Contains(rep.Guard, "could not be cancelled") {
			t.Errorf("guard %q, scheduled %t after %d logins", rep.Guard, scheduled, logins)
		}
	})
}

// A resumed run makes only the checks the run it resumes did not, and only
// from the starting configuration of that run.
func TestResume(t *testing.T) {
	t.Parallel()
	patterns := []string{"node/vlan/name/*", "node/hostname/*", "node/ntp/*", "node/lldp/*", "node/ip/dns/*"}
	sw := newSwitch(t)
	before := running(t, sw)
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	first, err := runOn(ctx, t, sw, testOptions(dir, patterns...), &cancelAfter{cancel: cancel, mark: "[2/"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("run: %v", err)
	}
	done := len(first.Results)

	// The switch holds another configuration: no resume without -resume-restore.
	s, err := session.New(t.Context(), sw.Conn(sim.PrefixSSH), session.Options{Dialect: fastiron.Dialect()})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EnterConfig(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Configure(t.Context(), []session.Line{{Text: "no lldp run"}}); err != nil {
		t.Fatal(err)
	}
	s.Close()
	o := options{out: dir, lab: true, resume: true}
	if _, err := runOn(t.Context(), t, sw, o, nil); err == nil || !strings.Contains(err.Error(), "-resume-restore") {
		t.Fatalf("resume on another configuration: %v", err)
	}
	o.restore = true
	var out strings.Builder
	rep, err := runOn(t.Context(), t, sw, o, &out)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Outcome != "complete" {
		t.Errorf("outcome %q", rep.Outcome)
	}
	all := countChecks(selected(t, patterns...)) + len(readChecks)
	if len(rep.Results) != all {
		t.Errorf("%d results; want %d", len(rep.Results), all)
	}
	if strings.Contains(out.String(), "node/vlan/name:") || done <= len(readChecks) {
		t.Errorf("the first units ran again, or none ran before:\n%s", out.String())
	}
	backAtStart(t, sw, before, rep)
}

// cancelAfter cancels once what is written to it holds mark.
type cancelAfter struct {
	strings.Builder
	cancel func()
	mark   string
}

func (c *cancelAfter) Write(p []byte) (int, error) {
	n, err := c.Builder.Write(p)
	if strings.Contains(c.String(), c.mark) {
		c.cancel()
	}
	return n, err
}
