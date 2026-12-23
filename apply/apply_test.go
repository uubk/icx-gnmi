package apply_test

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/apply"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

const running = "vlan 99 by port\n!\nend\n"

func fake() *sim.Switch {
	return &sim.Switch{Hostname: "sw", RunningConfig: running, Grammar: fastiron.Grammar()}
}

func reached(sw *sim.Switch) apply.Switch {
	return apply.Switch{Dial: func(context.Context) (io.ReadWriteCloser, error) { return sw.Conn(sim.PrefixSSH), nil }}
}

func desired(t *testing.T, text string) conf.Tree {
	t.Helper()
	tree, err := apply.Desired([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

// Options that do not say what they save, or that reload without saving,
// reach no switch.
func TestApplyNeedsItsChoices(t *testing.T) {
	cases := []struct {
		name string
		o    apply.Options
		err  error
	}{
		{"no saving stated", apply.Options{}, apply.ErrSaveUnstated},
		{"a saving that is none", apply.Options{Save: 7}, apply.ErrSaveUnstated},
		{"a reload without a save", apply.Options{Save: apply.LeaveUnsaved, Reload: apply.ReloadFirst}, apply.ErrReloadUnsaved},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sw := apply.Switch{Dial: func(context.Context) (io.ReadWriteCloser, error) {
				t.Error("the switch was dialled")
				return nil, errors.New("no switch")
			}}
			if _, err := apply.Apply(t.Context(), sw, conf.Tree{}, c.o); !errors.Is(err, c.err) {
				t.Errorf("Apply: %v; want %v", err, c.err)
			}
		})
	}
}

// A setting that takes effect after a reload only is typed only once the
// options say what to do about the reload.
func TestApplyRefusesAReloadUnstated(t *testing.T) {
	sw := fake()
	want := desired(t, "jumbo\nhostname sw-a1\n")
	res, err := apply.Apply(t.Context(), reached(sw), want, apply.Options{Save: apply.LeaveUnsaved})
	if !errors.Is(err, apply.ErrReloadUnstated) || !res.Change.NeedsReload() || res.Lines != 0 || len(sw.Lines()) != 0 {
		t.Fatalf("Apply: %v, %+v; lines %+v", err, res, sw.Lines())
	}
	if got := apply.ReloadOnly(res.Change.ReloadFirst); len(got) != 1 || got[0] != "jumbo" {
		t.Errorf("reload-only lines %q", got)
	}
	res, err = apply.Apply(t.Context(), reached(sw), want, apply.Options{Save: apply.LeaveUnsaved, Reload: apply.ReloadLater})
	if err != nil || !res.Held || res.Saved || sw.Saves() != 0 || len(res.Pending) != 1 {
		t.Errorf("Apply with ReloadLater: %v, %+v; %d saves", err, res, sw.Saves())
	}
}

// Read and Plan tell the lines of a change and type none.
func TestReadAndPlan(t *testing.T) {
	sw := fake()
	cur, err := apply.Read(t.Context(), reached(sw))
	if err != nil {
		t.Fatal(err)
	}
	c, err := apply.Plan(cur, desired(t, "hostname sw-a1\n"))
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, l := range session.Planned(c.All) {
		lines = append(lines, l.Text)
	}
	if got := strings.Join(lines, "; "); got != "no vlan 99; hostname sw-a1" || c.NeedsReload() {
		t.Errorf("plan %q, reload %t", got, c.NeedsReload())
	}
	if len(sw.Lines()) != 0 {
		t.Errorf("lines typed: %+v", sw.Lines())
	}
}

// A context that ends stops Apply at the command it waits for.
func TestApplyStopsWithItsContext(t *testing.T) {
	sw := fake()
	sw.Responses = map[string]sim.Response{"show running-config": {Delay: 3 * time.Second}}
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	started := time.Now()
	res, err := apply.Apply(ctx, reached(sw), desired(t, "hostname sw-a1\n"), apply.Options{Save: apply.WriteMemory})
	if !errors.Is(err, context.DeadlineExceeded) || res.Saved || sw.Saves() != 0 {
		t.Errorf("Apply: %v, %+v; %d saves", err, res, sw.Saves())
	}
	if took := time.Since(started); took > 5*time.Second {
		t.Errorf("Apply took %v after its context ended", took)
	}
}

// A text with a line the grammar does not know is refused, with the line.
func TestDesired(t *testing.T) {
	_, err := apply.Desired([]byte("hostname a\nno such line\n"))
	var unparsed *apply.UnparsedError
	if !errors.As(err, &unparsed) || len(unparsed.Lines) != 1 || unparsed.Lines[0].Text != "no such line" {
		t.Errorf("Desired: %v", err)
	}
}

// A line the switch does not answer leaves the lines before it
// counted as taken.
func TestApplyCountsLinesBeforeAnUnansweredOne(t *testing.T) {
	sw := fake()
	sw.Responses = map[string]sim.Response{"hostname sw-a1": {Hang: true}}
	res, err := apply.Apply(t.Context(), reached(sw), desired(t, "hostname sw-a1\n"), apply.Options{Save: apply.LeaveUnsaved})
	if err == nil || res.Lines != 1 {
		t.Errorf("Apply: %v, %d lines; want an error after 1 line (no vlan 99)", err, res.Lines)
	}
}
