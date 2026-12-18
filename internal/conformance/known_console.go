package conformance

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/uubk/icx-gnmi/v2/internal/transcript"
)

// firstCommands are the lines a session types first at the prompt it
// found: one of them ends its login.
var firstCommands = []string{"enable", skipPageLine, "end"}

// loginText is what the switch sent of the login in events before the
// first line typed, over the console before the first command: there the
// session types keys and answers before the prompt.
func loginText(events []transcript.Event, console bool) (text string, typed int) {
	var got strings.Builder
	for i, e := range events {
		if e.Dir == transcript.ToSwitch && (!console || slices.Contains(firstCommands, strings.TrimSpace(e.Data))) {
			return strings.ReplaceAll(got.String(), "\r", ""), i
		}
		if e.Dir == transcript.FromSwitch {
			got.WriteString(e.Data)
		}
	}
	return strings.ReplaceAll(got.String(), "\r", ""), len(events)
}

// promptHost is a prompt without its mode. A console may show the mode
// someone left it in.
func promptHost(prompt string) string {
	host, _, _ := strings.Cut(prompt, "(")
	return strings.TrimRight(host, ">#")
}

// checkConsoleLogin tells what the console showed the first session: the
// prompt without a session prefix, after an empty line, and whether it
// asked for a login.
func checkConsoleLogin(_ context.Context, r *runner, _ *unit) []Result {
	v := r.verdict("console-login", r.loginAt)
	got, _ := loginText(r.login, true)
	return []Result{v.done("after an empty line, a prompt without a session prefix, or the questions of a login and then one", metConsole(v, got))}
}

// metConsole says what the console showed a new session up to its first
// command, and differs where that is no prompt the session can take.
func metConsole(v *verdict, got string) string {
	m := promptRE.FindStringSubmatch(got)
	switch {
	case m == nil:
		v.differ("no prompt before the first command")
		return fmt.Sprintf("%q", got)
	case strings.Contains(m[1], "@"):
		v.differ("the prompt %q has a session prefix", m[1])
	}
	asked := "no login question"
	if strings.Contains(strings.ToLower(got), "login name:") || strings.Contains(strings.ToLower(got), "password:") {
		asked = "a login question"
	}
	return fmt.Sprintf("%s, prompt %q, after %q", asked, m[1], strings.TrimSpace(got[:len(got)-len(m[1])]))
}

// checkConsoleLogout closes the session, which logs the console out, and
// opens another: that one must not find a privileged session waiting.
func checkConsoleLogout(ctx context.Context, r *runner, u *unit) []Result {
	v := r.verdict("console-logout", r.note("%s", u.id))
	if _, err := r.session(ctx); err != nil {
		return u.notRun(err.Error())
	}
	left := r.rec.Path()
	r.drop()
	if _, err := r.session(ctx); err != nil {
		v.differ("a session after the logout: %v", err)
		return []Result{v.done("", "")}
	}
	var bye string
	if events, err := transcript.Read(left); err == nil {
		last := -1
		for i, e := range events {
			if e.Dir == transcript.ToSwitch && strings.TrimSpace(e.Data) == exitLine {
				last = i
			}
		}
		if last < 0 {
			v.differ("the session typed no exit before it closed")
		}
		for _, f := range events[last+1:] {
			if f.Dir == transcript.FromSwitch {
				bye += f.Data
			}
		}
	}
	events, err := transcript.Read(r.rec.Path())
	if err != nil {
		v.differ("%v", err)
	}
	got, _ := loginText(events, true)
	met := metConsole(v, got)
	if m := promptRE.FindStringSubmatch(got); m != nil && !strings.HasSuffix(m[1], ">") && !strings.Contains(strings.ToLower(got), "password:") {
		v.differ("the next session found the prompt %q without a login: the console was left in a privileged session", m[1])
	}
	return []Result{v.done(`"exit" in user EXEC logs the console out: the next session finds user EXEC, or a login question`,
		fmt.Sprintf("after the last exit the console printed %q; the next session met %s", strings.ReplaceAll(bye, "\r", ""), met))}
}
