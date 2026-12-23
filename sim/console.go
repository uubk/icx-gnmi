package sim

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/fake"
)

// What the serial console prints. An ICX6430 on 08.0.30u showed the login
// texts, the answer to a login and to one with an empty name and password
// (loginFailed, then pressEnter again), and its boot (bootSteps); the
// manuals show the line a paged display stops at and its 23 lines (command
// reference p.39); how the stop line is wiped is a guess, and so is that a
// login with a wrong name or password is answered as an empty one.
const (
	pressEnter      = "Press Enter key to login"
	loginHeader     = "User Access Verification"
	nameQuestion    = "Please Enter Login Name: "
	consolePassword = "Please Enter Password: "
	loginDone       = "User login successful."
	moreLine        = "--More--, next page: Space, next line: Return key, quit: Control-c"
	pageLines       = 23
	// LoggedOut is the State of a console nobody is logged in on.
	LoggedOut        = "logged out"
	stateUser        = "user"
	statePrivileged  = "privileged"
	keyQuit, keyPage = 'q', ' '
	keyQuitAlso      = 0x11
)

// Console is the serial console of a Switch: one CLI session that goes on
// while no stream is attached, in the state the last one left it in, and
// through a reload. It shows a prompt only after a line is typed, asks for
// a login where the Switch has a ConsolePassword, pages output until
// "skip-page-display", and prints the messages of a boot: at once, or with
// ConsoleBaud in the time the boot takes, and the log messages of the
// ports that come up after it.
type Console struct {
	sw   *Switch
	uart *uart
	// boots counts the reloads; the session on the line starts over after
	// each.
	boots atomic.Int64
	state atomic.Pointer[string]
	// refused counts the logins refused.
	refused atomic.Int64

	mu sync.Mutex
	// queued are the texts to print at each place of the next line typed,
	// due those to print after the prompt that follows the line typed
	// last.
	queued [places][]string
	due    []string
	// cut are the texts to print in the middle of the output of the line
	// typed last.
	cut []string
}

// Console returns the serial console of the switch, logged out.
func (s *Switch) Console() *Console {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.console == nil {
		var pace time.Duration
		if s.ConsoleBaud > 0 {
			pace = time.Second * bitsPerChar / time.Duration(s.ConsoleBaud)
		}
		c := &Console{sw: s, uart: newUART(pace, s.framedLog)}
		c.note(LoggedOut)
		s.console = c
		go func() {
			// An error only ends the line: it is closed.
			_ = (&conn{sw: s, prefix: PrefixConsole, r: bufio.NewReader(c.uart), w: c.uart, line: c}).console()
		}()
	}
	return s.console
}

// bitsPerChar is what a character takes on a line of 8 data bits, no
// parity and one stop bit.
const bitsPerChar = 10

// Attach plugs a cable in: it returns a stream to the console, which takes
// the line from a stream attached before. Closing it leaves the CLI as it
// is. Its method Quiet works as that of a Conn; a console that keeps time
// (ConsoleBaud) has none, as a serial line.
func (c *Console) Attach() io.ReadWriteCloser {
	client, server := fake.Pipe()
	c.uart.attach(server)
	if c.uart.pace > 0 {
		return struct{ io.ReadWriteCloser }{client}
	}
	return client
}

// Type types text on the console, as someone at the cable did before, and
// returns once the switch waits for more. It is for a console that keeps
// no time.
func (c *Console) Type(text string) {
	rw, server := fake.Pipe()
	c.uart.attach(server)
	defer rw.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = io.Copy(io.Discard, rw)
	}()
	if _, err := io.WriteString(rw, text); err != nil {
		return
	}
	<-rw.Quiet()
	rw.Close()
	<-done
}

// Print prints text on the console as the switch does unasked: a log
// message with "logging console", a notice.
func (c *Console) Print(text string) {
	_, _ = io.WriteString(c.uart, strings.ReplaceAll(strings.TrimSuffix(text, "\n"), "\n", lineEnd)+lineEnd)
}

// State is what the console is in: "logged out", "user", "privileged", or
// the config mode of its prompt.
func (c *Console) State() string { return *c.state.Load() }

// FailedLogins is how many logins the console refused.
func (c *Console) FailedLogins() int { return int(c.refused.Load()) }

// Close ends the console's session for good.
func (c *Console) Close() error { return c.uart.Close() }

func (c *Console) note(state string) { c.state.Store(&state) }

// reboot is the console's part of a reload: the messages of the boot, and
// a session that starts over.
func (c *Console) reboot() {
	boots := c.boots.Add(1)
	c.note(LoggedOut)
	c.sw.track(consoleLine{c})
	if u := c.uart; u.pace > 0 {
		u.mu.Lock()
		u.phase, u.in, u.storm = deaf, nil, nil
		u.storms++
		u.mu.Unlock()
		go c.boot(boots)
		return
	}
	c.write(bootText())
	if c.sw.ConsolePassword != "" {
		c.write(pressEnter + lineEnd)
	}
}

