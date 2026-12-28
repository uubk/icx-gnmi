package fastiron

import (
	. "github.com/uubk/gnxi-kit/v2/cli/conf" //nolint:staticcheck // the grammar reads as a table with the constructors unqualified
)

// interfaces are printed management first and tunnel last (traffic
// management guide p56-57); loopback between ve and tunnel is a guess.
func interfaces() *Node {
	return Container("interface", "",
		List("management", "interface management {id}", "id", Fixed(), printed,
			Leaf("id", "", Uint(1, 255)),
			Container("ip", "",
				Container("dhcp-client", "", Bool("enable", "ip dhcp-client enable", true)),
				ipAddress(Printed),
			),
		),
		// An ICX6430 switch image prints the lines of flexible
		// authentication first, then port-name, loop-detection, then
		// disable, access lists, use-radius-server, dual-mode, DHCP
		// snooping, the spanning tree protections, ARP inspection and
		// source guard, all before inline power, then voice-vlan,
		// stp-protect, the limits, stp-bpdu-guard and raguard; where these
		// stand among each other, and where the lines it was not seen to
		// print stand, is a guess. Its prompt names the speed of the port,
		// which the grammar does not know ("config-if-e1000-1/1/4").
		List("ethernet", "interface ethernet {port}", "port", Fixed(), Fills(secureMACVLAN), Prompt("config-if-e*-{port}"),
			Leaf("port", "", Port),
			portAuthentication(),
			portDot1x(),
			portMACAuthentication(),
			portName(Captured),
			Container("loop-detection", "loop-detection [shutdown-disable {shutdown-disable}]", Evidenced(Captured),
				Flag("shutdown-disable", "")),
			Flag("disable", "disable", Remove("enable"), Evidenced(Captured)),
			// The values of p1585, the 10G ones as the ICX6610 prints them;
			// the ICX6430 finds "1000-full" ambiguous, as it knows master and
			// slave of it.
			Leaf("speed-duplex", "speed-duplex {}", speeds, Overwrites(), Remove("no speed-duplex"), Admits(unambiguousSpeed)),
			Container("ip", "", router(ipAddress(Printed)), router(ipOSPF(Printed)), accessGroup(Captured), router(helperAddress())),
			router(bandwidth()),
			Container("ipv6", "", router(ipv6Address(Printed)), router(ipv6Enable()), router(ipv6OSPF(Printed)), trafficFilter(Captured)),
			// A port takes several servers, one line each.
			LeafList("use-radius-server", "use-radius-server {}", IP, PerLine(), Repeats(RepeatTaken), Evidenced(Captured)),
			// The VLAN is that of untagged traffic on a tagged port. The
			// switch prints two blanks before it (also upgrade guide p20),
			// and refuses the line where the port has dual mode.
			Container("dual-mode", "dual-mode [  {vlan}]", Admits(dualMode), Leaf("vlan", "", VlanID)),
			Container("dhcp-snooping", "", typed,
				Flag("trust", "dhcp snooping trust", Evidenced(Captured)),
				Flag("client-learning-disable", "dhcp snooping client-learning disable", Evidenced(Captured)),
			),
			portSTP(),
			Container("arp-inspection", "", typed, Flag("trust", "arp inspection trust", Evidenced(Captured))),
			Container("source-guard", "", typed, Flag("enable", "source-guard enable", Evidenced(Captured))),
			inlinePower(),
			// The ICX6430 warns of a voice VLAN the port is not in, and
			// takes it.
			Leaf("voice-vlan", "voice-vlan {}", VlanID, Evidenced(Captured), Overwrites(), Notes(voiceVLANNotes)),
			// A port of a stack prints it after "dual-mode" (L2 guide
			// p308), the ICX6430 after inline power.
			Flag("pvstplus-protect", "pvstplus-protect", Evidenced(Captured)),
			Flag("stp-protect", "stp-protect", Evidenced(Captured)),
			trafficLimits(),
			Flag("stp-bpdu-guard", "stp-bpdu-guard", Evidenced(Captured)),
			// The RA guard role of the port (command reference p1047); the
			// ICX6430 prints no line for host, the default.
			Leaf("raguard", "raguard {}", Enum("trust", "untrust", "host"), Unprinted("host"), Overwrites(),
				Evidenced(Captured)),
			// Fiber ports only: the ICX6430 refuses it on a copper port.
			Container("optical-monitor", "optical-monitor [{interval}]", printed, Admits(fiberPort),
				Leaf("interval", "", Uint(0, 65535))),
			portSFlow(),
			monitor(),
			portSecurity(),
		),
		// A virtual interface is there once a VLAN names it.
		List("ve", "interface ve {id}", "id", Fixed(), Prompt("config-vif-{id}"), routerOnly,
			Leaf("id", "", Uint(1, 4095)),
			portName(Printed),
			vrfForwarding(Captured),
			Container("ip", "", ipAddress(Captured), ipOSPF(Printed), accessGroup(Typed), helperAddress()),
			bandwidth(),
			Container("ipv6", "", ipv6Address(Captured), ipv6Enable(), ipv6OSPF(Printed), trafficFilter(Typed)),
		),
		List("loopback", "interface loopback {id}", "id", Prompt("config-lbif-{id}"), typed, routerOnly,
			Leaf("id", "", Uint(1, 64)),
			vrfForwarding(Typed),
			Container("ip", "", ipAddress(Typed), ipOSPF(Typed)),
			Container("ipv6", "", ipv6Address(Typed), ipv6OSPF(Typed)),
		),
		// GRE has no printed sample; the block is that of an IPv6 tunnel
		// (admin guide p147). At most 64 tunnels (L3 guide p114).
		List("tunnel", "interface tunnel {id}", "id", Prompt("config-tnif-{id}"), printed, routerOnly,
			Leaf("id", "", Uint(1, 64)),
			portName(Printed),
			vrfForwarding(Typed),
			Container("tunnel", "",
				Leaf("mode", "tunnel mode {}", Enum("gre ip", "ipv6ip"), typed),
				Leaf("source", "tunnel source {}", Union(IPv4, Interface)),
				Leaf("destination", "tunnel destination {}", IPv4),
				// Not on an ICX6610 (L3 guide p111).
				Leaf("loopback", "tunnel loopback {}", Port, typed),
				// PMTUD is on by default (L3 guide p114-115).
				Container("path-mtu-discovery", "", typed,
					Flag("disable", "tunnel path-mtu-discovery disable"),
				),
			),
			Container("keepalive", "keepalive {interval} {retries}", typed,
				Leaf("interval", "", Uint(2, 32767)),
				Leaf("retries", "", Uint(1, 255)),
			),
			Container("ip", "",
				ipAddress(Typed),
				Leaf("mtu", "ip mtu {}", Uint(576, 1476), typed),
				ipOSPF(Typed),
				accessGroup(Typed),
			),
			Container("ipv6", "", ipv6Address(Printed), ipv6OSPF(Printed)),
		),
	)
}

