package conformance

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/gnxi-kit/v2/cli/transcript"
)

// known is a check named for an assumption of KNOWN_ISSUES.md that the
// generic node checks do not cover.
type known struct {
	name string
	// ids are the names of the results it gives; just name when empty.
	ids []string
	// never says why the check never runs: it needs what a run does not
	// have.
	never string
	// console tells that the check runs over the serial console only.
	console bool
	run     func(ctx context.Context, r *runner, u *unit) []Result
}

// knownChecks run before the node checks, in this order; unsolicited
// output is looked for last of all, over the transcripts of the run.
var knownChecks = []known{
	// The guard's own check comes first, so that a run of it alone
	// ("-select known/reload-after") shows that the switch takes, shows
	// and cancels the guard reload before any configuration is typed.
	{name: "reload-after", ids: []string{"reload-after", "reload-across-sessions", "reload-cancel-none", "reload-show"}, run: checkReload},
	{name: "login", run: checkLogin},
	{name: "ssh", run: checkSSH},
	{name: "exec-error", run: checkExecError},
	{name: "absent-removal", run: checkAbsentRemoval},
	{name: "rejected-block", run: checkRejectedBlock},
	{name: "bang-line", run: checkBang},
	{name: "exit-privileged", run: checkExit},
	{name: "hostname-prompt", run: checkHostnamePrompt},
	{name: "hostname-elsewhere", run: checkHostnameElsewhere},
	{name: "long-line-echo", run: checkLongLine},
	{name: "uptime", run: checkUptime},
	{name: "ipv6-abbreviation", run: checkIPv6Abbreviation},
	{name: "port-list-form", run: checkPortList},
	{name: "bgp-cross-listing", ids: []string{"bgp-cross-listing", "bgp-cross-listing-one-family"}, run: checkCrossListing},
	{name: "vrf-forwarding", ids: []string{"vrf-forwarding-ve", "vrf-forwarding-loopback", "vrf-forwarding-tunnel"}, run: checkVRFForwarding},
	{name: "secret-mask", ids: []string{"secret-mask-username", "secret-mask-key"}, run: checkSecretMask},
	{name: "free-text", run: checkFreeText},
	{name: "banner-lines", run: checkBannerLines},
	{name: "banner-forms", ids: bannerFormIDs(), run: checkBannerForms},
	{name: "bang-in-block", run: checkBangInBlock},
	{name: "default-values", ids: defaultIDs(), run: checkDefaults},
	{name: "lag-primary-removal", run: checkLAGPrimary},
	{name: "router-interface-removal", run: checkRouterInterface},
	{name: "no-vrf-side-effect", run: checkNoVRF},
	{name: "console-login", console: true, run: checkConsoleLogin},
	{name: "console-logout", console: true, run: checkConsoleLogout},
	{name: "stacking", never: "needs a stack and reloads, and changes stacking of a live device"},
	{name: "module-provisioning", never: "needs a stack unit to provision and a reload"},
	{name: "reload-boots-saved", never: "needs a reboot of the switch"},
	{name: "write-memory", never: "the suite never saves the configuration"},
	{name: "enable-wrong-password", never: "logs in with a wrong enable password on purpose; try it by hand"},
	{name: "lacp-partner", never: "needs a second device on the test ports"},
	{name: "paging", never: "the session turns paging off, and ends a paged display only where it finds one at a console"},
	{name: "syslog-change", never: "needs a syslog listener the switch can reach, which the suite does not have"},
	{name: "unsolicited-output", run: checkUnsolicited},
}

func knownID(name string) string { return checkID(kindKnown, name) }

// result is a verdict on a named check.
func (r *runner) verdict(name, at string) *verdict {
	return newVerdict(knownID(name), kindKnown, "", "", at)
}

// chain is the nodes from the root to the node at a grammar path.
func (r *runner) chain(path string) ([]*conf.Node, error) { return grammarChain(r.root, path) }

