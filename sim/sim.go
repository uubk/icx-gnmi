// Package sim is a fake FastIron 08.0.30 switch for tests. It speaks the CLI:
// prompts and modes, echo, enable, skip-page-display, the running
// configuration, config mode with its sub-modes, and answers scripted per
// command. It records the config lines it receives. Given a grammar it
// applies them, by the rules of conf.Config, and prints the result as its
// running configuration; without one it takes every line and changes
// nothing. It pages output on its serial console only (Console).
//
// The connections to one Switch share its configuration, as sessions on a
// switch do.
package sim

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/cli/fake"
	"github.com/uubk/icx-gnmi/v2/fastiron"
)

// Session prefixes of the prompt.
const (
	PrefixSSH     = "SSH@"
	PrefixTelnet  = "telnet@"
	PrefixConsole = ""
)

// Texts the switch prints.
const (
	noEnablePassword = "No password has been assigned yet..."
	passwordQuestion = "Password:"
	badPassword      = "Error - Incorrect password"
	pageDisplayOff   = "Disable page display mode"
	flashWrite       = "Flash Memory Write (8192 bytes per dot) ."
	copyDone         = "Copy Done."
	invalidInput     = "Invalid input -> "
	typeHelp         = "Type ? for a list"
	errorPrefix      = "Error: "
	// runningHeader and startupHeader are what an ICX6430 on 08.0.30u
	// prints before the configuration in "show running-config" and "show
	// configuration"; it prints a blank line after the "end" line.
	runningHeader = "Current configuration:\n!\n"
	startupHeader = "!\nStartup-config data location is flash memory\n!\nStartup configuration:\n!\n"
	// clearedWarning is what "vrf forwarding" prints (L3 guide p.562).
	clearedWarning = "Warning: All IPv4 and IPv6 addresses (including link-local) on this interface have been removed"
	lineEnd        = "\r\n"
)

// Commands the switch knows.
const (
	cmdEnable      = "enable"
	cmdExit        = "exit"
	cmdEnd         = "end"
	cmdSkipPage    = "skip-page-display"
	cmdShow        = "show"
	cmdShowRunning = "show running-config"
	cmdShowConfig  = "show configuration"
	cmdShowVersion = "show version"
	cmdShowPorts   = "show interfaces brief"
	cmdShowACLs    = "show access-list all"
	cmdConfigure   = "configure terminal"
	cmdWriteMemory = "write memory"
	// cmdShowEngineID prints engineIDText, as in the admin guide of 08.0.30
	// (p159); no switch printed it here.
	cmdShowEngineID = "show snmp engineid"
	engineIDText    = "Local SNMP Engine ID: %s\nEngine Boots: 1\nEngine time: 5\n"
)

const modeConfig = "config"

