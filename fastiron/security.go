package fastiron

import (
	"reflect"
	"slices"
	"strconv"

	. "github.com/uubk/gnxi-kit/v2/cli/conf" //nolint:staticcheck // the grammar reads as a table with the constructors unqualified
)

// DHCP snooping, ARP inspection and IP source guard (security guide
// p396-415), typed only. The guide states that an ICX 6xxx does not run
// them together with 802.1X or MAC authentication (p402).

// dhcpSnooping is the VLANs DHCP snooping watches, one line each, which the
// ICX6430 prints sorted and takes again.
func dhcpSnooping() *Node {
	return Container("dhcp-snooping", "", Evidenced(Captured),
		LeafList("vlan", "ip dhcp snooping vlan {}", VlanID, PerLine(), Admits(activeVLAN), Sorted(),
			Repeats(RepeatTaken)),
	)
}

// arpInspection is the VLANs ARP inspection watches, one line each. The
// ICX6430 takes a VLAN that is there and holds a port only, with a warning
// that it flushes the VLAN's ARP entries, prints them sorted and takes one
// again.
func arpInspection() *Node {
	return Container("arp-inspection", "", typed,
		LeafList("vlan", "ip arp inspection vlan {}", VlanID, PerLine(), Admits(activeVLAN), Sorted(),
			Repeats(RepeatTaken), Notes(arpInspectionNotes), Evidenced(Captured)),
		Flag("syslog-disable", "ip arp inspection syslog disable", Evidenced(Captured)),
	)
}

// portSecurity is MAC port security, globally (with the mode prompt of
// security guide p190) and on a port (p191-194), whose prompt names the
// port and its speed ("config-port-security-e1000-1/1/4"). The ICX6430 prints the lines inside one level deeper, and
// no "port security" line of a port without content. It takes a new
// maximum over the old. It answers "no violation restrict" with "Type
// "violation shutdown" to switch to the other mode" and keeps it; the
// action is taken to change by typing the other one (Overwrites). The age
// of restrict is 5 minutes by default (p1708).
func portSecurity() *Node {
	return Container("port-security", "port security", Evidenced(Captured), Content(),
		Prompt("config-port-security-e*-{port}"),
		Flag("enable", "enable"),
		Leaf("maximum", "maximum {}", Uint(0, 4160), Overwrites()),
		portSecurityAge(),
		Container("violation", "violation {action} [{minutes}]", Overwrites(), Evidenced(Captured),
			Leaf("action", "", Enum("restrict", "shutdown")),
			Leaf("minutes", "", Uint(0, 1440)),
		),
		// A secure address names its VLAN: the ICX6430 prints one typed
		// without a VLAN on a port untagged in VLAN 5 with "5", prints them
		// in the order made, and refuses one past the maximum, 1 by default
		// ("Error - Could not add Secure MAC to port 1/1/4"), one it has,
		// and one of a VLAN that does not hold the port (secureMAC). The
		// guide prints one of a tagged port with the VLAN twice (p192),
		// which the grammar does not read.
		List("secure-mac-address", "secure-mac-address {mac} [{vlan}]", "mac", Admits(secureMAC),
			Leaf("mac", "", MAC),
			Leaf("vlan", "", VlanID, Evidenced(Captured)),
		),
	)
}

func globalPortSecurity() *Node {
	return Container("port-security", "port security", Prompt("config-port-security"), typed,
		Flag("enable", "enable"),
		portSecurityAge(),
		Leaf("autosave", "autosave {}", Uint(15, 1440)),
	)
}

// portSecurityAge is how long a secure address stays, in minutes; with
// absolute it goes when the time is up.
func portSecurityAge() *Node {
	return Container("age", "age {minutes} [absolute {absolute}]",
		Leaf("minutes", "", Uint(0, 1440)),
		Flag("absolute", ""),
	)
}

// raGuard is IPv6 RA guard: policies, with the mode prompt
// "config-ipv6-RAG-policy <name>" (command reference p655, seen on the
// ICX6430), and the VLANs they apply to (p656).
// The lines of a policy are typed only.
// The ICX6430 prints no line for the maximum preference high, the default
// (p828), takes a new one over the old, and refuses the policy of a VLAN
// that is not there.
func raGuard() *Node {
	return Container("raguard", "",
		List("policy", "ipv6 raguard policy {name}", "name", Prompt("config-ipv6-RAG-policy {name}"),
			Leaf("name", "", String),
			Flag("logging", "logging", Evidenced(Captured)),
			Leaf("maximum-preference", "maximum-preference {}", Enum("high", "low", "medium"), Evidenced(Captured),
				Unprinted("high"), Overwrites()),
			// It names an "ipv6 prefix-list" (p985), which the grammar does
			// not have; the ICX6430 switch image refuses it ("Invalid input
			// -> prefix-list conftest").
			Leaf("prefix-list", "prefix-list {}", String, typed, routerOnly),
		),
		// The ICX6430 refuses a VLAN without ports ("ERROR: vlan 3001 not
		// defined or active."), and prints the VLANs sorted.
		List("vlan", "ipv6 raguard vlan {vlan} policy {policy}", "vlan", Admits(activeRAGuardVLAN), Sorted(),
			Leaf("vlan", "", VlanID),
			Leaf("policy", "", String),
		),
	)
}

// secureMACVLAN gives the secure addresses of port, an entry of "interface
// ethernet", without a VLAN the VLAN other than the default one that holds
// the port untagged, as the ICX6430 prints them.
func secureMACVLAN(top, port Tree) {
	p, _ := port[leafPort].(string)
	var vid string
	vlans, _ := top["vlan"].([]Tree)
	for _, v := range vlans {
		if untagged, _ := v[leafUntag].([]string); v[leafVLANID] != defaultVLAN && slices.Contains(untagged, p) {
			vid, _ = v[leafVLANID].(string)
		}
	}
	if vid == "" {
		return
	}
	macs, _ := tree(port, "port-security")["secure-mac-address"].([]Tree)
	for _, m := range macs {
		if _, ok := m["vlan"]; !ok {
			m["vlan"] = vid
		}
	}
}

// secureMACRoom admits a secure address up to the maximum of the port, 1
// where none is set; block is the port security of the port.
func secureMACRoom(_ *Node, top, block Tree, v any) error {
	macs, _ := block["secure-mac-address"].([]Tree)
	mac, _ := v.(Tree)["mac"]
	if slices.ContainsFunc(macs, func(m Tree) bool { return m["mac"] == mac }) {
		return nil
	}
	limit := 1
	if m, ok := block["maximum"].(string); ok {
		limit, _ = strconv.Atoi(m)
	}
	if len(macs) < limit {
		return nil
	}
	return refused(secureMACFull, portOf(top, block))
}

// portOf is the port whose port security block is, empty if none.
func portOf(top, block Tree) string {
	ports, _ := tree(top, "interface")["ethernet"].([]Tree)
	for _, e := range ports {
		if ps := tree(e, "port-security"); ps != nil && reflect.ValueOf(ps).Pointer() == reflect.ValueOf(block).Pointer() {
			p, _ := e[leafPort].(string)
			return p
		}
	}
	return ""
}
