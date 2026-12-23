package state

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/oper"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
)

const (
	showNTP = "show ntp associations"
	showWho = "show who"

	nodeNTP     = "ntp-association"
	nodeSession = "session"
	leafLine    = "line"
)

var systemModule, systemRoot = module("system",
	"The time sources of a FastIron switch and who is logged in to it, as the switch reports them.",
	oper.List(nodeNTP, leafAddress, "The NTP servers and peers the switch knows",
		oper.Leaf(leafAddress, oper.Str),
		oper.Leaf("status", oper.Str, "synced, selected, candidate, outlier or falseticker; absent for none of them"),
		oper.Boolean("configured"),
		oper.Leaf("reference-clock", oper.Str),
		oper.Leaf("stratum", oper.Uint32),
		oper.Leaf("poll", oper.Uint32, "Seconds between two polls"),
		oper.Leaf("reach", oper.Str, "The last eight polls, a bit each, in octal"),
		oper.Leaf("delay", conf.Decimal(4), "Milliseconds"),
		oper.Leaf("offset", conf.Decimal(4), "Milliseconds"),
		oper.Leaf("dispersion", conf.Decimal(4), "Milliseconds"),
	),
	oper.List(nodeSession, leafLine, "The sessions that are established, the one that reads this among them",
		oper.Leaf(leafLine, oper.Str, "The kind and number of the line, like ssh-1"),
		oper.Leaf("type", oper.Str, "console, telnet or ssh"),
		oper.Leaf(leafID, oper.Uint32),
		oper.Leaf("direction", oper.Str, "inbound or outbound"),
		oper.Leaf("user", oper.Str),
		oper.Leaf(leafAddress, oper.Str, "The address of the client"),
		oper.Leaf("privilege", oper.Str),
		oper.Leaf("vrf-name", oper.Str),
		oper.Boolean("own", "The session that reads the state"),
	))

func system() oper.Area {
	return oper.Area{Name: "system", Schema: systemModule, Every: time.Minute, Read: func(ctx context.Context, q oper.Shower, _ conf.Tree) (conf.Tree, []string, error) {
		var b builder
		tree := conf.Tree{}
		err := b.parts(ctx, q,
			oper.Part{Command: showNTP, Read: func(text string) {
				if entries := b.ntp(text); len(entries) > 0 {
					tree[nodeNTP] = entries
				}
			}},
			oper.Part{Command: showWho, Read: func(text string) {
				if entries := b.who(text); len(entries) > 0 {
					tree[nodeSession] = entries
				}
			}})
		if err != nil {
			return nil, nil, err
		}
		return tree, b.Skipped, nil
	}}

}

// ntpMarks are the marks before an association, by what they tell.
var ntpMarks = map[byte]string{'*': "synced", '#': "selected", '+': "candidate", '-': "outlier", 'x': "falseticker"}

const (
	// ntpMarkBytes are what may stand before the address of an association.
	ntpMarkBytes  = " *#+-x~"
	ntpConfigured = '~'
	ntpHeader     = "address"
	// ntpLegend is in the line that explains the marks.
	ntpLegend = "falseticker"
)

