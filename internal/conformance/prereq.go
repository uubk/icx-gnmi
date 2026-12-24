package conformance

import (
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/icx-gnmi/v2/fastiron"
)

// The grammar knows no references between its nodes; the switch does. The
// prerequisites below add to an instance what the switch needs before the
// instance can stand: a VLAN for a virtual interface, a VRF for an
// interface in it, an access list an interface applies, and so on. Each
// is guessed from the manuals; a check whose prerequisite the switch
// refuses is reported with the line it refused.

// prerequisites adds to t what the new parts of t, those the starting
// configuration lacks, need.
func (b *builder) prerequisites(t conf.Tree, st *state) error {
	for range 4 {
		before := conf.Clone(t)
		var err error
		b.visit(b.root, t, b.base, nil, []conf.Tree{t}, func(path string, n *conf.Node, v any, stack []conf.Tree) {
			if err == nil {
				err = b.need(t, path, n, v, stack, st)
			}
		})
		if err != nil {
			return err
		}
		if reflect.DeepEqual(before, t) {
			return nil
		}
	}
	return nil
}

// visit calls fn for each list entry, block and value of t that base, the
// same place in the starting configuration, lacks. stack holds the trees
// from the root to the one that holds the node.
func (b *builder) visit(n *conf.Node, t, base conf.Tree, names []string, stack []conf.Tree, fn func(path string, n *conf.Node, v any, stack []conf.Tree)) {
	for _, c := range n.Children {
		at := append(slices.Clip(names), c.Name)
		path := "/" + strings.Join(at, "/")
		switch v := t[c.Name].(type) {
		case conf.Tree:
			if _, had := base[c.Name]; c.Cmd != "" && !had {
				fn(path, c, v, stack)
			}
			b.visit(c, v, tree(base, c.Name), at, append(slices.Clip(stack), v), fn)
		case []conf.Tree:
			old := entries(base, c.Name)
			for _, e := range v {
				be := c.Entry(old, e)
				if be == nil {
					fn(path, c, e, stack)
				}
				b.visit(c, e, be, at, append(slices.Clip(stack), e), fn)
			}
		case nil:
		default:
			if !reflect.DeepEqual(v, base[c.Name]) {
				fn(path, c, v, append(slices.Clip(stack), t))
			}
		}
	}
}

