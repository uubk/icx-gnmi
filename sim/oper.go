package sim

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
)

// Oper is the operational state a switch with a Grammar and Ports tells of
// in show commands, beside what its configuration gives: port names, VLANs,
// disabled ports, LAGs, VRFs and BGP neighbours. The formats are those an
// ICX6430 and an ICX6610 stack on 08.0.30u print; a switch image does not
// know the commands of a router image, and only a model that stacks knows
// "show stack".
type Oper struct {
	// Model is the model "show stack" names, like ICX6610-48.
	Model string
	// Stacks tells that the switch knows "show stack".
	Stacks bool
	// Up are the ports with a link. SetLink changes them while the switch
	// runs.
	Up []string
	// LLDP are the neighbours LLDP tells of where "lldp run" is configured.
	LLDP []LLDPNeighbor
	// MACs is the MAC address table.
	MACs []MACEntry
	// Idle are the BGP neighbours whose session is not established.
	Idle []string
	// Neighbors are the ARP table and the IPv6 neighbours.
	Neighbors []Neighbor
	// Groups are what IGMP snooping has learned, told of where "ip
	// multicast" is configured.
	Groups []Group
	// Licenses are the licences; a switch without any does not know "show
	// license", as an ICX6430.
	Licenses []License
}

// LLDPNeighbor is a neighbour on a port.
type LLDPNeighbor struct {
	Port, Name, ChassisID, PortID, PortDescription, Address string
}

// MACEntry is an entry of the MAC address table.
type MACEntry struct {
	MAC, Port string
	VLAN      int
}

// Show commands of operational state.
const (
	cmdShowInterfaces = "show interfaces"
	cmdShowLAGs       = "show lag brief"
	cmdShowLLDP       = "show lldp neighbors detail"
	cmdShowMACs       = "show mac-address"
	cmdShowPoE        = "show inline power"
	cmdShowChassis    = "show chassis"
	cmdShowStack      = "show stack"
	cmdShowMemory     = "show memory"
	cmdShowCPU        = "show cpu"
	cmdShowMedia      = "show media"
	cmdShowVRF        = "show vrf"
	cmdShowVLANs      = "show vlan"
	cmdShowSpan       = "show span"
	cmdShow8021w      = "show 802-1w"
	cmdShowMulticast  = "show ip multicast group"
	cmdShowLoops      = "show loop-detection status"
	cmdShowStackPorts = "show stack stack-ports"
	cmdShowFlash      = "show flash"
	cmdShowBoot       = "show boot-preference"
	cmdShowLicense    = "show license"
	cmdShowNTP        = "show ntp associations"
	cmdShowWho        = "show who"
)

// SetLink gives a port a link or takes it away.
func (s *Switch) SetLink(port string, up bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Oper.Up = slices.DeleteFunc(slices.Clone(s.Oper.Up), func(p string) bool { return p == port })
	if up {
		s.Oper.Up = append(s.Oper.Up, port)
	}
}

// operMAC is the made-up MAC address number n.
func operMAC(n int) string { return fmt.Sprintf("0200.5e00.%04x", n) }

// operPort is what the configuration and Oper tell of a port.
type operPort struct {
	name        string
	index       int
	description string
	disabled    bool
	up          bool
	// untagged is the VLAN of untagged traffic, 0 for none; tagged counts
	// the VLANs the port is tagged in.
	untagged, tagged int
	dual             bool
	lag              string
	poe              bool
}

// operView is the configuration as the show commands need it.
type operView struct {
	ports []operPort
	tree  conf.Tree
	oper  Oper
}

// view reads the configuration and Oper under the lock. Its tree is a copy:
// a show command prints from it while another session types configuration.
func (s *Switch) view() operView {
	cfg := s.config()
	s.mu.Lock()
	defer s.mu.Unlock()
	tree := conf.Clone(cfg.Tree())
	v := operView{tree: tree, oper: *s.Oper}
	v.oper.Up = slices.Clone(s.Oper.Up)
	iface, _ := tree["interface"].(conf.Tree)
	ethernet, _ := iface["ethernet"].([]conf.Tree)
	vlans, _ := tree["vlan"].([]conf.Tree)
	lags, _ := tree["lag"].([]conf.Tree)
	for i, name := range s.Ports {
		p := operPort{name: name, index: i + 1, up: slices.Contains(v.oper.Up, name), untagged: 1}
		for _, e := range ethernet {
			if e["port"] != name {
				continue
			}
			p.description, _ = e["port-name"].(string)
			p.disabled = e["disable"] == true
			_, p.poe = e["inline-power"]
			if dual, ok := e["dual-mode"].(conf.Tree); ok {
				p.dual = true
				p.untagged, _ = strconv.Atoi(fmt.Sprint(dual["vlan"]))
			}
		}
		for _, vl := range vlans {
			id, _ := strconv.Atoi(fmt.Sprint(vl["id"]))
			if members, _ := vl["untagged"].([]string); slices.Contains(members, name) {
				p.untagged = id
			}
			if members, _ := vl["tagged"].([]string); slices.Contains(members, name) {
				p.tagged++
			}
		}
		if p.tagged > 0 && !p.dual {
			p.untagged = 0
		}
		for _, l := range lags {
			if members, _ := l["ports"].([]string); slices.Contains(members, name) && l["deploy"] == true {
				p.lag, _ = l["id"].(string)
			}
		}
		p.up = p.up && !p.disabled
		v.ports = append(v.ports, p)
	}
	return v
}