// portDot1x is the 802.1X lines of one port. The ICX6430 prints no line for
// force-authorized, and takes a new value over the old. It refuses a filter
// its global table lacks, which the grammar does not have. "dot1x
// disable-filter-strict-security" is "no authentication
// filter-strict-security enable" to the ICX6430, which prints it so.
func portDot1x() *Node {
	return withFlexauth(Container("dot1x", "", printed,
		Leaf("port-control", "dot1x port-control {}", Enum("auto", "force-authorized", "force-unauthorized"),
			Admits(dot1xPort), Evidenced(Captured), Unprinted("force-authorized"), Overwrites()),
		Container("auth-filter", "dot1x auth-filter {id} {vlan}", typed, Admits(authFilter),
			Leaf("id", "", Uint(1, 1024)),
			Leaf("vlan", "", VlanID),
		),
	))
}

// portName is the name of a port; the ICX6430 takes a new one over the old.
func portName(e Evidence) *Node {
	return Leaf("port-name", "port-name {}", Text, Quoted(), Evidenced(e), Overwrites(), Admits(shortPortName))
}

// vrfForwarding moves an interface into a VRF. The switch drops the
// addresses and "interface properties" with it (L3 guide p562), so all of
// the interface's IP configuration goes.
func vrfForwarding(e Evidence) *Node {
	return Container("vrf", "", Leaf("forwarding", "vrf forwarding {}", String, Clears("ip", "ipv6"), Evidenced(e)))
}

