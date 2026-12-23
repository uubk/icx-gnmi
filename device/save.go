package device

import (
	"cmp"
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/cli/plan"
	"github.com/uubk/gnxi-kit/v2/cli/session"
)

// Save saves the running configuration with "write memory". It is refused
// (FailedPrecondition) while a reload is scheduled that undoes a change by
// booting the saved configuration: the guard of a Set, or one others
// scheduled. Before a reboot a client asked for it is what makes the reboot
// keep the changes.
func (s *Switch) Save(ctx context.Context) error {
	if s.holdsTurn(ctx) {
		if s.tally.saved {
			return nil
		}
	} else {
		if err := s.acquire(ctx); err != nil {
			return err
		}
		defer s.release()
	}
	if s.rebootAwaited() {
		return errRestarting
	}
	if !s.asked(ctx) {
		return status.Error(codes.Unavailable, "nothing is saved: the switch cannot be asked whether a reload is scheduled")
	}
	if st := s.guardStatus(); st != guardNone && st != guardRequested {
		return status.Errorf(codes.FailedPrecondition, "nothing is saved: %s, and saving would make it keep what it is there to undo", s.guardState())
	}
	snap, err := s.read(ctx)
	if err != nil {
		return status.Errorf(codes.Unavailable, "nothing is saved: cannot read the configuration of the switch: %v", err)
	}
	if err := s.writeMemory(ctx, snap.Tree); err != nil {
		return status.Errorf(codes.Unavailable, "whether the configuration is saved is unknown: %v", err)
	}
	s.logOf(ctx).Info("configuration saved on request")
	return nil
}

// writeMemory runs "write memory", reads the saved configuration back and
// records it, and checks that it holds held, unless that is nil. Called
// with turn held.
func (s *Switch) writeMemory(ctx context.Context, held conf.Tree) error {
	sess, err := s.session(ctx)
	if err != nil {
		return err
	}
	if err := sess.WriteMemory(ctx); err != nil {
		s.drop()
		return fmt.Errorf("write memory: %w", err)
	}
	text, err := sess.StartupConfig(ctx)
	if err != nil {
		s.dropUnlessSynced(err)
		return fmt.Errorf("reading the saved configuration after write memory: %w", err)
	}
	saved, unparsed := conf.Parse(s.root, text)
	s.wroteSaved(saved, unparsedLines(unparsed))
	if held == nil {
		return nil
	}
	if diffs := plan.Verify(s.root, held, saved); len(diffs) > 0 {
		return fmt.Errorf("after write memory the saved configuration differs from the running one at %s", diffs)
	}
	return nil
}

const cmdShowClock = "show clock"

var (
	// clockRE reads the time as the switch prints it in "show version" and
	// "show ntp status" (admin guide p.45): "03:21:29.365 GMT+00 Thu Dec 01
	// 2011". That "show clock" prints it so is taken on trust.
	clockRE = regexp.MustCompile(`([0-9]{2}:[0-9]{2}:[0-9]{2})(\.[0-9]{1,9})?\s+GMT([+-][0-9]{2})(?::?([0-9]{2}))?\s+[A-Za-z]{3}\s+([A-Za-z]{3}\s+[0-9]{1,2}\s+[0-9]{4})`)
	// clockSpaces are the blanks between the parts of a date.
	clockSpaces = regexp.MustCompile(`\s+`)
)

// Time is the clock of the switch, from "show clock".
func (s *Switch) Time(ctx context.Context) (time.Time, error) {
	if err := s.acquire(ctx); err != nil {
		return time.Time{}, err
	}
	defer s.release()
	sess, err := s.session(ctx)
	if err != nil {
		return time.Time{}, status.Errorf(codes.Unavailable, "%v", err)
	}
	text, err := sess.Exec(ctx, cmdShowClock)
	if err != nil {
		s.dropUnlessSynced(err)
		return time.Time{}, status.Errorf(codes.Unavailable, "%v", err)
	}
	t, ok := parseClock(text)
	if !ok {
		return time.Time{}, status.Errorf(codes.Unavailable, "%q: %v: %q", cmdShowClock, session.ErrUnknownOutput, strings.TrimSpace(text))
	}
	return t, nil
}

// parseClock reads the time "show clock" prints.
func parseClock(text string) (time.Time, bool) {
	m := clockRE.FindStringSubmatch(text)
	if m == nil {
		return time.Time{}, false
	}
	zone := m[3] + ":" + cmp.Or(m[4], "00")
	// Parse takes a fraction after the seconds without the layout naming one.
	t, err := time.Parse("15:04:05 -07:00 Jan 2 2006", m[1]+m[2]+" "+zone+" "+clockSpaces.ReplaceAllString(m[5], " "))
	return t, err == nil
}