// router reports whether the switch runs a router image.
func (s *Switch) router() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Image != conf.SwitchImage
}

// operShow runs a show command of operational state; known is false for a
// command this switch does not know.
func (c *conn) operShow(cmd string) (known bool, err error) {
	sw := c.sw
	if sw.Oper == nil || sw.Grammar == nil {
		return false, nil
	}
	v := sw.view()
	var out string
	switch {
	case cmd == cmdShowPorts:
		out = v.brief(sw.router())
	case cmd == cmdShowInterfaces:
		sw.mu.Lock()
		sw.operReads++
		reads := sw.operReads
		sw.mu.Unlock()
		out = v.detail(reads)
	case cmd == cmdShowLAGs:
		out = v.lags()
	case cmd == cmdShowLLDP:
		out = v.lldp()
	case cmd == cmdShowMACs:
		out = v.macs()
	case cmd == cmdShowPoE:
		out = v.poe()
	case cmd == cmdShowChassis:
		out = v.chassis()
	case cmd == cmdShowStack && v.oper.Stacks:
		out = v.stack()
	case cmd == cmdShowMemory:
		out = v.memory()
	case cmd == cmdShowCPU:
		out = "1 percent busy, from 64 sec ago\n1   sec avg:  1 percent busy\n5   sec avg:  1 percent busy\n60  sec avg:  1 percent busy\n300 sec avg:  1 percent busy"
	case cmd == cmdShowMedia:
		out = v.media()
	case cmd == cmdShowVLANs:
		out = v.showVLANs(sw.router())
	case cmd == cmdShowSpan:
		out = v.span(sw.router())
	case cmd == cmdShow8021w:
		out = v.rapid(sw.router())
	case cmd == cmdShowMulticast:
		out = v.multicastGroups()
	case cmd == cmdShowLoops:
		out = v.loopDetection()
	case cmd == cmdShowStackPorts && v.oper.Stacks:
		out = v.stackPorts()
	case cmd == cmdShowFlash:
		out = v.flash()
	case cmd == cmdShowBoot:
		out = bootPreference
	case cmd == cmdShowLicense && len(v.oper.Licenses) > 0:
		out = v.licenses()
	case cmd == cmdShowNTP:
		out = v.ntp()
	case cmd == cmdShowWho:
		out = v.who()
	case cmd == "show arp":
		out = v.arp("", sw.router())
	case cmd == "show ipv6 neighbor":
		out = v.ipv6Neighbors("")
	case !sw.router():
		return false, nil
	case cmd == cmdShowVRF:
		out = v.vrfs()
	case cmd == cmdRouteSummary:
		out = v.routeSummary()
	default:
		var ok bool
		if out, ok = v.routing(cmd); !ok {
			return false, nil
		}
	}
	return true, c.print(out)
}

// units are the stack units the ports are on, in order.
func (v operView) units() []string {
	var out []string
	for _, p := range v.ports {
		if unit, _, _ := strings.Cut(p.name, "/"); !slices.Contains(out, unit) {
			out = append(out, unit)
		}
	}
	return out
}

// brief is "show interfaces brief": the ports, the management port, and on
// a router image the virtual interfaces after a blank line.
func (v operView) brief(router bool) string {
	lines := []string{"", portsHeader}
	row := func(name, link, state, dupl, speed, trunk, tag, pvid, pri, mac, descr string) string {
		return fmt.Sprintf("%-10s %-7s %-7s %-4s %-5s %-5s %-3s %-4s %-3s %-15s %-15s",
			name, link, state, dupl, speed, trunk, tag, pvid, pri, mac, descr)
	}
	for _, p := range v.ports {
		link, state, dupl, speed := "Down", "None", "None", "None"
		switch {
		case p.disabled:
			link = "Disable"
		case p.up:
			link, state, dupl, speed = "Up", "Forward", "Full", "1G"
		}
		tag, pvid := "No", "N/A"
		if p.tagged > 0 {
			tag = "Yes"
		}
		if p.untagged > 0 {
			pvid = strconv.Itoa(p.untagged)
		}
		lines = append(lines, row(p.name, link, state, dupl, speed, cmpOr(p.lag, "None"), tag, pvid, "0", operMAC(p.index), p.description))
	}
	lines = append(lines, row("mgmt1", "Down", "None", "None", "None", "None", "No", "None", "0", operMAC(0), ""))
	if ves := v.ves(); router && len(ves) > 0 {
		lines = append(lines, "")
		for _, ve := range ves {
			link := "Down"
			if ve.up {
				link = "Up"
			}
			lines = append(lines, row("ve"+ve.id, link, "N/A", "N/A", "N/A", "None", "N/A", "N/A", "N/A", operMAC(0), ""))
		}
	}
	return strings.Join(lines, "\n")
}

