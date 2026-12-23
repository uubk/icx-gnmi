package conformance

import (
	"fmt"
	"net/netip"
	"slices"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/cli/plan"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/internal/sample"
)

// builder makes the instances of the nodes that the node checks configure:
// the starting configuration with the node added, and without it. Values
// come from the lab fragment first, then from the starting configuration;
// a value the starting configuration holds at the same node is taken only
// where nothing else fits and no entry of the starting configuration
// changes by it. Ports come from the test ports only.
type builder struct {
	root  *conf.Node
	base  conf.Tree
	pool  *sample.Pool
	used  *sample.Pool
	ports []string
	// avoid are the addresses of the session, which no prefix may hold.
	avoid []netip.Addr
	// taken are the subnets of the interfaces, which no new interface
	// address may overlap.
	taken []netip.Prefix
	vlans []string
	// fixed are values to take before the others, by node.
	fixed map[*conf.Node][]string
	// image is the kind of image the switch runs; a value names no
	// interface of a kind it lacks.
	image conf.Image
}

func newBuilder(root *conf.Node, base conf.Tree, ports []string, avoid []netip.Addr, image conf.Image) (*builder, error) {
	lab, unparsed := conf.Parse(root, labFragment)
	if len(unparsed) > 0 {
		return nil, fmt.Errorf("lab fragment: line %d has no command: %q", unparsed[0].Line, unparsed[0].Text)
	}
	b := &builder{root: root, base: conf.Normalize(root, base), pool: sample.NewPool(), used: sample.NewPool(), ports: ports, avoid: avoid, image: image}
	b.pool.Harvest(root, lab)
	b.pool.Harvest(root, b.base)
	b.used.Harvest(root, b.base)
	for _, kind := range root.Child("interface").Children {
		for _, e := range entries(tree(b.base, "interface"), kind.Name) {
			b.taken = append(b.taken, addresses(e)...)
		}
	}
	for _, v := range entries(b.base, "vlan") {
		id, _ := v["id"].(string)
		b.vlans = append(b.vlans, id)
	}
	return b, nil
}

// instance is a node of the grammar configured on top of the starting
// configuration.
type instance struct {
	node *conf.Node
	// without and with are the configuration without and with the node.
	without, with conf.Tree
	// present tells that the starting configuration holds the node: with
	// is the starting configuration.
	present bool
	// holder is the path of the tree that holds the node.
	holder []conf.PathElem
	// values are the values of the node the instance adds: list entries,
	// or values of a leaf-list, or the one value of a leaf.
	values []any
	// line is the node whose line states the value of a leaf without a
	// line of its own, nil for another node.
	line *conf.Node
}

// state is what an instance has taken so far.
type state struct {
	ports    []string
	chosen   map[*conf.Node][]string
	prefixes []netip.Prefix
	vlans    []string
}

func newState() *state { return &state{chosen: map[*conf.Node][]string{}} }

func (st *state) clone() *state {
	out := &state{ports: slices.Clone(st.ports), prefixes: slices.Clone(st.prefixes), vlans: slices.Clone(st.vlans), chosen: map[*conf.Node][]string{}}
	for n, vs := range st.chosen {
		out.chosen[n] = slices.Clone(vs)
	}
	return out
}

// errNoValue reports a node for which no value fits.
type errNoValue struct{ node, why string }

func (e errNoValue) Error() string { return fmt.Sprintf("no value fits %s: %s", e.node, e.why) }

// complete gives block t of node c the values its line needs.
func (b *builder) complete(c *conf.Node, t conf.Tree, st *state) error {
	if c.Cmd == "" {
		return nil
	}
	done := func() bool { _, ok := c.Line(t, nil, false); return ok }
	if err := b.fill(c, t, done, st); err != nil {
		return err
	}
	if !done() {
		return errNoValue{c.Name, "its line lacks a value"}
	}
	return nil
}

// fill gives the leaves of the line of c that t lacks values, in the order
// of the line, until done.
func (b *builder) fill(c *conf.Node, t conf.Tree, done func() bool, st *state) error {
	for _, l := range c.Children {
		if done() {
			return nil
		}
		if _, has := t[l.Name]; has || l.Cmd != "" || slices.Contains(c.Keys, l.Name) {
			continue
		}
		switch l.Kind {
		case conf.KLeaf:
			v, err := b.value(l, st, true)
			if len(l.Type.Values()) > 0 {
				// One of a few words, such as the type of an access list,
				// that the other values of the block may depend on: the
				// lab's, fresh or not.
				v, err = b.labValue(l, st)
			}
			if err != nil {
				return err
			}
			t[l.Name] = v
		case conf.KLeafList:
			v, err := b.value(l, st, true)
			if err != nil {
				return err
			}
			t[l.Name] = []string{v}
		}
	}
	return nil
}

