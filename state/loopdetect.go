package state

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/oper"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
)

const (
	showLoopDetection = "show loop-detection status"
	// loopDetectionOff is in what a switch without loop detection answers:
	// "loop detection is not configured on any port or vlan".
	loopDetectionOff = "is not configured"
)

var loopModule, loopRoot = module("loop-detection",
	"Loop detection of a FastIron switch, as it reports it.",
	oper.Leaf("interval", oper.Uint32, "Milliseconds between two packets"),
	oper.List(nodeEntry, leafName, "The ports and VLANs loop detection runs on",
		oper.Leaf(leafName, oper.Str),
		oper.Leaf("status", oper.Str, "As printed, like untag, FORWARDING"),
		oper.Leaf("error-disables", oper.Counter, "How often the port was disabled for a loop"),
		oper.Leaf("sent-packets", oper.Counter),
		oper.Leaf("received-packets", oper.Counter),
	))

func loopDetection() oper.Area {
	return oper.Area{Name: "loop-detection", Schema: loopModule, Every: time.Minute, Read: func(ctx context.Context, q oper.Shower, _ conf.Tree) (conf.Tree, []string, error) {
		text, err := ask(ctx, q, showLoopDetection)
		if err != nil {
			return nil, nil, err
		}
		if strings.Contains(text, loopDetectionOff) {
			return nil, nil, oper.ErrUnconfigured
		}
		var b builder
		return b.loopDetection(text), b.Skipped, nil
	}}

}

var (
	// loopInterval is the first line: "loop detection packets interval: 10
	// (unit 0.1 sec)".
	loopInterval = regexp.MustCompile(`^loop detection packets interval: ([0-9]+) \(unit 0\.1 sec\)`)
	loopRow      = regexp.MustCompile(`^[0-9]+\s+(\S+)\s+(\S.*?)\s+([0-9]+)\s+([0-9]+)\s+([0-9]+)$`)
)

// loopHeader starts the head of the table.
const loopHeader = "index "

// loopDetection reads "show loop-detection status" of an ICX6430 on
// 08.0.30u, with loop detection on ports; no switch ran it on a VLAN.
//
//	loop detection packets interval: 10 (unit 0.1 sec)
//	index port/vlan  status                         # errdis  sent-pkts recv-pkts
//	1     1/1/1      tagged, UP                     0         7304436   0
func (b *builder) loopDetection(text string) conf.Tree {
	s := loopRoot.Child(nodeEntry)
	tree := conf.Tree{}
	var entries []conf.Tree
	for _, l := range oper.Lines(text) {
		if m := loopInterval.FindStringSubmatch(l); m != nil {
			if tenths, err := strconv.Atoi(m[1]); err == nil {
				b.Put(tree, loopRoot, "interval", strconv.Itoa(tenths*100))
			}
		} else if m := loopRow.FindStringSubmatch(l); m != nil && oper.Entry(entries, leafName, m[1]) == nil {
			e := conf.Tree{leafName: m[1], "status": m[2]}
			b.Put(e, s, "error-disables", m[3])
			b.Put(e, s, "sent-packets", m[4])
			b.Put(e, s, "received-packets", m[5])
			entries = append(entries, e)
		} else if l != "" && !strings.HasPrefix(l, loopHeader) {
			b.Skip(showLoopDetection + ": " + l)
		}
	}
	if len(entries) > 0 {
		tree[nodeEntry] = entries
	}
	return tree
}
