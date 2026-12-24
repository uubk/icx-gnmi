package sim

import (
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strings"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
)

var (
	bgpCommand  = regexp.MustCompile(`^show (ip|ipv6) bgp (?:vrf (\S+) )?(summary|neighbors)$`)
	ospfCommand = regexp.MustCompile(`^show ip ospf (?:vrf (\S+) )?neighbor$`)
)

// Texts of a router image. noVRF and noOSPF are what an ICX6610 on 08.0.30u
// prints; noBGP is made up, as no switch without BGP was asked.
const (
	noVRF          = "Error - VRF(%s) does not exist or Route-Distinguisher not specified or Address Family not configured"
	noOSPF         = "Error: OSPF not running in routing instance %q"
	noBGP          = "Error: BGP not running"
	noBGPNeighbors = "No BGP neighbors are configured"
	defaultVRFName = "default-vrf"
)

// families are the address families of a VRF that are configured.
func families(vrf conf.Tree) []string {
	var out []string
	entries, _ := vrf["address-family"].([]conf.Tree)
	for _, e := range entries {
		afi, _ := e["afi"].(string)
		out = append(out, afi)
	}
	return out
}

// vrfs is "show vrf": a VRF is active once it has a route distinguisher.
func (v operView) vrfs() string {
	entries, _ := v.tree["vrf"].([]conf.Tree)
	lines := []string{
		fmt.Sprintf("Total number of VRFs configured: %d", len(entries)),
		"Status Codes - A:active, D:pending deletion, I:inactive",
		"Name                 Default RD          vrf|v4|v6 V4Routes V6Routes Interfaces",
	}
	total4, total6 := 0, 0
	flag := func(on bool) string {
		if on {
			return "A"
		}
		return "I"
	}
	for _, e := range entries {
		rd, active := e["rd"].(string)
		if !active {
			rd = "(not set)"
		}
		afs := families(e)
		v4, v6 := 0, 0
		if name, _ := e["name"].(string); active {
			v4, v6 = v.routeCounts(name)
		}
		total4, total6 = total4+v4, total6+v6
		lines = append(lines, fmt.Sprintf("%-20s %-19s %s  | %s| %s %8d %8d %-22s", e["name"], rd,
			flag(active), flag(active && slices.Contains(afs, "ipv4")), flag(active && slices.Contains(afs, "ipv6")), v4, v6, ""))
	}
	return strings.Join(append(lines, "",
		fmt.Sprintf("Total number of IPv4 unicast route for all non-default VRF is %d", total4),
		fmt.Sprintf("Total number of IPv6 unicast route for all non-default VRF is %d", total6)), "\n")
}

// vrfKnown tells that the VRF is configured and active; the default one,
// named by the empty string, is.
func (v operView) vrfKnown(name string) bool {
	entries, _ := v.tree["vrf"].([]conf.Tree)
	for _, e := range entries {
		if _, active := e["rd"]; active && e["name"] == name {
			return true
		}
	}
	return name == ""
}

// routing answers the commands of the routing instances; known is false
// for another command.
func (v operView) routing(cmd string) (out string, known bool) {
	for _, c := range []struct {
		command *regexp.Regexp
		show    func(m []string) string
	}{
		{arpCommand, func(m []string) string { return v.arp(m[1], true) }},
		{neighborsCommand, func(m []string) string { return v.ipv6Neighbors(m[1]) }},
		{routeCommand, func(m []string) string {
			if m[1] == "ipv6" {
				return v.routes6(m[2])
			}
			return v.routes4(m[2])
		}},
	} {
		if m := c.command.FindStringSubmatch(cmd); m != nil {
			if !v.vrfKnown(m[len(m)-1]) {
				return fmt.Sprintf(noVRF, m[len(m)-1]), true
			}
			return c.show(m), true
		}
	}
	router, _ := v.tree["router"].(conf.Tree)
	if m := ospfCommand.FindStringSubmatch(cmd); m != nil {
		return v.ospf(router, m[1]), true
	}
	m := bgpCommand.FindStringSubmatch(cmd)
	if m == nil {
		return "", false
	}
	bgp, ok := router["bgp"].(conf.Tree)
	if !ok {
		return noBGP, true
	}
	afi := map[string]string{"ip": "ipv4", "ipv6": "ipv6"}[m[1]]
	family, ok := v.bgpFamily(bgp, afi, m[2])
	if !ok {
		return fmt.Sprintf(noVRF, m[2]), true
	}
	var neighbors []conf.Tree
	entries, _ := family["neighbor"].([]conf.Tree)
	for _, n := range entries {
		// A neighbour of the other family is listed without its AS.
		if _, ok := n["remote-as"]; ok {
			neighbors = append(neighbors, n)
		}
	}
	local, _ := family["local-as"].(string)
	if local == "" {
		local, _ = bgp["local-as"].(string)
	}
	if m[3] == "summary" {
		return v.bgpSummary(afi, local, neighbors), true
	}
	return v.bgpNeighbors(m[2], neighbors), true
}

