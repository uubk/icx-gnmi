package sim_test

import (
	"io"
	"regexp"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

// terminal is someone at the cable of a console: it keeps what the console
// sends and types keys.
type terminal struct {
	t  *testing.T
	rw io.ReadWriteCloser
	mu sync.Mutex
	// text is what the console sent.
	text strings.Builder
}

func attach(t *testing.T, c *sim.Console) *terminal {
	term := &terminal{t: t, rw: c.Attach()}
	go func() {
		buf := make([]byte, 256)
		for {
			n, err := term.rw.Read(buf)
			term.mu.Lock()
			term.text.Write(buf[:n])
			term.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	return term
}

func (m *terminal) shown() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.text.String()
}

func (m *terminal) keys(keys string) {
	m.t.Helper()
	if _, err := io.WriteString(m.rw, keys); err != nil {
		m.t.Fatal(err)
	}
}

// await waits until the console has sent text after the first from
// characters, within a time, and returns where the text ends.
func (m *terminal) await(from int, text string, within time.Duration) int {
	m.t.Helper()
	for end := time.Now().Add(within); ; time.Sleep(time.Millisecond) {
		if i := strings.Index(m.shown()[from:], text); i >= 0 {
			return from + i + len(text)
		}
		if time.Now().After(end) {
			m.t.Fatalf("the console did not send %q within %v; it sent %q", text, within, m.shown()[from:])
		}
	}
}

// framedLogRE matches a log message as the console prints it.
var framedLogRE = regexp.MustCompile(`\r\nSYSLOG: <14>[^\r\n]* \r\n`)

// A console that keeps time prints the boot of an ICX6430 over 48 seconds.
// It takes no key before the kernel runs, keeps the Enter typed after that
// and answers them once it is online, as logins with an empty name; and
// the log messages of the ports that come up cut the echo and the output
// of what is typed then in two.
func TestConsoleBootKeepsTime(t *testing.T) {
	const user, password, name = "exampleCo-admin", "c0nsole-pw", "sw-exampleCo"
	synctest.Test(t, func(t *testing.T) {
		sw := &sim.Switch{
			Hostname: name, Grammar: fastiron.Grammar(), RunningConfig: "vlan 2 by port\n untagged ethe 1/1/1 to 1/1/2\n!\nvlan 3 by port\n untagged ethe 1/1/3\n!\naaa authentication login privilege-mode\nenable aaa console\n!\nend\n",
			ConsoleUser: user, ConsolePassword: password, ConsoleBaud: 9600,
		}
		console := sw.Console()
		defer console.Close()
		term := attach(t, console)
		login := func(from int) int {
			at := term.await(from, "Please Enter Login Name: ", time.Second)
			term.keys(user + "\r")
			at = term.await(at, "Please Enter Password: ", time.Second)
			term.keys(password + "\r")
			return term.await(at, name+"#", 2*time.Second)
		}
		term.keys("\r")
		at := login(0)
		term.keys("reload\r")
		at = term.await(at, "Warning: Console login authentication is enabled, Please make sure users are configured\r\nAre you sure? (enter 'y' or 'n'): ", time.Second)
		term.keys("y")
		start := time.Now()

		// Keys into the boot: one the boot code drops, one the kernel
		// answers with a line end, three the switch keeps.
		typed := []time.Duration{7 * time.Second, 30 * time.Second, 40 * time.Second, 41 * time.Second, 42 * time.Second}
		for i, d := range typed {
			time.Sleep(time.Until(start.Add(d)))
			if i == 0 {
				term.keys("\x15")
			}
			term.keys("\r")
		}
		for _, text := range []string{
			"Sent SIGTERM to all processes", "Enter 'b' to stop at boot monitor:", "Booting image from Primary", " done, booting the kernel.",
			"Starting the FastIron.", "OS>Unable to set the kernel wall time", "Parsing Config Data ...", "SYSLOG: <14>", "System initialization completed...console going online.",
		} {
			at = term.await(at, text, time.Minute)
		}
		if took := time.Since(start); took < 48*time.Second || took > 50*time.Second {
			t.Errorf("the console is online %v after the reload", took)
		}
		at = term.await(at, "Press Enter key to login\r\n", time.Second)
		online := time.Now()
		// The four Enter kept: a login that fails, and one more question.
		failed := term.await(at, "User login failure.", 2*time.Second)
		term.await(failed, "Security: Console login by user  failed", time.Second)
		failed = term.await(failed, "Please Enter Login Name: ", 2*time.Second)
		time.Sleep(time.Second)
		if rest := framedLogRE.ReplaceAllString(term.shown()[failed:], ""); rest != "" {
			t.Errorf("after the keys it kept the console sent %q", rest)
		}
		login(failed - len("Please Enter Login Name: "))

		// Into the fifteen messages 8.1 seconds after the console went
		// online, and the fourteen after 12.5.
		time.Sleep(time.Until(online.Add(8100*time.Millisecond - 8*time.Millisecond)))
		at = len(term.shown())
		term.keys("skip-page-display\r")
		end := term.await(at, "Disable page display mode\r\n"+name+"#", 5*time.Second)
		echo := term.shown()[at:end]
		if m := regexp.MustCompile(`^skip-p[a-z]*(\r\nSYSLOG: <14>[^\r\n]* \r\n){10,}[a-z-]+\r\n`).FindString(echo); m == "" || framedLogRE.ReplaceAllString(m, "") != "skip-page-display\r\n" {
			t.Errorf("the echo among the log messages: %q", echo)
		}
		time.Sleep(time.Until(online.Add(12500*time.Millisecond - 60*time.Millisecond)))
		at = len(term.shown())
		term.keys("show running-config\r")
		end = term.await(at, "\r\nend\r\n\r\n"+name+"#", 10*time.Second)
		out := term.shown()[at:end]
		cut := regexp.MustCompile(`[^\r\n]\r\nSYSLOG: <14>[^\r\n]* \r\n`).FindAllString(out, -1)
		if want := "show running-config\r\nCurrent configuration:\r\n!\r\n" + strings.ReplaceAll(sw.Saved(), "\n", "\r\n") + "\r\n" + name + "#"; len(cut) != 1 || framedLogRE.ReplaceAllString(out, "") != want {
			t.Errorf("%d lines cut by log messages; the output: %q", len(cut), out)
		}
		term.rw.Close()
	})
}
