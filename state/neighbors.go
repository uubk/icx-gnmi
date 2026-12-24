package state

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/oper"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
)

// Address families, by the name vyos-neighbors-oper and vyos-routes-oper
// give them.
const (
	familyInet  = "inet"
	familyInet6 = "inet6"
)

// neighborNodes are the nodes of one routing instance. The leaves have the
// names vyos-neighbors-oper gives them where FastIron tells the same.
func neighborNodes() []any {
	return []any{
		oper.List(nodeInterface, leafName, "Ports that have neighbours; a LAG by the first of its ports",
			oper.Leaf(leafName, oper.Str),
			oper.List(nodeNeighbor, leafAddress, "Neighbours by their IP address",
				oper.Leaf(leafAddress, oper.Str),
				oper.Leaf(nodeFamily, oper.Str, "inet or inet6"),
				oper.Leaf("lladdr", oper.MAC),
				oper.Boolean("router", "The neighbour says that it is a router; of IPv6 only"),
				oper.LeafList("state", oper.Str, "Of IPv6 the state of neighbour discovery: REACHABLE, STALE, DELAY, PROBE, INCOMPLETE. Of ARP the status as printed in upper case, like VALID"),
				oper.Leaf("type", oper.Str, "dynamic or static, as printed in lower case; of ARP only"),
				oper.Leaf(nodeVLAN, oper.VLAN, "Of IPv6, and of ARP on a switch image"),
				oper.LeafList(nodePort, oper.Str, "The port the neighbour is on, or the ports of its LAG"),
			)),
	}
}

var neighborsModule, neighborsRoot = module("neighbors",
	"ARP and IPv6 neighbours of a FastIron switch, as it reports them: the default routing instance at the top, every VRF below vrf.",
	append(neighborNodes(), oper.List(nodeVRF, leafName, "VRFs that have neighbours", append([]any{oper.Leaf(leafName, oper.Str)}, neighborNodes()...)...))...)

func neighbors() oper.Area {
	return oper.Area{Name: "neighbors", Schema: neighborsModule, Every: time.Minute, Read: readNeighbors}
}

// neighborCommand shows the neighbours of a family in the VRF, the default
// one when empty.
func neighborCommand(family, vrf string) string {
	command := "show arp"
	if family == familyInet6 {
		command = "show ipv6 neighbor"
	}
	if vrf != "" {
		command += " vrf " + vrf
	}
	return command
}

// readNeighbors reads both tables of the default instance, then those of
// every active VRF.
func readNeighbors(ctx context.Context, q oper.Shower, _ conf.Tree) (conf.Tree, []string, error) {
	var b builder
	instance := func(v vrf) (conf.Tree, error) {
		var found []conf.Tree
		for _, family := range []string{familyInet, familyInet6} {
			if v.name != "" && (family == familyInet && !v.v4 || family == familyInet6 && !v.v6) {
				continue
			}
			text, ok, err := b.answer(ctx, q, neighborCommand(family, v.name))
			if err != nil {
				return nil, err
			}
			if !ok {
				continue
			}
			if family == familyInet {
				found = append(found, b.arp(text)...)
			} else {
				found = append(found, b.ipv6Neighbors(text)...)
			}
		}
		return neighborTree(found), nil
	}
	tree, err := instance(vrf{})
	if err != nil {
		return nil, nil, err
	}
	all, err := vrfs(ctx, q)
	if err != nil {
		return nil, nil, err
	}
	var entries []conf.Tree
	for _, v := range all {
		inst, err := instance(v)
		if err != nil {
			return nil, nil, err
		}
		if len(inst) > 0 {
			inst[leafName] = v.name
			entries = append(entries, inst)
		}
	}
	if len(entries) > 0 {
		tree[nodeVRF] = entries
	}
	return tree, b.Skipped, nil
}

// neighborTree is the tree of an instance from its neighbours: by the
// first port each is on, then by address.
func neighborTree(found []conf.Tree) conf.Tree {
	var interfaces []conf.Tree
	for _, n := range found {
		name := n[nodePort].([]string)[0]
		i := oper.Entry(interfaces, leafName, name)
		if i == nil {
			i = conf.Tree{leafName: name}
			interfaces = append(interfaces, i)
		}
		held, _ := i[nodeNeighbor].([]conf.Tree)
		if oper.Entry(held, leafAddress, n[leafAddress].(string)) == nil {
			i[nodeNeighbor] = append(held, n)
		}
	}
	slices.SortStableFunc(interfaces, func(x, y conf.Tree) int { return comparePorts(x[leafName].(string), y[leafName].(string)) })
	for _, i := range interfaces {
		slices.SortStableFunc(i[nodeNeighbor].([]conf.Tree), func(x, y conf.Tree) int {
			return compareAddresses(x[leafAddress].(string), y[leafAddress].(string))
		})
	}
	if len(interfaces) == 0 {
		return conf.Tree{}
	}
	return conf.Tree{nodeInterface: interfaces}
}