// bgpFamily is the address family afi of the VRF in "router bgp", the
// default one when vrf is empty: the switch has both families of that one
// once BGP runs.
func (v operView) bgpFamily(bgp conf.Tree, afi, vrf string) (conf.Tree, bool) {
	list, key := "address-family", ""
	if vrf != "" {
		list, key = "vrf-address-family", vrf
	}
	entries, _ := bgp[list].([]conf.Tree)
	for _, e := range entries {
		name, _ := e["vrf"].(string)
		if e["afi"] == afi && name == key {
			return e, true
		}
	}
	return conf.Tree{}, vrf == ""
}

func (v operView) established(n conf.Tree) bool {
	addr, _ := n["address"].(string)
	return !slices.Contains(v.oper.Idle, addr)
}

func (v operView) bgpSummary(afi, local string, neighbors []conf.Tree) string {
	up := 0
	for _, n := range neighbors {
		if v.established(n) {
			up++
		}
	}
	width := 17
	if afi == "ipv6" {
		width = 25
	}
	lines := []string{
		"  BGP4 Summary ",
		"  Router ID: 192.0.2.1   Local AS Number: " + local,
		"  Confederation Identifier: not configured",
		"  Confederation Peers: ",
		"  Maximum Number of IP ECMP Paths Supported for Load Sharing: 1",
		fmt.Sprintf("  Number of Neighbors Configured: %d, UP: %d", len(neighbors), up),
		fmt.Sprintf("  Number of Routes Installed: %d", 2*up),
		"  Number of Routes Advertising to All Neighbors: 0 (0 entries)",
		"  Number of Attribute Entries Installed: 0",
		fmt.Sprintf("  %-*s AS#         State   Time          Rt:Accepted Filtered Sent     ToSend", width, "Neighbor Address"),
	}
	for _, n := range neighbors {
		state, time, accepted := "CONN", "1d 2h 3m", 0
		if v.established(n) {
			state, time, accepted = "ESTAB", "2d21h41m", 2
		}
		lines = append(lines, fmt.Sprintf("  %-*s %-11s %-7s %-13s %-11d %-8d %-8d %-9d", width, n["address"], n["remote-as"], state, time, accepted, 0, 1, 0))
	}
	return strings.Join(lines, "\n")
}

func (v operView) bgpNeighbors(vrf string, neighbors []conf.Tree) string {
	if len(neighbors) == 0 {
		return noBGPNeighbors
	}
	var b strings.Builder
	fmt.Fprintf(&b, "    Total number of BGP Neighbors: %d\n", len(neighbors))
	for i, n := range neighbors {
		addr, _ := n["address"].(string)
		local := "192.0.2.1"
		if a, err := netip.ParseAddr(addr); err == nil && a.Is6() {
			local = "2001:db8::1"
		}
		state, time, tcp, messages := "CONNECT", "1d2h3m4s", "SYN-SENT", 0
		if v.established(n) {
			state, time, tcp, messages = "ESTABLISHED", "2d21h8m30s", "ESTABLISHED", 100
		}
		fmt.Fprintf(&b, "%-3d IP Address: %s, AS: %s (EBGP), RouterID: %s, VRF: %s\n", i+1, addr, n["remote-as"], "203.0.113.1", cmpOr(vrf, defaultVRFName))
		fmt.Fprintf(&b, "    State: %s, Time: %s, KeepAliveTime: 60, HoldTime: 180\n", state, time)
		b.WriteString("    Minimal Route Advertisement Interval: 0 seconds\n")
		b.WriteString("    Messages:    Open    Update  KeepAlive Notification Refresh-Req\n")
		fmt.Fprintf(&b, "       Sent    : %-7d %-7d %-9d %-12d %-11d\n", messages/100, messages/50, messages, 0, 0)
		fmt.Fprintf(&b, "       Received: %-7d %-7d %-9d %-12d %-11d\n", messages/100, messages/50, messages, 0, 0)
		b.WriteString("    Last Connection Reset Reason:Unknown\n")
		fmt.Fprintf(&b, "    TCP Connection state: %s\n", tcp)
		fmt.Fprintf(&b, "       Local host:  %s, Local  Port: 8045\n", local)
		fmt.Fprintf(&b, "       Remote host: %s, Remote Port: 179\n\n", addr)
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// ospf is the neighbours of OSPF in the VRF: none, below the head of the
// table of the layer 3 guide, where the instance is configured.
func (v operView) ospf(router conf.Tree, vrf string) string {
	running := false
	if vrf == "" {
		_, running = router["ospf"]
	} else {
		entries, _ := router["ospf-vrf"].([]conf.Tree)
		for _, e := range entries {
			running = running || e["vrf"] == vrf
		}
	}
	if !running {
		return fmt.Sprintf(noOSPF, cmpOr(vrf, defaultVRFName))
	}
	return "Port  Address       Pri  State     Neigh Address  Neigh ID    Ev Op Cnt "
}
