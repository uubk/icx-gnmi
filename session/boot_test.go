package session_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

// bootOnline is when the console of sim is online after a reload.
const bootOnline = 48500 * time.Millisecond

// A session opened at any time of a boot types one empty line at most that
// the switch keeps, so no login fails once the console is online, and it
// is logged in soon after that.
func TestConsoleOpenedDuringBoot(t *testing.T) {
	opens := []time.Duration{
		time.Second,              // before the boot prints
		7 * time.Second,          // the boot code prints
		12 * time.Second,         // it is silent for 9 s
		19500 * time.Millisecond, // the image is checked
		20500 * time.Millisecond, // and uncompressed
		23 * time.Second,         // silent before the kernel
		27600 * time.Millisecond, // the kernel prints, and answers Enter with a line end
		30 * time.Second,         // silent for 8 s
		36 * time.Second,
		36700 * time.Millisecond, // the switch starts, and keeps what is typed
		38500 * time.Millisecond,
		41 * time.Second,
		44 * time.Second,
		46 * time.Second,
		48100 * time.Millisecond, // Settle before the console is online
		48600 * time.Millisecond, // while it goes online
		50 * time.Second,         // online, before the log messages
		52 * time.Second,         // among them
		60 * time.Second,
	}
	for _, login := range []bool{true, false} {
		for _, at := range opens {
			t.Run(fmt.Sprintf("login %t, opened after %v", login, at), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					sw := &sim.Switch{Hostname: hostname, Grammar: fastiron.Grammar(), RunningConfig: "vlan 2 by port\n!\nend\n", ConsoleBaud: 9600}
					opts := session.Options{Dialect: fastiron.Dialect(), Console: &session.Console{}, Timeout: 2 * time.Minute}
					if login {
						sw.ConsoleUser, sw.ConsolePassword = consoleUser, consolePass
						opts.Console = &session.Console{User: consoleUser, Password: consolePass}
					}
					console := sw.Console()
					defer console.Close()
					s, err := session.New(t.Context(), console.Attach(), opts)
					if err != nil {
						t.Fatal(err)
					}
					if err := s.Reload(t.Context(), true); err != nil {
						t.Fatal(err)
					}
					start := time.Now()
					s.Close()

					time.Sleep(time.Until(start.Add(at)))
					line := &typist{ReadWriteCloser: console.Attach()}
					s, err = session.New(t.Context(), line, opts)
					if err != nil {
						t.Fatalf("New: %v; keys %q", err, line.since("\x15"))
					}
					took := time.Since(start)
					keys := line.since("\x15")
					t.Logf("logged in %v after the reload; keys %q", took, keys)
					if n := console.FailedLogins(); n != 0 {
						t.Errorf("%d logins failed; keys %q", n, keys)
					}
					// keptWait, and the login among the log messages.
					if most := max(at, bootOnline) + 12*time.Second; took > most {
						t.Errorf("logged in %v after the reload, want within %v", took, most)
					}
					before, _, _ := strings.Cut(keys, "enable")
					if login {
						before, _, _ = strings.Cut(keys, consoleUser)
					}
					if n := strings.Count(before, "\r"); n > 2 {
						t.Errorf("%d empty lines typed before the login; keys %q", n, keys)
					}
					if err := s.Close(); err != nil {
						t.Fatal(err)
					}
				})
			})
		}
	}
}

// A console at the boot monitor is no user EXEC prompt: the session fails
// there and types no enable.
func TestConsoleAtBootMonitor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		line := play([]beat{{keys: "\r", text: "\r\nBOOT MONITOR> "}})
		_, err := session.New(t.Context(), line, session.Options{Dialect: fastiron.Dialect(), Console: &session.Console{}, Timeout: 2 * time.Minute})
		if !errors.Is(err, session.ErrMode) || !strings.Contains(err.Error(), "boot monitor") {
			t.Fatalf("New: %v, want %v at the boot monitor", err, session.ErrMode)
		}
		if keys := line.keys(); strings.Contains(keys, "enable") {
			t.Errorf("keys %q: enable typed at the boot monitor", keys)
		}
	})
}

// A console that never sends anything, as that of a switch without power
// or a cable that is not plugged in, is typed an empty line every
// bootQuiet until Timeout ends the attempt.
func TestConsoleSilent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		line := play(nil)
		start := time.Now()
		_, err := session.New(t.Context(), line, session.Options{Dialect: fastiron.Dialect(), Console: &session.Console{}, Timeout: 2 * time.Minute})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("New: %v, want %v", err, context.DeadlineExceeded)
		}
		if took := time.Since(start); took != 2*time.Minute {
			t.Errorf("the attempt took %v", took)
		}
		if got, want := line.keys(), "\x15\r"+strings.Repeat("\r", 5); got != want {
			t.Errorf("keys %q, want %q", got, want)
		}
	})
}