// grammarChain is the nodes from root to the node at a grammar path.
func grammarChain(root *conf.Node, path string) ([]*conf.Node, error) {
	n := root
	var out []*conf.Node
	for _, name := range strings.Split(strings.Trim(path, "/"), "/") {
		if n = n.Child(name); n == nil {
			return nil, fmt.Errorf("no node %s", path)
		}
		out = append(out, n)
	}
	return out, nil
}

// instanceAt builds an instance of the node at path, taking the values of
// fixed, by grammar path, before any other.
func (r *runner) instanceAt(path string, count int, fixed map[string][]string) (instance, error) {
	chain, err := r.chain(path)
	if err != nil {
		return instance{}, err
	}
	if reason := r.target.cannot(chain[len(chain)-1]); reason != "" {
		return instance{}, errors.New(reason)
	}
	r.b.fixed = map[*conf.Node][]string{}
	defer func() { r.b.fixed = nil }()
	for p, values := range fixed {
		c, err := r.chain(p)
		if err != nil {
			return instance{}, err
		}
		r.b.fixed[c[len(c)-1]] = values
	}
	inst, err := r.b.build(chain, count)
	if err != nil {
		return instance{}, err
	}
	if reason := r.refuse(inst); reason != "" {
		return instance{}, errors.New(reason)
	}
	return inst, nil
}

// probe configures the instance of the node at path and compares what the
// switch takes and prints with the model; the caller restores.
func (r *runner) probe(ctx context.Context, name, path string, count int, fixed map[string][]string) Result {
	inst, err := r.instanceAt(path, count, fixed)
	if err != nil {
		return notRun(knownID(name), kindKnown, "", "", err.Error())
	}
	return r.probeTree(ctx, name, inst.node, inst.without, inst.with)
}

// probeTree moves the switch to without, then to with, and judges the
// second move.
func (r *runner) probeTree(ctx context.Context, name string, n *conf.Node, without, with conf.Tree) Result {
	for _, t := range []conf.Tree{without, with} {
		if x := touched(r.root, r.excl, r.base.tree, t); x != nil {
			return notRun(knownID(name), kindKnown, "", "", fmt.Sprintf("it would change %s, which is excluded: %s", x.Path, x.Reason))
		}
	}
	setup := r.apply(ctx, r.base, without, knownID(name)+": its context")
	if f := setupFailed(r, setup); f != "" {
		return notRun(knownID(name), kindKnown, "", "", fmt.Sprintf("its context could not be made (%s): %s", setup.at, f))
	}
	m := r.apply(ctx, setup.after, with, knownID(name))
	accept := r.judgeAccept(r.verdict(name, m.at), m)
	res := r.judgeReadback(r.verdict(name, m.at), n, m, m)
	if res.Status == NotRun {
		return res
	}
	res.Changes = slices.DeleteFunc(res.Changes, func(c Change) bool { return c.What == changePromote })
	if accept.Status == Differs {
		res.Status = Differs
		res.Observed = accept.Observed + "\n" + res.Observed
	}
	return res
}

// oneSession is why a check that needs a second session is not run over
// the serial console.
const oneSession = "needs a second session, and the serial console is one"

// second opens another session to the switch, recorded like the first.
func (r *runner) second(ctx context.Context) (*session.Session, error) {
	if r.console() {
		return nil, errors.New(oneSession)
	}
	rw, err := r.dial(ctx)
	if err != nil {
		return nil, fmt.Errorf("dial: %w", err)
	}
	rec, err := r.dir.Record(rw)
	if err != nil {
		rw.Close()
		return nil, err
	}
	r.sessions++
	r.files = append(r.files, rec.Path())
	return session.New(ctx, rec, r.sopts)
}

// promptRE matches a prompt at the end of what the switch sent.
var promptRE = regexp.MustCompile(`(?:^|\n)((?:SSH@|telnet@)?[^#>()\n]+(?:>|#|\([^()\n]+\)#)) *$`)

