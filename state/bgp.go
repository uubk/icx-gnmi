package state

import (
	"cmp"
	"context"
	"errors"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/oper"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
)

const (
	nodeFamily   = "family"
	nodeVRF      = "vrf"
	nodeStats    = "message-stats"
	leafAddress  = "address"
	leafBGPState = "bgp-state"
	leafUpEpoch  = "bgp-timer-up-established-epoch"

	bgpEstablished = "Established"
	// bgpNoNeighbors is what the ICX6610 on 08.0.30u prints for the
	// neighbours of an instance without any.
	bgpNoNeighbors = "No BGP neighbors are configured"
)

// prefixCounters are the counts of prefixes of a neighbour in one address
// family, in the order a summary prints them.
var prefixCounters = []string{"accepted-prefix-counter", "filtered-prefix-counter", "sent-prefix-counter", "to-send-prefix-counter"}

// copyLeaves sets in dst the leaves of src that it holds.
func copyLeaves(dst, src conf.Tree, names ...string) {
	for _, name := range names {
		if v, ok := src[name]; ok {
			dst[name] = v
		}
	}
}

// bgpFamilies are the address families, by the word of their commands.
var bgpFamilies = []struct{ word, name string }{{"ip", "ipv4_unicast"}, {"ipv6", "ipv6_unicast"}}

// bgpInstance are the nodes of one routing instance. The leaves have the
// names vyos-bgp-oper gives them where FastIron tells the same.
func bgpInstance() []any {
	return []any{
		oper.List(nodeFamily, leafName, "Address families: ipv4_unicast, ipv6_unicast",
			oper.Join([]any{oper.Leaf(leafName, oper.Str)},
				oper.Leaves(oper.Str, "router-id", "vrf-name"),
				oper.Leaves(oper.Uint32, "as", "rib-count", "peer-count", "failed-peers", "displayed-peers", "total-peers"))...),
		oper.List(nodeNeighbor, leafAddress, "Neighbours by their address",
			oper.Join([]any{oper.Leaf(leafAddress, oper.Str)},
				oper.Leaves(oper.Str, "neighbor-addr", leafBGPState, "remote-router-id", "local-router-id", "last-reset-due-to", "host-local", "host-foreign"),
				[]any{oper.Boolean("nbr-external-link")},
				oper.Leaves(oper.Uint32, "remote-as", "local-as", leafUpEpoch, "bgp-timer-hold-time-msecs",
					"bgp-timer-keep-alive-interval-msecs", "port-local", "port-foreign"),
				[]any{
					oper.Container(nodeStats, oper.Leaves(oper.Counter, "opens-sent", "opens-recv", "notifications-sent", "notifications-recv",
						"updates-sent", "updates-recv", "keepalives-sent", "keepalives-recv",
						"route-refresh-sent", "route-refresh-recv", "total-sent", "total-recv")...),
					oper.List(nodeFamily, leafName, "Address families of the neighbour",
						oper.Join([]any{oper.Leaf(leafName, oper.Str)},
							oper.Leaves(oper.Uint32, prefixCounters...))...),
				})...),
	}
}

var bgpModule, bgpRoot = module("bgp",
	"BGP of a FastIron switch, as it reports it: the default routing instance at the top, every VRF below vrf.",
	append(bgpInstance(), oper.List(nodeVRF, leafName, "VRFs that run BGP", append([]any{oper.Leaf(leafName, oper.Str)}, bgpInstance()...)...))...)

func bgp(o Options) oper.Area {
	return oper.Area{Name: "bgp", Schema: bgpModule, Every: time.Minute, Read: func(ctx context.Context, q oper.Shower, prev conf.Tree) (conf.Tree, []string, error) {
		return readBGP(ctx, q, prev, o.now())
	}}

}