// need adds what the value v of node n at path needs. stack ends with the
// tree that holds v.
func (b *builder) need(t conf.Tree, path string, n *conf.Node, v any, stack []conf.Tree, st *state) error {
	s, _ := v.(string)
	e, _ := v.(conf.Tree)
	switch {
	case path == "/interface/ve" && e != nil:
		return b.needVLAN(t, "", e["id"], st)
	case n.Name == "forwarding" && under(path, "/interface"):
		return b.needVRF(t, s, []string{"ipv4", "ipv6"}, st)
	case path == "/router/bgp/vrf-address-family" && e != nil:
		vrf, _ := e["vrf"].(string)
		afi, _ := e["afi"].(string)
		if err := b.needVRF(t, vrf, []string{afi}, st); err != nil {
			return err
		}
		return b.needLocalAS(t, st)
	case strings.HasPrefix(path, "/router/bgp/") && strings.HasSuffix(path, "/neighbor") && e != nil:
		return b.needLocalAS(t, st)
	case path == "/authentication/restricted-vlan", path == "/authentication/critical-vlan":
		return b.needMember(t, s, "", st)
	case path == "/authentication/auth-fail-action":
		auth := stack[len(stack)-1]
		if _, ok := auth["restricted-vlan"]; ok {
			return nil
		}
		v, err := b.value(b.root.Child("authentication").Child("restricted-vlan"), st, false)
		if err != nil {
			return err
		}
		auth["restricted-vlan"] = v
		return b.needMember(t, v, "", st)
	case path == "/snmp-server/group/access":
		return b.needACL(t, "/ip/access-list", s, st)
	case path == "/vlan/multicast/router-port":
		vid, _ := stack[1]["id"].(string)
		for _, p := range values(v) {
			if err := b.needMember(t, vid, p, st); err != nil {
				return err
			}
		}
	case path == "/vlan/spanning-tree/ieee-802-1w-priority":
		holderAt(stack[1], []conf.PathElem{{Name: "spanning-tree"}})["ieee-802-1w"] = true
		vid, _ := stack[1]["id"].(string)
		return b.needMember(t, vid, "", st)
	case path == "/interface/ethernet/port-security/secure-mac-address" && e != nil:
		ps := stack[len(stack)-1]
		if n := len(entries(ps, "secure-mac-address")); n > 1 {
			if m, _ := strconv.Atoi(fmt.Sprint(ps["maximum"])); m < n {
				ps["maximum"] = strconv.Itoa(n)
			}
		}
	case path == "/ip/arp-inspection/vlan", path == "/ip/dhcp-snooping/vlan":
		for _, id := range values(v) {
			if err := b.needMember(t, id, "", st); err != nil {
				return err
			}
		}
	case path == "/interface/ethernet/authentication/timeout-action/vlan":
		// The action without the VLAN, which the instance takes away,
		// needs the global critical VLAN.
		stack[len(stack)-1]["action"] = "critical-vlan"
		if err := b.needMember(t, s, "", st); err != nil {
			return err
		}
		auth := holderAt(t, []conf.PathElem{{Name: "authentication"}})
		if _, ok := auth["critical-vlan"]; !ok {
			v, err := b.value(b.root.Child("authentication").Child("critical-vlan"), st, false)
			if err != nil {
				return err
			}
			auth["critical-vlan"] = v
			if err := b.needMember(t, v, "", st); err != nil {
				return err
			}
		}
		return b.needAuth(t, "dot1x", stack[2], st)
	case path == "/snmp-server/group/security-level" && s != n.Unprinted,
		path == "/snmp-server/host/security-level", path == "/snmp-server/host/user":
		stack[len(stack)-1]["version"] = "v3"
	case path == "/snmp-server/host/port":
		// A port follows a community or a user.
		host := stack[len(stack)-1]
		if _, ok := host["user"]; ok {
			return nil
		}
		if _, ok := host["community"]; !ok {
			c, err := b.value(b.root.Child("snmp-server").Child("host").Child("community"), st, true)
			if err != nil {
				return err
			}
			host["community"] = c
		}
	case path == "/interface/ethernet/authentication/fail-action":
		if err := b.needMember(t, s, "", st); err != nil {
			return err
		}
		return b.needAuth(t, "dot1x", stack[2], st)
	case path == "/interface/ethernet/port-security/secure-mac-address/vlan":
		port, _ := stack[2]["port"].(string)
		return b.needMember(t, s, port, st)
	case n.Type == conf.VlanID && path != "/vlan/id":
		for _, id := range values(v) {
			if err := b.needVLAN(t, id, nil, st); err != nil {
				return err
			}
		}
		if under(path, "/interface/ethernet/authentication") {
			return b.needAuth(t, "dot1x", stack[2], st)
		}
	case under(path, "/interface") && strings.Contains(path, "/ip/ospf/"):
		return b.needOSPF(t, path, n, s, stack, "ip", "ospf", st)
	case under(path, "/interface") && strings.Contains(path, "/ipv6/ospf/"):
		return b.needOSPF(t, path, n, s, stack, "ipv6", "ospfv3", st)
	case strings.HasSuffix(path, "/ip/access-group") && e != nil:
		return b.needACL(t, "/ip/access-list", e["acl"], st)
	case strings.HasSuffix(path, "/ipv6/traffic-filter") && e != nil:
		return b.needACL(t, "/ipv6/access-list", e["acl"], st)
	case n.Type == fastiron.Interface:
		return b.needInterface(t, s, st)
	case path == "/lag/primary-port":
		lag := stack[len(stack)-1]
		if ports, _ := lag["ports"].([]string); !slices.Contains(ports, s) {
			lag["ports"] = append(slices.Clone(ports), s)
		}
	case path == "/lag/deploy":
		lag := stack[len(stack)-1]
		ports, _ := lag["ports"].([]string)
		for len(ports) < min(2, len(b.ports)) {
			p, err := b.port(st)
			if err != nil {
				return err
			}
			ports = append(ports, p)
		}
		lag["ports"] = ports
		if _, ok := lag["primary-port"]; !ok && len(ports) > 0 {
			lag["primary-port"] = ports[0]
		}
	case path == "/vlan/tagged", path == "/vlan/untagged":
		b.freePorts(t, stack[len(stack)-1], v)
	case path == "/authentication/dot1x/ports", path == "/authentication/mac-authentication/ports":
		stack[len(stack)-1]["enable"] = true
		b.freePorts(t, conf.Tree{}, v)
		return b.needDefaultVLAN(t, st)
	case path == "/authentication/dot1x/enable", path == "/authentication/mac-authentication/enable":
		return b.needDefaultVLAN(t, st)
	case under(path, "/interface/ethernet/authentication"), under(path, "/interface/ethernet/dot1x"):
		return b.needAuth(t, "dot1x", stack[2], st)
	case under(path, "/interface/ethernet/mac-authentication"):
		return b.needAuth(t, "mac-authentication", stack[2], st)
	case path == "/interface/ethernet/dual-mode":
		port, _ := stack[2]["port"].(string)
		vid, _ := tree(stack[2], "dual-mode")["vlan"].(string)
		return b.needMember(t, vid, port, st)
	case path == "/vlan/spanning-tree/enable", path == "/vlan/loop-detection", path == "/vlan/webauth":
		vid, _ := stack[1]["id"].(string)
		return b.needMember(t, vid, "", st)
	case path == "/vlan/spanning-tree/ieee-802-1w-port" && e != nil:
		holderAt(stack[1], []conf.PathElem{{Name: "spanning-tree"}})["ieee-802-1w"] = true
		vid, _ := stack[1]["id"].(string)
		port, _ := e["port"].(string)
		return b.needMember(t, vid, port, st)
	case path == "/ipv6/raguard/vlan" && e != nil:
		b.needPolicy(t, e["policy"])
		vid, _ := e["vlan"].(string)
		return b.needMember(t, vid, "", st)
	case (path == "/ospf/range" || path == "/ospf/virtual-link") && e != nil:
		return b.needArea(t, "ospf", e["area"])
	case under(path, "/interface/tunnel") && path != "/interface/tunnel/tunnel/mode" && len(stack) > 2:
		tunnel := stack[2]
		if e != nil && path == "/interface/tunnel" {
			tunnel = e
		}
		mode := b.root.Child("interface").Child("tunnel").Child("tunnel").Child("mode")
		inner := tree(tunnel, "tunnel")
		if inner == nil {
			inner = conf.Tree{}
			tunnel["tunnel"] = inner
		}
		if _, ok := inner["mode"]; !ok {
			v, err := b.value(mode, st, true)
			if err != nil {
				return err
			}
			inner["mode"] = v
		}
	}
	return nil
}

