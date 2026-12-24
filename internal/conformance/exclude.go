package conformance

import (
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"strings"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
)

// exclusion is configuration no check may change.
type exclusion struct {
	// Path names a node, or with keys an entry, of the configuration.
	Path   string `json:"path"`
	Reason string `json:"reason"`
	// Policy marks an exclusion the suite makes whatever the starting
	// configuration holds; -allow lifts it.
	Policy bool `json:"policy,omitempty"`
	elems  []conf.PathElem
}

// covers reports whether the exclusion holds what path names, or path
// holds it.
func (x exclusion) covers(path []conf.PathElem) bool {
	n := min(len(x.elems), len(path))
	for i := range n {
		a, b := x.elems[i], path[i]
		if a.Name != b.Name {
			return false
		}
		if a.Keys != nil && b.Keys != nil && !maps.Equal(a.Keys, b.Keys) {
			return false
		}
	}
	return true
}

func excluding(elems []conf.PathElem, reason string, policy bool) exclusion {
	return exclusion{Path: conf.FormatPath(elems), Reason: reason, Policy: policy, elems: elems}
}

func elems(names ...string) []conf.PathElem {
	out := make([]conf.PathElem, len(names))
	for i, n := range names {
		out[i] = conf.PathElem{Name: n}
	}
	return out
}

// policies are excluded whatever the starting configuration holds.
var policies = []struct {
	path   []string
	reason string
	// on is the kind of session the policy protects; every kind when zero.
	on sessionKind
}{
	{[]string{"stack"}, "stacking takes effect after a reload, and stack-port is not for a live stack (command reference p.1594)", 0},
	{[]string{"aaa"}, "AAA decides how the session and every new login get in", 0},
	{[]string{"enable"}, "the enable passwords decide how the session reaches privileged EXEC, and enable aaa console whether the console asks for a login", 0},
	{[]string{"ip", "ssh"}, "the session runs over SSH", overNetwork},
	{[]string{"ip", "dhcp-client"}, "the DHCP client may hold the address the session reaches", overNetwork},
	{[]string{"ip", "dhcp-client-enable"}, "the DHCP client may hold the address the session reaches", overNetwork},
	{[]string{"ip", "address"}, "the management address of a switch image may be the one the session reaches", overNetwork},
	{[]string{"ip", "default-gateway"}, "the gateway of the management address of a switch image may lead to the session's peer", overNetwork},
	{[]string{"vlan", "management-vlan"}, "the management VLAN of a switch image carries its management address", overNetwork},
	{[]string{"vlan", "default-gateway"}, "the gateway of the management VLAN of a switch image may lead to the session's peer", overNetwork},
	{[]string{"management-vrf"}, "the management VRF decides where management access is taken", overNetwork},
	{[]string{"interface", "management"}, "the out-of-band management port", overNetwork},
	{[]string{"global-stp"}, "spanning tree of every VLAN, the management VLAN's too", overNetwork},
	{[]string{"spanning-tree"}, "a single spanning tree spans every VLAN, the management VLAN's too", overNetwork},
	{[]string{"mstp"}, "MSTP spans every VLAN it maps, the management VLAN's too", overNetwork},
	{[]string{"port-security"}, "port security enabled globally holds on every port, the session's too", overNetwork},
	{[]string{"interface", "ethernet", "inline-power"}, "a powered device draws power without a link (one that boots, or has failed), and a change of inline power cuts it; the power budget is shared by every port", 0},
	{[]string{"logging", "console"}, "the switch then prints its log messages on the console, among the answers the session reads", overConsole},
}

// sessionKind is how the session reaches the switch.
type sessionKind int

const (
	overNetwork sessionKind = iota + 1
	overConsole
)

// consoleNote tells in the report what a session over the console lifts.
const consoleNote = "the session runs over the serial console: what protects a session over the network (the addresses, VLANs and routes it runs through, " +
	"SSH, spanning tree, global port security) is not excluded"

// chosen are the exclusions -exclude names.
func chosen(paths []string) []exclusion {
	var out []exclusion
	for _, p := range paths {
		out = append(out, excluding(elems(strings.Split(strings.Trim(p, "/"), "/")...), "excluded by -exclude", false))
	}
	return out
}

// mgmt is what the management session depends on.
type mgmt struct {
	// switches are the addresses of the switch the session reaches.
	switches []netip.Addr
	// peers are the addresses the switch sees the session come from.
	peers []netip.Addr
	// console tells that the session runs over the serial console: it
	// depends on no address.
	console bool
}

// kind is how the session reaches the switch.
func (m mgmt) kind() sessionKind {
	if m.console {
		return overConsole
	}
	return overNetwork
}

