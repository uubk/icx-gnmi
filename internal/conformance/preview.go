package conformance

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

// The preview plays the units of a run on a fake switch that holds the
// starting configuration, before the run, and tells from the lines typed
// what of the starting configuration each unit changes. The fake switch
// follows the model: what a switch does beyond it, such as an untagged port
// leaving the VLAN it was in, is not seen.

// touches is what a unit changes on the fake switch, the way back included.
type touches struct {
	// Existing are the objects of the starting configuration it changes,
	// the test ports aside: a list entry, a block with a line of its own,
	// or a value.
	Existing []string `json:"existing,omitempty"`
	// Ports are the test ports whose lines it changes.
	Ports []string `json:"test_ports,omitempty"`
	// New are the objects it makes that the starting configuration lacks.
	New []string `json:"new,omitempty"`
}

// previewUnits previews the units of the run, keeps what each changes in
// the report, says it, and returns the units in the order they run: those
// that change the starting configuration after the others, so that a stop
// at one of them loses none of the others. A unit whose way back the plan
// does not take on the fake switch is not run; with -new-only, nor is one
// that changes the starting configuration.
func (r *runner) previewUnits(ctx context.Context, units []*unit, rep *Report, out io.Writer) ([]*unit, error) {
	found, refused, err := r.preview(ctx, r.set)
	if err != nil {
		return nil, err
	}
	rep.Touches = found
	for _, u := range units {
		if why := refused[u.id]; why != "" && u.reason == "" {
			u.reason = why
		}
		if t := found[u.id]; r.set.Select.NewOnly && u.reason == "" && len(t.Existing) > 0 {
			u.reason = fmt.Sprintf("on a fake switch it changes %s of the starting configuration (-new-only)", strings.Join(t.Existing, ", "))
		}
	}
	rank := func(u *unit) int {
		switch {
		case r.risky(u) != "":
			return 3
		case u.id == knownID("unsolicited-output"):
			return 2
		case u.reason == "" && len(found[u.id].Existing) > 0:
			return 1
		}
		return 0
	}
	units = slices.Clone(units)
	slices.SortStableFunc(units, func(a, b *unit) int { return rank(a) - rank(b) })
	previewText(out, units, found, r.set.TestPorts)
	return units, nil
}

// preview plays the units the settings select on a fake switch that holds
// the starting configuration, and returns what each changes, by unit ID,
// and why a unit is not to run: the plan from what the fake switch prints
// after it did not take it back, or the unit changed an excluded object
// there. Such a unit is left out of the next play.
func (r *runner) preview(ctx context.Context, set settings) (map[string]touches, map[string]string, error) {
	refused := map[string]string{}
	for {
		found, err := r.previewOnce(ctx, set, refused)
		var stop unitStop
		if errors.As(err, &stop) && refused[stop.unit] == "" {
			refused[stop.unit] = fmt.Sprintf("on a fake switch that holds the starting configuration, its way back fails: %v", stop.err)
			continue
		}
		if err != nil {
			return nil, nil, fmt.Errorf("on a fake switch that holds the starting configuration: %w", err)
		}
		return found, refused, nil
	}
}

// simDial is how a run reaches a fake switch: over its console where the
// run it stands in for does, else as over SSH.
func simDial(sw *sim.Switch, console bool) (func(context.Context) (io.ReadWriteCloser, error), session.Options) {
	if console {
		return func(context.Context) (io.ReadWriteCloser, error) { return sw.Console().Attach(), nil }, session.Options{Dialect: fastiron.Dialect(), Console: &session.Console{}}
	}
	return func(context.Context) (io.ReadWriteCloser, error) { return sw.Conn(sim.PrefixSSH), nil }, session.Options{Dialect: fastiron.Dialect()}
}

