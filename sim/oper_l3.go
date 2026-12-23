package sim

import (
	"cmp"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
)

// Neighbor is an entry of the ARP table, or of the IPv6 neighbours where
// its address is one of IPv6. Port may name the ports of a LAG, as
// "1/3/4*2/3/5"; the VRF is the default one when empty.
type Neighbor struct {
	Address, MAC, Port, VRF string
	VLAN                    int
}

var (
	arpCommand       = regexp.MustCompile(`^show arp(?: vrf (\S+))?$`)
	neighborsCommand = regexp.MustCompile(`^show ipv6 neighbor(?: vrf (\S+))?$`)
	routeCommand     = regexp.MustCompile(`^show (ip|ipv6) route(?: vrf (\S+))?$`)
)

const cmdRouteSummary = "show ip route summary"

// neighbors are those of a family in the VRF.
func (v operView) neighbors(vrf string, v6 bool) []Neighbor {
	var out []Neighbor
	for _, n := range v.oper.Neighbors {
		if a, err := netip.ParseAddr(n.Address); err == nil && a.Is6() == v6 && n.VRF == vrf {
			out = append(out, n)
		}
	}
	return out
}

// arp is "show arp": a router image tells the routing instance, a switch
// image the VLAN.
func (v operView) arp(vrf string, router bool) string {
	found := v.neighbors(vrf, false)
	if !router {
		lines := []string{fmt.Sprintf("All ARPs: %d, maximum capacity: 4096", len(found)),
			"No.   IP              MAC            Type     Age Port           Status VLAN "}
		for i, n := range found {
			lines = append(lines, fmt.Sprintf("%-5d %-15s %s %-8s %-3d %-14s %-6s %-5d", i+1, n.Address, n.MAC, "Dynamic", 0, n.Port, "Valid", n.VLAN))
		}
		return strings.Join(append(lines, fmt.Sprintf("Total ARP Entries : %d", len(found))), "\n")
	}
	instance := "Entries in default routing instance:"
	if vrf != "" {
		instance = "Entries in VRF " + vrf + ":"
	}
	lines := []string{fmt.Sprintf("Total number of ARP entries: %d", len(found)), instance,
		"No.   IP Address       MAC Address    Type     Age Port               Status"}
	for i, n := range found {
		lines = append(lines, fmt.Sprintf("%-5d %-16s %s %-8s %-4d %-18s%-6s", i+1, n.Address, n.MAC, "Dynamic", 1, n.Port, "Valid"))
	}
	return strings.Join(lines, "\n")
}

// ipv6Neighbors is "show ipv6 neighbor", which names the first port of a
// LAG.
func (v operView) ipv6Neighbors(vrf string) string {
	found := v.neighbors(vrf, true)
	lines := []string{"Neighbor Entries in VRF: " + cmpOr(vrf, defaultVRFName),
		" IPv6 Address                            LinkLayer-Addr State   Age Port               vlan  IsR  "}
	for _, n := range found {
		port, _, _ := strings.Cut(n.Port, "*")
		lines = append(lines, fmt.Sprintf(" %-39s %s %-7s %-3d %-18s %-5d %d", n.Address, n.MAC, "REACH", 5, "e "+port, n.VLAN, 0))
	}
	return strings.Join(append(lines, "", fmt.Sprintf("Total number of entries: %d", len(found))), "\n")
}

// operRoute is a route of a table.
type operRoute struct {
	prefix netip.Prefix
	// gateway is invalid for a connected route and one that drops.
	gateway        netip.Addr
	port, code     string
	distance, cost int
}

// routes are the routes of a family in the VRF, the default one when
// empty: the networks of the virtual interfaces, and the static routes of
// IPv4, by the interface their gateway is on.
func (v operView) routes(vrf string, v6 bool) []operRoute {
	var out []operRoute
	iface, _ := v.tree["interface"].(conf.Tree)
	ves, _ := iface["ve"].([]conf.Tree)
	for _, ve := range ves {
		forwarding, _ := ve["vrf"].(conf.Tree)
		if name, _ := forwarding["forwarding"].(string); name != vrf {
			continue
		}
		family, code := "ip", "D"
		if v6 {
			family, code = "ipv6", "C"
		}
		addresses, _ := ve[family].(conf.Tree)
		list, _ := addresses["address"].([]string)
		for _, a := range list {
			if p, err := netip.ParsePrefix(a); err == nil {
				out = append(out, operRoute{prefix: p.Masked(), port: fmt.Sprintf("ve %v", ve["id"]), code: code})
			}
		}
	}
	if !v6 {
		connected := slices.Clone(out)
		for _, s := range v.staticRoutes(vrf) {
			r := operRoute{code: "S", distance: 1, cost: 1, port: "drop"}
			var err error
			if r.prefix, err = netip.ParsePrefix(fmt.Sprint(s["prefix"])); err != nil {
				continue
			}
			// The switch prints the distance of the line as the metric.
			if d, err := strconv.Atoi(fmt.Sprint(s["distance"])); err == nil {
				r.cost = d
			}
			if r.gateway, err = netip.ParseAddr(fmt.Sprint(s["next-hop"])); err == nil {
				for _, c := range connected {
					if c.prefix.Contains(r.gateway) {
						r.port = c.port
					}
				}
			}
			out = append(out, r)
		}
	}
	slices.SortStableFunc(out, func(x, y operRoute) int {
		return cmp.Or(x.prefix.Addr().Compare(y.prefix.Addr()), cmp.Compare(x.prefix.Bits(), y.prefix.Bits()))
	})
	return out
}