// exclusions derives what no check may change from the starting
// configuration, and says what it could not derive.
func exclusions(root *conf.Node, base conf.Tree, m mgmt, allow []string) ([]exclusion, []string) {
	var out []exclusion
	var notes []string
	for _, p := range policies {
		path := "/" + strings.Join(p.path, "/")
		if p.on != 0 && p.on != m.kind() {
			continue
		}
		if slices.Contains(allow, path) {
			notes = append(notes, fmt.Sprintf("%s is allowed by -allow", path))
			continue
		}
		out = append(out, excluding(elems(p.path...), p.reason, true))
	}

	if m.console {
		notes = append(notes, consoleNote)
	} else {
		out = append(out, inBand(root, base, m, &notes)...)
	}
	for _, server := range []string{"radius", "tacacs+"} {
		if aaaUses(base, server) {
			name := strings.TrimSuffix(server, "+") + "-server"
			out = append(out, excluding(elems(name), "AAA of the starting configuration logs in through "+server, false))
		}
	}
	for _, u := range entries(base, "username") {
		name, _ := u["name"].(string)
		out = append(out, excluding([]conf.PathElem{{Name: "username", Keys: map[string]string{"name": name}}}, "a user of the starting configuration", false))
	}
	out = append(out, secrets(root, base, nil)...)
	out = append(out, maskedLists(root, base, nil)...)
	slices.SortStableFunc(out, func(a, b exclusion) int { return strings.Compare(a.Path, b.Path) })
	return slices.CompactFunc(out, func(a, b exclusion) bool { return a.Path == b.Path }), notes
}

// inBand derives what a session over the network runs through: the
// interface, VLAN and VRF of the address it reaches, and the routes or
// routing protocols that lead to its peer.
func inBand(root *conf.Node, base conf.Tree, m mgmt, notes *[]string) []exclusion {
	var out []exclusion
	ifaces, _ := base["interface"].(conf.Tree)
	var connected []netip.Prefix
	vrfs := []string{""}
	found := false
	for _, kind := range root.Child("interface").Children {
		for _, e := range entries(ifaces, kind.Name) {
			prefixes := addresses(e)
			if !slices.ContainsFunc(prefixes, func(p netip.Prefix) bool { return slices.Contains(m.switches, p.Addr()) }) {
				continue
			}
			found = true
			id, _ := e[kind.Keys[0]].(string)
			path := []conf.PathElem{{Name: "interface"}, {Name: kind.Name, Keys: map[string]string{kind.Keys[0]: id}}}
			out = append(out, excluding(path, "holds the address the session reaches", false))
			connected = append(connected, prefixes...)
			if v, ok := tree(e, "vrf")["forwarding"].(string); ok {
				vrfs = append(vrfs, v)
				out = append(out, excluding([]conf.PathElem{{Name: "vrf", Keys: map[string]string{"name": v}}}, "the VRF of the management interface", false))
			}
			if kind.Name == "ve" {
				for _, vlan := range entries(base, "vlan") {
					if vlan["router-interface"] == id {
						vid, _ := vlan["id"].(string)
						out = append(out, excluding([]conf.PathElem{{Name: "vlan", Keys: map[string]string{"id": vid}}}, "the VLAN of the management interface", false))
					}
				}
			}
		}
	}
	// A switch image has one address of its own, in its management VLAN.
	if a, ok := tree(base, "ip")["address"].(string); ok {
		if p, err := netip.ParsePrefix(a); err == nil && slices.Contains(m.switches, p.Addr()) {
			found = true
			connected = append(connected, p)
			for _, vlan := range entries(base, "vlan") {
				if on, _ := vlan["management-vlan"].(bool); on {
					vid, _ := vlan["id"].(string)
					out = append(out, excluding([]conf.PathElem{{Name: "vlan", Keys: map[string]string{"id": vid}}}, "the management VLAN, which carries the address the session reaches", false))
				}
			}
		}
	}
	if !found {
		*notes = append(*notes, "no interface of the starting configuration holds the address the session reaches (-mgmt-address): "+
			"the default VLAN and its interface are excluded, and the routing protocols")
		out = append(out, excluding([]conf.PathElem{{Name: "vlan", Keys: map[string]string{"id": "1"}}}, "the default VLAN may carry the session", false))
		for _, vlan := range entries(base, "vlan") {
			if ve, ok := vlan["router-interface"].(string); ok && vlan["id"] == "1" {
				out = append(out, excluding([]conf.PathElem{{Name: "interface"}, {Name: "ve", Keys: map[string]string{"id": ve}}}, "the interface of the default VLAN may carry the session", false))
			}
		}
	}

	routed := false
	for _, r := range routes(base) {
		p, err := netip.ParsePrefix(r.prefix)
		if err != nil || !slices.ContainsFunc(m.peers, p.Contains) {
			continue
		}
		routed = true
		out = append(out, excluding(r.path, "a route to the session's peer", false))
	}
	direct := slices.ContainsFunc(m.peers, func(a netip.Addr) bool {
		return slices.ContainsFunc(connected, func(p netip.Prefix) bool { return p.Masked().Contains(a) })
	})
	if !direct && !routed || !found {
		for _, p := range [][]string{{"router"}, {"ospf"}, {"ospfv3"}, {"ip", "router-id"}} {
			out = append(out, excluding(elems(p...), "no static route or connected subnet reaches the session's peer, so a routing protocol may", false))
		}
	}
	if slices.ContainsFunc(append(slices.Clone(m.switches), m.peers...), netip.Addr.Is6) {
		out = append(out, excluding(elems("ipv6", "unicast-routing"), "the session runs over IPv6", false))
	}
	return out
}