// consoleLine is the console among the connections a reload ends.
type consoleLine struct{ c *Console }

func (l consoleLine) Close() error {
	l.c.reboot()
	return nil
}

// console runs the CLI on the console line until the line is closed.
func (c *conn) console() error {
	c.sw.track(consoleLine{c.line})
	woke := false
	for {
		c.enabled, c.mode, c.cursor, c.paging = false, "", nil, true
		c.line.note(LoggedOut)
		boots := c.line.boots.Load()
		// A console shows nothing until a line is typed.
		for !woke {
			switch _, err := c.readLine(true); {
			case errors.Is(err, errInterrupt):
			case err != nil:
				return err
			default:
				woke = true
			}
		}
		woke = false
		if c.line.boots.Load() != boots {
			// The switch reloaded while the line was typed.
			continue
		}
		ok, err := c.consoleLogin()
		if ok && err == nil && c.line.boots.Load() == boots {
			c.enabled = c.sw.loginPrivileged()
			woke, err = c.interact(boots)
		}
		if err != nil {
			return err
		}
	}
}

// consoleLogin asks for the login of a switch with a ConsolePassword, and
// reports whether it was given: a refused one leaves the console logged
// out.
func (c *conn) consoleLogin() (bool, error) {
	sw := c.sw
	if sw.ConsolePassword == "" {
		return true, nil
	}
	if err := c.print(loginHeader); err != nil {
		return false, err
	}
	ask := func(question string, echo bool) (string, error) {
		if _, err := io.WriteString(c.w, question); err != nil {
			return "", err
		}
		answer, err := c.readLine(echo)
		if errors.Is(err, errInterrupt) {
			err = nil
		}
		return answer, err
	}
	var name string
	var err error
	if sw.ConsoleUser != "" {
		if name, err = ask(nameQuestion, true); err != nil {
			return false, err
		}
	}
	password, err := ask(consolePassword, false)
	if err != nil {
		return false, err
	}
	if name == sw.ConsoleUser && password == sw.ConsolePassword {
		return true, c.print("\n" + loginDone + "\n")
	}
	c.line.refused.Add(1)
	failed := loginFailed + lineEnd + lineEnd
	if sw.ConsoleNotices || c.line.uart.pace > 0 {
		failed += sw.framedLog(fmt.Sprintf(loginFailLog, name))
	}
	_, err = io.WriteString(c.w, failed+lineEnd+lineEnd+pressEnter+lineEnd)
	return false, err
}

// interact runs the CLI of a logged-in console until the user logs out or
// the switch reloads; woke tells that the line typed last was typed to a
// switch that had reloaded, and so wakes its console.
func (c *conn) interact(boots int64) (woke bool, err error) {
	for {
		text := c.inText()
		if !text {
			if _, err := io.WriteString(c.w, c.prompt()); err != nil {
				return false, err
			}
		}
		switch {
		case c.mode != "":
			c.line.note(c.mode)
		case c.enabled:
			c.line.note(statePrivileged)
		default:
			c.line.note(stateUser)
		}
		line, err := c.readLine(true)
		if c.line.boots.Load() != boots {
			return err == nil, nil
		}
		switch {
		case errors.Is(err, errInterrupt):
			continue
		case err != nil:
			return false, err
		case text:
			if err := c.textLine(line); err != nil {
				return false, err
			}
			continue
		}
		quit, err := c.do(strings.TrimSpace(line))
		switch {
		case err != nil:
			return false, err
		case c.line.boots.Load() != boots:
			return false, nil
		case quit && c.sw.ConsolePassword != "":
			return false, c.print(pressEnter)
		case quit:
			return false, nil
		}
	}
}

// paged prints text a page at a time: after each it stops at a line that
// says how to go on, takes a key, and wipes the line.
func (c *conn) paged(text string) error {
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	for n := pageLines; len(lines) > 0; {
		n = min(n, len(lines))
		if _, err := io.WriteString(c.w, strings.Join(lines[:n], lineEnd)+lineEnd); err != nil {
			return err
		}
		if lines = lines[n:]; len(lines) == 0 {
			return nil
		}
		if _, err := io.WriteString(c.w, moreLine); err != nil {
			return err
		}
		key, err := c.key()
		if err != nil {
			return err
		}
		if _, err := io.WriteString(c.w, "\r"+strings.Repeat(" ", len(moreLine))+"\r"); err != nil {
			return err
		}
		switch key {
		case keyPage:
			n = pageLines
		case '\r', '\n':
			n = 1
		case keyBreak, keyQuit, 'Q', keyQuitAlso:
			return nil
		}
	}
	return nil
}

// key reads one key, typed without a line end.
func (c *conn) key() (byte, error) {
	for {
		b, err := c.r.ReadByte()
		if err != nil {
			return 0, err
		}
		if c.skipLF {
			c.skipLF = false
			if b == '\n' {
				continue
			}
		}
		c.skipLF = b == '\r'
		return b, nil
	}
}