func checkLogin(_ context.Context, r *runner, _ *unit) []Result {
	v := r.verdict("login", r.loginAt)
	var prompt string
	enable := ""
	got, typed := loginText(r.login, r.console())
	if typed < len(r.login) && strings.TrimSpace(r.login[typed].Data) == "enable" {
		// The answer runs to the next line typed other than the
		// password.
		var reply strings.Builder
		for _, f := range r.login[typed+1:] {
			if f.Dir == transcript.ToSwitch && strings.TrimSpace(f.Data) != transcript.Mask {
				break
			}
			if f.Dir == transcript.FromSwitch {
				reply.WriteString(f.Data)
			}
		}
		enable = strings.TrimSpace(strings.ReplaceAll(reply.String(), "\r", ""))
	}
	if m := promptRE.FindStringSubmatch(got); m != nil {
		prompt = m[1]
	}
	host, _ := r.base.tree["hostname"].(string)
	want := "SSH@" + host
	if r.console() {
		want = host
	}
	switch {
	case prompt == "":
		v.differ("no prompt before the first line typed")
	case host != "" && promptHost(prompt) != want:
		v.differ("the first prompt is %q; the session takes %q and a mode", prompt, want)
	}
	if enable != "" && !strings.Contains(enable, "#") {
		v.differ("enable answers %q", enable)
	}
	observed := fmt.Sprintf("first prompt %q", prompt)
	if enable != "" {
		observed += fmt.Sprintf("; enable answers %q", enable)
	}
	return []Result{v.done(fmt.Sprintf("a prompt %q with > or #; enable asks with a line ending in Password: or enables at once", want), observed)}
}

func checkSSH(_ context.Context, r *runner, u *unit) []Result {
	if r.console() {
		return u.notRun("the session runs over the serial console, not SSH")
	}
	v := r.verdict("ssh", r.loginAt)
	offered := "the defaults of golang.org/x/crypto/ssh"
	if a := r.set.Algorithms; a != "" {
		offered = a
	}
	return []Result{v.done("an SSH session with password or keyboard-interactive authentication", "logged in, offering "+offered)}
}

func checkExecError(ctx context.Context, r *runner, _ *unit) []Result {
	const cmd = "show conformance-no-such-command"
	v := r.verdict("exec-error", r.note("%s", knownID("exec-error")))
	out, err := r.exec(ctx, cmd)
	if !errors.Is(err, session.ErrRejected) {
		v.differ("%q gives no line starting with Error or Invalid input: %v", cmd, err)
	}
	return []Result{v.done("a line starting with Error or Invalid input", strings.TrimSpace(out))}
}

// rawTrial types lines as they are, where the switch holds from, and
// compares the outcome with the model's.
func (r *runner) rawTrial(ctx context.Context, name string, from observed, model conf.Tree, texts []string, what string) (Result, move) {
	typed := make([]session.Line, len(texts))
	for i, t := range texts {
		typed[i] = session.Line{Text: t}
	}
	return r.trial(ctx, r.verdict(name, ""), knownID(name), from, model, typed, what)
}

// freshVLAN is a VLAN id the starting configuration lacks.
func (r *runner) freshVLAN() (string, error) {
	return r.b.value(r.root.Child("vlan").Child("id"), newState(), false)
}

// checkAbsentRemoval removes a VLAN that is not there, which the ICX6430
// takes without a word.
func checkAbsentRemoval(ctx context.Context, r *runner, _ *unit) []Result {
	id, err := r.freshVLAN()
	if err != nil {
		return []Result{notRun(knownID("absent-removal"), kindKnown, "", "", err.Error())}
	}
	vlan := r.root.Child("vlan")
	line, _ := vlan.Line(conf.Tree{"id": id}, nil, true)
	res, _ := r.rawTrial(ctx, "absent-removal", r.base, r.base.tree, []string{line}, fmt.Sprintf("%q for a VLAN that is not there", line))
	return []Result{res}
}