// arpIgnored start the lines around the table of "show arp".
var arpIgnored = []string{"Total ", "Entries in ", "No. ", "All ARPs:"}

// arp reads "show arp" of an ICX6610 on 08.0.30u, and of an ICX6430,
// whose switch image names the VLAN as well:
//
//	No.   IP Address       MAC Address    Type     Age Port               Status
//	2     192.0.2.101      02e0.5200.0015 Dynamic  7    1/3/4*2/3/5       Valid
//
//	No.   IP              MAC            Type     Age Port           Status VLAN
//	1     198.19.6.101    02e0.5200.000f Dynamic  0   1/3/1          Valid  6
//
// An entry without a MAC address, one that is not resolved, is left out.
func (b *builder) arp(text string) []conf.Tree {
	s := neighborsRoot.Child(nodeInterface).Child(nodeNeighbor)
	var out []conf.Tree
	for _, l := range oper.Lines(text) {
		f := strings.Fields(l)
		switch {
		case len(f) == 0 || hasPrefix(l, arpIgnored):
			continue
		case len(f) < 7 || !isAddress(f[1]):
			if len(f) < 3 || !isAddress(f[1]) || !oper.None(f[2]) {
				b.Skip("show arp: " + l)
			}
			continue
		case oper.None(f[2]):
			continue
		}
		n := conf.Tree{leafAddress: f[1], nodeFamily: familyInet, "type": strings.ToLower(f[3]),
			nodePort: strings.Split(f[5], portSeparator), "state": []string{strings.ToUpper(f[6])}}
		b.Put(n, s, "lladdr", f[2])
		if len(f) > 7 {
			b.Put(n, s, nodeVLAN, f[7])
		}
		out = append(out, n)
	}
	return out
}

// neighborStateNames are the states of neighbour discovery the switch
// abbreviates, by the name iproute2 gives them; only REACH was seen.
var neighborStateNames = map[string]string{"REACH": "REACHABLE", "INCOMP": "INCOMPLETE"}

// ipv6Ignored start the lines around the table of "show ipv6 neighbor".
var ipv6Ignored = []string{"Neighbor Entries in", "IPv6 Address", "Total number of entries"}

// ethernetPrefix is the word before a port in the tables of IPv6.
var ethernetPrefix = regexp.MustCompile(`^(?:e|ethe|ethernet)$`)

// ipv6Neighbors reads "show ipv6 neighbor" of an ICX6430 and an ICX6610
// on 08.0.30u; of a LAG it names one port:
//
//	IPv6 Address                            LinkLayer-Addr State   Age Port               vlan  IsR
//	fe80::e0:52ff:fe00:44                   02e0.5200.0044 STALE   299 e 1/3/4            1242  1
func (b *builder) ipv6Neighbors(text string) []conf.Tree {
	s := neighborsRoot.Child(nodeInterface).Child(nodeNeighbor)
	var out []conf.Tree
	for _, l := range oper.Lines(text) {
		f := strings.Fields(l)
		switch {
		case len(f) == 0 || hasPrefix(strings.TrimSpace(l), ipv6Ignored):
			continue
		case len(f) < 7 || !isAddress(f[0]):
			b.Skip("show ipv6 neighbor: " + l)
			continue
		}
		state, ok := neighborStateNames[f[2]]
		if !ok {
			state = f[2]
		}
		n := conf.Tree{leafAddress: f[0], nodeFamily: familyInet6, "state": []string{state},
			nodePort: []string{portName(f[4 : len(f)-2])}, "router": f[len(f)-1] == "1"}
		b.Put(n, s, "lladdr", f[1])
		b.Put(n, s, nodeVLAN, f[len(f)-2])
		out = append(out, n)
	}
	return out
}

// portName is the name of an interface the switch prints as words, as the
// interfaces are named: "e 1/3/4" is 1/3/4, "ve 1242" is ve1242.
func portName(words []string) string {
	if len(words) > 1 && ethernetPrefix.MatchString(words[0]) {
		words = words[1:]
	}
	return strings.Join(words, "")
}