// secrets excludes what holds a secret of the starting configuration: the
// switch prints it masked, so no way back can type it again.
func secrets(n *conf.Node, t conf.Tree, path []conf.PathElem) []exclusion {
	var out []exclusion
	for _, c := range n.Children {
		at := append(slices.Clip(path), conf.PathElem{Name: c.Name})
		switch v := t[c.Name].(type) {
		case conf.Tree:
			out = append(out, secrets(c, v, at)...)
		case []conf.Tree:
			if maskedKey(c) {
				// Excluded whole (maskedLists).
				continue
			}
			for _, e := range v {
				keys := map[string]string{}
				for _, k := range c.Keys {
					keys[k], _ = e[k].(string)
				}
				entry := append(slices.Clip(path), conf.PathElem{Name: c.Name, Keys: keys})
				if holdsSecret(c, e) {
					out = append(out, excluding(entry, "holds a secret the switch prints masked: no way back can restore it", false))
					continue
				}
				out = append(out, secrets(c, e, entry)...)
			}
		case string:
			if c.Secret {
				out = append(out, excluding(at, "holds a secret the switch prints masked: no way back can restore it", false))
			}
		}
	}
	return out
}

func holdsSecret(list *conf.Node, e conf.Tree) bool {
	for _, c := range list.Children {
		if _, ok := e[c.Name].(string); ok && c.Secret && c.Cmd == "" {
			return true
		}
	}
	return false
}

func aaaUses(base conf.Tree, method string) bool {
	for _, kind := range []string{"authentication", "authorization", "accounting"} {
		for _, e := range entries(tree(base, "aaa"), kind) {
			if m, _ := e["method"].([]string); slices.Contains(m, method) {
				return true
			}
		}
	}
	return false
}

// route is a static route of a configuration and its path.
type route struct {
	prefix string
	path   []conf.PathElem
}

func routes(base conf.Tree) []route {
	var out []route
	add := func(t conf.Tree, at []conf.PathElem) {
		for _, r := range entries(tree(t, "ip"), "route") {
			p, _ := r["prefix"].(string)
			nh, _ := r["next-hop"].(string)
			out = append(out, route{prefix: p, path: append(slices.Clip(at), conf.PathElem{Name: "ip"},
				conf.PathElem{Name: "route", Keys: map[string]string{"prefix": p, "next-hop": nh}})})
		}
	}
	add(base, nil)
	for _, v := range entries(base, "vrf") {
		name, _ := v["name"].(string)
		for _, af := range entries(v, "address-family") {
			afi, _ := af["afi"].(string)
			add(af, []conf.PathElem{{Name: "vrf", Keys: map[string]string{"name": name}}, {Name: "address-family", Keys: map[string]string{"afi": afi}}})
		}
	}
	return out
}

// addresses are the IPv4 and IPv6 addresses of an interface entry.
func addresses(e conf.Tree) []netip.Prefix {
	var out []netip.Prefix
	for _, family := range []string{"ip", "ipv6"} {
		v, _ := tree(e, family)["address"].([]string)
		for _, a := range v {
			if p, err := netip.ParsePrefix(a); err == nil {
				out = append(out, p)
			}
		}
	}
	return out
}

func tree(t conf.Tree, name string) conf.Tree {
	sub, _ := t[name].(conf.Tree)
	return sub
}

func entries(t conf.Tree, name string) []conf.Tree {
	e, _ := t[name].([]conf.Tree)
	return e
}

// touched is the exclusion a change from a to b touches, nil if none: one
// that holds what changes, or a VLAN of which a new value names the id (a
// port's dual-mode or voice VLAN), as that makes a port a member of it.
func touched(root *conf.Node, excl []exclusion, a, b conf.Tree) *exclusion {
	for _, c := range conf.Diff(root, conf.Normalize(root, a), conf.Normalize(root, b)) {
		for i := range excl {
			if excl[i].covers(c.Path) || namesVLAN(c, excl[i]) {
				return &excl[i]
			}
		}
	}
	return nil
}

// namesVLAN reports whether change c sets a VLAN id that x excludes.
func namesVLAN(c conf.Change, x exclusion) bool {
	if c.Node == nil || c.Node.Type != conf.VlanID || len(x.elems) != 1 || x.elems[0].Name != "vlan" || x.elems[0].Keys == nil {
		return false
	}
	id := x.elems[0].Keys["id"]
	switch v := c.Value.(type) {
	case string:
		return v == id
	case []string:
		return slices.Contains(v, id)
	}
	return false
}
