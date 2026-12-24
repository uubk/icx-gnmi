package sim

import (
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
)

// Commands of the scheduled reload, typed in privileged EXEC (admin guide
// p.104).
const (
	cmdReload       = "reload"
	cmdReloadAfter  = "reload after"
	cmdReloadCancel = "reload cancel"
	cmdShowReload   = "show reload"
)

// What the ICX6430 prints about a scheduled reload, and its uptime.
const (
	reloadScheduled = ReloadStarts + " %d days %d hours %d minutes %d seconds from now"
	noReload        = "No scheduled reload"
	reloadCancelled = "Scheduled reload cancelled"
	// consoleLogin is the warning of "reload", "reload after" and "reload
	// cancel" on an ICX6430 whose configuration holds "enable aaa
	// console"; that this line is what makes it print the warning is a
	// guess.
	consoleLogin = "Warning: Console login authentication is enabled, Please make sure users are configured"
	// reloadQuestion is what "reload" asks, and unsavedQuestion what it
	// asks after a y, which it echoes with a line end, where the running
	// configuration is not saved: both as the console of an ICX6430 on
	// 08.0.30u asked them. It echoed no y that started the reload, and
	// went on with its boot (bootSteps). rebooting is what follows the y
	// on another line (L3 guide p.560), which no switch showed.
	reloadQuestion  = "Are you sure? (enter 'y' or 'n'): "
	rebooting       = "Rebooting(0)..."
	unsavedQuestion = "Running Config data has been changed.   Do you want to continue\r\nthe reload without saving the running config? (enter 'y' or 'n'): "
	// UptimeIs leads the uptime in "show version", ReloadStarts the time
	// left of a scheduled reload in "show reload".
	UptimeIs     = "uptime is"
	ReloadStarts = "Reload will start"
	uptimeLine   = "STACKID 1  system " + UptimeIs + " %s"
)

// flashes are the code flash modules "reload after" may name.
var flashes = map[string]bool{FlashPrimary: true, FlashSecondary: true}

// Saved is the startup configuration: what "write memory" saved last, and
// RunningConfig before, as the switch prints it once it has applied it.
func (s *Switch) Saved() string {
	if s.Grammar != nil {
		s.config()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saved()
}

func (s *Switch) saved() string {
	switch {
	case s.written:
		return s.startup
	case s.initial != "":
		return s.initial
	}
	return s.RunningConfig
}

// Reload is the time of the scheduled reload, as "reload after" gave it,
// and whether one is scheduled.
func (s *Switch) Reload() (time.Duration, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reload, s.pending
}

// Fire runs the scheduled reload now, if one is scheduled, and reports
// whether one was: the switch closes every connection and runs its saved
// configuration from then on.
func (s *Switch) Fire() bool { return s.restart(true) }

// restart reloads the switch; with scheduled, only if a reload is
// scheduled, and it reports whether one was.
func (s *Switch) restart(scheduled bool) bool {
	s.mu.Lock()
	if scheduled && !s.pending {
		s.mu.Unlock()
		return false
	}
	s.pending = false
	s.Booted = s.now()
	if f := s.Flash; f != nil {
		f.preference = slices.Clone(f.saved)
		f.Booted = f.bootFlash(s.reloadFlash)
		// A switch that knows its kind of image takes that of the image it
		// boots, and reads its saved configuration as that kind does: the
		// lines of the other kind are lost.
		if kind := kindOf(f.image(f.Booted).Label); s.Image != conf.AnyImage && kind != conf.AnyImage && kind != s.Image {
			s.Image, s.model = kind, nil
		}
	}
	s.reloadFlash = ""
	if s.Grammar != nil {
		if s.model == nil {
			s.model = s.rules()
		}
		text := s.saved()
		if s.TrackPasswords {
			text = s.RunningConfig
			if s.written {
				text = s.startupRaw
			}
		}
		tree, _ := conf.Parse(s.model, text)
		s.cfg = conf.NewConfig(s.model, tree)
		s.printed = false
	}
	conns := s.conns
	s.conns = nil
	s.mu.Unlock()
	for c := range conns {
		c.Close()
	}
	return true
}

// uptime is the line of "show version" with the time since Booted, as the
// command reference prints it (p.1527): an ICX6430 on 08.0.30u leaves out
// a unit whose count is zero ("83 day(s) 16 hour(s) 31 second(s)").
func (s *Switch) uptime() string {
	s.mu.Lock()
	up := s.now().Sub(s.Booted).Truncate(time.Second)
	s.mu.Unlock()
	counts := []struct {
		n    int
		unit string
	}{
		{int(up / (24 * time.Hour)), "day"}, {int(up/time.Hour) % 24, "hour"},
		{int(up/time.Minute) % 60, "minute"}, {int(up/time.Second) % 60, "second"},
	}
	var parts []string
	for _, c := range counts {
		if c.n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s(s)", c.n, c.unit))
		}
	}
	if len(parts) == 0 {
		parts = []string{"0 second(s)"}
	}
	return fmt.Sprintf(uptimeLine, strings.Join(parts, " "))
}

