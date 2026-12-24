package plan_test

import (
	"math/rand/v2"
	"slices"
	"strings"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/icx-gnmi/v2/internal/sample"
)

// spare holds values of each type for the random changes to draw from,
// next to those of the capture.
const spare = `vlan 300 name spare by port
 tagged ethe 3/1/1 ethe 3/1/7
 router-interface ve 300
!
system-max ip-route 9000
vrf blue
 rd 64999:7
 ip router-id 198.51.100.77
 address-family ipv6 max-route 64
 exit-address-family
exit-vrf
aaa authentication enable default radius local
hostname sw-spare
ip dns server-address 2001:db8::53
ip route 203.0.113.0/26 203.0.113.77 7
username spare password pw2
ntp
 server 2001:db8::123
!
interface ethernet 3/1/1
 speed-duplex 1000-full
!
interface ve 300
 vrf forwarding blue
 ip address 203.0.113.65 255.255.255.192
 ipv6 address 2001:db8:300::1/64
!
lag spare static id 9
 ports ethernet 3/1/2 to 3/1/3
 primary-port 3/1/2
 lacp-timeout long
!
stack mac 0000.5e00.5399
router bgp
 local-as 64999
 address-family ipv4 unicast vrf blue
 local-as 64998
 neighbor 203.0.113.99 remote-as 64997
 redistribute static
 exit-address-family
!
`

// mutator makes random changes to a tree, with values that stand somewhere
// in a configuration for the same node or type.
type mutator struct {
	rng  *rand.Rand
	pool *sample.Pool
}

func (m *mutator) pick(c *conf.Node) (string, bool) {
	values := m.pool.Values(c)
	if len(values) == 0 {
		return "", false
	}
	return values[m.rng.IntN(len(values))], true
}

// site is a node and the tree that holds it, an entry of in when in is a list.
type site struct {
	node, in *conf.Node
	tree     conf.Tree
}

func sites(n *conf.Node, tree conf.Tree, out []site) []site {
	for _, c := range n.Children {
		if c.ReadOnly {
			continue
		}
		out = append(out, site{node: c, in: n, tree: tree})
		switch v := tree[c.Name].(type) {
		case conf.Tree:
			out = sites(c, v, out)
		case []conf.Tree:
			for _, e := range v {
				out = sites(c, e, out)
			}
		case nil:
			if c.Kind == conf.KContainer && c.Cmd == "" {
				sub := conf.Tree{}
				tree[c.Name] = sub
				out = sites(c, sub, out)
			}
		}
	}
	return out
}

// mutate makes one change somewhere in tree.
func (m *mutator) mutate(root *conf.Node, tree conf.Tree) {
	for {
		all := sites(root, tree, nil)
		if s := all[m.rng.IntN(len(all))]; m.change(s) {
			return
		}
	}
}

// headed reports whether the line of the block s stands in can still be
// written, with every value of it the tree holds: a value in an optional
// group with another one prints only with that one.
func headed(s site) bool {
	if s.in.Cmd == "" {
		return true
	}
	line, ok := s.in.Line(s.tree, nil, false)
	if !ok {
		return false
	}
	words := strings.Fields(line)
	for _, c := range s.in.Children {
		if c.Cmd != "" {
			continue
		}
		if v, held := s.tree[c.Name].(string); held && !containsRun(words, strings.Fields(v)) {
			return false
		}
		if on, _ := s.tree[c.Name].(bool); on && c.Kind == conf.KFlag {
			without := conf.Clone(s.tree)
			delete(without, c.Name)
			if other, _ := s.in.Line(without, nil, false); other == line {
				return false
			}
		}
	}
	return true
}

// containsRun reports whether run stands in words, word by word.
func containsRun(words, run []string) bool {
	for i := 0; i+len(run) <= len(words); i++ {
		if slices.Equal(words[i:i+len(run)], run) {
			return true
		}
	}
	return false
}