func checkRejectedBlock(ctx context.Context, r *runner, _ *unit) []Result {
	const line = "vlan 5000 by port"
	res, m := r.rawTrial(ctx, "rejected-block", r.base, r.base.tree, []string{line}, fmt.Sprintf("%q, a VLAN id out of range", line))
	if len(m.results) > 0 && m.results[0].Mode != session.ModeConfig {
		res.Status = Differs
		res.Observed += fmt.Sprintf("\nthe prompt shows %s after the refused line, not %s", m.results[0].Mode, session.ModeConfig)
	}
	return []Result{res}
}

func checkBang(ctx context.Context, r *runner, _ *unit) []Result {
	res, _ := r.rawTrial(ctx, "bang-line", r.base, r.base.tree, []string{"!"}, `"!" typed in config mode`)
	return []Result{res}
}

// checkBangInBlock types "!" in the block of the first test port, which the
// model takes to change nothing, the mode included.
func checkBangInBlock(ctx context.Context, r *runner, _ *unit) []Result {
	const name = "bang-in-block"
	if len(r.set.TestPorts) == 0 {
		return []Result{notRun(knownID(name), kindKnown, "", "", "needs a test port (-test-ports)")}
	}
	enter, _ := r.root.Child("interface").Child("ethernet").Line(conf.Tree{"port": r.set.TestPorts[0]}, nil, false)
	res, m := r.rawTrial(ctx, name, r.base, r.base.tree, []string{enter, "!", exitLine}, `"!" typed in the block of a port`)
	if len(m.results) > 1 && m.results[1].Mode != m.results[0].Mode {
		res.Status = Differs
		res.Observed += fmt.Sprintf("\nafter \"!\" the prompt shows %s, not %s", m.results[1].Mode, m.results[0].Mode)
	}
	return []Result{res}
}

// checkExit types "exit" in privileged EXEC, in a second session; over the
// console in the only one, which is then closed.
func checkExit(ctx context.Context, r *runner, _ *unit) []Result {
	v := r.verdict("exit-privileged", r.note("%s", knownID("exit-privileged")))
	open, done := r.second, func(s *session.Session) { s.Close() }
	if r.console() {
		open, done = r.session, func(*session.Session) { r.drop() }
	}
	s, err := open(ctx)
	if err != nil {
		v.differ("a session: %v", err)
		return []Result{v.done("", "")}
	}
	defer done(s)
	_, err = s.Exec(ctx, "exit")
	if s.Mode() != session.ModeUser {
		v.differ("after exit the prompt shows %s: %v", s.Mode(), err)
	}
	return []Result{v.done(`"exit" in privileged EXEC leads to user EXEC`, fmt.Sprintf("the prompt shows %s", s.Mode()))}
}

func checkHostnamePrompt(ctx context.Context, r *runner, _ *unit) []Result {
	const name = "conftest-a-long-host-name-31chr"
	res := r.probe(ctx, "hostname-prompt", "/hostname", 1, map[string][]string{"/hostname": {name}})
	return []Result{res}
}

func checkLongLine(ctx context.Context, r *runner, _ *unit) []Result {
	text := "conformance " + strings.Repeat("long-line ", 20)
	res := r.probe(ctx, "long-line-echo", "/snmp-server/location", 1, map[string][]string{"/snmp-server/location": {strings.TrimSpace(text)}})
	return []Result{res}
}

func checkIPv6Abbreviation(ctx context.Context, r *runner, _ *unit) []Result {
	// Two equal runs of zeros: RFC 5952 shortens the first.
	res := r.probe(ctx, "ipv6-abbreviation", "/interface/ve/ipv6/address", 1,
		map[string][]string{"/interface/ve/ipv6/address": {"2001:db8::1:0:0:1/64"}})
	return []Result{res}
}

func checkPortList(ctx context.Context, r *runner, _ *unit) []Result {
	if len(r.set.TestPorts) < 3 {
		return []Result{notRun(knownID("port-list-form"), kindKnown, "", "", "needs three test ports (-test-ports), two of them next to each other")}
	}
	res := r.probe(ctx, "port-list-form", "/vlan/tagged", 3, nil)
	return []Result{res}
}