// values are the values of a leaf or a leaf-list.
func values(v any) []string {
	switch v := v.(type) {
	case string:
		return []string{v}
	case []string:
		return v
	}
	return nil
}

// freePorts takes the ports of value, which VLAN vlan gets, out of every
// other VLAN that holds them untagged, the default one aside, which is
// always there: the switch takes a port into a VLAN only from the default
// one (fastiron inDefaultVLAN). A port then is back in the default VLAN.
func (b *builder) freePorts(t, vlan conf.Tree, value any) {
	ports, _ := value.([]string)
	for _, v := range entries(t, "vlan") {
		if b.root.Child("vlan").Fixed(v) || v["id"] == vlan["id"] {
			continue
		}
		untagged, _ := v["untagged"].([]string)
		left := slices.DeleteFunc(slices.Clone(untagged), func(p string) bool { return slices.Contains(ports, p) })
		switch {
		case len(left) == len(untagged):
		case len(left) == 0:
			delete(v, "untagged")
		default:
			v["untagged"] = left
		}
	}
}

// The ICX6430 refuses or ignores these where the VLAN holds no port: DHCP
// snooping, ARP inspection, Web Authentication, spanning tree; and it
// refuses dual mode on a port tagged nowhere.

// needMember makes VLAN id, or a fresh one where id is empty, hold port
// tagged, or a test port where port is empty, unless it holds a port
// already; the port leaves the VLANs that hold it untagged.
func (b *builder) needMember(t conf.Tree, id, port string, st *state) error {
	if id == "" {
		var err error
		if id, err = b.value(b.root.Child("vlan").Child("id"), st, false); err != nil {
			return err
		}
	}
	if err := b.needVLAN(t, id, nil, st); err != nil {
		return err
	}
	vlans := entries(t, "vlan")
	vlan := vlans[slices.IndexFunc(vlans, func(v conf.Tree) bool { return v["id"] == id })]
	tagged, _ := vlan["tagged"].([]string)
	untagged, _ := vlan["untagged"].([]string)
	switch {
	case port != "" && (slices.Contains(tagged, port) || slices.Contains(untagged, port)):
		return nil
	case port == "" && len(tagged)+len(untagged) > 0:
		return nil
	case port == "":
		p, err := b.port(st)
		if err != nil {
			return err
		}
		port = p
	}
	vlan["tagged"] = append(slices.Clone(tagged), port)
	b.freePorts(t, vlan, []string{port})
	return nil
}

