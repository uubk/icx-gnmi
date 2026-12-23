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
	nodeRoute   = "route"
	nodeEntry   = "entry"
	nodeNextHop = "next-hop"
	nodeSummary = "summary"

	leafRoutesTotal  = "routes-total"
	leafTableOmitted = "table-omitted"
	leafPrefix       = "prefix"
	leafProtocol     = "protocol"

	// routeDirect and routeDrop are what "show ip route" prints for the
	// gateway of a connected route and the port of one that drops.
	routeDirect = "DIRECT"
	routeDrop   = "drop"
)

// routeNodes are the nodes of one routing instance. The leaves have the
// names vyos-routes-oper gives them where FastIron tells the same.
func routeNodes() []any {
	return []any{
		oper.List(nodeFamily, leafName, "Address families: inet, inet6",
			oper.Leaf(leafName, oper.Str),
			oper.Leaf(leafRoutesTotal, oper.Uint32),
			oper.Boolean(leafTableOmitted, "The table has more routes than are read, or none is read: only the counts are served"),
			oper.List(nodeSummary, "type", "Numbers of routes by where they come from; of the default instance only",
				oper.Leaf("type", oper.Str),
				oper.Leaf("rib", oper.Uint32)),
			oper.List(nodeRoute, leafPrefix, "Prefixes; absent when table-omitted is set",
				oper.Leaf(leafPrefix, oper.Str),
				oper.List(nodeEntry, leafProtocol, "The route to the prefix by its protocol: bgp, connected, ospf, rip, static, isis, local",
					oper.Leaf(leafProtocol, oper.Str),
					oper.Leaf("code", oper.Str, "The type as printed, like Be for a route of eBGP"),
					oper.Leaf("distance", oper.Uint32),
					oper.Leaf("metric", oper.Uint32),
					oper.Leaf("vrf-name", oper.Str),
					oper.Leaf("uptime", oper.Str, "How long the route is there, as printed"),
					oper.List(nodeNextHop, "index", "Next hops by their position in the switch's list, from 0",
						oper.Leaf("index", oper.Uint32),
						oper.Leaf("ip", oper.Str),
						oper.Leaf("interface-name", oper.Str),
						oper.Boolean("directly-connected"),
						oper.Boolean("blackhole")))),
		),
	}
}

var routesModule, routesRoot = module("routes",
	"The routing tables of a FastIron router image, as it reports them: the default routing instance at the top, every VRF below vrf.",
	append(routeNodes(), oper.List(nodeVRF, leafName, "VRFs", append([]any{oper.Leaf(leafName, oper.Str)}, routeNodes()...)...))...)

func routes(o Options) oper.Area {
	return oper.Area{Name: "routes", Schema: routesModule, Every: time.Minute, Read: func(ctx context.Context, q oper.Shower, _ conf.Tree) (conf.Tree, []string, error) {
		return readRoutes(ctx, q, o.MaxRoutes)
	}}

}

// routeFamilies are the address families, by the word of their commands.
var routeFamilies = []struct{ word, name string }{{"ip", familyInet}, {"ipv6", familyInet6}}

func routeCommand(word, vrf string) string {
	if vrf != "" {
		return "show " + word + " route vrf " + vrf
	}
	return "show " + word + " route"
}

// summaryCommand shows how many routes the default instance has.
func summaryCommand(word string) string { return "show " + word + " route summary" }

