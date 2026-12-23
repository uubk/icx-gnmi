package state

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
)

const (
	showMulticast = "show ip multicast group"
	// notEnabled is in what a switch answers for a feature that is off:
	// `global "ip multicast" or vlan "multicast" is not enabled`.
	notEnabled = "is not enabled"

	nodeGroup = "group"
)

var multicastModule, multicastRoot = module("multicast",
	"The multicast groups IGMP snooping of a FastIron switch has learned, as the switch reports them.",
	list(nodeVLAN, leafID, "VLANs with groups",
		leaf(leafID, vlanT),
		leaf("groups", uint32T, "The groups the switch counts"),
		leaf("group-ports", uint32T, "The pairs of group and port the switch counts"),
		list(nodeGroup, "address port", "Groups by their address and the port with a member",
			leaf(leafAddress, str),
			leaf(nodePort, str),
			boolean("static"),
			boolean("querier", "What the switch prints as QR"),
			leaf("mode", str, "exclude or include"),
			leaf("sources", uint32T, "The sources the switch counts"),
		)))

func multicast() Area {
	return Area{Name: "multicast", Schema: multicastModule, Every: time.Minute, Read: func(ctx context.Context, q Shower, _ conf.Tree) (conf.Tree, []string, error) {
		text, err := ask(ctx, q, showMulticast)
		if err != nil {
			return nil, nil, err
		}
		if strings.Contains(text, notEnabled) {
			return nil, nil, errUnconfigured
		}
		var b builder
		tree := conf.Tree{}
		if entries := b.multicastGroups(text); len(entries) > 0 {
			tree[nodeVLAN] = entries
		}
		return tree, b.skipped, nil
	}}

}

// multicastVLAN heads the groups of a VLAN: "VL3 : 2 groups, 2 group-port".
var multicastVLAN = regexp.MustCompile(`^VL([0-9]+)\s*:\s*([0-9]+) groups?, ([0-9]+) group-port`)

// multicastIgnored start the legend and the head of a table.
var multicastIgnored = []string{"p-:", "group "}

var (
	multicastModes = map[string]string{"EX": "exclude", "IN": "include"}
	yesNo          = map[string]bool{"yes": true, "no": false, "Y": true, "N": false}
)

// multicastGroups reads "show ip multicast group" of an ICX6430 on
// 08.0.30u; "life", the seconds a group has left, is not served.
//
//	VL3 : 2 groups, 2 group-port
//	      group            p-port      ST     QR     life  mode    source
//	1     224.0.1.187      e1/3/1      no     yes    40    EX      0
func (b *builder) multicastGroups(text string) []conf.Tree {
	s := multicastRoot.Child(nodeVLAN)
	var entries []conf.Tree
	var cur conf.Tree
	for _, l := range lines(text) {
		f := strings.Fields(l)
		if m := multicastVLAN.FindStringSubmatch(l); m != nil {
			cur = conf.Tree{}
			b.put(cur, s, leafID, m[1])
			if _, ok := cur[leafID]; !ok {
				cur = nil
				continue
			}
			b.put(cur, s, "groups", m[2])
			b.put(cur, s, "group-ports", m[3])
			entries = append(entries, cur)
		} else if len(f) == 0 || hasPrefix(strings.TrimSpace(l), multicastIgnored) {
			continue
		} else if len(f) != 8 || !isAddress(f[1]) || cur == nil {
			b.skip(showMulticast + ": " + l)
		} else {
			g := conf.Tree{leafAddress: f[1], nodePort: strings.TrimPrefix(f[2], "e")}
			if v, ok := yesNo[f[3]]; ok {
				g["static"] = v
			}
			if v, ok := yesNo[f[4]]; ok {
				g["querier"] = v
			}
			if mode, ok := multicastModes[f[6]]; ok {
				g["mode"] = mode
			}
			b.put(g, s.Child(nodeGroup), "sources", f[7])
			groups, _ := cur[nodeGroup].([]conf.Tree)
			cur[nodeGroup] = append(groups, g)
		}
	}
	return entries
}
