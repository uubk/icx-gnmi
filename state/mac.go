package state

import (
	"cmp"
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/oper"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
)

const showMACAddress = "show mac-address"

// portSeparator stands between the ports of a LAG an address is learned on.
const portSeparator = "*"

var macModule, macRoot = module("mac", "The MAC address table of a FastIron switch, as it reports it.",
	oper.Leaf("total-entries", oper.Uint32, "The entries the switch counts"),
	oper.Boolean("truncated", "The table holds more entries than are served"),
	oper.List("entry", "vlan mac", "Addresses per VLAN",
		oper.Leaf("vlan", oper.VLAN),
		oper.Leaf("mac", oper.MAC),
		oper.LeafList("port", oper.Str, "The port the address is on, or the ports of its LAG"),
		oper.Leaf("type", oper.Str, "dynamic or static, as printed in lower case"),
	))

func macTable(o Options) oper.Area {
	return oper.Area{Name: "mac", Schema: macModule, Every: time.Minute, Read: func(ctx context.Context, q oper.Shower, _ conf.Tree) (conf.Tree, []string, error) {
		text, err := ask(ctx, q, showMACAddress)
		if err != nil {
			return nil, nil, err
		}
		var b builder
		return b.macTable(text, o.MaxMACs), b.Skipped, nil
	}}

}

var (
	macTotal = regexp.MustCompile(`^Total active entries from all ports = ([0-9]+)`)
	macWord  = regexp.MustCompile(`^[0-9a-f]{4}\.[0-9a-f]{4}\.[0-9a-f]{4}$`)
)

// macHeader starts the head of the table, which the switch prints again
// every 21 entries.
const macHeader = "MAC-Address"

// macTable reads "show mac-address" of an ICX6430 and an ICX6610 on
// 08.0.30u, and serves at most limit entries, the lowest VLANs and
// addresses first:
//
//	Total active entries from all ports = 48
//	MAC-Address     Port                 Type          Index  VLAN
//	0200.0000.0001  1/3/4*2/3/5          Dynamic       31120  1243
func (b *builder) macTable(text string, limit int) conf.Tree {
	s := macRoot.Child("entry")
	tree := conf.Tree{"truncated": false}
	var entries []conf.Tree
	seen := map[string]bool{}
	for _, l := range oper.Lines(text) {
		f := strings.Fields(l)
		if m := macTotal.FindStringSubmatch(l); m != nil {
			b.Put(tree, macRoot, "total-entries", m[1])
			continue
		}
		if len(f) == 0 || f[0] == macHeader {
			continue
		}
		if len(f) < 4 || !macWord.MatchString(f[0]) {
			b.Skip(showMACAddress + ": " + l)
			continue
		}
		e := conf.Tree{"mac": f[0], "port": strings.Split(f[1], portSeparator), "type": strings.ToLower(f[2])}
		b.Put(e, s, "vlan", f[len(f)-1])
		vlan, ok := e["vlan"].(string)
		if !ok || seen[vlan+" "+f[0]] {
			continue
		}
		seen[vlan+" "+f[0]] = true
		entries = append(entries, e)
	}
	slices.SortFunc(entries, func(x, y conf.Tree) int {
		xv, _ := strconv.Atoi(x["vlan"].(string))
		yv, _ := strconv.Atoi(y["vlan"].(string))
		return cmp.Or(cmp.Compare(xv, yv), cmp.Compare(x["mac"].(string), y["mac"].(string)))
	})
	if len(entries) > limit {
		entries, tree["truncated"] = entries[:limit], true
	}
	if len(entries) > 0 {
		tree["entry"] = entries
	}
	return tree
}