// readRoutes reads, for each instance and family, the number of routes and
// then the table, where it has at most limit of them. The number of the
// default instance is that of the summary, that of a VRF the one "show
// vrf" tells. A switch image knows no "show ip route".
func readRoutes(ctx context.Context, q oper.Shower, limit int) (conf.Tree, []string, error) {
	var b builder
	tree := conf.Tree{}
	var families []conf.Tree
	for i, fam := range routeFamilies {
		text, err := ask(ctx, q, summaryCommand(fam.word))
		var refused *oper.Refusal
		family := conf.Tree{leafName: fam.name}
		count := -1
		switch {
		case errors.Is(err, oper.ErrUnsupported) && i == 0:
			return nil, nil, err
		case errors.Is(err, oper.ErrUnsupported):
			// Without a summary the table itself tells its size.
		case errors.As(err, &refused):
			b.Skip(refused.Error())
			continue
		case err != nil:
			return nil, nil, err
		default:
			count = b.routeSummary(family, text)
		}
		if err := b.routeTable(ctx, q, family, fam.word, "", count, limit); err != nil {
			return nil, nil, err
		}
		families = append(families, family)
	}
	if len(families) > 0 {
		tree[nodeFamily] = families
	}
	all, err := vrfs(ctx, q)
	if err != nil {
		return nil, nil, err
	}
	var entries []conf.Tree
	for _, v := range all {
		inst := conf.Tree{leafName: v.name}
		families = nil
		for _, fam := range routeFamilies {
			count := v.routes4
			if fam.name == familyInet6 {
				count = v.routes6
			}
			if fam.name == familyInet && !v.v4 || fam.name == familyInet6 && !v.v6 {
				continue
			}
			family := conf.Tree{leafName: fam.name}
			if err := b.routeTable(ctx, q, family, fam.word, v.name, count, limit); err != nil {
				return nil, nil, err
			}
			families = append(families, family)
		}
		if len(families) > 0 {
			inst[nodeFamily] = families
			entries = append(entries, inst)
		}
	}
	if len(entries) > 0 {
		tree[nodeVRF] = entries
	}
	return tree, b.Skipped, nil
}

var (
	// summaryTotal heads a summary, "IP Routing Table - 2 entries:", and the
	// table of IPv6, "IPv6 Routing Table - 13 entries:".
	summaryTotal = regexp.MustCompile(`^IP(?:v6)? Routing Table - ([0-9]+) entries`)
	// summaryCount is a number of the second line of a summary: "1
	// connected, 1 static, 0 RIP, 0 OSPF, 0 BGP".
	summaryCount = regexp.MustCompile(`([0-9]+) ([A-Za-z]+)`)
	routeTotal   = regexp.MustCompile(`^Total number of IP routes: ([0-9]+)`)
)

// routeSummary reads "show ip route summary" of an ICX6610 on 08.0.30u
// into the family, and returns the number of routes, -1 when it tells
// none. No switch printed the summary of IPv6.
//
//	IP Routing Table - 2 entries:
//	  1 connected, 1 static, 0 RIP, 0 OSPF, 0 BGP
//	  Number of prefixes:
//	  /0: 1 /24: 1
//	Nexthop Table Entry - 2 entries
func (b *builder) routeSummary(family conf.Tree, text string) int {
	s := routesRoot.Child(nodeFamily)
	count := -1
	all := oper.Lines(text)
	for i, l := range all {
		m := summaryTotal.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		b.Put(family, s, leafRoutesTotal, m[1])
		count, _ = strconv.Atoi(m[1])
		if i+1 == len(all) {
			break
		}
		var types []conf.Tree
		for _, c := range summaryCount.FindAllStringSubmatch(all[i+1], -1) {
			e := conf.Tree{"type": strings.ToLower(c[2])}
			b.Put(e, s.Child(nodeSummary), "rib", c[1])
			types = append(types, e)
		}
		if len(types) > 0 {
			family[nodeSummary] = types
		}
		break
	}
	if count < 0 {
		b.Skip("route summary without a number of routes")
	}
	return count
}

