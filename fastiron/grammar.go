// Package fastiron is the grammar of the FastIron 08.0.30 configuration
// language. The order of the nodes is the order the switch prints them in.
//
// The evidence of a node tells how its line is known: nodes the capture in
// testdata shows are Captured, the others come from the 08.0.30 manuals.
package fastiron

import (
	"strconv"
	"sync"

	. "github.com/uubk/gnxi-kit/v2/cli/conf" //nolint:staticcheck // the grammar reads as a table with the constructors unqualified
)

// Organization is the organization of the YANG modules of this module.
const Organization = "uubk"

// YANGModule names the YANG module of the grammar.
func YANGModule() Module {
	return Module{
		Name:         "icx-fastiron",
		Namespace:    "urn:uubk:icx-fastiron",
		Prefix:       "icx",
		Organization: Organization,
		Description:  "Configuration of Brocade/Ruckus ICX switches running FastIron 08.0.30, shaped like its CLI.",
		Revision:     "2026-11-29",
	}
}

const (
	exitAddressFamily = "exit-address-family"
	exitVRF           = "exit-vrf"
	// secretMask is what the switch prints in place of a password.
	secretMask = "....."
	// encryptedKey stands for a key typed in clear text, which the switch
	// prints encrypted after a digit, "radius-server key 2 $ZHNn..." on the
	// ICX6430: what it encrypts to is not known.
	encryptedKey = "2 $....."
	// encryptedKey1 is the same after the digit 1, as the ICX6430 prints
	// "mac-authentication password-override".
	encryptedKey1 = "1 $....."
	defaultVLAN   = "1"
	// portKeyword is the word the switch prints before a port of a list.
	portKeyword = "ethe"
)

var (
	addressFamily = Enum("ipv4", "ipv6")
	uint32Type    = Uint(0, 0xffffffff)
	uint16Type    = Uint(1, 0xffff)
	uint16Type0   = Uint(0, 0xffff)
	printed       = Evidenced(Printed)
	// hostname is one word without the characters that end it in a prompt,
	// by which the session reads the mode, and without "?", which asks for
	// help.
	hostname = Pattern("hostname", `[^#>()?\s]+`)
	typed    = Evidenced(Typed)
	// multicastAgeType is the age interval of IGMP snooping: the ICX6430
	// takes one that is no multiple of 20 as the next multiple
	// ("Membership time must be multiple of 20. Changed to 160" for 141).
	multicastAgeType = UintStep(20, 26000, 20)
)

// Grammar returns the compiled grammar, one tree shared by every caller.
func Grammar() *Node { return compiled() }

var compiled = sync.OnceValue(func() *Node {
	root, err := Compile(grammar())
	if err != nil {
		panic(err)
	}
	return root
})

