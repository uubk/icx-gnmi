package session_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/fastiron"
)

// wire is a serial line that plays a script: what a switch sent, and when.
// It cannot tell silence.
type wire struct {
	out  chan []byte
	news chan struct{}
	done chan struct{}
	once sync.Once
	rest []byte

	mu    sync.Mutex
	typed strings.Builder
}

// beat is a step of a script: the line sends text, after the keys were
// typed, if any are given, and then some time has passed.
type beat struct {
	keys  string
	after time.Duration
	text  string
}

// play starts a line that plays script; keys typed that the script does
// not wait for are passed over.
func play(script []beat) *wire {
	w := &wire{out: make(chan []byte), news: make(chan struct{}, 1), done: make(chan struct{})}
	go func() {
		at := 0
		for _, b := range script {
			for b.keys != "" {
				w.mu.Lock()
				i := strings.Index(w.typed.String()[at:], b.keys)
				w.mu.Unlock()
				if i >= 0 {
					at += i + len(b.keys)
					break
				}
				select {
				case <-w.news:
				case <-w.done:
					return
				}
			}
			select {
			case <-time.After(b.after):
			case <-w.done:
				return
			}
			select {
			case w.out <- []byte(b.text):
			case <-w.done:
				return
			}
		}
	}()
	return w
}

func (w *wire) Read(b []byte) (int, error) {
	if len(w.rest) == 0 {
		select {
		case w.rest = <-w.out:
		case <-w.done:
			return 0, io.EOF
		}
	}
	n := copy(b, w.rest)
	w.rest = w.rest[n:]
	return n, nil
}

func (w *wire) Write(b []byte) (int, error) {
	w.mu.Lock()
	w.typed.Write(b)
	w.mu.Unlock()
	select {
	case w.news <- struct{}{}:
	default:
	}
	return len(b), nil
}

func (w *wire) Close() error {
	w.once.Do(func() { close(w.done) })
	return nil
}

func (w *wire) keys() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.typed.String()
}

// What the console of an ICX6430-C12 on 08.0.30u sent in the minute after
// a reload, with the names replaced: its log messages, each framed in line
// ends and a tenth of a second long at 9600 baud, and its texts.
const (
	stormHost   = "sw-exampleCo"
	stormPrompt = stormHost + "#"
	stormSettle = 500 * time.Millisecond
	// logTime is what a log message takes on the line.
	logTime = 105 * time.Millisecond
)

func stormLog(text string) string {
	return "\r\nSYSLOG: <14>Jan  1 00:00:33 " + stormHost + " " + text + " \r\n"
}

// stormLogs is a script of n log messages, one after the other.
func stormLogs(n int) []beat {
	var out []beat
	for i := range n {
		text := "STP: VLAN " + string(rune('1'+i%8)) + " Port 1/3/1 STP State -> BLOCKING (DOT1wTransition)"
		if i == n-1 {
			text = "System: Interface ethernet 1/3/1, state up"
		}
		out = append(out, beat{after: logTime, text: stormLog(text)})
	}
	return out
}

func script(parts ...[]beat) []beat {
	var out []beat
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// stormLogin is the login of the first session after the boot, from a
// console logged out to the prompt, log messages after the questions.
func stormLogin() []beat {
	return script(
		[]beat{{keys: "\x15\r", after: 60 * time.Millisecond, text: "\r\r\n\r\nUser Access Verification\r\n\r\nPlease Enter Login Name: "}},
		stormLogs(4),
		[]beat{
			{keys: consoleUser + "\r", after: 70 * time.Millisecond, text: consoleUser + "\r\r\nPlease Enter Password: "},
			{keys: consolePass + "\r", after: 70 * time.Millisecond, text: "\r\nUser login successful.\r\n\r\n"},
			{after: logTime, text: stormLog("Security: console login by " + consoleUser + " to PRIVILEGED EXEC mode")},
			{text: stormPrompt},
		},
		stormLogs(2),
		[]beat{{after: 350 * time.Millisecond}},
		stormLogs(4),
	)
}

// stormLogout is how the console answers the two "exit" of a session that
// closes.
func stormLogout() []beat {
	return []beat{
		{keys: "exit\r", after: 80 * time.Millisecond, text: "exit\r\r\n" + stormLog("Security: console logout by "+consoleUser+" from PRIVILEGED EXEC mode") + stormHost + ">"},
		{keys: "exit\r", after: 80 * time.Millisecond, text: "exit\r\r\n" + stormLog("Security: console logout by "+consoleUser+" from USER EXEC mode") + "\r\n\r\nPress Enter key to login\r\n"},
	}
}

func stormOptions(logs slog.Handler) session.Options {
	return session.Options{Dialect: fastiron.Dialect(),
		Console: &session.Console{User: consoleUser, Password: consolePass},
		Settle:  stormSettle, Timeout: 2 * time.Minute, Logger: slog.New(logs),
	}
}

// The first session after a reload types "skip-page-display" into the log
// messages of the ports that come up. The switch printed eight characters
// of the echo, ten log messages, and the rest of the echo: the session
// takes the messages out and goes on, and reads a configuration whose
// lines the messages cut the same way as the switch printed it.
func TestConsoleEchoCutByLogMessages(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		line := play(script(
			stormLogin(),
			[]beat{{keys: "skip-page-display\r", after: 68 * time.Millisecond, text: "skip-pag"}},
			stormLogs(10),
			[]beat{{after: 85 * time.Millisecond, text: "e-display\r\r\nDisable page display mode\r\n" + stormPrompt}},
			stormLogs(5),
			[]beat{{keys: "show running-config\r", after: 120 * time.Millisecond, text: "show running-config\r\r\nCurrent configuration:\r\n!\r\nver 08.0.30uT311\r\n!\r\nvlan 2 by po"}},
			stormLogs(2),
			[]beat{{text: "rt\r\n tagged ethe 1/1/1 \r\n"}},
			stormLogs(1),
			[]beat{{text: " untagged ethe 1/1/2 \r\n!\r\nend\r\n"}},
			stormLogs(1),
			[]beat{{text: "\r\n" + stormPrompt}},
			stormLogs(1),
			stormLogout(),
		))
		logs := &warnings{}
		start := time.Now()
		s, err := session.New(t.Context(), line, stormOptions(logs))
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if took := time.Since(start); took > 5*time.Second {
			t.Errorf("the login took %v", took)
		}
		text, err := s.RunningConfig(t.Context())
		if want := "ver 08.0.30uT311\n!\nvlan 2 by port\n tagged ethe 1/1/1 \n untagged ethe 1/1/2 \n!\nend\n"; err != nil || text != want {
			t.Errorf("the running configuration: %q, %v; want %q", text, err, want)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		if n := strings.Count(line.keys(), "exit\r"); n != 2 {
			t.Errorf("the session typed exit %d times; keys %q", n, line.keys())
		}
		for _, want := range []string{"VLAN 1 Port 1/3/1 STP State -> BLOCKING", "Interface ethernet 1/3/1, state up"} {
			if !logs.hold(want) {
				t.Errorf("no warning holds %q", want)
			}
		}
	})
}

