package fastiron

import (
	. "github.com/uubk/gnxi-kit/v2/cli/conf" //nolint:staticcheck // the grammar reads as a table with the constructors unqualified
)

var authOrder = Enum("dot1x mac-auth", "mac-auth dot1x")

// authentication is flexible authentication: 802.1X and MAC
// authentication as 08.0.20 and later print them (upgrade guide p17-21,
// security guide p260-269). The switch prints it after the VLANs and
// before the interfaces (upgrade guide p18).
//
// The ICX6430 prints the 802.1X and MAC authentication settings but enable
// one level deep with no "authentication" line above them where the block
// holds nothing else (Headless); it prints no line for auth-order dot1x
// mac-auth, max-hw-age 70 and max-sw-age 120, the defaults (command
// reference p55, p801, p803); it takes a new value of each setting over the
// old, a port list of 802.1X or MAC authentication typed again, and cdp
// after fdp in pass-through, which it prints sorted. It refuses a
// restricted or critical VLAN without ports ("Error - Vlan 3003 does not
// exist", as for a VLAN that is not there: security guide p260 calls such a
// VLAN inactive) and takes one with a tagged port, refuses
// auth-fail-action without a restricted VLAN, and 802.1X or MAC
// authentication on a port untagged in a VLAN other than the default one.
// It prints the critical VLAN before the default one; where the restricted
// VLAN stands among them is a guess.
func authentication() *Node {
	return Container("authentication", "authentication", Prompt("config-authen"), Evidenced(Captured), Content(),
		Leaf("critical-vlan", "critical-vlan {}", VlanID, Admits(activeAuthVLAN), Evidenced(Captured), Overwrites()),
		Leaf("auth-default-vlan", "auth-default-vlan {}", VlanID, Admits(vlanThere), Evidenced(Captured), Overwrites()),
		Leaf("restricted-vlan", "restricted-vlan {}", VlanID, Admits(activeAuthVLAN), Evidenced(Captured), Overwrites()),
		Flag("auth-fail-action", "auth-fail-action restricted-vlan", Admits(restrictedVLANSet)),
		Leaf("auth-order", "auth-order {}", authOrder, Unprinted(authOrder.Values()[0])),
		Container("auth-vlan-mode", "", Flag("multiple-untagged", "auth-vlan-mode multiple-untagged", Evidenced(Captured))),
		Flag("re-authentication", "re-authentication", Evidenced(Captured)),
		Leaf("reauth-period", "reauth-period {}", uint32Type, Evidenced(Captured), Overwrites()),
		Leaf("max-hw-age", "max-hw-age {}", uint16Type, Evidenced(Captured), Unprinted("70"), Overwrites()),
		Leaf("max-sw-age", "max-sw-age {}", uint16Type, Evidenced(Captured), Unprinted("120"), Overwrites()),
		Container("disable-aging", "", Evidenced(Captured),
			Flag("all", "disable-aging"),
			Flag("permitted-mac-only", "disable-aging permitted-mac-only"),
			Flag("denied-mac-only", "disable-aging denied-mac-only"),
		),
		Container("dot1x", "",
			Flag("enable", "dot1x enable", Admits(defaultVLANSet), Evidenced(Captured)),
			LeafList("ports", "dot1x enable {*}", Port, Ports(portKeyword), Admits(authPorts), Repeats(RepeatTaken),
				Evidenced(Captured)),
			Leaf("max-req", "dot1x max-req {}", Uint(1, 10), Headless(), Evidenced(Captured), Overwrites()),
			Leaf("max-reauth-req", "dot1x max-reauth-req {}", Uint(1, 10), Headless(), Evidenced(Captured), Overwrites()),
			Container("timeout", "", Evidenced(Captured),
				Leaf("quiet-period", "dot1x timeout quiet-period {}", uint16Type, Headless(), Overwrites()),
				Leaf("supplicant", "dot1x timeout supplicant {}", uint16Type, Headless(), Overwrites()),
				Leaf("tx-period", "dot1x timeout tx-period {}", uint16Type, Headless(), Overwrites()),
			),
		),
		Container("mac-authentication", "",
			Flag("enable", "mac-authentication enable", Admits(defaultVLANSet), Evidenced(Captured)),
			LeafList("ports", "mac-authentication enable {*}", Port, Ports(portKeyword), Admits(authPorts),
				Repeats(RepeatTaken), Evidenced(Captured)),
			Flag("dot1x-override", "mac-authentication dot1x-override", Headless(), Evidenced(Captured)),
			// The password the switch sends in place of the MAC address
			// (command reference p793); the ICX6430 prints it encrypted
			// after the digit 1.
			Leaf("password-override", "mac-authentication password-override {}", Key, Secret(encryptedKey1),
				Remove("no mac-authentication password-override"), Headless(), Evidenced(Captured), Overwrites()),
			Container("password-format", "mac-authentication password-format {format} [upper-case {upper-case}]",
				Headless(), Evidenced(Captured),
				Leaf("format", "", Enum("xx-xx-xx-xx-xx-xx", "xxxx.xxxx.xxxx", "xxxxxxxxxxxx")),
				Flag("upper-case", ""),
			),
		),
		// On by default (command reference p431); the ICX6430 finds "no
		// filter-strict-security" incomplete, and prints "no
		// filter-strict-security enable".
		Bool("filter-strict-security", "filter-strict-security enable", true, Evidenced(Captured)),
		// What passes a port before its client is authenticated (p965).
		LeafList("pass-through", "pass-through {}", Enum("cdp", "fdp", "lldp"), PerLine(), Sorted(),
			Repeats(RepeatTaken), Evidenced(Captured)),
	)
}