// now reads the switch's clock.
func (s *Switch) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Switch) track(c io.Closer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conns == nil {
		s.conns = map[io.Closer]struct{}{}
	}
	if s.Booted.IsZero() {
		s.Booted = s.now()
	}
	s.conns[c] = struct{}{}
}

func (s *Switch) untrack(c io.Closer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.conns, c)
}

// reloadCommand runs a command of the scheduled reload; known is false for
// any other command.
func (c *conn) reloadCommand(cmd string) (known bool, err error) {
	sw := c.sw
	sw.mu.Lock()
	at, pending, now := sw.reloadAt, sw.pending, sw.now()
	sw.mu.Unlock()
	switch {
	case cmd == cmdShowReload && pending:
		return true, c.print(scheduled(at.Sub(now)))
	case cmd == cmdShowReload:
		return true, c.print(noReload)
	case cmd == cmdReloadCancel && !pending:
		return true, c.print(sw.warning() + noReload)
	case cmd == cmdReloadCancel:
		sw.mu.Lock()
		sw.pending = false
		sw.mu.Unlock()
		return true, c.print(sw.warning() + reloadCancelled)
	}
	rest, ok := strings.CutPrefix(cmd, cmdReloadAfter+" ")
	if !ok {
		return false, nil
	}
	d, ok := parseReload(rest)
	if !ok {
		return false, nil
	}
	sw.mu.Lock()
	sw.reload, sw.reloadAt, sw.pending = d, sw.now().Add(d), true
	sw.reloadFlash = ""
	if f := strings.Fields(rest); len(f) == 2 {
		sw.reloadFlash = f[1]
	}
	sw.mu.Unlock()
	return true, c.print(strings.TrimSuffix(sw.warning(), "\n"))
}

// scheduled is what "show reload" prints for a reload due in d.
func scheduled(d time.Duration) string {
	s := int(max(d, 0).Round(time.Second) / time.Second)
	return fmt.Sprintf(reloadScheduled, s/86400, s/3600%24, s/60%60, s%60)
}

// warning is the line the commands of the scheduled reload print before
// their answer, with its line break; empty when there is none.
func (s *Switch) warning() string {
	if s.Grammar == nil {
		return ""
	}
	cfg := s.config()
	s.mu.Lock()
	defer s.mu.Unlock()
	if enable, _ := cfg.Tree()["enable"].(conf.Tree); enable["aaa-console"] == true {
		return consoleLogin + "\n"
	}
	return ""
}

// parseReload reads "dd:hh:mm [primary | secondary]".
func parseReload(s string) (time.Duration, bool) {
	f := strings.Fields(s)
	if len(f) == 0 || len(f) > 2 || len(f) == 2 && !flashes[f[1]] {
		return 0, false
	}
	parts := strings.Split(f[0], ":")
	if len(parts) != 3 {
		return 0, false
	}
	limits := []int{99, 23, 59}
	units := []time.Duration{24 * time.Hour, time.Hour, time.Minute}
	var d time.Duration
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || len(p) != 2 || n < 0 || n > limits[i] {
			return 0, false
		}
		d += time.Duration(n) * units[i]
	}
	return d, d > 0
}

// reloadNow runs "reload": the switch asks, and reloads on y.
func (c *conn) reloadNow() error {
	if _, err := io.WriteString(c.w, strings.ReplaceAll(c.sw.warning(), "\n", lineEnd)); err != nil {
		return err
	}
	questions := []string{reloadQuestion}
	if c.sw.running() != c.sw.Saved() {
		questions = append(questions, unsavedQuestion)
	}
	for i, q := range questions {
		if _, err := io.WriteString(c.w, q); err != nil {
			return err
		}
		key, err := c.key()
		if err != nil {
			return err
		}
		switch {
		case key != 'y':
			_, err := io.WriteString(c.w, lineEnd)
			return err
		case i < len(questions)-1:
			if _, err := io.WriteString(c.w, "y"+lineEnd); err != nil {
				return err
			}
		}
	}
	if c.line == nil {
		if _, err := io.WriteString(c.w, rebooting+lineEnd); err != nil {
			return err
		}
	}
	c.sw.restart(false)
	return nil
}