// An echo that misses a character behind the log messages that cut it is
// none. The answer and the prompt follow, and log messages for two more
// seconds: the session fails once the console pauses for Settle, not at
// the end of Timeout, and not while the messages still come, behind which
// the switch holds what it owes.
func TestConsoleEchoMangledAmongLogMessages(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const storm = 19
		line := play(script(
			stormLogin(),
			[]beat{{keys: "skip-page-display\r", after: 68 * time.Millisecond, text: "skip-page-display\r\r\nDisable page display mode\r\n" + stormPrompt}},
			[]beat{{keys: "show clock\r", after: 68 * time.Millisecond, text: "show c"}},
			stormLogs(3),
			[]beat{{text: "ock\r\r\n10:00:00.000 GMT+00 Sat Nov 28 2026\r\n" + stormPrompt}},
			stormLogs(storm),
			[]beat{
				{keys: "\x03", after: 80 * time.Millisecond, text: "^C\r\r\n" + stormPrompt},
				{keys: "\x15\r", after: 80 * time.Millisecond, text: "\r\r\n" + stormPrompt},
			},
			stormLogout(),
		))
		s, err := session.New(t.Context(), line, stormOptions(&warnings{}))
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		start := time.Now()
		_, err = s.Exec(t.Context(), "show clock")
		took := time.Since(start)
		if err == nil || !strings.Contains(err.Error(), outOfSync) || !strings.Contains(err.Error(), `"show cock"`) || errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Exec: %v, want an echo that does not follow", err)
		}
		if least, most := (3+storm)*logTime+stormSettle, (3+storm)*logTime+2*stormSettle; took < least || took > most {
			t.Errorf("the command failed after %v, want between %v and %v", took, least, most)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(line.keys(), "\x03\x15\rexit\rexit\r") {
			t.Errorf("keys %q", line.keys())
		}
	})
}

// The boot prints "OS>Unable to set the kernel wall time" and then nothing
// for longer than Settle. The line is no prompt of a host "OS": the
// session waits for the prompt of the switch.
func TestBootTextIsNoPrompt(t *testing.T) {
	const (
		boot    = "Starting the FastIron.\r\nFIPS Disabled:PORT NOT DISABLED\r\nplatform type 48\r\nOS>Unable to set the kernel wall time \n"
		after   = "Starting Main Task .CPSS DxCh Version: cpss3.4p1 release\r\nPre Parsing Config Data ...\r\n\r\nParsing Config Data ...\r\n"
		online  = "System initialization completed...console going online.\r\r\n"
		skipped = "skip-page-display\r\r\nDisable page display mode\r\n"
	)
	cases := []struct {
		name   string
		opts   session.Options
		prompt string
		// rest is what follows the boot.
		rest []beat
	}{
		{name: "console", opts: session.Options{Console: &session.Console{}}, prompt: stormHost + ">", rest: []beat{
			{keys: "\r", after: time.Second, text: online + "\r\n" + stormHost + ">"},
			{keys: "enable\r", after: 80 * time.Millisecond, text: "enable\r\r\nNo password has been assigned yet...\r\n" + stormPrompt},
			{keys: "skip-page-display\r", after: 80 * time.Millisecond, text: skipped + stormPrompt},
		}},
		{name: "ssh", prompt: "SSH@" + stormPrompt, rest: []beat{
			{keys: "\r", after: time.Second, text: online + "\r\nSSH@" + stormPrompt},
			{keys: "skip-page-display\r", after: 80 * time.Millisecond, text: skipped + "SSH@" + stormPrompt},
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				line := play(script([]beat{{text: boot}, {after: 3 * stormSettle, text: after}}, c.rest))
				defer line.Close()
				c.opts.Dialect, c.opts.Settle, c.opts.Timeout = fastiron.Dialect(), stormSettle, time.Minute
				s, err := session.New(t.Context(), line, c.opts)
				if err != nil {
					t.Fatalf("New: %v; keys %q", err, line.keys())
				}
				if s.Mode() != session.ModePrivileged {
					t.Errorf("mode %s", s.Mode())
				}
				if strings.Contains(line.keys(), "enable") != (c.opts.Console != nil) {
					t.Errorf("keys %q", line.keys())
				}
			})
		})
	}
}