// Switch is a fake switch. Set its fields before the first connection.
type Switch struct {
	// Hostname is the name in the prompt where the configuration sets none.
	Hostname       string
	EnablePassword string
	// TrackPasswords uses CLI-configured passwords in place of the fixture
	// defaults once a password is configured.
	TrackPasswords bool
	// Banner is printed before the first prompt of an SSH or telnet
	// session. The ICX6430 prints no "banner motd" there.
	Banner string
	// RunningConfig is what "show running-config" prints; with a Grammar,
	// what it prints before the first config line. "show configuration"
	// prints it until "write memory" saves another one.
	RunningConfig string
	// Version is what "show version" prints, followed by the uptime since
	// Booted unless it holds an uptime; without it the command is unknown.
	Version string
	// Booted is when the switch started; Fire sets it. Zero is the time of
	// the first connection.
	Booted time.Time
	// Now is the switch's clock, for its uptime and scheduled reload; nil
	// reads the time of day.
	Now func() time.Time
	// Ports are the ports "show interfaces brief" lists, all with their link
	// down; without them the command is unknown.
	Ports []string
	// Grammar makes the switch apply the config lines it gets.
	Grammar *conf.Node
	// Image is the kind of image the switch runs: it knows no line of a
	// node of the other kind. AnyImage knows every line.
	Image conf.Image
	// Notes makes the switch, with a Grammar, print the notes the grammar
	// gives for config lines that succeed.
	Notes bool
	// ClientKeys is what "show ip client-pub-key" prints, the client keys
	// an SCP to sshPubKey replaces; HostKeys are the host keys the CLI
	// removes and generates. Neither changes the keys of ListenSSH.
	ClientKeys string
	HostKeys   HostKeys
	// Responses script the answer to a command, keyed by the command as typed
	// without surrounding blanks, in any mode.
	Responses map[string]Response
	// Deviate makes the switch, with a Grammar, differ from the model the
	// grammar states.
	Deviate Deviations
	// ConsolePassword makes the serial console ask for a login, as with
	// "enable aaa console": for this password, and before it for
	// ConsoleUser where that is set.
	ConsoleUser     string
	ConsolePassword string
	// ConsoleNotices makes the serial console print what an ICX6430 with
	// "logging console" prints there for a port that is disabled: a log
	// message in the answer and, before the echo of the next line typed,
	// a notice of the PoE controller with its log message.
	ConsoleNotices bool
	// ConsoleBaud makes the serial console keep the time of a line of that
	// speed, as the console of an ICX6430 at 9600 did: a character takes
	// its ten bits, a reload the 48 seconds of its boot, with the keys
	// typed meanwhile dropped or kept as that switch did, and for 70
	// seconds after it the console prints the log messages and notices of
	// the ports that come up, wherever they fall in an echo or a line of
	// output. Its streams tell no silence.
	ConsoleBaud int
	// Oper makes the switch, with a Grammar and Ports, answer the show
	// commands of its operational state.
	Oper *Oper
	// Flash makes the switch tell of its code flash, take images by SCP
	// and boot the one chosen.
	Flash *Flash
	// EngineID is the local SNMP engine ID in hexadecimal that "show snmp
	// engineid" prints; without it the command is unknown.
	EngineID string

	mu    sync.Mutex
	lines []Line
	execs []string
	saves int
	reads int
	// cfg is the applied configuration, set at first use, by the rules of
	// model: Grammar with the deviations applied.
	cfg   *conf.Config
	model *conf.Node
	// startup is what "write memory" saved last; written tells that it did.
	// initial is the starting configuration as the switch prints it.
	startup    string
	startupRaw string
	written    bool
	initial    string
	// reload is the time a scheduled reload was set for, reloadAt when it
	// runs.
	reload   time.Duration
	reloadAt time.Time
	pending  bool
	// reloadFlash is the flash the scheduled reload names, if any.
	reloadFlash string
	conns       map[io.Closer]struct{}
	// reprinted are the reprints Deviate.After added.
	reprinted map[string]string
	// text is the running configuration as printed last, while printed
	// tells that no line changed it since.
	text    string
	printed bool
	// console is the serial console, once asked for.
	console *Console
	// operReads counts "show interfaces".
	operReads int
	// breaks counts the commands Ctrl-C stopped.
	breaks int
}

// Response is a scripted answer to a command.
type Response struct {
	// Output is printed after the echo.
	Output string
	// Reject keeps the command from taking effect, so a mode-entering command
	// leaves the mode as it was.
	Reject bool
	// Hang makes the switch print nothing more on the connection.
	Hang bool
	// Running makes the command run until Ctrl-C is typed, as ping and
	// traceroute do; Output is printed then. What is typed before is lost.
	Running bool
	// Delay is how long the switch takes before it answers, as a slow
	// switch or a large configuration does.
	Delay time.Duration
}

// Line is a line typed in config mode.
type Line struct {
	// Mode is the mode the line ran in, as the prompt shows it between
	// parentheses.
	Mode string
	Text string
}

// Lines returns the lines typed in config mode, in order.
func (s *Switch) Lines() []Line {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Line(nil), s.lines...)
}

// Commands returns the commands typed in privileged EXEC, in order.
func (s *Switch) Commands() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.execs)
}

// Breaks counts the commands Ctrl-C stopped.
func (s *Switch) Breaks() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.breaks
}

// Saves counts "write memory".
func (s *Switch) Saves() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saves
}

// Reads counts the times the running configuration was printed.
func (s *Switch) Reads() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reads
}

// Conn returns an in-memory connection to the CLI, logged in to user EXEC,
// with prompts showing prefix. Closing it ends the switch's side. Its
// method Quiet returns a channel that is closed once the switch waits for
// input and everything it sent has been read.
func (s *Switch) Conn(prefix string) io.ReadWriteCloser {
	client, server := fake.Pipe()
	go func() {
		defer server.Close()
		// An error only ends the connection.
		_ = s.serve(server, prefix)
	}()
	return client
}