// states reports whether the line of c for t states the value of its leaf
// name: the line without it is another.
func states(c *conf.Node, t conf.Tree, name string) bool {
	with, ok := c.Line(t, nil, false)
	without := conf.Clone(t)
	delete(without, name)
	other, _ := c.Line(without, nil, false)
	return ok && with != other
}

// entry makes a new entry of list c in holder, under keys no entry has; a
// list whose entries are always there may give an existing one. An entry of
// a list without a line of its own gets the value of its first line.
func (b *builder) entry(c *conf.Node, holder conf.Tree, st *state) (conf.Tree, error) {
	existing := entries(holder, c.Name)
	always := c.Fixed(conf.Tree{})
	var try func(i int, e conf.Tree) (conf.Tree, bool, error)
	try = func(i int, e conf.Tree) (conf.Tree, bool, error) {
		if i == len(c.Keys) {
			found := c.Entry(existing, e)
			return e, (found == nil || always) && (always || !c.Fixed(e)), nil
		}
		key := c.Child(c.Keys[i])
		if key.Type == fastiron.Port {
			p, err := b.port(st)
			if err != nil {
				return nil, false, err
			}
			e[key.Name] = p
			return try(i+1, e)
		}
		// The value a line that leaves the key out stands for first, then
		// fresh values; any value will do where the entry as a whole is
		// new.
		values := b.candidates(key)
		slices.SortStableFunc(values, func(x, y string) int {
			return boolRank(!b.fresh(key, x, st)) - boolRank(!b.fresh(key, y, st))
		})
		if key.Implied != "" {
			values = append([]string{key.Implied}, slices.DeleteFunc(values, func(v string) bool { return v == key.Implied })...)
		}
		for _, v := range values {
			if !b.usable(key, v, st) || (slices.Contains(st.chosen[key], v) && v != key.Implied) {
				continue
			}
			next := conf.Clone(e)
			next[key.Name] = v
			if got, ok, err := try(i+1, next); err != nil || ok {
				if ok {
					b.take(key, v, st)
				}
				return got, ok, err
			}
		}
		return nil, false, nil
	}
	e, ok, err := try(0, conf.Tree{})
	switch {
	case err != nil:
		return nil, err
	case !ok:
		return nil, errNoValue{c.Name, "no fresh key"}
	}
	if found := c.Entry(existing, e); found != nil {
		return found, nil
	}
	if err := b.complete(c, e, st); err != nil {
		return nil, err
	}
	if c.Cmd == "" || c.Content {
		if err := b.content(c, e, st); err != nil {
			return nil, err
		}
	}
	holder[c.Name] = append(existing, e)
	return e, nil
}

// content gives block t of node c the value of its first line: the content
// of an entry of a list without a line of its own, or of a block the switch
// prints only with content; of an entry whose line holds all it has, its
// first option.
func (b *builder) content(c *conf.Node, t conf.Tree, st *state) error {
	inLine := c.Cmd != "" && !c.Block()
	for _, l := range c.Children {
		if (l.Cmd == "") != inLine || slices.Contains(c.Keys, l.Name) {
			continue
		}
		return b.set(l, t, st)
	}
	return nil
}

func boolRank(b bool) int {
	if b {
		return 1
	}
	return 0
}

// set gives leaf c in t a value.
func (b *builder) set(c *conf.Node, t conf.Tree, st *state) error {
	switch c.Kind {
	case conf.KFlag:
		t[c.Name] = true
	case conf.KBool:
		t[c.Name] = !c.Default
	case conf.KLeafList:
		v, err := b.value(c, st, false)
		if err != nil {
			return err
		}
		old, _ := t[c.Name].([]string)
		t[c.Name] = append(slices.Clone(old), v)
	default:
		v, err := b.value(c, st, false)
		if err != nil {
			return err
		}
		t[c.Name] = v
	}
	return nil
}

