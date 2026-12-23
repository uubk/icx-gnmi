package conformance

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/session"
)

// The guard reload is scheduled with "reload after dd:hh:mm", a time span,
// and read back with "show reload", read as a span too: nothing compares a
// time of the switch's clock with another, so a clock that was never set
// (a switch prints its start in 1970) matters only if the switch refuses
// the command for it or shows the reload otherwise, which the read-back
// tells. The admin guide (p.104) says only that the scheduled reload
// "requires the system clock".

const showReload = "show reload"

// guardClock is what a guard that cannot be relied on is told with.
const guardClock = "the scheduled reload requires the system clock (admin guide p.104), which may not be set; " +
	"-reload-guard 0 runs without the guard, and a lost session then leaves the switch where it is"

// nearGuard reports whether a reload "show reload" tells is due in is the
// one scheduled d ahead: the switch counts in whole minutes, and some time
// passes between the two commands.
func nearGuard(in, d time.Duration) bool {
	return in <= d+time.Minute && in >= d-2*time.Minute
}

// arm schedules the guard reload, replacing one scheduled before, and checks
// with "show reload" that the switch holds it. Before the first it checks
// that no reload is scheduled: the guard would replace one scheduled by
// others, and cancel it at the end.
func (r *runner) arm(ctx context.Context) error {
	if r.set.Guard <= 0 {
		return nil
	}
	if !r.guardUntil.IsZero() {
		if err := r.disarm(ctx); err != nil {
			return err
		}
	} else if err := r.noReload(ctx); err != nil {
		return err
	}
	s, err := r.session(ctx)
	if err != nil {
		return err
	}
	start := time.Now()
	after, err := s.ScheduleReload(ctx, r.set.Guard)
	// A reload may be scheduled whatever the answer.
	r.guardUntil = start.Add(r.set.Guard)
	if err != nil {
		if !usable(err) {
			r.drop()
		}
		return fmt.Errorf("scheduling the guard reload: %w; %s", err, guardClock)
	}
	r.guardUntil = start.Add(after)
	shown, err := r.showReload(ctx)
	if err != nil {
		return fmt.Errorf("reading back the guard reload: %w; %s", err, guardClock)
	}
	if !shown.Scheduled || !nearGuard(shown.In, after) {
		return fmt.Errorf("after scheduling a reload in %v the switch shows %s; %s", after, describeReload(shown), guardClock)
	}
	return nil
}

// noReload checks that "show reload" tells of no reload.
func (r *runner) noReload(ctx context.Context) error {
	shown, err := r.showReload(ctx)
	switch {
	case err != nil:
		return fmt.Errorf("reading the scheduled reload before the guard: %w; %s", err, guardClock)
	case shown.Scheduled:
		return fmt.Errorf("the switch shows %s already, which the guard would replace and then cancel: "+
			"if it is the guard of an earlier run, \"reload cancel\" cancels it; else wait until it has run", describeReload(shown))
	}
	return nil
}

// disarm cancels the guard reload and checks with "show reload" that none
// is left.
func (r *runner) disarm(ctx context.Context) error {
	if r.guardUntil.IsZero() {
		return nil
	}
	s, err := r.session(ctx)
	if err != nil {
		return err
	}
	cerr := s.CancelReload(ctx)
	if !usable(cerr) {
		r.drop()
		return fmt.Errorf("cancelling the guard reload: %w", cerr)
	}
	shown, err := r.showReload(ctx)
	switch {
	case err != nil:
		return fmt.Errorf("cancelling the guard reload (%v): %w", cerr, err)
	case shown.Scheduled:
		return fmt.Errorf("cancelling the guard reload (%v): the switch still shows %s", cerr, describeReload(shown))
	}
	r.guardUntil = time.Time{}
	return nil
}

// showReload reads the scheduled reload.
func (r *runner) showReload(ctx context.Context) (session.Reload, error) {
	s, err := r.session(ctx)
	if err != nil {
		return session.Reload{}, err
	}
	shown, err := s.ShowReload(ctx)
	if err != nil && !errors.Is(err, session.ErrUnknownOutput) && (!usable(err) || s.Mode() != session.ModePrivileged) {
		r.drop()
	}
	return shown, err
}

func describeReload(rr session.Reload) string {
	if !rr.Scheduled {
		return "no reload"
	}
	return fmt.Sprintf("a reload in %v", rr.In)
}

var digits = regexp.MustCompile(`[0-9]+`)

// digitless is text with its numbers blanked, to compare what two sessions
// show of the same reload at different times.
func digitless(s string) string { return digits.ReplaceAllString(strings.TrimSpace(s), "#") }
