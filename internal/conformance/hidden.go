package conformance

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/cli/session"
)

// The switch holds a block of a node it prints only with content (a named
// IPv4 access list, the global authentication, a port's port security)
// without printing it while it is empty, as after a rule it refused: a
// starting configuration printed byte for byte again proves no such block
// gone. The way back types the removal of each such block the lines of a
// check entered or made, whatever the switch prints, and the residue check
// at the end of the run reads the access lists with a show command.

// showACLs lists the IPv4 access lists, numbered and named, rules or none
// (command reference p1133).
const showACLs = "show access-list all"

// aclHeadRE finds the line that starts a list in its output: "Extended IP
// access list 100 (...)" (p1134), taken to read so for a named list, a
// colon after the name too. The ICX6430 printed nothing where it held no
// list; what it prints for a named one is not known.
var aclHeadRE = regexp.MustCompile(`^(?:Standard|Extended) IP access list (\S+?):?(?:\s|$)`)

// aclNames are the lists the output of showACLs names; unread are its
// lines where it names none, which the residue check cannot read.
func aclNames(out string) (names, unread []string) {
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		m := aclHeadRE.FindStringSubmatch(line)
		switch {
		case m != nil && !slices.Contains(names, m[1]):
			names = append(names, m[1])
		case m == nil && line != "":
			unread = append(unread, line)
		}
	}
	if len(names) > 0 {
		unread = nil
	}
	return names, unread
}

// typedTexts are the lines of batches as typed, continuations included.
func typedTexts(batches [][]session.Line) [][]string {
	out := make([][]string, len(batches))
	for i, batch := range batches {
		for _, l := range batch {
			out[i] = append(out[i], l.Text)
			out[i] = append(out[i], l.Continuation...)
		}
	}
	return out
}

// clearOpened types the removal of each block that lines entered or made
// and the starting configuration lacks, of a node the switch prints only
// with content, as a batch of its own; a removal the switch refuses, as of
// a block it does not hold, is no error. It skips a block an exclusion
// covers, and records the blocks for the residue check.
func (r *runner) clearOpened(ctx context.Context, label string, typed [][]session.Line) error {
	opened := conf.Opened(r.root, r.base.tree, typedTexts(typed))
	if len(opened) == 0 {
		return nil
	}
	r.note("clear what %s opened", label)
	for _, u := range opened {
		if slices.ContainsFunc(r.excl, func(x exclusion) bool { return x.covers(u.Path) }) {
			continue
		}
		if !slices.ContainsFunc(r.opened, func(o conf.Unseen) bool { return o.String() == u.String() }) {
			r.opened = append(r.opened, u)
		}
		lines := make([]session.Line, len(u.Lines))
		for i, l := range u.Lines {
			lines[i] = session.Line{Text: l}
		}
		if _, err := r.configure(ctx, lines); !usable(err) {
			return fmt.Errorf("%w: removing %s after %s: %v", errStop, u, label, err)
		}
	}
	cur, err := r.read(ctx)
	switch {
	case err != nil:
		return fmt.Errorf("%w: %v", errStop, err)
	case !r.restored(cur):
		return fmt.Errorf("%w: removing the blocks %s opened changed what the switch prints: %s", errStop, label,
			strings.Join(r.residue(cur), "; "))
	}
	return nil
}

// residueCheck reads the access lists the switch holds, printed or not, and
// compares them with those the starting configuration prints; it lists the
// other blocks the run opened, which the way back removed after each check
// by their lines.
func (r *runner) residueCheck(ctx context.Context) Result {
	v := newVerdict(checkID(kindRead, "residue"), kindRead, "", "", r.note("%s", showACLs))
	out, err := r.exec(ctx, showACLs)
	if err != nil || errorOutput(out) {
		return v.notRun(fmt.Sprintf("%q: %v %s", showACLs, err, strings.TrimSpace(out)))
	}
	held, unread := aclNames(out)
	if len(unread) > 0 {
		v.differ("%q prints lines that name no access list the check reads: %q", showACLs, unread)
	}
	start := r.printedACLs()
	var acls, others []string
	for _, u := range r.opened {
		if last := u.Path[len(u.Path)-1]; last.Name == "access-list" && last.Keys["name"] != "" {
			acls = append(acls, last.Keys["name"])
			continue
		}
		others = append(others, u.String())
	}
	for _, name := range held {
		switch {
		case slices.Contains(start, name):
		case slices.Contains(acls, name):
			v.differ("the switch holds the access list %s, which the run opened, and does not print it", name)
		default:
			v.differ("the switch holds the access list %s, which its configuration does not print", name)
		}
	}
	expected := fmt.Sprintf("the access lists the starting configuration prints (%s); the run opened the access lists %s "+
		"and removed them and %s by their lines", orNone(start), orNone(acls), orNone(others))
	return v.done(expected, "the switch holds the access lists "+orNone(held))
}

func orNone(s []string) string {
	if len(s) == 0 {
		return "(none)"
	}
	return strings.Join(s, ", ")
}

// printedACLs are the IPv4 access lists the starting configuration prints,
// numbered and named.
func (r *runner) printedACLs() []string {
	var out []string
	for _, a := range entries(r.base.tree, "access-list") {
		id, _ := a["id"].(string)
		out = append(out, id)
	}
	for _, a := range entries(tree(r.base.tree, "ip"), "access-list") {
		name, _ := a["name"].(string)
		out = append(out, name)
	}
	return out
}