// serve runs the CLI on rw until the connection ends or the user logs out.
// A reload closes rw.
func (s *Switch) serve(rw io.ReadWriteCloser, prefix string) error {
	s.track(rw)
	defer s.untrack(rw)
	c := &conn{sw: s, prefix: prefix, r: bufio.NewReader(rw), w: rw}
	if prefix == PrefixConsole {
		// A console shows its prompt only after a line is typed.
		if _, err := c.readLine(true); err != nil {
			return err
		}
	} else if err := c.print(s.Banner); err != nil {
		return err
	} else {
		c.enabled = s.loginPrivileged()
	}
	for {
		// The lines of a text get no prompt.
		text := c.inText()
		if !text {
			if _, err := io.WriteString(c.w, c.prompt()); err != nil {
				return err
			}
		}
		line, err := c.readLine(true)
		if errors.Is(err, errInterrupt) {
			continue
		}
		if err != nil {
			return err
		}
		if text {
			if err := c.textLine(line); err != nil {
				return err
			}
			continue
		}
		if quit, err := c.do(strings.TrimSpace(line)); quit || err != nil {
			return err
		}
	}
}

type conn struct {
	sw     *Switch
	prefix string
	r      *bufio.Reader
	w      io.Writer
	// skipLF drops the "\n" of a "\r\n" line end.
	skipLF  bool
	enabled bool
	// mode is the config mode the prompt shows; empty outside config mode.
	mode string
	// cursor is the place in the applied configuration, with a Grammar.
	cursor *conf.Cursor
	// line is the serial console the session runs on, nil for another one;
	// paging tells that it pages its output.
	line   *Console
	paging bool
}

func (c *conn) prompt() string {
	name := c.sw.name()
	switch {
	case c.mode != "":
		return c.prefix + name + "(" + c.mode + ")#"
	case c.enabled:
		return c.prefix + name + "#"
	default:
		return c.prefix + name + ">"
	}
}

// name is the host name the prompt shows: with a Grammar, that of the
// running configuration where it has one (a top-level node marked Host),
// else Hostname.
func (s *Switch) name() string {
	if s.Grammar == nil {
		return s.Hostname
	}
	cfg := s.config()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, n := range s.Grammar.Children {
		if v, ok := cfg.Tree()[n.Name].(string); ok && n.Host {
			return v
		}
	}
	return s.Hostname
}

// loginPrivileged reports whether a login over the network starts in
// privileged EXEC, as on an ICX6430 with "aaa authentication login
// privilege-mode".
func (s *Switch) loginPrivileged() bool {
	if s.Grammar == nil {
		return false
	}
	cfg := s.config()
	s.mu.Lock()
	defer s.mu.Unlock()
	aaa, _ := cfg.Tree()["aaa"].(conf.Tree)
	return aaa["login-privilege-mode"] == true
}

// do runs a command and reports whether the session ends.
func (c *conn) do(cmd string) (quit bool, err error) {
	switch {
	case cmd == "":
	case c.mode != "":
		c.record(cmd)
	case c.enabled:
		c.sw.mu.Lock()
		c.sw.execs = append(c.sw.execs, cmd)
		c.sw.mu.Unlock()
	}
	r, scripted := c.sw.Responses[cmd]
	if scripted {
		time.Sleep(r.Delay)
		if r.Hang {
			_, err := io.Copy(io.Discard, c.r)
			return true, err
		}
		for r.Running {
			b, err := c.r.ReadByte()
			if err != nil {
				return true, err
			}
			if b == keyBreak {
				c.sw.mu.Lock()
				c.sw.breaks++
				c.sw.mu.Unlock()
				break
			}
		}
		if err := c.print(r.Output); err != nil || r.Reject {
			return false, err
		}
	}
	var known bool
	switch {
	case c.mode != "":
		mode := c.mode
		if known, err = true, c.config(cmd); err == nil {
			err = c.noticed(mode, cmd)
		}
	case c.enabled:
		known, err = c.privileged(cmd)
	default:
		known, quit, err = c.user(cmd)
	}
	if known || scripted || err != nil {
		return quit, err
	}
	// The ICX6430 names the words after "show" it does not know.
	word := cmd
	if rest, ok := strings.CutPrefix(cmd, cmdShow+" "); ok {
		word = rest
	}
	return false, c.print(invalidInput + word + "\n" + typeHelp)
}