// staticRoutes are the "ip route" lines of the VRF.
func (v operView) staticRoutes(vrf string) []conf.Tree {
	ip, _ := v.tree["ip"].(conf.Tree)
	if vrf != "" {
		ip = nil
		vrfs, _ := v.tree["vrf"].([]conf.Tree)
		for _, e := range vrfs {
			families, _ := e["address-family"].([]conf.Tree)
			for _, f := range families {
				if e["name"] == vrf && f["afi"] == "ipv4" {
					ip, _ = f["ip"].(conf.Tree)
				}
			}
		}
	}
	routes, _ := ip["route"].([]conf.Tree)
	return routes
}

// routeUptime is how long every route is there.
const routeUptime = "1d2h"

// routes4 is "show ip route".
func (v operView) routes4(vrf string) string {
	found := v.routes(vrf, false)
	lines := []string{fmt.Sprintf("Total number of IP routes: %d", len(found)),
		"Type Codes - B:BGP D:Connected O:OSPF R:RIP S:Static; Cost - Dist/Metric",
		"BGP  Codes - i:iBGP e:eBGP",
		"OSPF Codes - i:Inter Area 1:External Type 1 2:External Type 2",
		"        Destination        Gateway         Port          Cost          Type Uptime"}
	for i, r := range found {
		gateway := "DIRECT"
		if r.gateway.IsValid() {
			gateway = r.gateway.String()
		}
		lines = append(lines, fmt.Sprintf("%-7d %-18s %-15s %-13s %-13s %-4s %-6s", i+1, r.prefix, gateway, r.port, fmt.Sprintf("%d/%d", r.distance, r.cost), r.code, routeUptime))
	}
	return strings.Join(lines, "\n")
}

// routeSummary is "show ip route summary" of the default instance.
func (v operView) routeSummary() string {
	found := v.routes("", false)
	static := 0
	lengths := map[int]int{}
	for _, r := range found {
		lengths[r.prefix.Bits()]++
		if r.code == "S" {
			static++
		}
	}
	prefixes := "  "
	for bits := 0; bits <= 32; bits++ {
		if n := lengths[bits]; n > 0 {
			prefixes += fmt.Sprintf("/%d: %d ", bits, n)
		}
	}
	return strings.Join([]string{
		fmt.Sprintf("IP Routing Table - %d entries:", len(found)),
		fmt.Sprintf("  %d connected, %d static, 0 RIP, 0 OSPF, 0 BGP", len(found)-static, static),
		"  Number of prefixes:", prefixes,
		fmt.Sprintf("Nexthop Table Entry - %d entries", len(found)),
	}, "\n")
}

// Columns of "show ipv6 route": what is wider than its column is followed
// by a new line.
const (
	route6PrefixWidth  = 21
	route6GatewayStart = 27
	route6GatewayWidth = 18
	route6PortStart    = 46
)

// routes6 is "show ipv6 route"; a table without routes is its first line.
func (v operView) routes6(vrf string) string {
	found := v.routes(vrf, true)
	lines := []string{fmt.Sprintf("IPv6 Routing Table - %d entries:", len(found))}
	if len(found) == 0 {
		return lines[0]
	}
	lines = append(lines,
		"Type Codes - B:BGP C:Connected I:ISIS L:Local O:OSPF R:RIP S:Static",
		"BGP  Codes - i:iBGP e:eBGP",
		"OSPF Codes - i:Inter Area 1:External Type 1 2:External Type 2",
		"STATIC Codes - d:DHCPv6",
		"Type IPv6 Prefix           Next Hop Router    Interface     Dis/Metric     Uptime")
	for _, r := range found {
		line := fmt.Sprintf("%-4s %s", r.code, r.prefix)
		pad := func(width, start int, s string) {
			if len(s) > width {
				lines = append(lines, line)
				line = ""
			}
			line += strings.Repeat(" ", start-len(line))
		}
		pad(route6PrefixWidth, route6GatewayStart, r.prefix.String())
		line += "::"
		pad(route6GatewayWidth, route6PortStart, "::")
		lines = append(lines, line+fmt.Sprintf("%-13s %-14s %-6s", r.port, fmt.Sprintf("%d/%d", r.distance, r.cost), routeUptime))
	}
	return strings.Join(lines, "\n")
}

// routeCounts are the numbers of routes of the VRF, of IPv4 and of IPv6.
func (v operView) routeCounts(vrf string) (v4, v6 int) {
	return len(v.routes(vrf, false)), len(v.routes(vrf, true))
}