// needDefaultVLAN gives flexible authentication its default VLAN, which
// the ICX6430 needs before 802.1X or MAC authentication.
func (b *builder) needDefaultVLAN(t conf.Tree, st *state) error {
	auth := holderAt(t, []conf.PathElem{{Name: "authentication"}})
	if _, ok := auth["auth-default-vlan"]; ok {
		return nil
	}
	v, err := b.value(b.root.Child("authentication").Child("auth-default-vlan"), st, false)
	auth["auth-default-vlan"] = v
	return err
}

// needAuth enables 802.1X or MAC authentication (kind), on port too, which
// the ICX6430 needs before the authentication lines of a port, and takes
// the port out of the VLANs other than the default one that hold it
// untagged, as the ICX6430 refuses them on such a port.
func (b *builder) needAuth(t conf.Tree, kind string, port conf.Tree, st *state) error {
	p, _ := port["port"].(string)
	k := holderAt(t, []conf.PathElem{{Name: "authentication"}, {Name: kind}})
	k["enable"] = true
	if ports, _ := k["ports"].([]string); !slices.Contains(ports, p) {
		k["ports"] = append(slices.Clone(ports), p)
	}
	b.freePorts(t, conf.Tree{}, []string{p})
	return b.needDefaultVLAN(t, st)
}

// needPolicy makes the RA guard policy a VLAN names.
func (b *builder) needPolicy(t conf.Tree, name any) {
	rag := holderAt(t, []conf.PathElem{{Name: "ipv6"}, {Name: "raguard"}})
	if !slices.ContainsFunc(entries(rag, "policy"), func(p conf.Tree) bool { return p["name"] == name }) {
		rag["policy"] = append(entries(rag, "policy"), conf.Tree{"name": name})
	}
}

// needVLAN makes a VLAN with the given id, or with a fresh one, that routes
// through ve when ve is set.
func (b *builder) needVLAN(t conf.Tree, id string, ve any, st *state) error {
	for _, v := range entries(t, "vlan") {
		if (id != "" && v["id"] == id) || (ve != nil && v["router-interface"] == ve) {
			return nil
		}
	}
	if id == "" {
		var err error
		if id, err = b.value(b.root.Child("vlan").Child("id"), st, false); err != nil {
			return err
		}
	}
	vlan := conf.Tree{"id": id}
	if ve != nil {
		vlan["router-interface"] = ve
	}
	t["vlan"] = append(entries(t, "vlan"), vlan)
	return nil
}

// needVRF makes VRF name, with a route distinguisher, hold the address
// families afis.
func (b *builder) needVRF(t conf.Tree, name string, afis []string, st *state) error {
	if name == "" {
		return nil
	}
	list := entries(t, "vrf")
	i := slices.IndexFunc(list, func(v conf.Tree) bool { return v["name"] == name })
	if i < 0 {
		rd, err := b.value(b.root.Child("vrf").Child("rd"), st, false)
		if err != nil {
			return err
		}
		t["vrf"] = append(list, conf.Tree{"name": name, "rd": rd})
		list, i = entries(t, "vrf"), len(list)
	}
	vrf := list[i]
	families := entries(vrf, "address-family")
	for _, afi := range afis {
		if !slices.ContainsFunc(families, func(f conf.Tree) bool { return f["afi"] == afi }) {
			families = append(families, conf.Tree{"afi": afi})
		}
	}
	vrf["address-family"] = families
	return nil
}