func (c *conn) user(cmd string) (known, quit bool, err error) {
	switch cmd {
	case "":
	case cmdExit:
		return true, true, nil
	case cmdEnable:
		return true, false, c.enable()
	default:
		return false, false, nil
	}
	return true, false, nil
}

func (c *conn) enable() error {
	want := c.sw.EnablePassword
	known := true
	if s := c.sw; s.TrackPasswords {
		s.config()
		s.mu.Lock()
		configured := fastiron.EnablePassword(s.cfg.Tree())
		s.mu.Unlock()
		if configured != "" {
			want, known = fastiron.ClearPassword(configured)
		}
	}
	if want == "" {
		c.enabled = true
		return c.print(noEnablePassword)
	}
	if _, err := io.WriteString(c.w, passwordQuestion); err != nil {
		return err
	}
	password, err := c.readLine(false)
	if errors.Is(err, errInterrupt) {
		return nil
	}
	if err != nil {
		return err
	}
	if !known || password != want {
		return c.print(badPassword)
	}
	c.enabled = true
	return nil
}

func (c *conn) privileged(cmd string) (known bool, err error) {
	switch cmd {
	case "":
	case cmdExit:
		c.enabled = false
	case cmdSkipPage:
		c.paging = false
		err = c.print(pageDisplayOff)
	case cmdShowRunning:
		c.sw.mu.Lock()
		c.sw.reads++
		c.sw.mu.Unlock()
		err = c.print(framed(runningHeader, c.sw.running()))
	case cmdShowConfig:
		err = c.print(framed(startupHeader, c.sw.Saved()))
	case cmdShowVersion, cmdShowPorts:
		if known, err := c.operShow(cmd); known || err != nil {
			return known, err
		}
		return c.show(cmd)
	case cmdShowEngineID:
		if c.sw.EngineID == "" {
			return false, nil
		}
		err = c.print(fmt.Sprintf(engineIDText, c.sw.EngineID))
	case cmdShowACLs:
		if c.sw.Grammar == nil {
			return false, nil
		}
		err = c.print(c.sw.accessLists())
	case cmdConfigure:
		c.mode = modeConfig
		if c.sw.Grammar != nil {
			c.cursor = c.sw.config().Cursor()
		}
	case cmdWriteMemory:
		err = c.save()
	case cmdReload:
		err = c.reloadNow()
	default:
		if known, err := c.flashShow(cmd); known || err != nil {
			return known, err
		}
		if known, err := c.keysShow(cmd); known || err != nil {
			return known, err
		}
		if known, err := c.operShow(cmd); known || err != nil {
			return known, err
		}
		return c.reloadCommand(cmd)
	}
	return true, err
}

// running is the text of the running configuration.
func (s *Switch) running() string {
	if s.Grammar == nil {
		return s.RunningConfig
	}
	cfg := s.config()
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.printed {
		s.text, s.printed = s.withBoot(s.Deviate.print(cfg.Text(), s.reprinted)), true
	}
	return s.text
}

func (c *conn) save() error {
	text := c.sw.running()
	c.sw.mu.Lock()
	c.sw.saves++
	c.sw.startup, c.sw.written = text, true
	if c.sw.TrackPasswords {
		c.sw.startupRaw = conf.Render(c.sw.model, c.sw.cfg.Tree())
	}
	if f := c.sw.Flash; f != nil {
		f.saved = slices.Clone(f.preference)
	}
	c.sw.mu.Unlock()
	// The ICX6430 on 08.0.30u prompts again at once, then prints that the
	// save has ended.
	if err := c.write(lineEnd + c.prompt()); err != nil {
		return err
	}
	return c.print(flashWrite + "\n" + fastiron.Dialect().SaveDone + "\n" + copyDone)
}

// framed is a configuration listing as the switch prints it: header, the
// configuration, a blank line.
func framed(header, config string) string {
	return header + strings.TrimSuffix(config, "\n") + "\n\n"
}
