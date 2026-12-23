package sim

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
)

// Group is a multicast group IGMP snooping has learned on a port.
type Group struct {
	VLAN          int
	Address, Port string
}

// Texts of layer 2 that an ICX6430 and an ICX6610 on 08.0.30u print.
const (
	noMulticast     = `global "ip multicast" or vlan "multicast" is not enabled`
	noLoopDetection = "loop detection is not configured on any port or vlan"
	noSpan          = "\nSpanning-tree is not configured on port-vlan %d\n"
	no8021w         = "\nIEEE 802-1w is not configured on port-vlan %d\n"
	zeroBridge      = "0000000000000000"
	defaultVLAN     = 1
)

// Spanning tree protocols of a VLAN.
const (
	stpNone = iota
	stp8021D
	stpDraft
	stp8021w
)

// operVLAN is a VLAN of the configuration with its ports.
type operVLAN struct {
	id                     int
	name                   string
	untagged, tagged, dual []string
	stp                    int
}

// ports are the ports of the VLAN, in the order of the switch.
func (vl operVLAN) ports(v operView) []string {
	var out []string
	for _, p := range v.ports {
		if slices.Contains(vl.untagged, p.name) || slices.Contains(vl.tagged, p.name) || slices.Contains(vl.dual, p.name) {
			out = append(out, p.name)
		}
	}
	return out
}

// vlans are the VLANs with their ports: a port is untagged in the default
// VLAN unless another VLAN has it, and a dual-mode port is listed as such
// in its untagged VLAN. On a switch image a VLAN without a word on
// spanning tree runs 802.1D, on a router image none.
func (v operView) vlans(router bool) []operVLAN {
	var out []operVLAN
	entries, _ := v.tree["vlan"].([]conf.Tree)
	for _, e := range entries {
		vl := operVLAN{}
		vl.id, _ = strconv.Atoi(fmt.Sprint(e["id"]))
		vl.name, _ = e["name"].(string)
		tagged, _ := e["tagged"].([]string)
		for _, p := range v.ports {
			switch {
			case p.dual && p.untagged == vl.id:
				vl.dual = append(vl.dual, p.name)
			case slices.Contains(tagged, p.name):
				vl.tagged = append(vl.tagged, p.name)
			case p.untagged == vl.id:
				vl.untagged = append(vl.untagged, p.name)
			}
		}
		span, _ := e["spanning-tree"].(conf.Tree)
		switch {
		case span["ieee-802-1w"] != nil:
			vl.stp = stp8021w
		case span["rstp"] != nil:
			vl.stp = stpDraft
		case span["enable"] != nil || !router:
			vl.stp = stp8021D
		}
		out = append(out, vl)
	}
	return out
}

// portsPerLine is how many ports of a module "show vlan" prints on a line.
const portsPerLine = 12

// vlanPorts are the lines of one kind of ports of a VLAN: a line per
// module, and a further one after every twelve ports.
func vlanPorts(label string, ports []string) []string {
	if len(ports) == 0 {
		return []string{label + " Ports: None"}
	}
	var out []string
	module, n := "", 0
	for _, p := range ports {
		f := strings.Split(p, "/")
		if len(f) != 3 {
			continue
		}
		if m := "(U" + f[0] + "/M" + f[1] + ")"; m != module || n == portsPerLine {
			module, n = m, 0
			out = append(out, label+" Ports: "+m)
		}
		port, _ := strconv.Atoi(f[2])
		out[len(out)-1] += fmt.Sprintf("%4d", port)
		n++
	}
	for i := range out {
		out[i] += " "
	}
	return out
}

// showVLANs is "show vlan"; a router image ends every VLAN with a blank
// line.
func (v operView) showVLANs(router bool) string {
	vlans := v.vlans(router)
	lines := []string{
		fmt.Sprintf("Total PORT-VLAN entries: %d", len(vlans)), "Maximum PORT-VLAN entries: 64", "",
		"Legend: [Stk=Stack-Id, S=Slot]", "",
	}
	for _, vl := range vlans {
		span := "On"
		if vl.stp == stpNone {
			span = "Off"
		}
		lines = append(lines, fmt.Sprintf("PORT-VLAN %d, Name %s, Priority level0, Spanning tree %s", vl.id, cmpOr(vl.name, "[None]"), span))
		lines = append(lines, vlanPorts(" Untagged", vl.untagged)...)
		lines = append(lines, vlanPorts("   Tagged", vl.tagged)...)
		lines = append(lines, "   Uplink Ports: None")
		lines = append(lines, vlanPorts(" DualMode", vl.dual)...)
		lines = append(lines, " Mac-Vlan Ports: None", "     Monitoring: Disabled")
		if router {
			lines = append(lines, "")
		}
	}
	return strings.Join(lines, "\n")
}

// bridge is the bridge id of the switch, which is the root of every tree.
func bridge() string { return "8000" + strings.ReplaceAll(operMAC(0), ".", "") }

