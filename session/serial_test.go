//go:build darwin || linux

package session_test

import (
	"strings"
	"testing"

	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/sim"
)

// The serial device of a console, a pseudo-terminal here, takes a session
// as the stream of the fake switch does, more than once.
func TestSerialDevice(t *testing.T) {
	sw := consoleSwitch(t)
	sw.ConsoleUser, sw.ConsolePassword, sw.EnablePassword = consoleUser, consolePass, enablePass
	console := sw.Console()
	console.Type("\r" + consoleUser + "\r" + consolePass + "\renable\r" + enablePass + "\rshow running-config\r")
	pty, err := sim.OpenPTY(console.Attach())
	if err != nil {
		t.Skipf("no pseudo-terminal here: %v", err)
	}
	defer pty.Close()
	opts := fast
	opts.EnablePassword = enablePass
	opts.Console = &session.Console{User: consoleUser, Password: consolePass}
	for range 2 {
		rw, err := session.OpenSerial(session.Serial{Device: pty.Path})
		if err != nil {
			t.Fatal(err)
		}
		if other, err := session.OpenSerial(session.Serial{Device: pty.Path}); err == nil {
			other.Close()
			t.Error("the device opens twice")
		}
		s, err := session.New(t.Context(), rw, opts)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		text, err := s.RunningConfig(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(text, "end\n") || len(text) < 4000 {
			t.Errorf("running configuration read short: %d bytes", len(text))
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		if got := console.State(); got != sim.LoggedOut {
			t.Errorf("after the session the console is %s, want %s", got, sim.LoggedOut)
		}
	}
}

func TestSerialDeviceRefused(t *testing.T) {
	if _, err := session.OpenSerial(session.Serial{Device: "/dev/null"}); err == nil {
		t.Error("/dev/null opens as a serial device")
	}
	if _, err := session.OpenSerial(session.Serial{Device: "/dev/null", Baud: 1234}); err == nil || !strings.Contains(err.Error(), "1234 baud") {
		t.Errorf("1234 baud: %v", err)
	}
}