func grammar() *Node {
	return Container("fastiron", "",
		Leaf("version", "ver {}", String, ReadOnly()),
		stack(),
		Flag("global-stp", "global-stp"),
		spanningTree(),
		lag(),
		vlan(),
		// The ICX6430 prints it after the VLANs, and takes a new one over the
		// old; where it stands to errdisable is a guess.
		Leaf("loop-detection-interval", "loop-detection-interval {}", Uint(1, 100), Evidenced(Captured), Overwrites()),
		errdisable(),
		mstp(),
		authentication(),
		router(List("system-max", "system-max {name} {value}", "name", Reload(), Overwrites(), Notes(systemMaxNotes),
			Leaf("name", "", String),
			Leaf("value", "", uint32Type),
		)),
		router(vrf()),
		aaa(),
		// The ICX6430 prints it after aaa, and takes a new one over the old.
		Leaf("console-timeout", "console timeout {}", Uint(0, 240), Evidenced(Captured), Overwrites()),
		// Printed between aaa and enable by an ICX6430 switch image, which
		// answers the line and its removal with a note of its own.
		Flag("jumbo", "jumbo", Reload(), Admits(jumboOnce), Notes(jumboNotes), RemoveNotes(jumboRemoveNotes)),
		numberedACL(),
		enable(),
		Leaf("hostname", "hostname {}", hostname, Overwrites(), Host()),
		Container("ip", "",
			// The ICX6430 prints ARP inspection and DHCP snooping before its
			// address.
			arpInspection(),
			dhcpSnooping(),
			// The management address of a switch image.
			Leaf("address", "ip address {}", IPv4Interface, switchOnly),
			// A switch image prints it (admin guide p57, command reference
			// p1161).
			Leaf("default-gateway", "ip default-gateway {}", IPv4, printed, switchOnly),
			// A router image prints the DHCP client off as this line, a
			// switch image as "no ip dhcp-client enable" after the DNS lines.
			Container("dhcp-client", "", routerOnly, Flag("disable", "ip dhcp-client disable")),
			// An ICX6610 router image prints the server after the DHCP
			// client line, before the DNS lines; an ICX6430 switch image
			// after its DHCP client line, which follows the DNS lines.
			dhcpServer(),
			Container("dns", "",
				// Printed before the servers (L3 guide p44).
				// The ICX6430 takes a name typed again.
				LeafList("domain-list", "ip dns domain-list {}", String, PerLine(), Repeats(RepeatTaken), Evidenced(Captured)),
				// The ICX6430 adds the servers a line names to those it holds,
				// at the end, passes over those it holds, and takes away
				// those "no" names (p509 types the removal with them). The
				// order is the order of asking.
				LeafList("server-address", "ip dns server-address {*}", IP, Members(), Ordered(), Repeats(RepeatTaken)),
			),
			// On by default (command reference p497).
			Bool("dhcp-client-enable", "ip dhcp-client enable", true, switchOnly),
			// IGMP snooping, passive by default (command reference p540-551).
			// The ICX6430 prints the interval and the version after the mode,
			// takes a new mode, interval, version or leave wait time over the
			// old, and prints no line for version 2, the default.
			Container("multicast", "", Evidenced(Captured), Fills(multicastAge),
				Leaf("mode", "ip multicast {}", Enum("active", "passive"), Overwrites()),
				Leaf("query-interval", "ip multicast query-interval {}", Uint(10, 3600), Overwrites()),
				Leaf("version", "ip multicast version {}", Uint(2, 3), Overwrites(), Unprinted("2")),
				// Seconds before a port leaves after a leave message (p545).
				Leaf("leave-wait-time", "ip multicast leave-wait-time {}", Uint(1, 5), Overwrites()),
				// The ICX6430 sets it to 140 with a query interval of 60, and
				// keeps it when the interval changes; twice the interval and
				// 20, rounded up to a multiple of 20, is a guess
				// (multicastAge).
				Leaf("age-interval", "ip multicast age-interval {}", multicastAgeType, Overwrites(), Notes(membershipNotes)),
			),
			// The ICX6430 switch image knows none of the source interfaces
			// ("Invalid input -> radius source-interface ethernet 1/1/4").
			Leaf("radius-source-interface", "ip radius source-interface {}", Interface, typed, routerOnly),
			router(staticRoutes()),
			Leaf("router-id", "ip router-id {}", IPv4, typed, routerOnly),
			ssh(),
			Leaf("syslog-source-interface", "ip syslog source-interface {}", Interface, typed, routerOnly),
			Leaf("tacacs-source-interface", "ip tacacs source-interface {}", Interface, typed, routerOnly),
			namedACL(),
		),
		Container("ipv6", "",
			Flag("unicast-routing", "ipv6 unicast-routing", routerOnly),
			raGuard(),
			ipv6ACL(),
		),
		logging(),
		// The ICX6430 takes 0 or 10-570 seconds ("Error - 600 not equal to 0
		// or between 10 and 570"), and prints "mac-age-time 500" as "mac-age
		// 500" after "logging console". It takes "mac-age 500" typed, and a
		// new value over the old.
		Leaf("mac-age-time", "mac-age {}", Uint(0, 86400), Evidenced(Captured), Admits(macAge), Overwrites()),
		Leaf("management-vrf", "management-vrf {}", String, typed, routerOnly),
		globalPortSecurity(),
		Container("telnet", "", Bool("server", "telnet server", true)),
		// The privilege level stands before the password: 0 super-user,
		// the default, which the ICX6430 does not print, 4 port-config, 5
		// read-only (command reference p1698).
		List("username", "username {name} [privilege {privilege}] password {password}", "name",
			Overwrites(), Remove("no username {name}"),
			Leaf("name", "", String),
			Leaf("privilege", "", Enum("0", "4", "5"), Unprinted("0"), Evidenced(Captured)),
			Leaf("password", "", Key, Secret(secretMask)),
		),
		// An ICX6430 switch image prints the RADIUS key after the users,
		// SNMP after it, the clock after SNMP, and a banner after
		// web-management, before the interfaces. It prints "cdp run" and
		// "fdp run" right after the users too; where they stand to the
		// RADIUS and TACACS+ lines is a guess.
		radiusServer(),
		tacacsServer(),
		Flag("cdp-run", "cdp run", Evidenced(Captured)),
		Flag("fdp-run", "fdp run", Evidenced(Captured)),
		snmpServer(),
		clock(),
		ntp(),
		webManagement(),
		banner(),
		// The ICX6430 switch image does not know it ("Invalid input").
		Container("hitless-failover", "", routerOnly, Flag("enable", "hitless-failover enable")),
		router(ospf()),
		router(ospfVRF()),
		router(ospfv3()),
		router(ospfv3VRF()),
		sflow(),
		mirrorPort(),
		interfaces(),
		Container("router", "", routerOnly, bgp()),
		Container("lldp", "", Flag("run", "lldp run")),
	)
}

// Marks of the nodes only one kind of image has: a switch image does not
// route, and has a management address, gateway and DHCP client of its own.
var (
	routerOnly = OnImage(RouterImage)
	switchOnly = OnImage(SwitchImage)
)

// router marks n as a node only a router image has.
func router(n *Node) *Node {
	routerOnly(n)
	return n
}

// multicastAge gives IGMP snooping with a query interval and no age interval
// the one the ICX6430 sets: twice the interval and 20 seconds.
func multicastAge(_, m Tree) {
	q, ok := m["query-interval"].(string)
	if _, has := m["age-interval"]; !ok || has {
		return
	}
	if n, err := strconv.Atoi(q); err == nil {
		if age, err := multicastAgeType.Canonical(strconv.Itoa(2*n + 20)); err == nil {
			m["age-interval"] = age
		}
	}
}
