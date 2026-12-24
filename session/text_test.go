package session_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

// Show returns what a show command prints whatever its lines read as, an
// output of thousands of lines whole, and types nothing but show commands.
func TestShow(t *testing.T) {
	var long strings.Builder
	for i := range 5000 {
		long.WriteString("  line ")
		long.WriteString(strings.Repeat("x", i%60))
		long.WriteString("\n")
	}
	const odd = "Port name is up\nError: this is a port name\n  0 input errors\n"
	sw := &sim.Switch{Hostname: "sw", Responses: map[string]sim.Response{
		"show long":    {Output: long.String()},
		"show odd":     {Output: odd},
		"show ip ospf": {Output: "Error: OSPF not running in routing instance \"default-vrf\"\n"},
	}}
	s, err := session.New(t.Context(), sw.Conn(sim.PrefixSSH), session.Options{Dialect: fastiron.Dialect()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for command, want := range map[string]string{
		"show long":    long.String(),
		"show odd":     odd,
		"show ip ospf": "Error: OSPF not running in routing instance \"default-vrf\"\n",
		"show nothing": "Invalid input -> nothing\nType ? for a list\n",
	} {
		if got, err := s.Show(t.Context(), command); err != nil || got != want {
			t.Errorf("Show(%q) = %d bytes, %v; want %d bytes", command, len(got), err, len(want))
		}
	}
	if _, err := s.Exec(t.Context(), "show odd"); !errors.Is(err, session.ErrRejected) {
		t.Errorf("Exec of the same: %v; want a rejection", err)
	}
	for _, command := range []string{"write memory", "configure terminal", "reload", "showme"} {
		if _, err := s.Show(t.Context(), command); err == nil {
			t.Errorf("Show(%q) is taken", command)
		}
	}
	if got := sw.Commands(); len(got) != 6 {
		t.Errorf("commands typed: %q", got)
	}
}

// Probe returns what ping and traceroute print, waits longer than Timeout for it, and
// types nothing else; the commands after it have Timeout again.
func TestProbe(t *testing.T) {
	const reply = "Reply from 10.1.2.3        : bytes=16 time<1ms TTL=64\n"
	slow := sim.Response{Output: reply, Delay: 500 * time.Millisecond}
	sw := &sim.Switch{Hostname: "sw", Responses: map[string]sim.Response{"ping 10.1.2.3": slow, "traceroute 10.1.2.3": slow, "show slow": slow}}
	s, err := session.New(t.Context(), opaque{sw.Conn(sim.PrefixSSH)}, session.Options{Dialect: fastiron.Dialect(), Timeout: 200 * time.Millisecond, Settle: 50 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, command := range []string{"ping 10.1.2.3", "traceroute 10.1.2.3"} {
		if got, err := s.Probe(t.Context(), command, time.Minute); err != nil || got != reply {
			t.Errorf("Probe(%q) = %q, %v; want %q", command, got, err, reply)
		}
	}
	for _, command := range []string{"show version", "pingpong", "traceroutes", "reload", "write memory"} {
		if _, err := s.Probe(t.Context(), command, time.Minute); err == nil {
			t.Errorf("Probe(%q) is taken", command)
		}
	}
	if got := sw.Commands(); len(got) != 3 || got[1] != "ping 10.1.2.3" || got[2] != "traceroute 10.1.2.3" {
		t.Errorf("commands typed: %q", got)
	}
	if _, err := s.Show(t.Context(), "show slow"); err == nil {
		t.Error("a show command waits longer than Timeout")
	}
}

// A probe its ctx or its timeout ends is stopped with Ctrl-C, and the
// session works on; where the switch does not stop it, the session fails.
func TestProbeInterrupted(t *testing.T) {
	const reply = "Reply from 10.1.2.3        : bytes=16 time<1ms TTL=64\n"
	for _, c := range []struct {
		name     string
		running  sim.Response
		cancel   bool
		want     error
		survives bool
	}{
		{"the client goes away", sim.Response{Running: true, Output: "Request timed out.\n"}, true, context.Canceled, true},
		{"the probe times out", sim.Response{Running: true}, false, context.DeadlineExceeded, true},
		{"the switch ignores Ctrl-C", sim.Response{Hang: true}, true, context.Canceled, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			sw := &sim.Switch{Hostname: "sw", Responses: map[string]sim.Response{
				"ping 10.1.2.3 count 100": c.running, "ping 10.1.2.3": {Output: reply}}}
			s, err := session.New(t.Context(), opaque{sw.Conn(sim.PrefixSSH)}, session.Options{Dialect: fastiron.Dialect(), Timeout: time.Second, Settle: 50 * time.Millisecond})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			ctx, timeout := t.Context(), time.Minute
			if c.cancel {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				defer time.AfterFunc(200*time.Millisecond, cancel).Stop()
			} else {
				timeout = 200 * time.Millisecond
			}
			_, err = s.Probe(ctx, "ping 10.1.2.3 count 100", timeout)
			if !errors.Is(err, c.want) || errors.Is(err, session.ErrInterrupted) != c.survives {
				t.Errorf("Probe: %v; want %v, interrupted %t", err, c.want, c.survives)
			}
			got, err := s.Probe(t.Context(), "ping 10.1.2.3", time.Minute)
			if c.survives && (err != nil || got != reply) {
				t.Errorf("the next probe: %q, %v; want %q", got, err, reply)
			}
			if !c.survives && err == nil {
				t.Error("the next probe runs on a session the switch did not answer")
			}
			if want := map[bool]int{true: 1}[c.survives]; sw.Breaks() != want {
				t.Errorf("%d commands stopped with Ctrl-C; want %d", sw.Breaks(), want)
			}
		})
	}
}