// routeTable reads the table of a family of the VRF into family, unless
// count, the number of routes when it is known, or the table itself is
// beyond limit.
func (b *builder) routeTable(ctx context.Context, q oper.Shower, family conf.Tree, word, vrf string, count, limit int) error {
	s := routesRoot.Child(nodeFamily)
	if count >= 0 {
		b.Put(family, s, leafRoutesTotal, strconv.Itoa(count))
	}
	family[leafTableOmitted] = true
	if limit == 0 || count > limit {
		return nil
	}
	text, ok, err := b.answer(ctx, q, routeCommand(word, vrf))
	if err != nil || !ok {
		return err
	}
	var found []conf.Tree
	total := ""
	if word == routeFamilies[0].word {
		found, total = b.routes4(text, cmp.Or(vrf, defaultVRF))
	} else {
		found, total = b.routes6(text, cmp.Or(vrf, defaultVRF))
	}
	b.Put(family, s, leafRoutesTotal, total)
	if _, ok := family[leafRoutesTotal]; !ok {
		family[leafRoutesTotal] = strconv.Itoa(len(found))
	}
	if len(found) > limit {
		return nil
	}
	family[leafTableOmitted] = false
	slices.SortStableFunc(found, func(x, y conf.Tree) int { return comparePrefixes(x[leafPrefix].(string), y[leafPrefix].(string)) })
	if len(found) > 0 {
		family[nodeRoute] = found
	}
	return nil
}

// comparePrefixes orders prefixes by address and length, and what is no
// prefix as text after them.
func comparePrefixes(x, y string) int {
	a, errA := netip.ParsePrefix(x)
	b, errB := netip.ParsePrefix(y)
	switch {
	case errA == nil && errB == nil:
		return cmp.Or(a.Addr().Compare(b.Addr()), cmp.Compare(a.Bits(), b.Bits()))
	case errA == nil:
		return -1
	case errB == nil:
		return 1
	}
	return cmp.Compare(x, y)
}

// routeProtocols are the protocols by the first letter of the type of a
// route, named as FRR names them.
var routeProtocols = map[byte]string{
	'B': "bgp", 'C': "connected", 'D': "connected", 'I': "isis", 'L': "local", 'O': "ospf", 'R': "rip", 'S': "static",
}

// routeCost is the distance and metric of a route: "20/0".
var routeCost = regexp.MustCompile(`^([0-9]+)/([0-9]+)$`)

// routeHop is one next hop of a route as the tables print it.
type routeHop struct {
	prefix, code, gateway, port, distance, metric, uptime string
}

// addRoute adds a hop to the routes: to the entry of its prefix and
// protocol where there is one, as a further next hop.
func (b *builder) addRoute(found []conf.Tree, h routeHop, vrf string) []conf.Tree {
	s := routesRoot.Child(nodeFamily).Child(nodeRoute).Child(nodeEntry)
	if _, err := netip.ParsePrefix(h.prefix); err != nil || h.code == "" {
		b.Skip("route to " + h.prefix)
		return found
	}
	protocol, ok := routeProtocols[h.code[0]]
	if !ok {
		protocol = strings.ToLower(h.code)
	}
	route := oper.Entry(found, leafPrefix, h.prefix)
	if route == nil {
		route = conf.Tree{leafPrefix: h.prefix}
		found = append(found, route)
	}
	entries, _ := route[nodeEntry].([]conf.Tree)
	e := oper.Entry(entries, leafProtocol, protocol)
	if e == nil {
		e = conf.Tree{leafProtocol: protocol, "code": h.code, "vrf-name": vrf}
		b.Put(e, s, "distance", h.distance)
		b.Put(e, s, "metric", h.metric)
		if h.uptime != "" {
			e["uptime"] = h.uptime
		}
		route[nodeEntry] = append(entries, e)
	}
	hops, _ := e[nodeNextHop].([]conf.Tree)
	hop := conf.Tree{"index": strconv.Itoa(len(hops))}
	if addr, err := netip.ParseAddr(h.gateway); err == nil && !addr.IsUnspecified() {
		hop["ip"] = h.gateway
	} else {
		hop["directly-connected"] = true
	}
	if h.port == routeDrop {
		hop["blackhole"] = true
	} else if h.port != "" {
		hop["interface-name"] = h.port
	}
	e[nodeNextHop] = append(hops, hop)
	return found
}

// routes4Ignored start the lines before the routes of "show ip route".
var routes4Ignored = []string{"Type Codes", "BGP ", "OSPF Codes", "Destination"}