func (m *mutator) change(s site) bool {
	c, t := s.node, s.tree
	old, has := t[c.Name]
	coin := m.rng.IntN(2) == 0
	switch c.Kind {
	case conf.KFlag:
		if has {
			delete(t, c.Name)
		} else {
			t[c.Name] = true
		}
		if c.Cmd == "" && !headed(s) {
			restore(t, c.Name, old, has)
			return false
		}
	case conf.KBool:
		if has {
			delete(t, c.Name)
		} else {
			t[c.Name] = !c.Default
		}
	case conf.KLeaf:
		switch {
		case slices.Contains(s.in.Keys, c.Name):
			return false
		case has && coin:
			// No command takes a value off the line of a block that
			// overwrites.
			if delete(t, c.Name); (c.Cmd == "" && s.in.Overwrite) || !headed(s) {
				t[c.Name] = old
				return false
			}
		default:
			v, ok := m.pick(c)
			if !ok || v == old {
				return false
			}
			if t[c.Name] = v; !headed(s) {
				restore(t, c.Name, old, has)
				return false
			}
		}
	case conf.KLeafList:
		values := slices.Clone(values(t, c.Name))
		v, ok := m.pick(c)
		switch {
		case len(values) > 0 && coin:
			values = slices.Delete(values, 0, 1)
		case ok && !slices.Contains(values, v):
			values = append(values, v)
		case len(values) > 1:
			values[0], values[1] = values[1], values[0]
		default:
			return false
		}
		if t[c.Name] = values; len(values) == 0 {
			delete(t, c.Name)
		}
		if !headed(s) {
			t[c.Name] = old
			return false
		}
	case conf.KContainer:
		switch {
		case c.Cmd == "":
			return false
		case has:
			delete(t, c.Name)
		default:
			sub := conf.Tree{}
			for _, leaf := range c.Children {
				if v, ok := m.pick(leaf); ok && leaf.Cmd == "" {
					sub[leaf.Name] = v
				}
			}
			if _, ok := c.Line(sub, nil, false); !ok {
				return false
			}
			t[c.Name] = sub
		}
	case conf.KList:
		list := slices.Clone(entriesOf(t, c.Name))
		if len(list) > 0 && coin {
			i := m.rng.IntN(len(list))
			t[c.Name] = slices.Delete(list, i, i+1)
			return true
		}
		// A new entry is a copy of another one, or holds what its line
		// states, under keys no entry has.
		e := conf.Tree{}
		if len(list) > 0 && m.rng.IntN(3) > 0 {
			e = conf.Normalize(c, list[m.rng.IntN(len(list))])
			// What the switch states of an entry is not to be copied.
			for _, leaf := range c.Children {
				if leaf.ReadOnly {
					delete(e, leaf.Name)
				}
			}
		}
		for _, leaf := range c.Children {
			_, held := e[leaf.Name]
			key := slices.Contains(c.Keys, leaf.Name)
			// The walk must be reversible from readback. A masked key
			// cannot name the entry on the way back (TestApplyMaskedListKey).
			if key && leaf.Secret {
				return false
			}
			if key || (leaf.Cmd == "" && leaf.Kind == conf.KLeaf && !held) {
				v, ok := m.pick(leaf)
				if !ok {
					return false
				}
				e[leaf.Name] = v
			}
		}
		if c.Entry(list, e) != nil {
			return false
		}
		if _, ok := c.Line(e, nil, false); c.Cmd != "" && !ok {
			return false
		}
		t[c.Name] = append(list, e)
	}
	return true
}

// restore puts back the value a tree held, or takes away one it did not.
func restore(t conf.Tree, name string, old any, had bool) {
	if had {
		t[name] = old
	} else {
		delete(t, name)
	}
}

func entriesOf(t conf.Tree, name string) []conf.Tree {
	e, _ := t[name].([]conf.Tree)
	return e
}

func values(t conf.Tree, name string) []string {
	v, _ := t[name].([]string)
	return v
}
