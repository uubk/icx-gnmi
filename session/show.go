package session

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Show commands read besides the running configuration.
const (
	cmdShowStartup  = "show configuration"
	cmdShowVersion  = "show version"
	cmdShowReload   = "show reload"
	cmdShowEngineID = "show snmp engineid"
)

// ErrUnknownOutput reports output a show command is not known to print.
var ErrUnknownOutput = errors.New("output not recognised")

// StartupConfig returns "show configuration", the saved configuration,
// from its first line after the header. It ends at the prompt, not at an
// "end" line: a switch that never saved may print none.
func (s *Session) StartupConfig(ctx context.Context) (string, error) {
	text, err := s.Exec(ctx, cmdShowStartup)
	if err == nil {
		err = s.unbroken(cmdShowStartup, text)
	}
	return configBody(text), err
}

// configHeaders are the lines an ICX6430 on 08.0.30u prints before a
// configuration, between "!" lines: "show running-config" the first, "show
// configuration" the other two.
var configHeaders = []string{"Current configuration:", "Startup-config data location is flash memory", "Startup configuration:"}

// configBody is a configuration listing without the header lines, and the
// "!" and blank lines around them, before its first line, and without the
// blank lines after its last.
func configBody(text string) string {
	lines := strings.SplitAfter(text, "\n")
	start := 0
	for ; start < len(lines); start++ {
		l := strings.TrimRight(lines[start], " \n")
		if l != "" && l != "!" && !slices.Contains(configHeaders, l) {
			break
		}
	}
	body := strings.TrimRight(strings.Join(lines[start:], ""), "\n")
	if body == "" {
		return ""
	}
	return body + "\n"
}

// Version is "show version": what the switch says of its hardware and
// software, and how long it has run (Uptime). It reads the uptime, and an
// error of ErrUnknownOutput tells that the output holds none.
func (s *Session) Version(ctx context.Context) (text string, uptime time.Duration, err error) {
	text, err = s.Exec(ctx, cmdShowVersion)
	if err != nil {
		return text, 0, err
	}
	d, ok := ParseUptime(text)
	if !ok {
		return text, 0, fmt.Errorf("%q: %w: no uptime", cmdShowVersion, ErrUnknownOutput)
	}
	return text, d, nil
}

// Reload is a reload "show reload" tells of.
type Reload struct {
	// Scheduled tells that a reload is scheduled, In from now.
	Scheduled bool
	In        time.Duration
}

// ShowReload reads "show reload".
func (s *Session) ShowReload(ctx context.Context) (Reload, error) {
	out, err := s.Exec(ctx, cmdShowReload)
	if err != nil {
		return Reload{}, err
	}
	r, ok := ParseReload(out)
	if !ok {
		return Reload{}, fmt.Errorf("%q: %w: %q", cmdShowReload, ErrUnknownOutput, strings.TrimSpace(out))
	}
	return r, nil
}

// EngineID reads the local SNMP engine ID from "show snmp engineid".
func (s *Session) EngineID(ctx context.Context) ([]byte, error) {
	out, err := s.Exec(ctx, cmdShowEngineID)
	if err != nil {
		return nil, err
	}
	id, ok := ParseEngineID(out)
	if !ok {
		return nil, fmt.Errorf("%q: %w: %q", cmdShowEngineID, ErrUnknownOutput, strings.TrimSpace(out))
	}
	return id, nil
}

// ParseEngineID reads the line "Local SNMP Engine ID: 800007c70300e05290ab60"
// of "show snmp engineid", as the admin guide of 08.0.30 (p159) prints it;
// no switch printed it here. An engine ID is 5 to 32 octets (RFC 3411).
func ParseEngineID(text string) ([]byte, bool) {
	m := engineIDRE.FindStringSubmatch(text)
	if m == nil {
		return nil, false
	}
	id, err := hex.DecodeString(m[1])
	return id, err == nil && len(id) >= 5 && len(id) <= 32
}

var (
	// engineIDRE finds the local engine ID in "show snmp engineid".
	engineIDRE = regexp.MustCompile(`(?im)^\s*Local SNMP Engine ID\s*:\s*([0-9a-f]+)\s*$`)
	// uptimeRE finds the uptime of a unit in "show version", as "STACKID 1
	// system uptime is 2 minute(s) 35 second(s)" (command reference p.1527).
	uptimeRE = regexp.MustCompile(`(?im)\buptime is (.*)$`)
	// spanRE is a number of a unit of time, as "2 minute(s)" or "3 days".
	spanRE = regexp.MustCompile(`(?i)\b([0-9]+) ?(day|hour|minute|min|second|sec)s?\b`)
	// noReloadRE is the answer of "show reload" with none scheduled.
	noReloadRE = regexp.MustCompile(`(?i)\bno (scheduled )?reload\b|\bnot scheduled\b`)
	reloadRE   = regexp.MustCompile(`(?i)\breload\b`)
)

var spanUnits = map[string]time.Duration{
	"day": 24 * time.Hour, "hour": time.Hour, "minute": time.Minute, "min": time.Minute, "second": time.Second, "sec": time.Second,
}

// ParseUptime reads the uptime "show version" prints. A stack prints one per
// unit; the longest is the stack's.
func ParseUptime(text string) (time.Duration, bool) {
	var longest time.Duration
	found := false
	for _, m := range uptimeRE.FindAllStringSubmatch(text, -1) {
		if d, ok := span(m[1]); ok {
			longest, found = max(longest, d), true
		}
	}
	return longest, found
}

// ParseReload reads what "show reload" prints, which no manual shows. The
// ICX6430 prints "No scheduled reload" and "Reload will start 0 days 0
// hours 29 minutes 56 seconds from now". Beyond these, a text that says
// "no reload" or "not scheduled" is taken for none, and one that names a
// reload and a time for one that runs after that time.
func ParseReload(text string) (Reload, bool) {
	switch d, ok := span(text); {
	case noReloadRE.MatchString(text):
		return Reload{}, true
	case ok && reloadRE.MatchString(text):
		return Reload{Scheduled: true, In: d}, true
	}
	return Reload{}, false
}

// span adds up the spans of time in text.
func span(text string) (time.Duration, bool) {
	ms := spanRE.FindAllStringSubmatch(text, -1)
	var d time.Duration
	for _, m := range ms {
		n, err := strconv.Atoi(m[1])
		if err != nil {
			return 0, false
		}
		d += time.Duration(n) * spanUnits[strings.ToLower(m[2])]
	}
	return d, len(ms) > 0
}