// portAuthentication is the flexible authentication of one port, which
// the ICX6430 refuses while neither 802.1X nor MAC authentication is
// enabled; it refuses the order of the methods on a port neither is
// enabled on. It prints these lines first in the port, takes a new value
// of each over the old, and prints no line for the defaults of p128 and
// p130 and the order of the global default. It takes strict filter
// security, on by default (p125), and prints nothing for it, and its "no"
// line when off. It refuses a default VLAN that is the global one.
func portAuthentication() *Node {
	return withFlexauth(Container("authentication", "", Evidenced(Captured),
		Leaf("auth-default-vlan", "authentication auth-default-vlan {}", VlanID, Admits(notGlobalDefaultVLAN), Overwrites()),
		Leaf("max-sessions", "authentication max-sessions {}", Uint(1, 1024), Unprinted("2"), Overwrites()),
		Leaf("auth-order", "authentication auth-order {}", authOrder, Evidenced(Captured), Admits(authPort),
			Unprinted(authOrder.Values()[0]), Overwrites()),
		Flag("auth-vlan-mode", "authentication auth-vlan-mode multiple-untagged"),
		Leaf("disable-aging", "authentication disable-aging {}", Enum("permitted-mac-only", "denied-mac-only"),
			Overwrites()),
		Container("dos-protection", "",
			Flag("enable", "authentication dos-protection enable"),
			Leaf("mac-limit", "authentication dos-protection mac-limit {}", uint16Type, Overwrites()),
		),
		// The removal takes no VLAN (command reference p123). The ICX6430
		// refused a VLAN without ports ("Error - Incorrect VLAN 3003
		// specified for port 1/1/4"), as it does a global restricted VLAN.
		Leaf("fail-action", "authentication fail-action restricted-vlan {}", VlanID, Evidenced(Captured),
			Remove("no authentication fail-action restricted-vlan"), Admits(failVLAN), Overwrites()),
		Bool("filter-strict-security", "authentication filter-strict-security enable", true, Evidenced(Captured)),
		Leaf("reauth-timeout", "authentication reauth-timeout {}", Uint(60, 0xffffffff), Evidenced(Captured),
			Unprinted("60"), Overwrites()),
		Flag("source-guard-protection", "authentication source-guard-protection enable"),
		// A VLAN is typed after critical-vlan only, and the removal takes
		// it too (p133); the ICX6430 refuses critical-vlan without one where
		// no global critical VLAN is set, takes and prints it with one, and
		// takes a new VLAN over the old; the global critical VLAN typed it
		// prints as no VLAN (Fills). "dot1x auth-timeout-action" and
		// "mac-authentication auth-timeout-action" are this line to the
		// ICX6430, which prints them so.
		Container("timeout-action", "authentication timeout-action {action} [{vlan}]", Admits(criticalVLANOnly), Overwrites(),
			Fills(globalCriticalVLAN),
			Leaf("action", "", Enum("success", "failure", "critical-vlan")),
			Leaf("vlan", "", VlanID, Evidenced(Captured)),
		),
	))
}

// portMACAuthentication is the MAC authentication lines of one port
// (command reference p760-787). "mac-authentication dos-protection" is
// "authentication dos-protection" to the ICX6430, which prints it so. It
// takes the other lines and prints nothing for them, with flexible
// authentication or without: the model ignores them.
func portMACAuthentication() *Node {
	return Container("mac-authentication", "", typed,
		Leaf("apply-mac-auth-filter", "mac-authentication apply-mac-auth-filter {}", Uint(1, 1024),
			Admits(ignoredWithFlexauth)),
		Flag("enable-dynamic-vlan", "mac-authentication enable-dynamic-vlan", Admits(ignored)),
	)
}