// ntp reads "show ntp associations" of an ICX6430 and an ICX6610 on
// 08.0.30u; "when", the seconds since the last answer, is not served.
//
//	   address         ref clock      st  when  poll reach  delay   offset  disp
//	*~198.18.97.15    PPS              1    58    64   377  0.994   0.0076  3.998
//	* synced, # selected, + candidate, - outlayer, x falseticker, ~ configured
func (b *builder) ntp(text string) []conf.Tree {
	s := systemRoot.Child(nodeNTP)
	var entries []conf.Tree
	for _, l := range oper.Lines(text) {
		if strings.TrimSpace(l) == "" || strings.HasPrefix(strings.TrimSpace(l), ntpHeader) || strings.Contains(l, ntpLegend) {
			continue
		}
		e := conf.Tree{"configured": false}
		i := 0
		for ; i < len(l) && strings.IndexByte(ntpMarkBytes, l[i]) >= 0; i++ {
			if l[i] == ntpConfigured {
				e["configured"] = true
			} else if status, ok := ntpMarks[l[i]]; ok {
				e["status"] = status
			}
		}
		f := strings.Fields(l[i:])
		if len(f) != 9 || oper.Entry(entries, leafAddress, f[0]) != nil {
			b.Skip(showNTP + ": " + l)
			continue
		}
		e[leafAddress], e["reference-clock"], e["reach"] = f[0], f[1], f[5]
		b.Put(e, s, "stratum", f[2])
		b.Put(e, s, "poll", f[4])
		b.Put(e, s, "delay", f[6])
		b.Put(e, s, "offset", f[7])
		b.Put(e, s, "dispersion", f[8])
		entries = append(entries, e)
	}
	return entries
}

var (
	// whoSection heads the lines of a kind: "Console connections (by unit
	// number):", "SSH connections (inbound):", "SSH connection (outbound):".
	whoSection = regexp.MustCompile(`^(Console|Telnet|SSH) connections?(?: \(([a-z]+)[^)]*\))?:`)
	whoLine    = regexp.MustCompile(`^\s*([0-9]+)\s+(\S.*)$`)
	whoVRF     = regexp.MustCompile(`^using vrf (\S+?)\.?$`)
)

const (
	whoEstablished = "established"
	whoOwn         = "you are connecting to this session"
	whoIdle        = " in idle"
	whoStatus      = " status: "
	// whoDefaultVRF is how the switch names the default routing instance.
	whoDefaultVRF = "default-vrf"
)

// whoItems are the items of an established line, by the leaf they are.
var whoItems = map[string]string{"user is ": "user", "client ip address ": leafAddress, "privilege ": "privilege"}

// whoDirections are the directions a section names.
var whoDirections = map[string]bool{"inbound": true, "outbound": true}

// who reads "show who" of an ICX6430 and an ICX6610 stack on 08.0.30u,
// of which it takes the lines that are established:
//
//	SSH connections (inbound):
//	 1	established, client ip address 192.0.2.210, server hostkey RSA, user is root, privilege super-user
//		using vrf blue.
//		you are connecting to this session
//	 2	closed
func (b *builder) who(text string) []conf.Tree {
	s := systemRoot.Child(nodeSession)
	var entries []conf.Tree
	var kind, direction string
	var cur conf.Tree
	for _, l := range oper.Lines(text) {
		trimmed := strings.TrimSpace(l)
		if m := whoSection.FindStringSubmatch(l); m != nil {
			kind, direction, cur = strings.ToLower(m[1]), "", nil
			if whoDirections[m[2]] {
				direction = m[2]
			}
		} else if m := whoLine.FindStringSubmatch(l); m != nil && kind != "" {
			cur = nil
			items := strings.Split(m[2], ", ")
			if items[0] != whoEstablished {
				continue
			}
			cur = conf.Tree{leafLine: kind + "-" + m[1], "type": kind, "own": false}
			b.Put(cur, s, leafID, m[1])
			if direction != "" {
				cur["direction"] = direction
			}
			for _, item := range items[1:] {
				for prefix, name := range whoItems {
					if v, ok := strings.CutPrefix(item, prefix); ok {
						cur[name] = v
					}
				}
			}
			entries = append(entries, cur)
		} else if m := whoVRF.FindStringSubmatch(trimmed); m != nil && cur != nil {
			cur["vrf-name"] = m[1]
			if m[1] == whoDefaultVRF {
				cur["vrf-name"] = defaultVRF
			}
		} else if trimmed == whoOwn && cur != nil {
			cur["own"] = true
		} else if trimmed != "" && !strings.HasSuffix(trimmed, whoIdle) && !strings.Contains(l, whoStatus) && !strings.HasSuffix(trimmed, ":") {
			b.Skip(showWho + ": " + l)
		}
	}
	return entries
}