// span is "show span": the instances of 802.1D and of the draft of 802.1W.
func (v operView) span(router bool) string {
	var b strings.Builder
	for _, vl := range v.vlans(router) {
		if vl.stp != stp8021D && vl.stp != stpDraft {
			fmt.Fprintf(&b, noSpan, vl.id)
			continue
		}
		kind := "STP (IEEE 802.1D)"
		if vl.stp == stpDraft {
			kind = "RSTP (IEEE 802.1W/D3)"
		}
		fmt.Fprintf(&b, "\nSTP instance owned by VLAN %d\n\nGlobal %s Parameters:\n\n", vl.id, kind)
		b.WriteString("VLAN Root             Root Root      Prio Max He- Ho- Fwd Last    Chg Bridge      \n" +
			" ID   ID              Cost Port      rity Age llo ld  dly Chang   cnt Address     \n" +
			"                                     Hex  sec sec sec sec sec                     \n")
		fmt.Fprintf(&b, "%4d %s %-4d %-9s %-4s %-3d %-3d %-3d %-3d %-7d %-3d %s\n", vl.id, bridge(), 0, "Root", "8000", 20, 2, 1, 15, 1000, 1, bridge()[4:])
		b.WriteString("\nPort STP Parameters:\n\n" +
			"Port      Prio Path  State       Fwd    Design  Designated       Designated       \n" +
			"Num       rity Cost              Trans  Cost    Root             Bridge           \n" +
			"          Hex                                                                     \n")
		for _, name := range vl.ports(v) {
			cost, state, transitions, id := 0, "DISABLED", 0, zeroBridge
			if slices.Contains(v.oper.Up, name) {
				cost, state, transitions, id = 4, "FORWARDING", 1, bridge()
			}
			fmt.Fprintf(&b, "%-9s %-4s %-5d %-11s %-6d %-7d %s %s \n", name, "80", cost, state, transitions, 0, id, id)
		}
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// rapid is "show 802-1w": the instances of 802.1W.
func (v operView) rapid(router bool) string {
	var b strings.Builder
	for _, vl := range v.vlans(router) {
		if vl.stp != stp8021w {
			fmt.Fprintf(&b, no8021w, vl.id)
			continue
		}
		fmt.Fprintf(&b, "\n--- VLAN %d [ STP Instance owned by VLAN %d ] ----------------------------\n\n", vl.id, vl.id)
		b.WriteString("Bridge IEEE 802.1W Parameters:\n\n" +
			"Bridge           Bridge Bridge Bridge Force    tx   \n" +
			"Identifier       MaxAge Hello  FwdDly Version  Hold \n" +
			"hex              sec    sec    sec             cnt  \n")
		fmt.Fprintf(&b, "%s %-6d %-6d %-6d %-8s %-5d\n\n", bridge(), 20, 2, 15, "Default", 3)
		b.WriteString("RootBridge       RootPath  DesignatedBri-   Root   Max Fwd Hel \n" +
			"Identifier       Cost      dge Identifier   Port   Age Dly lo  \n" +
			"hex                        hex                     sec sec sec \n")
		fmt.Fprintf(&b, "%s %-9d %s %-6s %-3d %-3d %-4d\n\n", bridge(), 0, bridge(), "Root", 20, 15, 2)
		b.WriteString("Port IEEE 802.1W Parameters:\n\n" +
			"          <--- Config Params --><-------------- Current state -----------------> \n" +
			"Port      Pri PortPath P2P Edge Role       State       Designa-  Designated       \n" +
			"Num           Cost     Mac Port                        ted cost  bridge           \n")
		for _, name := range vl.ports(v) {
			cost, role, state, id := 0, "DISABLED", "DISABLED", zeroBridge
			if slices.Contains(v.oper.Up, name) {
				cost, role, state, id = 20000, "DESIGNATED", "FORWARDING", bridge()
			}
			fmt.Fprintf(&b, "%-9s %-3d %-8d %-3s %-4s %-10s %-11s %-9d %s \n", name, 128, cost, "F", "F", role, state, 0, id)
		}
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// multicastGroups is "show ip multicast group": the groups of Oper where
// "ip multicast" is configured.
func (v operView) multicastGroups() string {
	ip, _ := v.tree["ip"].(conf.Tree)
	if _, ok := ip["multicast"]; !ok {
		return noMulticast
	}
	lines := []string{"p-:physical, ST:static, QR:querier, EX:exclude, IN:include, Y:yes, N:no"}
	groups := slices.Clone(v.oper.Groups)
	slices.SortStableFunc(groups, func(x, y Group) int { return x.VLAN - y.VLAN })
	for i, g := range groups {
		if i == 0 || groups[i-1].VLAN != g.VLAN {
			n := 0
			for _, o := range groups {
				if o.VLAN == g.VLAN {
					n++
				}
			}
			lines = append(lines, fmt.Sprintf("VL%d : %d groups, %d group-port", g.VLAN, n, n),
				"      group            p-port      ST     QR     life  mode    source    ")
		}
		lines = append(lines, fmt.Sprintf("%-5d %-16s %-11s %-6s %-6s %-5d %-7s %-10d", i+1, g.Address, "e"+g.Port, "no", "yes", 180, "EX", 0))
	}
	return strings.Join(lines, "\n")
}

// loopDetection is "show loop-detection status": the ports with
// "loop-detection".
func (v operView) loopDetection() string {
	iface, _ := v.tree["interface"].(conf.Tree)
	ethernet, _ := iface["ethernet"].([]conf.Tree)
	lines := []string{"loop detection packets interval: 10 (unit 0.1 sec)",
		"index port/vlan  status                         # errdis  sent-pkts recv-pkts"}
	for _, p := range v.ports {
		i := slices.IndexFunc(ethernet, func(e conf.Tree) bool { return e["port"] == p.name })
		if i < 0 {
			continue
		}
		if _, ok := ethernet[i]["loop-detection"]; !ok {
			continue
		}
		status, sent := "untag, DISABLED", 0
		switch {
		case p.up && p.tagged > 0:
			status, sent = "tagged, UP", 1000*p.index
		case p.up:
			status, sent = "untag, FORWARDING", 1000*p.index
		case p.tagged > 0:
			status = "tagged, DISABLED"
		}
		lines = append(lines, fmt.Sprintf("%-5d %-10s %-30s %-9d %-9d %-9d", len(lines)-1, p.name, status, 0, sent, 0))
	}
	if len(lines) == 2 {
		return noLoopDetection
	}
	return strings.Join(lines, "\n")
}