func (b *builder) needLocalAS(t conf.Tree, st *state) error {
	bgp := holderAt(t, []conf.PathElem{{Name: "router"}, {Name: "bgp"}})
	if _, ok := bgp["local-as"]; ok {
		return nil
	}
	v, err := b.value(b.root.Child("router").Child("bgp").Child("local-as"), st, true)
	bgp["local-as"] = v
	return err
}

// needOSPF gives the interface of an OSPF line an area and an address, and
// the router the area.
func (b *builder) needOSPF(t conf.Tree, path string, n *conf.Node, s string, stack []conf.Tree, family, router string, st *state) error {
	if n.Name == "area" {
		return b.needArea(t, router, s)
	}
	if len(stack) < 3 {
		return nil
	}
	iface, kind := stack[2], strings.Split(path, "/")[2]
	ospf := holderAt(iface, []conf.PathElem{{Name: family}, {Name: "ospf"}})
	if _, ok := ospf["area"]; !ok {
		area := b.root.Child("interface").Child(kind).Child(family).Child("ospf").Child("area")
		v, err := b.value(area, st, true)
		if err != nil {
			return err
		}
		ospf["area"] = v
	}
	ip := holderAt(iface, []conf.PathElem{{Name: family}})
	if _, ok := ip["address"]; !ok {
		addr := b.root.Child("interface").Child(kind).Child(family).Child("address")
		v, err := b.value(addr, st, false)
		if err != nil {
			return err
		}
		ip["address"] = []string{v}
	}
	return nil
}

func (b *builder) needArea(t conf.Tree, router string, id any) error {
	if id == nil {
		return nil
	}
	ospf := holderAt(t, []conf.PathElem{{Name: router}})
	if slices.ContainsFunc(entries(ospf, "area"), func(a conf.Tree) bool { return a["id"] == id }) {
		return nil
	}
	ospf["area"] = append(entries(ospf, "area"), conf.Tree{"id": id})
	return nil
}

// needACL makes the access list an interface applies: a numbered one for a
// number, else a named one at list.
func (b *builder) needACL(t conf.Tree, list string, acl any, st *state) error {
	name, _ := acl.(string)
	if _, err := strconv.Atoi(name); err == nil {
		if slices.ContainsFunc(entries(t, "access-list"), func(a conf.Tree) bool { return a["id"] == name }) {
			return nil
		}
		rule, err := b.value(b.root.Child("access-list").Child("rule"), st, true)
		t["access-list"] = append(entries(t, "access-list"), conf.Tree{"id": name, "rule": []string{rule}})
		return err
	}
	names := strings.Split(strings.Trim(list, "/"), "/")
	holder := holderAt(t, []conf.PathElem{{Name: names[0]}})
	if slices.ContainsFunc(entries(holder, names[1]), func(a conf.Tree) bool { return a["name"] == name }) {
		return nil
	}
	node := b.root.Child(names[0]).Child(names[1])
	entry := conf.Tree{"name": name}
	for _, c := range node.Children {
		if c.Name == "name" {
			continue
		}
		// The lab's own values, fresh or not: a type other than the lab's
		// may not take its rules.
		v, err := b.labValue(c, st)
		if err != nil {
			return err
		}
		if c.Kind == conf.KLeafList {
			entry[c.Name] = []string{v}
		} else {
			entry[c.Name] = v
		}
	}
	holder[names[1]] = append(entries(holder, names[1]), entry)
	return nil
}

// needInterface makes the loopback or virtual interface a value names.
func (b *builder) needInterface(t conf.Tree, ref string, st *state) error {
	f := strings.Fields(ref)
	if len(f) != 2 {
		return nil
	}
	switch f[0] {
	case "ve":
		return b.needVLAN(t, "", f[1], st)
	case "loopback":
		ifaces := holderAt(t, []conf.PathElem{{Name: "interface"}})
		if slices.ContainsFunc(entries(ifaces, "loopback"), func(l conf.Tree) bool { return l["id"] == f[1] }) {
			return nil
		}
		addr, err := b.value(b.root.Child("interface").Child("loopback").Child("ip").Child("address"), st, false)
		if err != nil {
			return err
		}
		ifaces["loopback"] = append(entries(ifaces, "loopback"), conf.Tree{"id": f[1], "ip": conf.Tree{"address": []string{addr}}})
	}
	return nil
}
