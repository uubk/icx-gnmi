package fastiron

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/session"
	cryptossh "golang.org/x/crypto/ssh"
)

// The code flashes of a switch, as its commands name them.
const (
	FlashPrimary   = "primary"
	FlashSecondary = "secondary"
)

// MaxReload is the longest time "reload after" takes: 99 days, 23 hours
// and 59 minutes.
const MaxReload = 100*24*time.Hour - time.Minute

const (
	cmdReloadAfter = "reload after"
	// answerYes and answerNo answer a question "(enter 'y' or 'n')"; the
	// switch takes the key without a line end.
	answerYes = "y"
	answerNo  = "n"
)

// Error and warning lines as FastIron 08.0.30 prints them. The ICX6430
// refuses with "error - port ethe ... are not member of default vlan",
// "ERROR: vlan 3001 not defined or active", "Incomplete command.",
// "Ambiguous input -> 1000-full" and "Empty string not allowed!" too.
var errorPrefixes = []string{"Error", "error - ", "ERROR", "Invalid input", "Incomplete command", "Ambiguous input", "Empty string not allowed"}

const warningPrefix = "Warning"

// configHeaders are the lines an ICX6430 on 08.0.30u prints before a
// configuration, between "!" lines: "show running-config" the first, "show
// configuration" the other two.
var configHeaders = []string{"Current configuration:", "Startup-config data location is flash memory", "Startup configuration:"}

var (
	// confirmRE matches the end of a question the switch takes one key
	// for, as "Are you sure? (enter 'y' or 'n'): " (L3 guide p.560, and
	// seen on an ICX6430).
	confirmRE = regexp.MustCompile(`(?i)\(enter .?y.? or .?n.?\):?$`)
	// unsavedRE matches a question about a configuration that is not
	// saved, as an ICX6430 on 08.0.30u asks after the first: "Running
	// Config data has been changed.   Do you want to continue", and on the
	// next line "the reload without saving the running config? (enter 'y'
	// or 'n'): ". It does not match the warning that switch prints before
	// the first question where its console asks for a login: "Warning:
	// Console login authentication is enabled, Please make sure users are
	// configured".
	unsavedRE = regexp.MustCompile(`(?i)\bconfig(uration)?\b|sav`)
)

var dialect = &session.Dialect{
	Enable:      "enable",
	Exit:        "exit",
	Configure:   "configure terminal",
	End:         "end",
	Setup:       []string{"skip-page-display"},
	ShowRunning: "show running-config",
	ShowStartup: "show configuration",
	ShowVersion: "show version",
	ShowReload:  "show reload",
	WriteMemory: "write memory",
	// An ICX6430 on 08.0.30u prompts again at once on "write memory" and
	// prints this line, after "Flash Memory Write (8192 bytes per dot) .",
	// once the save has ended.
	SaveDone: "Write startup-config done.",
	Reload:   "reload",
	// "reload after dd:hh:mm" and "reload cancel" (admin guide p.104).
	CancelReload:   "reload cancel",
	ScheduleReload: scheduleReload,
	MaxReload:      MaxReload,
	// A console shows no prefix.
	Prefixes:     []string{"SSH@", "telnet@"},
	ErrorLine:    ErrorLine,
	WarningLine:  func(l string) bool { return strings.HasPrefix(l, warningPrefix) },
	ConfigHeader: func(l string) bool { return slices.Contains(configHeaders, l) },
	ConfigEnd:    "end",
	Questions: []session.Question{
		{Match: confirmRE, About: unsavedRE, Proceed: answerYes, Abort: answerNo, Unsaved: true},
		{Match: confirmRE, Proceed: answerYes, Abort: answerNo},
	},
	// Ping and traceroute print "Type Control-c to abort".
	Interrupt: "\x03",
	// An ICX6430 on 08.0.30u offers only diffie-hellman-group1-sha1 and
	// has no command for another key exchange.
	KeyExchanges: append(cryptossh.SupportedAlgorithms().KeyExchanges, cryptossh.InsecureKeyExchangeDH1SHA1),
	Console: &session.ConsoleDialect{
		// "Please Enter Login Name:" on a console (admin guide p.83),
		// "Username:" over telnet.
		NameQuestions: []string{"login name:", "username:", "login:"},
		// "Press Enter key to login" (admin guide p.83, and seen on an
		// ICX6430), "Press <Enter> to accept and continue the login
		// process....".
		PressEnter: regexp.MustCompile(`(?i)\bpress <?enter>? `),
		// "--More--, next page: Space, next line: Return key, quit:
		// Control-c" (command reference p.39).
		PagerMark: "--More--",
		// A switch stopped at its boot stands there (upgrade guide p.39);
		// it reads as a user EXEC prompt of a host "BOOT MONITOR".
		BootMonitorPrompt: "BOOT MONITOR>",
		// "SYSLOG: <14>..." (admin guide p.270).
		LogMark: "SYSLOG: <",
		// An ICX6430 on 08.0.30u prints "PoE: Power disabled on port 1/1/4
		// because of admin off.", an empty line, and "SYSLOG: <14>Nov 28
		// 17:59:45 host System: PoE: Power disabled on port 1/1/4 because
		// of admin off. ".
		LogSystem: "System: ",
		// "System initialization completed...console going online."
		OnlineMark: "console going online",
		// "Uncompressing Image... done, booting the kernel."
		KernelMark: "booting the kernel",
		// An ICX6430-C12 on 08.0.30u that boots prints nothing for up to
		// 9 s before its kernel runs, and for up to 8.4 s after, when it
		// keeps what is typed and takes each line for an answer to its
		// login questions once it is online: one line kept starts the
		// login, a second is an empty name.
		BootQuiet: 20 * time.Second,
		KeptWait:  5 * time.Second,
	},
}

// Dialect is the CLI of FastIron 08.0.30.
func Dialect() *session.Dialect { return dialect }

// scheduleReload is "reload after dd:hh:mm", with the code flash to boot
// where one is named: "reload after dd:hh:mm primary".
func scheduleReload(minutes int, flash string) string {
	line := fmt.Sprintf("%s %02d:%02d:%02d", cmdReloadAfter, minutes/(24*60), minutes/60%24, minutes%60)
	if flash != "" {
		line += " " + flash
	}
	return line
}

// ErrorLine reports whether a line of output, without leading blanks, is
// one FastIron prints for an error.
func ErrorLine(l string) bool {
	return slices.ContainsFunc(errorPrefixes, func(p string) bool { return strings.HasPrefix(l, p) })
}
