package conformance

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/session"
)

// skipPageLine is a harmless EXEC command, which the session types at login.
const skipPageLine = "skip-page-display"

// checkHostnameElsewhere renames the switch from a second session and has
// the first session go on at the prompt it shows then, as the gateway's
// session does when others rename the switch.
func checkHostnameElsewhere(ctx context.Context, r *runner, u *unit) []Result {
	const name = "conftest-renamed-elsewhere"
	if r.console() {
		return u.notRun(oneSession)
	}
	v := r.verdict("hostname-elsewhere", r.note("%s", u.id))
	if _, err := r.session(ctx); err != nil {
		return u.notRun(err.Error())
	}
	s2, err := r.second(ctx)
	if err != nil {
		return u.notRun(fmt.Sprintf("a second session: %v", err))
	}
	err = s2.EnterConfig(ctx)
	if err == nil {
		_, err = s2.Configure(ctx, []session.Line{{Text: "hostname " + name, Renames: true, Host: name}})
	}
	if err == nil {
		err = s2.ExitConfig(ctx)
	}
	s2.Close()
	if err != nil {
		v.differ("renaming from a second session: %v", err)
	}
	// The rename is no change of the grammar: the report notes it.
	r.notes = append(r.notes, fmt.Sprintf("%s: a second session renamed the switch %s; the way back names it as before", u.id, name))
	start := time.Now()
	_, eerr := r.exec(ctx, skipPageLine)
	took := time.Since(start)
	if eerr != nil {
		v.differ("%s in the first session after the rename: %v", skipPageLine, eerr)
	}
	if err := r.restore(ctx, u.id); err != nil {
		v.differ("%v", err)
	}
	return []Result{v.done("the first session goes on at the prompt with the new name",
		fmt.Sprintf("%s took %v: %v", skipPageLine, took.Round(time.Millisecond), eerr))}
}

// checkUptime reads the uptime of "show version" twice, a pause apart
// (command reference p.1527), as the gateway does to tell a restart.
func checkUptime(ctx context.Context, r *runner, u *unit) []Result {
	v := r.verdict("uptime", r.note("%s", u.id))
	first, err := r.exec(ctx, showVersion)
	if err != nil {
		return u.notRun(err.Error())
	}
	start := time.Now()
	select {
	case <-time.After(r.pause):
	case <-ctx.Done():
		return u.notRun(ctx.Err().Error())
	}
	second, err := r.exec(ctx, showVersion)
	if err != nil {
		return u.notRun(err.Error())
	}
	elapsed := time.Since(start)
	up1, ok1 := session.ParseUptime(first)
	up2, ok2 := session.ParseUptime(second)
	switch grown := up2 - up1; {
	case !ok1 || !ok2:
		v.differ("no line with \"uptime is\" and a time")
	case grown < 0 || grown > elapsed+2*time.Second:
		v.differ("the uptime went from %v to %v in %v", up1, up2, elapsed.Round(time.Millisecond))
	}
	var lines []string
	for _, l := range strings.Split(second, "\n") {
		if strings.Contains(l, "uptime") {
			lines = append(lines, strings.TrimSpace(l))
		}
	}
	return []Result{v.done("a line \"system uptime is <n> day(s) <n> hour(s) <n> minute(s) <n> second(s)\" per unit, growing with time",
		strings.Join(lines, "\n"))}
}
