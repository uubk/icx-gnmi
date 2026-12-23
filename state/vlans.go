package state

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/oper"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
)

const showVLAN = "show vlan"

const nodeVLAN = "vlan"

// vlanMembers are the kinds of ports of a VLAN, by the word "show vlan"
// names them with.
var vlanMembers = map[string]string{
	"Untagged": "untagged", "Tagged": "tagged", "Uplink": "uplink", "DualMode": "dual-mode", "Mac-Vlan": "mac-vlan",
}

var vlansModule, vlansRoot = module("vlans",
	"The port VLANs of a FastIron switch and the ports in them, as the switch reports them.",
	oper.Leaf("total", oper.Uint32, "The VLANs the switch counts"),
	oper.Leaf("maximum", oper.Uint32, "The most VLANs the switch holds"),
	oper.List(nodeVLAN, leafID, "Port VLANs",
		oper.Leaf(leafID, oper.VLAN),
		oper.Leaf(leafName, oper.Str),
		oper.Leaf("priority", conf.Uint(0, 7)),
		oper.Boolean("spanning-tree", "A spanning tree runs in the VLAN"),
		oper.LeafList("untagged", oper.Str, "Ports that carry the VLAN without a tag"),
		oper.LeafList("tagged", oper.Str, "Ports that carry the VLAN with a tag"),
		oper.LeafList("uplink", oper.Str),
		oper.LeafList("dual-mode", oper.Str, "Tagged ports that carry the VLAN without a tag"),
		oper.LeafList("mac-vlan", oper.Str),
		oper.Boolean("monitoring"),
	))

func vlans() oper.Area {
	return oper.Area{Name: "vlans", Schema: vlansModule, Every: 5 * time.Minute, Read: func(ctx context.Context, q oper.Shower, _ conf.Tree) (conf.Tree, []string, error) {
		text, err := ask(ctx, q, showVLAN)
		if err != nil {
			return nil, nil, err
		}
		var b builder
		return b.vlans(text), b.Skipped, nil
	}}

}

var (
	vlanTotal   = regexp.MustCompile(`^(Total|Maximum) PORT-VLAN entries: ([0-9]+)`)
	vlanHead    = regexp.MustCompile(`^PORT-VLAN ([0-9]+), Name (.*), Priority level([0-9]+), Spanning tree (\S+)`)
	vlanPorts   = regexp.MustCompile(`^\s*(\S+) Ports: (.*)$`)
	vlanModule  = regexp.MustCompile(`^\(U([0-9]+)/M([0-9]+)\)\s+(.*)$`)
	vlanMonitor = regexp.MustCompile(`^\s*Monitoring: (\S+)`)
)

const (
	vlanNoName = "[None]"
	vlanLegend = "Legend:"
)

// switchWords are how the switch says that something is on or off.
var switchWords = map[string]bool{"On": true, "Enabled": true, "Off": false, "Disabled": false}

// vlans reads "show vlan" of an ICX6430 and an ICX6610 stack on 08.0.30u.
// The ports of one module stand on a line, or on several where they are
// many:
//
//	PORT-VLAN 2, Name [None], Priority level0, Spanning tree On
//	 Untagged Ports: (U1/M1)   2
//	   Tagged Ports: (U1/M1)   1
//	   Tagged Ports: (U1/M3)   1   2
//	   Uplink Ports: None
//	 DualMode Ports: None
//	 Mac-Vlan Ports: None
//	     Monitoring: Disabled
func (b *builder) vlans(text string) conf.Tree {
	s := vlansRoot.Child(nodeVLAN)
	tree := conf.Tree{}
	var entries []conf.Tree
	var cur conf.Tree
	for _, l := range oper.Lines(text) {
		if m := vlanTotal.FindStringSubmatch(l); m != nil {
			b.Put(tree, vlansRoot, strings.ToLower(m[1]), m[2])
		} else if m := vlanHead.FindStringSubmatch(l); m != nil {
			cur = conf.Tree{}
			b.Put(cur, s, leafID, m[1])
			if _, ok := cur[leafID]; !ok {
				cur = nil
				continue
			}
			if m[2] != vlanNoName {
				cur[leafName] = m[2]
			}
			b.Put(cur, s, "priority", m[3])
			if on, ok := switchWords[m[4]]; ok {
				cur["spanning-tree"] = on
			}
			entries = append(entries, cur)
		} else if m := vlanMonitor.FindStringSubmatch(l); m != nil && cur != nil {
			if on, ok := switchWords[m[1]]; ok {
				cur["monitoring"] = on
			}
		} else if m := vlanPorts.FindStringSubmatch(l); m != nil && cur != nil && vlanMembers[m[1]] != "" {
			if oper.None(m[2]) {
				continue
			}
			module := vlanModule.FindStringSubmatch(m[2])
			if module == nil {
				b.Skip(showVLAN + ": " + l)
				continue
			}
			kind := vlanMembers[m[1]]
			ports, _ := cur[kind].([]string)
			for _, n := range strings.Fields(module[3]) {
				ports = append(ports, module[1]+"/"+module[2]+"/"+n)
			}
			cur[kind] = ports
		} else if l != "" && !strings.HasPrefix(l, vlanLegend) {
			b.Skip(showVLAN + ": " + l)
		}
	}
	if len(entries) > 0 {
		tree[nodeVLAN] = entries
	}
	return tree
}