// previewOnce plays the units but those of skip once.
func (r *runner) previewOnce(ctx context.Context, set settings, skip map[string]string) (map[string]touches, error) {
	host, _ := r.base.tree["hostname"].(string)
	sw := &sim.Switch{
		Hostname: host, RunningConfig: r.base.text, Grammar: r.root, Image: r.target.image(), Notes: true,
		Version: r.version, Ports: r.target.Ports,
	}
	dir, err := os.MkdirTemp("", tool+"-preview-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	type mark struct {
		id    string
		lines int
	}
	var marks []mark
	set.Select.NewOnly = false
	// The guard types no configuration.
	set.Guard = 0
	o := options{lab: true, out: dir, set: set, scratch: true, root: r.root, planOnly: true, skip: skip,
		unitDone: func(id string) { marks = append(marks, mark{id, len(sw.Lines())}) }}
	dial, sopts := simDial(sw, set.Serial != "")
	if set.Serial != "" {
		defer sw.Console().Close()
	}
	// The fake switch tells when it waits for input, which is all the
	// session needs to know of time.
	if _, err := run(ctx, o, dial, sopts, io.Discard); err != nil {
		return nil, err
	}
	base := conf.Normalize(r.root, r.base.tree)
	start, _ := conf.Parse(r.root, r.base.text)
	lines := sw.Lines()
	sets := map[string]*[touchKinds]map[string]bool{}
	unit := 0
	replayLines(r.root, start, lines, func(i int, now conf.Tree) {
		for unit < len(marks) && i >= marks[unit].lines {
			unit++
		}
		if unit == len(marks) {
			return
		}
		id := marks[unit].id
		if sets[id] == nil {
			sets[id] = &[touchKinds]map[string]bool{{}, {}, {}}
		}
		for _, c := range conf.Diff(r.root, base, conf.Normalize(r.root, now)) {
			kind, what := r.touch(base, c)
			for _, w := range what {
				sets[id][kind][w] = true
			}
		}
	})
	out := map[string]touches{}
	for id, s := range sets {
		out[id] = touches{
			Existing: slices.Sorted(maps.Keys(s[touchExisting])),
			Ports:    slices.Sorted(maps.Keys(s[touchPort])),
			New:      slices.Sorted(maps.Keys(s[touchNew])),
		}
	}
	return out, nil
}

// What a change touches.
const (
	touchExisting = iota
	touchPort
	touchNew
	touchKinds
)

// touch says what change c of base touches, and names it: the test ports
// whose VLAN membership alone it changes, or what classify says.
func (r *runner) touch(base conf.Tree, c conf.Change) (int, []string) {
	if ports := r.memberships(base, c); ports != nil {
		return touchPort, ports
	}
	kind, what := r.classify(base, c.Path)
	return kind, []string{what}
}

// classify says what a change at path touches: an object of base other
// than a test port, a test port, or an object base lacks, and names it.
func (r *runner) classify(base conf.Tree, path []conf.PathElem) (int, string) {
	existing, made := objectAt(r.root, base, path)
	at := existing
	if at == nil {
		at = made
	}
	if len(at) >= 2 && at[0].Name == "interface" && at[1].Name == "ethernet" && slices.Contains(r.set.TestPorts, at[1].Keys["port"]) {
		return touchPort, at[1].Keys["port"]
	}
	if existing != nil {
		return touchExisting, conf.FormatPath(existing)
	}
	return touchNew, conf.FormatPath(made)
}

// memberships are the test ports a change of the ports of a VLAN of base
// adds or takes away where they are all it changes: a test port's
// membership counts as part of the test port, not as a change of the VLAN,
// which keeps its other ports. Nil for another change.
func (r *runner) memberships(base conf.Tree, c conf.Change) []string {
	if len(c.Path) != 2 || c.Path[0].Name != "vlan" || (c.Path[1].Name != "tagged" && c.Path[1].Name != "untagged") ||
		slices.ContainsFunc(r.excl, func(x exclusion) bool { return x.covers(c.Path) }) {
		return nil
	}
	i := slices.IndexFunc(entries(base, "vlan"), func(v conf.Tree) bool { return hasKeys(v, c.Path[0].Keys) })
	if i < 0 {
		return nil
	}
	old, _ := entries(base, "vlan")[i][c.Path[1].Name].([]string)
	now, _ := c.Value.([]string)
	var moved []string
	for _, p := range old {
		if !slices.Contains(now, p) {
			moved = append(moved, p)
		}
	}
	for _, p := range now {
		if !slices.Contains(old, p) {
			moved = append(moved, p)
		}
	}
	if len(moved) == 0 || slices.ContainsFunc(moved, func(p string) bool { return !slices.Contains(r.set.TestPorts, p) }) {
		return nil
	}
	return moved
}

