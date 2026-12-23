package conformance

import (
	"strings"
	"testing"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

// The run refuses to start where it could do harm, before it types a line.
func TestRefusals(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		setup func(*testing.T, *sim.Switch, *options)
		err   string
	}{
		{"unsaved configuration with the guard", func(_ *testing.T, sw *sim.Switch, _ *options) {
			sw.RunningConfig = strings.Replace(sw.RunningConfig, "lldp run\n", "", 1)
			sw.Responses = nil
		}, "differs from the saved one"},
		{"a disabled test port", func(_ *testing.T, _ *sim.Switch, o *options) { o.set.TestPorts = []string{"1/3/5"} }, "disables it"},
		{"a test port in a LAG", func(_ *testing.T, _ *sim.Switch, o *options) { o.set.TestPorts = []string{"1/1/2"} }, "LAG srv1"},
		{"a test port in the VLAN of the session", func(_ *testing.T, _ *sim.Switch, o *options) {
			o.set.Addresses = []string{"198.51.100.2"}
			o.set.TestPorts = []string{"1/1/5"}
		}, "VLAN 1243, which carries the session"},
		{"a test port the switch lacks", func(_ *testing.T, _ *sim.Switch, o *options) { o.set.TestPorts = []string{"9/9/9"} }, "no such port"},
		// What a switch might print for a reload with its clock unset: a
		// time, not a span.
		{"a scheduled reload shown as a time", func(_ *testing.T, sw *sim.Switch, _ *options) {
			sw.Responses = map[string]sim.Response{"show reload": {Output: "Reload scheduled at 00:30:00 GMT+00 Thu Jan 01 1970", Reject: true}}
		}, "the scheduled reload requires the system clock"},
		{"reload after refused", func(_ *testing.T, sw *sim.Switch, _ *options) {
			sw.Responses = map[string]sim.Response{"reload after 00:00:30": {Output: "Error - system clock is not set", Reject: true}}
		}, "scheduling the guard reload"},
		{"a reload scheduled by others", func(t *testing.T, sw *sim.Switch, _ *options) {
			s, err := session.New(t.Context(), sw.Conn(sim.PrefixSSH), session.Options{Dialect: fastiron.Dialect()})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if _, err := s.ScheduleReload(t.Context(), time.Hour); err != nil {
				t.Fatal(err)
			}
		}, "which the guard would replace"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			sw := newSwitch(t)
			o := testOptions(t.TempDir(), "node/vlan/*")
			c.setup(t, sw, &o)
			if c.name == "unsaved configuration with the guard" {
				// Saved is the capture; running loses a line.
				saved := capture(t)
				sw.RunningConfig = saved
				s, err := session.New(t.Context(), sw.Conn(sim.PrefixSSH), session.Options{Dialect: fastiron.Dialect()})
				if err != nil {
					t.Fatal(err)
				}
				_ = s.EnterConfig(t.Context())
				if _, err := s.Configure(t.Context(), []session.Line{{Text: "no lldp run"}}); err != nil {
					t.Fatal(err)
				}
				s.Close()
			}
			typed := len(sw.Lines())
			_, err := runOn(t.Context(), t, sw, o, nil)
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("run: %v; want %q", err, c.err)
			}
			if n := len(sw.Lines()); n != typed {
				t.Errorf("%d config lines typed", n-typed)
			}
		})
	}
	t.Run("the reload check alone", func(t *testing.T) {
		t.Parallel()
		sw := newSwitch(t)
		before := running(t, sw)
		rep, err := runOn(t.Context(), t, sw, testOptions(t.TempDir(), "known/reload-after"), nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(rep.Results) != len(readChecks)+4 || len(sw.Lines()) != 0 {
			t.Errorf("%d results, %d config lines typed", len(rep.Results), len(sw.Lines()))
		}
		for _, id := range []string{"reload-after", "reload-show", "reload-across-sessions", "reload-cancel-none"} {
			if r := result(t, rep, knownID(id)); r.Status != Held {
				t.Errorf("%s %s: %s", r.ID, r.Status, r.Observed)
			}
		}
		backAtStart(t, sw, before, rep)
	})
	t.Run("dry run", func(t *testing.T) {
		t.Parallel()
		sw := newSwitch(t)
		o := testOptions(t.TempDir())
		o.dryRun, o.lab = true, false
		rep, err := runOn(t.Context(), t, sw, o, nil)
		if err != nil || !strings.HasPrefix(rep.Outcome, "dry run") || len(sw.Lines()) != 0 {
			t.Errorf("dry run: %v, %q, %d lines typed", err, rep.Outcome, len(sw.Lines()))
		}
	})
}