// routes4 reads "show ip route" of an ICX6610 on 08.0.30u: the routes, and
// the number of them it tells. A prefix with several paths is taken to
// stand on a line per path; no switch printed one.
//
//	Total number of IP routes: 26
//	        Destination        Gateway         Port          Cost          Type Uptime
//	1       0.0.0.0/0          192.0.2.4       ve 1242       20/0          Be   6d21h
//	9       192.0.2.0/24       DIRECT          ve 1242       0/0           D    82d0h
//	11      198.18.244.0/24    DIRECT          drop          1/16          S    82d0h
func (b *builder) routes4(text, vrf string) (found []conf.Tree, total string) {
	for _, l := range oper.Lines(text) {
		f := strings.Fields(l)
		if m := routeTotal.FindStringSubmatch(l); m != nil {
			total = m[1]
			continue
		}
		if len(f) == 0 || hasPrefix(strings.TrimSpace(l), routes4Ignored) {
			continue
		}
		// The words of the port lie between the gateway and the cost.
		cost := slices.IndexFunc(f, routeCost.MatchString)
		if cost < 4 || cost+1 >= len(f) {
			b.Skip("show ip route: " + l)
			continue
		}
		c := routeCost.FindStringSubmatch(f[cost])
		h := routeHop{prefix: f[1], gateway: f[2], port: portName(f[3:cost]), distance: c[1], metric: c[2], code: f[cost+1]}
		if cost+2 < len(f) {
			h.uptime = f[cost+2]
		}
		found = b.addRoute(found, h, vrf)
	}
	return found, total
}

// routes6Start starts a route of "show ipv6 route": its type and prefix.
var routes6Start = regexp.MustCompile(`^([A-Z][A-Za-z0-9]*)\s+(\S+/[0-9]+)(?:\s|$)`)

// routes6Ignored start the lines before the routes of "show ipv6 route".
var routes6Ignored = []string{"Type Codes", "BGP ", "OSPF Codes", "STATIC Codes", "Type IPv6"}

// routes6 reads "show ipv6 route" of an ICX6610 on 08.0.30u: the routes,
// and the number of them it tells. A route stands on as many lines as its
// addresses need; further lines with a next hop are taken to be further
// paths, of which no switch printed one.
//
//	IPv6 Routing Table - 13 entries:
//	Type IPv6 Prefix           Next Hop Router    Interface     Dis/Metric     Uptime
//	Be   ::/0                  2001:db8:1:a001:1000:1000:1000:1003
//	                                              ve 1242       20/0           6d21h
//	C    2001:db8:1:a001:1000:1000:1000:1000/120
//	                           ::                 ve 1242       0/0            82d0h
func (b *builder) routes6(text, vrf string) (found []conf.Tree, total string) {
	var code, prefix string
	var words []string
	flush := func() {
		// Each path ends with its cost and uptime.
		for len(words) > 0 {
			cost := slices.IndexFunc(words, routeCost.MatchString)
			if prefix == "" || cost < 1 {
				b.Skip("show ipv6 route: " + prefix + " " + strings.Join(words, " "))
				break
			}
			c := routeCost.FindStringSubmatch(words[cost])
			h := routeHop{prefix: prefix, code: code, gateway: words[0], port: portName(words[1:cost]), distance: c[1], metric: c[2]}
			words = words[cost+1:]
			if len(words) > 0 {
				h.uptime, words = words[0], words[1:]
			}
			found = b.addRoute(found, h, vrf)
		}
		words = nil
	}
	for _, l := range oper.Lines(text) {
		if m := summaryTotal.FindStringSubmatch(l); m != nil {
			total = m[1]
		} else if m := routes6Start.FindStringSubmatch(l); m != nil {
			flush()
			code, prefix = m[1], m[2]
			words = strings.Fields(l)[2:]
		} else if strings.HasPrefix(l, " ") && prefix != "" {
			words = append(words, strings.Fields(l)...)
		} else if l != "" && !hasPrefix(l, routes6Ignored) {
			b.Skip("show ipv6 route: " + l)
		}
	}
	flush()
	return found, total
}