// objectAt finds what of base a change at path touches: the deepest list
// entry or block with a line of its own on the path that base holds, or
// the value at path where base holds one (existing); and the first element
// of the path base lacks (made), nil where base holds the whole path. A
// list keyed by a masked secret that base holds entries of is touched as a
// whole.
func objectAt(root *conf.Node, base conf.Tree, path []conf.PathElem) (existing, made []conf.PathElem) {
	n, t := root, base
	for i, e := range path {
		c := n.Child(e.Name)
		if c == nil {
			return existing, path[:i+1]
		}
		switch c.Kind {
		case conf.KList:
			list := entries(t, e.Name)
			if maskedKey(c) && len(list) > 0 {
				// The entries print alike: a change of any is one of
				// those the starting configuration holds.
				return append(slices.Clone(path[:i]), conf.PathElem{Name: e.Name}), nil
			}
			j := slices.IndexFunc(list, func(x conf.Tree) bool { return hasKeys(x, e.Keys) })
			if e.Keys == nil || j < 0 {
				return existing, path[:i+1]
			}
			t, existing = list[j], path[:i+1]
		case conf.KContainer:
			sub, ok := t[e.Name].(conf.Tree)
			if !ok {
				return existing, path[:i+1]
			}
			t = sub
			if c.Cmd != "" {
				existing = path[:i+1]
			}
		default:
			if _, ok := t[e.Name]; ok {
				return path[:i+1], nil
			}
			return existing, path[:i+1]
		}
		n = c
	}
	return existing, nil
}

// replayLines applies lines, typed in config mode from start on, to the
// model and calls each with the index of each line and the configuration
// after it.
func replayLines(root *conf.Node, start conf.Tree, lines []sim.Line, each func(i int, now conf.Tree)) {
	cfg := conf.NewConfig(root, start)
	k := cfg.Cursor()
	for i, l := range lines {
		switch {
		case k.InText():
		case l.Text == "end" || l.Mode == "config" && l.Text == exitLine:
			k.Reset()
			continue
		case l.Mode == "config" && k.Depth() > 0:
			k.Reset()
		}
		_, _ = k.Line(l.Text)
		each(i, cfg.Tree())
	}
}

// previewText says what the units that run change, by the preview.
func previewText(out io.Writer, units []*unit, found map[string]touches, ports []string) {
	existing := map[string][]string{}
	made := map[string]int{}
	var none, onPorts, newOnly int
	for _, u := range units {
		if u.reason != "" {
			continue
		}
		t := found[u.id]
		for _, x := range t.Existing {
			existing[x] = append(existing[x], u.id)
		}
		for _, x := range t.New {
			made[keyless(x)]++
		}
		switch {
		case len(t.Existing) > 0:
		case len(t.New) > 0:
			newOnly++
		case len(t.Ports) > 0:
			onPorts++
		default:
			none++
		}
	}
	fmt.Fprintf(out, "%s: played first on a fake switch that holds the starting configuration, the units that run change:\n", tool)
	fmt.Fprintf(out, "  nothing: %d units\n", none)
	fmt.Fprintf(out, "  the test ports %s and nothing else: %d units\n", strings.Join(ports, ", "), onPorts)
	var kinds []string
	for _, k := range slices.Sorted(maps.Keys(made)) {
		kinds = append(kinds, fmt.Sprintf("%s (%d)", k, made[k]))
	}
	fmt.Fprintf(out, "  new objects, and maybe the test ports: %d units; units per object: %s\n", newOnly, strings.Join(kinds, ", "))
	fmt.Fprintf(out, "  objects of the starting configuration other than the test ports: %d objects\n", len(existing))
	for _, x := range slices.Sorted(maps.Keys(existing)) {
		fmt.Fprintf(out, "    %s: %s\n", x, strings.Join(existing[x], ", "))
	}
}

// keyless is a path with its keys left out.
func keyless(path string) string {
	var b strings.Builder
	depth := 0
	for _, c := range path {
		switch {
		case c == '[':
			depth++
		case c == ']':
			depth--
		case depth == 0:
			b.WriteRune(c)
		}
	}
	return b.String()
}