func ipAddress(e Evidence) *Node {
	return LeafList("address", "ip address {}", IPv4Interface, PerLine(), Evidenced(e))
}

func ipv6Address(e Evidence) *Node {
	return LeafList("address", "ipv6 address {}", IPv6Interface, PerLine(), Evidenced(e))
}

// bandwidth is printed between the IPv4 and the IPv6 lines of a virtual
// interface (command reference p1473) and first on an ethernet one
// (p1471); the grammar prints it after the IPv4 lines on both. The
// ICX6430 switch image knows no bandwidth of a port, nor "ipv6 enable".
func bandwidth() *Node {
	return Leaf("bandwidth", "bandwidth {}", uint32Type, printed)
}

// ipv6Enable is printed after the addresses (L3 guide p211).
func ipv6Enable() *Node {
	return Flag("enable", "ipv6 enable", printed)
}

// accessGroup applies an IPv4 access list, one per direction; the ICX6430
// prints "in" before "out".
func accessGroup(e Evidence) *Node {
	return List("access-group", "ip access-group {acl} {direction}", "direction", Evidenced(e), Sorted(),
		Leaf("direction", "", Enum("in", "out")),
		Leaf("acl", "", String),
	)
}

// trafficFilter applies an IPv6 access list, one per direction, sorted
// like accessGroup.
func trafficFilter(e Evidence) *Node {
	return List("traffic-filter", "ipv6 traffic-filter {acl} {direction}", "direction", Evidenced(e), Sorted(),
		Leaf("direction", "", Enum("in", "out")),
		Leaf("acl", "", String),
	)
}

// helperAddress is the DHCP relay of an interface: the servers by their
// index (security guide p404).
func helperAddress() *Node {
	return List("helper-address", "ip helper-address {index} {address}", "index", typed,
		Leaf("index", "", Uint(1, 16)),
		Leaf("address", "", IPv4),
	)
}

// speeds are the values of speed-duplex.
var speeds = Enum("10-full", "10-half", "100-full", "100-half", "1000-full", "1000-full-master", "1000-full-slave",
	"10G-full", "10G-full-master", "10G-full-slave", "2500-full", "2500-full-master", "2500-full-slave", "auto")

// trafficLimits are the rate limits of flooded traffic. The switch prints a
// bare rate (traffic management guide p56) where the command reference
// types "kbps" after it (p183, p872, p1689), which the ICX6430 refuses
// ("Invalid input -> kbps"). On an FCX, ICX6430, ICX6450,
// ICX6610 and ICX6650, multicast and unknown unicast have no rate of their
// own: the line without one counts them in the broadcast limit (traffic
// management guide p54, p56-57); the ICX6430 refuses a rate after them. It
// prints that line with a blank after "limit", refuses the one of
// multicast typed again where it is set ("Already Configured Multicast on
// this port"), takes unknown unicast so, and notes that they stop counting
// when the broadcast limit goes.
func trafficLimits() *Node {
	counted := func(kind string, opts ...any) *Node {
		return Container(kind+"-limit", kind+" limit", append([]any{Evidenced(Captured)}, opts...)...)
	}
	return Container("limit", "",
		Container("broadcast-limit", "broadcast limit {rate}", Evidenced(Captured),
			Notes(limitRoundNotes), RemoveNotes(limitRemoveNotes),
			Leaf("rate", "", uint32Type),
		),
		counted("multicast", Admits(multicastLimitOnce)),
		counted("unknown-unicast"),
	)
}

// inlinePower is PoE on a port (command reference p467); its options are
// typed only.
func inlinePower() *Node {
	return Container("inline-power",
		"inline power [power-by-class {power-by-class}] [power-limit {power-limit}] [priority {priority}]",
		Remove("no inline power"),
		Leaf("power-by-class", "", Uint(0, 4), typed),
		Leaf("power-limit", "", Uint(1000, 95000), typed),
		Leaf("priority", "", Uint(1, 3), typed),
	)
}
