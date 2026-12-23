package state

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"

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
	leaf("interval", uint32T, "Milliseconds between two packets"),
	list(nodeEntry, leafName, "The ports and VLANs loop detection runs on",
		leaf(leafName, str),
		leaf("status", str, "As printed, like untag, FORWARDING"),
		leaf("error-disables", counter, "How often the port was disabled for a loop"),
		leaf("sent-packets", counter),
		leaf("received-packets", counter),
	))

func loopDetection() Area {
	return Area{Name: "loop-detection", Schema: loopModule, Every: time.Minute, Read: func(ctx context.Context, q Shower, _ conf.Tree) (conf.Tree, []string, error) {
		text, err := ask(ctx, q, showLoopDetection)
		if err != nil {
			return nil, nil, err
		}
		if strings.Contains(text, loopDetectionOff) {
			return nil, nil, errUnconfigured
		}
		var b builder
		return b.loopDetection(text), b.skipped, nil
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
	for _, l := range lines(text) {
		if m := loopInterval.FindStringSubmatch(l); m != nil {
			if tenths, err := strconv.Atoi(m[1]); err == nil {
				b.put(tree, loopRoot, "interval", strconv.Itoa(tenths*100))
			}
		} else if m := loopRow.FindStringSubmatch(l); m != nil && entry(entries, leafName, m[1]) == nil {
			e := conf.Tree{leafName: m[1], "status": m[2]}
			b.put(e, s, "error-disables", m[3])
			b.put(e, s, "sent-packets", m[4])
			b.put(e, s, "received-packets", m[5])
			entries = append(entries, e)
		} else if l != "" && !strings.HasPrefix(l, loopHeader) {
			b.skip(showLoopDetection + ": " + l)
		}
	}
	if len(entries) > 0 {
		tree[nodeEntry] = entries
	}
	return tree
}