// build makes an instance of the last node of chain with count values of
// it, in the order the switch would sort last: a list's entries and a
// leaf-list's values descending.
func (b *builder) build(chain []*conf.Node, count int) (instance, error) {
	st := newState()
	with := conf.Clone(b.base)
	holder := with
	var path []conf.PathElem
	// made are the entries of the path by their place in it, whose keys a
	// prerequisite may change (the version of an SNMPv3 group).
	made := map[int]conf.Tree{}
	for _, c := range chain[:len(chain)-1] {
		switch {
		case c.Kind == conf.KList:
			e, err := b.entry(c, holder, st)
			if err != nil {
				return instance{}, err
			}
			holder = e
			made[len(path)] = e
			path = append(path, conf.PathElem{Name: c.Name, Keys: keysOf(c, e)})
		default:
			t, ok := holder[c.Name].(conf.Tree)
			if !ok {
				t = conf.Tree{}
				if err := b.complete(c, t, st); err != nil {
					return instance{}, err
				}
				holder[c.Name] = t
			}
			holder = t
			path = append(path, conf.PathElem{Name: c.Name})
		}
	}
	parent := chain[len(chain)-1]
	if len(chain) > 1 {
		parent = chain[len(chain)-2]
	}
	n := chain[len(chain)-1]
	inst := instance{node: n, holder: path}
	if n.Cmd == "" && parent != n {
		inst.line = parent
	}
	// The starting configuration may hold the node itself, in a block it
	// holds: then the instance takes it away and adds it again.
	inBase, _ := lookupHolder(b.base, path)
	if old, has := inBase[n.Name]; has && count == 1 && (n.Kind == conf.KLeaf || n.Kind == conf.KFlag || n.Kind == conf.KBool || n.Kind == conf.KContainer) {
		inst.present, inst.values = true, []any{old}
		inst.with = conf.Clone(b.base)
		inst.without = conf.Clone(b.base)
		delete(holderAt(inst.without, path), n.Name)
		return inst, nil
	}
	for range count {
		var v any
		switch n.Kind {
		case conf.KList:
			e, err := b.entry(n, holder, st)
			if err != nil {
				return instance{}, err
			}
			v = e
		case conf.KContainer:
			t := conf.Tree{}
			if err := b.complete(n, t, st); err != nil {
				return instance{}, err
			}
			if n.Content {
				if err := b.content(n, t, st); err != nil {
					return instance{}, err
				}
			}
			holder[n.Name], v = t, t
		case conf.KLeafList:
			if err := b.set(n, holder, st); err != nil {
				return instance{}, err
			}
			all := holder[n.Name].([]string)
			v = all[len(all)-1]
		default:
			if err := b.set(n, holder, st); err != nil {
				return instance{}, err
			}
			v = holder[n.Name]
			// A value of an option may need the ones before it in the
			// line (radius-server host ... auth-port ... acct-port ...).
			if n.Cmd == "" && parent != n {
				if err := b.complete(parent, holder, st); err != nil {
					return instance{}, err
				}
				if err := b.fill(parent, holder, func() bool { return states(parent, holder, n.Name) }, st); err != nil {
					return instance{}, err
				}
			}
		}
		inst.values = append(inst.values, v)
	}
	if count > 1 {
		descend(n, holder, inst.values)
	}
	if err := b.prerequisites(with, st); err != nil {
		return instance{}, err
	}
	for i, e := range made {
		path[i].Keys = keysOf(chain[i], e)
	}
	inst.holder = path
	inst.with = with
	inst.without = conf.Clone(with)
	inst.remove(inst.without)
	if b.refusesBareHolder(inst) {
		// An entry whose line states its keys alone, which the model
		// refuses (an SNMPv3 host without its user), goes as a whole.
		inst.without = withoutHolderOf(with, inst)
	}
	return inst, nil
}

// refusesBareHolder reports whether the entry that holds the instance's
// value in its line holds nothing but its keys without it, and the model
// refuses it so.
func (b *builder) refusesBareHolder(inst instance) bool {
	if inst.line == nil || inst.line.Kind != conf.KList {
		return false
	}
	h, ok := lookupHolder(inst.without, inst.holder)
	if !ok {
		return false
	}
	for name := range h {
		if !slices.Contains(inst.line.Keys, name) {
			return false
		}
	}
	if _, err := plan.New(b.root, b.base, inst.with); err != nil {
		return false
	}
	_, err := plan.New(b.root, b.base, inst.without)
	return err != nil
}

// remove takes the values of the instance out of t.
func (inst instance) remove(t conf.Tree) {
	h := holderAt(t, inst.holder)
	n := inst.node
	switch n.Kind {
	case conf.KList:
		h[n.Name] = slices.DeleteFunc(entries(h, n.Name), func(e conf.Tree) bool {
			return slices.ContainsFunc(inst.values, func(v any) bool { return n.Entry([]conf.Tree{v.(conf.Tree)}, e) != nil })
		})
	case conf.KLeafList:
		vs, _ := h[n.Name].([]string)
		h[n.Name] = slices.DeleteFunc(slices.Clone(vs), func(s string) bool { return slices.Contains(inst.values, any(s)) })
	default:
		delete(h, n.Name)
		// The values of the line that it then no longer states go too.
		if inst.line == nil {
			return
		}
		for _, c := range inst.line.Children {
			if _, has := h[c.Name]; has && c.Cmd == "" && !slices.Contains(inst.line.Keys, c.Name) && !states(inst.line, h, c.Name) {
				delete(h, c.Name)
			}
		}
	}
}