// readBGP reads the default instance, then every active VRF. A switch that
// does not know the command has no BGP; one that refuses it runs none.
func readBGP(ctx context.Context, q oper.Shower, prev conf.Tree, now time.Time) (conf.Tree, []string, error) {
	var b builder
	tree, err := b.bgpInstance(ctx, q, "", prev, now)
	var refused *oper.Refusal
	switch {
	case errors.Is(err, oper.ErrUnsupported):
		return nil, nil, err
	case errors.As(err, &refused):
		return nil, nil, errors.Join(oper.ErrUnconfigured, err)
	case err != nil:
		return nil, nil, err
	}
	all, err := vrfs(ctx, q)
	if err != nil {
		return nil, nil, err
	}
	old, _ := prev[nodeVRF].([]conf.Tree)
	var entries []conf.Tree
	for _, v := range all {
		inst, err := b.bgpInstance(ctx, q, v.name, oper.Entry(old, leafName, v.name), now)
		if errors.As(err, &refused) {
			// The VRF runs no BGP.
			continue
		}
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

// bgpCommand is the command that shows what of the address family word in
// the VRF, the default one when empty.
func bgpCommand(word, vrf, what string) string {
	if vrf != "" {
		return "show " + word + " bgp vrf " + vrf + " " + what
	}
	return "show " + word + " bgp " + what
}

// bgpInstance reads the families and neighbours of one routing instance. A
// refusal of the first family is returned; one of the second leaves it out.
func (b *builder) bgpInstance(ctx context.Context, q oper.Shower, vrf string, prev conf.Tree, now time.Time) (conf.Tree, error) {
	var families, neighbors []conf.Tree
	for i, fam := range bgpFamilies {
		text, err := ask(ctx, q, bgpCommand(fam.word, vrf, "summary"))
		var refused *oper.Refusal
		if errors.As(err, &refused) && i > 0 {
			continue
		}
		if err != nil {
			return nil, err
		}
		family, rows := b.bgpSummary(text)
		if family == nil {
			continue
		}
		family[leafName], family["vrf-name"] = fam.name, cmp.Or(vrf, defaultVRF)
		families = append(families, family)
		if len(rows) == 0 {
			continue
		}
		if text, err = ask(ctx, q, bgpCommand(fam.word, vrf, "neighbors")); err != nil && !errors.As(err, &refused) {
			return nil, err
		}
		detail := b.bgpNeighbors(text)
		for _, row := range rows {
			addr := row[leafAddress].(string)
			n := oper.Entry(neighbors, leafAddress, addr)
			if n == nil {
				if n = oper.Entry(detail, leafAddress, addr); n == nil {
					n = conf.Tree{leafAddress: addr, "neighbor-addr": addr}
					copyLeaves(n, row, "remote-as", leafBGPState)
				}
				for _, name := range []string{"as", "router-id"} {
					if v, ok := family[name]; ok {
						n["local-"+name] = v
					}
				}
				neighbors = append(neighbors, n)
			}
			counts := conf.Tree{leafName: fam.name}
			copyLeaves(counts, row, prefixCounters...)
			held, _ := n[nodeFamily].([]conf.Tree)
			n[nodeFamily] = append(held, counts)
		}
	}
	old, _ := prev[nodeNeighbor].([]conf.Tree)
	for _, n := range neighbors {
		up, _ := n[upFor].(time.Duration)
		delete(n, upFor)
		if n[leafBGPState] != bgpEstablished || up == 0 {
			continue
		}
		n[leafUpEpoch] = oper.SteadyEpoch(now, up, oper.Entry(old, leafAddress, n[leafAddress].(string))[leafUpEpoch])
	}
	slices.SortStableFunc(neighbors, func(x, y conf.Tree) int {
		return compareAddresses(x[leafAddress].(string), y[leafAddress].(string))
	})
	tree := conf.Tree{}
	if len(families) > 0 {
		tree[nodeFamily] = families
	}
	if len(neighbors) > 0 {
		tree[nodeNeighbor] = neighbors
	}
	return tree, nil
}

// upFor is where a neighbour read from the switch holds how long its
// session is in its state, until the time it came up is worked out.
const upFor = " up"

// compareAddresses orders IP addresses by value, IPv4 first, and what is
// no address as text after them.
func compareAddresses(x, y string) int {
	a, errA := netip.ParseAddr(x)
	b, errB := netip.ParseAddr(y)
	switch {
	case errA == nil && errB == nil:
		return a.Compare(b)
	case errA == nil:
		return -1
	case errB == nil:
		return 1
	}
	return cmp.Compare(x, y)
}

var (
	summaryRouter    = regexp.MustCompile(`Router ID: (\S+)\s+Local AS Number: ([0-9]+)`)
	summaryNeighbors = regexp.MustCompile(`Number of Neighbors Configured: ([0-9]+), UP: ([0-9]+)`)
	summaryRoutes    = regexp.MustCompile(`Number of Routes Installed: ([0-9]+)`)
)

// summaryHeader starts the head of the table of neighbours in a summary.
const summaryHeader = "Neighbor Address"

// summaryStates are the states of a session as a summary abbreviates them;
// only ESTAB and CONN were seen.
var summaryStates = map[string]string{
	"ESTAB": bgpEstablished, "CONN": "Connect", "ACTIV": "Active", "IDLE": "Idle", "OPENS": "OpenSent", "OPENC": "OpenConfirm",
}

// bgpSummary reads "show ip bgp summary" of an ICX6610 on 08.0.30u: the
// family, nil when the text is no summary, and a row per neighbour.
//
//	Router ID: 192.0.2.1   Local AS Number: 64496
//	Number of Neighbors Configured: 13, UP: 11
//	Number of Routes Installed: 75, Uses 6450 bytes
//	Neighbor Address  AS#         State   Time          Rt:Accepted Filtered Sent     ToSend
//	192.0.2.112       64500       ESTAB   2d21h 8m      11          0        24       0
func (b *builder) bgpSummary(text string) (family conf.Tree, rows []conf.Tree) {
	s := bgpRoot.Child(nodeFamily)
	table := false
	configured, up := 0, 0
	for _, l := range oper.Lines(text) {
		f := strings.Fields(l)
		switch {
		case len(f) == 0:
		case table:
			// The time may hold a blank: the last four words are the counts.
			if len(f) < 8 {
				b.Skip("bgp summary: " + l)
				continue
			}
			state, ok := summaryStates[f[2]]
			if !ok {
				state = f[2]
			}
			row := conf.Tree{leafAddress: f[0], leafBGPState: state}
			n := bgpRoot.Child(nodeNeighbor)
			b.Put(row, n, "remote-as", f[1])
			counts := f[len(f)-4:]
			for i, name := range prefixCounters {
				b.Put(row, n.Child(nodeFamily), name, counts[i])
			}
			rows = append(rows, row)
		case strings.HasPrefix(strings.TrimSpace(l), summaryHeader):
			table = true
		default:
			if m := summaryRouter.FindStringSubmatch(l); m != nil {
				family = conf.Tree{"router-id": m[1]}
				b.Put(family, s, "as", m[2])
			} else if m := summaryNeighbors.FindStringSubmatch(l); m != nil && family != nil {
				configured, _ = strconv.Atoi(m[1])
				up, _ = strconv.Atoi(m[2])
				b.Put(family, s, "peer-count", m[1])
				b.Put(family, s, "total-peers", m[1])
				b.Put(family, s, "failed-peers", strconv.Itoa(max(configured-up, 0)))
			} else if m := summaryRoutes.FindStringSubmatch(l); m != nil && family != nil {
				b.Put(family, s, "rib-count", m[1])
			}
		}
	}
	if family != nil {
		family["displayed-peers"] = strconv.Itoa(len(rows))
	}
	return family, rows
}

var (
	neighborHead  = regexp.MustCompile(`^[0-9]+\s+IP Address: (\S+), AS: ([0-9]+) \((\w+)\), RouterID: ([^,\s]+)`)
	neighborState = regexp.MustCompile(`^State: (\S+), Time: (\S+), KeepAliveTime: ([0-9]+), HoldTime: ([0-9]+)`)
	neighborSent  = regexp.MustCompile(`^(Sent|Received)\s*:\s+([0-9]+)\s+([0-9]+)\s+([0-9]+)\s+([0-9]+)\s+([0-9]+)$`)
	neighborReset = regexp.MustCompile(`^Last Connection Reset Reason:\s*(.*)$`)
	neighborHost  = regexp.MustCompile(`^(Local|Remote) host:\s+(\S+), (?:Local|Remote)\s+Port: ([0-9]+)`)
	// neighborTime is how long a session is in its state: "6d21h41m4s".
	neighborTime = regexp.MustCompile(`^(?:([0-9]+)d)?(?:([0-9]+)h)?(?:([0-9]+)m)?(?:([0-9]+)s)?$`)
)

// neighborStates are the states of a session as the switch prints them, by
// the name FRR gives them; only ESTABLISHED and CONNECT were seen.
var neighborStates = map[string]string{
	"ESTABLISHED": bgpEstablished, "CONNECT": "Connect", "ACTIVE": "Active", "IDLE": "Idle",
	"OPEN_SENT": "OpenSent", "OPENSENT": "OpenSent", "OPEN_CONFIRM": "OpenConfirm", "OPENCONFIRM": "OpenConfirm",
}

// externalLink is how the switch marks a neighbour of another AS.
const externalLink = "EBGP"

// messageKinds are the columns of the table of messages, by the word of
// their counters.
var messageKinds = []string{"opens", "updates", "keepalives", "notifications", "route-refresh"}

// bgpNeighbors reads "show ip bgp neighbors" of an ICX6610 on 08.0.30u,
// of which it takes, per neighbour:
//
//	1   IP Address: 192.0.2.4, AS: 64500 (EBGP), RouterID: 203.0.113.4, VRF: blue
//	    State: ESTABLISHED, Time: 6d21h41m4s, KeepAliveTime: 30, HoldTime: 90
//	    Messages:    Open    Update  KeepAlive Notification Refresh-Req
//	       Sent    : 2       75      262659    0            0
//	       Received: 2       171     259607    0            0
//	    Last Connection Reset Reason:TCP Connection Closed by Remote
//	       Local host:  192.0.2.1, Local  Port: 8140
//	       Remote host: 192.0.2.4, Remote Port: 179
func (b *builder) bgpNeighbors(text string) []conf.Tree {
	if strings.Contains(text, bgpNoNeighbors) {
		return nil
	}
	s := bgpRoot.Child(nodeNeighbor)
	var entries []conf.Tree
	var cur conf.Tree
	for _, l := range oper.Lines(text) {
		if m := neighborHead.FindStringSubmatch(l); m != nil {
			cur = conf.Tree{leafAddress: m[1], "neighbor-addr": m[1], "nbr-external-link": m[3] == externalLink, "remote-router-id": m[4]}
			b.Put(cur, s, "remote-as", m[2])
			entries = append(entries, cur)
			continue
		}
		l = strings.TrimSpace(l)
		if cur == nil {
			continue
		}
		if m := neighborState.FindStringSubmatch(l); m != nil {
			state, ok := neighborStates[m[1]]
			if !ok {
				state = m[1]
			}
			cur[leafBGPState] = state
			if d, ok := neighborDuration(m[2]); ok {
				cur[upFor] = d
			}
			b.Put(cur, s, "bgp-timer-keep-alive-interval-msecs", m[3]+"000")
			b.Put(cur, s, "bgp-timer-hold-time-msecs", m[4]+"000")
		} else if m := neighborSent.FindStringSubmatch(l); m != nil {
			stats, _ := cur[nodeStats].(conf.Tree)
			if stats == nil {
				stats = conf.Tree{}
				cur[nodeStats] = stats
			}
			suffix := map[string]string{"Sent": "-sent", "Received": "-recv"}[m[1]]
			total := uint64(0)
			for i, kind := range messageKinds {
				b.Put(stats, s.Child(nodeStats), kind+suffix, m[i+2])
				n, _ := strconv.ParseUint(m[i+2], 10, 64)
				total += n
			}
			stats["total"+suffix] = strconv.FormatUint(total, 10)
		} else if m := neighborReset.FindStringSubmatch(l); m != nil {
			if m[1] != "" {
				cur["last-reset-due-to"] = m[1]
			}
		} else if m := neighborHost.FindStringSubmatch(l); m != nil {
			side := map[string]string{"Local": "local", "Remote": "foreign"}[m[1]]
			cur["host-"+side] = m[2]
			b.Put(cur, s, "port-"+side, m[3])
		}
	}
	return entries
}

func neighborDuration(s string) (time.Duration, bool) {
	m := neighborTime.FindStringSubmatch(s)
	if m == nil || s == "" {
		return 0, false
	}
	var d time.Duration
	for i, unit := range []time.Duration{24 * time.Hour, time.Hour, time.Minute, time.Second} {
		n, _ := strconv.Atoi(m[i+1])
		d += time.Duration(n) * unit
	}
	return d, true
}