// aaa is AAA. A method list is the default one (command reference
// p56-60), but for "aaa authentication enable implicit-user", which takes
// no methods and prints after the default list of enable.
func aaa() *Node {
	return Container("aaa", "",
		List("authentication", "aaa authentication {service} {list} [{method*}]", "service list",
			Leaf("service", "", String),
			Leaf("list", "", Enum("default", "implicit-user")),
			LeafList("method", "", String),
		),
		Flag("login-privilege-mode", "aaa authentication login privilege-mode"),
		// The level is the privilege level of commands (security guide p44).
		List("authorization", "aaa authorization {service} [{level}] default {method*}", "service", printed,
			Leaf("service", "", Enum("commands", "exec")),
			Leaf("level", "", Uint(0, 5)),
			LeafList("method", "", String),
		),
		List("accounting", "aaa accounting {service} [{level}] default start-stop {method*}", "service", printed,
			Leaf("service", "", Enum("commands", "dot1x", "exec", "system")),
			Leaf("level", "", Uint(0, 5)),
			LeafList("method", "", String),
		),
	)
}

// radiusServer is printed by an old release only (security guide p200);
// the options of a host are typed, each after the one before it (command
// reference p1041), as the ICX6430 refuses them otherwise. The ICX6430
// prints no line for the default retransmit count, and takes a new key,
// retransmit count or timeout over the old, and a host typed again with
// other options, but for the key, which only the removal of the host takes
// away (seen). It refuses port-only after the key ("Invalid input ->
// port-only"). It prints a host typed with auth-port 1645 alone as
// "auth-port 1645 acct-port 1813 default", and one with auth-port 1812
// alone bare (Fills).
func radiusServer() *Node {
	return Container("radius-server", "", printed,
		List("host", "radius-server host {address} [auth-port {auth-port} [acct-port {acct-port} [{usage} "+
			"[key {key} [dot1x {dot1x}]]]]]", "address",
			Remove("no radius-server host {address}"), Evidenced(Captured), Fills(hostPorts("1812", "1813")), Overwrites(),
			Leaf("address", "", IP),
			Leaf("auth-port", "", uint16Type),
			Leaf("acct-port", "", uint16Type, Evidenced(Captured)),
			Leaf("usage", "", Enum("default", "authentication-only", "accounting-only"), typed),
			Leaf("key", "", Key, Secret(encryptedKey), Evidenced(Captured), Stays()),
			Flag("dot1x", "", Evidenced(Captured)),
		),
		Leaf("key", "radius-server key {}", Key, Secret(encryptedKey), Remove("no radius-server key"), Evidenced(Captured),
			Overwrites()),
		Leaf("retransmit", "radius-server retransmit {}", Uint(1, 5), Evidenced(Captured), Unprinted("3"), Overwrites()),
		Leaf("timeout", "radius-server timeout {}", Uint(1, 60), Evidenced(Captured), Overwrites()),
	)
}

// tacacsServer is printed in the security guide (p44, p55); the options of
// a host are typed, nested as those of a RADIUS server (p1640). The ICX6430
// prints a host typed with auth-port 4949 alone as "auth-port 4949
// default", and one with auth-port 49 alone bare (Fills); a host typed again
// replaces its options but the key, which stays where the line leaves it
// out (seen). It refuses an accounting port ("Invalid input -> acct-port
// 4950 default").
func tacacsServer() *Node {
	return Container("tacacs-server", "", printed,
		List("host", "tacacs-server host {address} [auth-port {auth-port} [{usage} [key {key}]]]",
			"address", Remove("no tacacs-server host {address}"), Evidenced(Captured), Fills(hostPorts("49", "")), Overwrites(),
			Leaf("address", "", IP),
			Leaf("auth-port", "", uint16Type),
			Leaf("usage", "", Enum("default", "authentication-only", "authorization-only", "accounting-only"), typed),
			Leaf("key", "", Key, Secret(encryptedKey), Evidenced(Captured), Stays()),
		),
		Leaf("key", "tacacs-server key {}", Key, Secret(encryptedKey), Remove("no tacacs-server key"), Overwrites(),
			Evidenced(Captured)),
	)
}

// hostPorts fills a RADIUS or TACACS+ host as the ICX6430 prints it: with an
// authentication port, the accounting port acct (none for TACACS+, empty)
// and the usage "default" where they are left out; and bare where these
// are the defaults, auth the authentication port, and nothing follows.
func hostPorts(auth, acct string) func(_, host Tree) {
	return func(_, host Tree) {
		if _, ok := host["auth-port"]; !ok {
			return
		}
		if _, ok := host["acct-port"]; !ok && acct != "" {
			host["acct-port"] = acct
		}
		if _, ok := host["usage"]; !ok {
			host["usage"] = "default"
		}
		for name := range host {
			switch name {
			case "address", "auth-port", "acct-port", "usage":
			default:
				return
			}
		}
		if host["auth-port"] == auth && (acct == "" || host["acct-port"] == acct) && host["usage"] == "default" {
			delete(host, "auth-port")
			delete(host, "acct-port")
			delete(host, "usage")
		}
	}
}