func checkSecretMask(ctx context.Context, r *runner, _ *unit) []Result {
	user := r.probe(ctx, "secret-mask-username", "/username", 1, nil)
	if err := r.restore(ctx, knownID("secret-mask-username")); err != nil {
		return []Result{user, notRun(knownID("secret-mask-key"), kindKnown, "", "", err.Error())}
	}
	key := r.probe(ctx, "secret-mask-key", "/radius-server/key", 1, nil)
	return []Result{user, key}
}

// checkBannerLines types a banner of several lines, a blank one among
// them, which the switch asks for after "banner motd <delimiter>" (admin
// guide p82), and reads it back.
func checkBannerLines(ctx context.Context, r *runner, _ *unit) []Result {
	const text = "conformance banner\n\n  of three lines"
	res := r.probe(ctx, "banner-lines", "/banner/motd", 1, map[string][]string{"/banner/motd": {text}})
	return []Result{res}
}

// defaults are values the manual does not show printed at their default
// (KNOWN_ISSUES.md, Grammar from the manuals).
var defaults = []struct {
	name, path string
	fixed      map[string][]string
}{
	{"ospf-cost", "/interface/ve/ip/ospf/cost", map[string][]string{"/interface/ve/ip/ospf/cost": {"1"}}},
	{"ospf-hello-interval", "/interface/ve/ip/ospf/hello-interval", map[string][]string{"/interface/ve/ip/ospf/hello-interval": {"10"}}},
	{"ospf-dead-interval", "/interface/ve/ip/ospf/dead-interval", map[string][]string{"/interface/ve/ip/ospf/dead-interval": {"40"}}},
	{"ospf-priority", "/interface/ve/ip/ospf/priority", map[string][]string{"/interface/ve/ip/ospf/priority": {"1"}}},
	{"tunnel-mtu", "/interface/tunnel/ip/mtu", map[string][]string{"/interface/tunnel/ip/mtu": {"1476"}}},
	{"keepalive", "/interface/tunnel/keepalive", map[string][]string{"/interface/tunnel/keepalive/interval": {"10"}, "/interface/tunnel/keepalive/retries": {"3"}}},
}

func defaultIDs() []string {
	var out []string
	for _, d := range defaults {
		out = append(out, "default-"+d.name)
	}
	return out
}

func checkDefaults(ctx context.Context, r *runner, _ *unit) []Result {
	var out []Result
	for i, d := range defaults {
		if i > 0 {
			if err := r.restore(ctx, knownID("default-"+defaults[i-1].name)); err != nil {
				for _, rest := range defaults[i:] {
					out = append(out, notRun(knownID("default-"+rest.name), kindKnown, "", "", err.Error()))
				}
				return out
			}
		}
		res := r.probe(ctx, "default-"+d.name, d.path, 1, d.fixed)
		out = append(out, res)
	}
	return out
}

// checkUnsolicited looks through the transcripts of the run for output
// that came while no command was waiting for an answer: after a prompt and
// before the next line typed.
func checkUnsolicited(_ context.Context, r *runner, _ *unit) []Result {
	v := r.verdict("unsolicited-output", "")
	var found []string
	for _, file := range r.files {
		events, err := transcript.Read(file)
		if err != nil {
			v.differ("%v", err)
			continue
		}
		idle := false
		for _, e := range events {
			switch {
			case e.Dir == transcript.ToSwitch:
				idle = false
			case idle && strings.TrimSpace(e.Data) != "":
				found = append(found, fmt.Sprintf("%s:%d %q", filepath.Base(file), e.Line, e.Data))
			case !strings.HasSuffix(e.Data, "\n") && promptRE.MatchString(strings.ReplaceAll(e.Data, "\r", "")):
				idle = true
			}
		}
	}
	for _, f := range found {
		v.differ("output while idle: %s", f)
	}
	return []Result{v.done("nothing between a prompt and the next line typed", fmt.Sprintf("%d transcripts read", len(r.files)))}
}