func cmpOr(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

type operVE struct {
	id string
	up bool
}

// ves are the virtual interfaces the VLANs name, up where a port of the
// VLAN has a link.
func (v operView) ves() []operVE {
	var out []operVE
	vlans, _ := v.tree["vlan"].([]conf.Tree)
	for _, vl := range vlans {
		id, ok := vl["router-interface"].(string)
		if !ok {
			continue
		}
		ve := operVE{id: id}
		for _, list := range []string{"tagged", "untagged"} {
			members, _ := vl[list].([]string)
			for _, p := range v.ports {
				ve.up = ve.up || p.up && slices.Contains(members, p.name)
			}
		}
		out = append(out, ve)
	}
	return out
}

// detail is "show interfaces": every port, then the management port. The
// counters of a port with a link grow with every read.
func (v operView) detail(reads int) string {
	var b strings.Builder
	block := func(p operPort, kind, name string) {
		status, line, since, state := "down", "down", "down", "BLOCKING"
		speed, duplex, packets := "unknown", "unknown", 0
		switch {
		case p.disabled:
			status, state = "disabled", "DISABLED"
		case p.up:
			status, line, since, state, speed, duplex = "up", "up", "up", "FORWARDING", "1Gbit", "fdx"
			packets = reads * 1000 * p.index
		}
		fmt.Fprintf(&b, "%s%s is %s, line protocol is %s \n", kind, name, status, line)
		fmt.Fprintf(&b, "  Port %s for 1 day(s) 2 hour(s) 3 minute(s) 4 second(s) \n", since)
		fmt.Fprintf(&b, "  Hardware is %s, address is %s (bia %s)\n", kind, operMAC(p.index), operMAC(p.index))
		fmt.Fprintf(&b, "  Configured speed auto, actual %s, configured duplex fdx, actual %s\n", speed, duplex)
		b.WriteString("  Configured mdi mode AUTO, actual unknown\n")
		switch {
		case name == "mgmt1":
			b.WriteString("  Not a Member of any VLAN , port is untagged, port state is NONE\n")
		case p.dual:
			fmt.Fprintf(&b, "  Member of %d L2 VLANs, port is dual mode in Vlan %d, port state is %s\n", p.tagged+1, p.untagged, state)
		case p.tagged > 0:
			fmt.Fprintf(&b, "  Member of %d L2 VLANs, port is tagged, port state is %s\n", p.tagged, state)
		default:
			fmt.Fprintf(&b, "  Member of L2 VLAN ID %d, port is untagged, port state is %s\n", p.untagged, state)
		}
		if name != "mgmt1" {
			b.WriteString("  BPDU guard is Disabled, ROOT protect is Disabled, Designated protect is Disabled\n" +
				"  Link Error Dampening is Disabled\n" +
				"  STP configured to ON, priority is level0, mac-learning is enabled\n" +
				"  Flow Control is config enabled, oper enabled, negotiation disabled\n" +
				"  Mirror disabled, Monitor disabled\n" +
				"  Mac-notification is disabled\n" +
				"  Not member of any active trunks\n" +
				"  Not member of any configured trunks\n")
		}
		if p.description != "" {
			fmt.Fprintf(&b, "  Port name is %s\n", p.description)
		} else {
			b.WriteString("  No port name\n")
		}
		if name != "mgmt1" {
			b.WriteString("  Inter-Packet Gap (IPG) is 96 bit times\n")
		}
		b.WriteString("  MTU 1500 bytes, encapsulation ethernet\n")
		fmt.Fprintf(&b, "  300 second input rate: %d bits/sec, %d packets/sec, 0.00%% utilization\n", packets/10, packets/1000)
		fmt.Fprintf(&b, "  300 second output rate: %d bits/sec, %d packets/sec, 0.00%% utilization\n", packets/5, packets/500)
		fmt.Fprintf(&b, "  %d packets input, %d bytes, 0 no buffer\n", packets, packets*100)
		fmt.Fprintf(&b, "  Received 0 broadcasts, 0 multicasts, %d unicasts\n", packets)
		b.WriteString("  0 input errors, 0 CRC, 0 frame, 0 ignored\n  0 runts, 0 giants\n")
		fmt.Fprintf(&b, "  %d packets output, %d bytes, 0 underruns\n", 2*packets, packets*200)
		fmt.Fprintf(&b, "  Transmitted 0 broadcasts, 0 multicasts, %d unicasts\n", 2*packets)
		b.WriteString("  0 output errors, 0 collisions\n")
		if name == "mgmt1" {
			return
		}
		b.WriteString("  Relay Agent Information option: Disabled\n\nEgress queues:\nQueue counters    Queued packets    Dropped Packets\n")
		for q := range 8 {
			fmt.Fprintf(&b, "    %d %19d %19d\n", q, 0, 0)
		}
	}
	for _, p := range v.ports {
		block(p, "GigabitEthernet", p.name)
	}
	block(operPort{}, "GigEthernet", "mgmt1")
	return strings.TrimSuffix(b.String(), "\n")
}

// lags is "show lag brief".
func (v operView) lags() string {
	lags, _ := v.tree["lag"].([]conf.Tree)
	if len(lags) == 0 {
		return "No LAG available."
	}
	deployed := 0
	var rows []string
	for _, l := range lags {
		deploy, trunk := "N", "none"
		if l["deploy"] == true {
			deployed++
			deploy, trunk = "Y", fmt.Sprint(l["id"])
		}
		members, _ := l["ports"].([]string)
		primary, _ := l["primary-port"].(string)
		rows = append(rows, fmt.Sprintf("%-14s%-9s%-5s%-6s%-9s%s ", l["name"], l["type"], deploy, trunk, cmpOr(primary, "none"), portList(members)))
	}
	head := []string{
		fmt.Sprintf("Total number of LAGs:          %d", len(lags)),
		fmt.Sprintf("Total number of deployed LAGs: %d", deployed),
		fmt.Sprintf("Total number of trunks created:%d (%d available)", deployed, 120-deployed),
		"LACP System Priority / ID:     1 / " + operMAC(0),
		"LACP Long timeout:             120, default: 120",
		"LACP Short timeout:            3, default: 3",
		"",
		"LAG           Type   Deploy Trunk Primary  Port List",
	}
	return strings.Join(append(head, rows...), "\n") + "\n"
}

// portList writes ports as "e 1/3/4 e 2/3/4 to 2/3/5": runs of ports of
// one module as a range.
func portList(ports []string) string {
	number := func(p string) (module string, n int) {
		i := strings.LastIndex(p, "/")
		n, _ = strconv.Atoi(p[i+1:])
		return p[:i+1], n
	}
	var out []string
	for i := 0; i < len(ports); i++ {
		j := i
		for j+1 < len(ports) {
			am, an := number(ports[j])
			bm, bn := number(ports[j+1])
			if am != bm || bn != an+1 {
				break
			}
			j++
		}
		out = append(out, "e "+ports[i])
		if j > i {
			out = append(out, "to "+ports[j])
		}
		i = j
	}
	return strings.Join(out, " ")
}

// lldp is "show lldp neighbors detail".
func (v operView) lldp() string {
	if run, _ := v.tree["lldp"].(conf.Tree); run["run"] != true {
		return "LLDP is not running"
	}
	var b strings.Builder
	for _, n := range v.oper.LLDP {
		fmt.Fprintf(&b, "Local port: %s\n  Neighbor: %s, TTL 109 seconds\n", n.Port, n.ChassisID)
		fmt.Fprintf(&b, "    + Chassis ID (MAC address): %s\n", n.ChassisID)
		fmt.Fprintf(&b, "    + Port ID (interface name): %q\n", n.PortID)
		b.WriteString("    + Time to live: 120 seconds\n")
		fmt.Fprintf(&b, "    + System name         : %q\n", n.Name)
		b.WriteString("    + System capabilities : bridge, router\n      Enabled capabilities: bridge\n")
		if n.Address != "" {
			fmt.Fprintf(&b, "    + Management address (IPv4): %s\n", n.Address)
		}
		if n.PortDescription != "" {
			fmt.Fprintf(&b, "    + Port description    : %q\n", n.PortDescription)
		}
		b.WriteString("\n")
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// macsPerHeader is how many entries the switch prints below one head.
const macsPerHeader = 21

// macs is "show mac-address".
func (v operView) macs() string {
	lines := []string{fmt.Sprintf("Total active entries from all ports = %d", len(v.oper.MACs))}
	for i, e := range v.oper.MACs {
		if i%macsPerHeader == 0 {
			lines = append(lines, "MAC-Address     Port                 Type          Index  VLAN ")
		}
		lines = append(lines, fmt.Sprintf("%-15s %-20s %-13s %-6d %-5d", e.MAC, e.Port, "Dynamic", 1000+4*i, e.VLAN))
	}
	return strings.Join(lines, "\n")
}
