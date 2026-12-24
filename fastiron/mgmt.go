package fastiron

import (
	"fmt"
	"slices"
	"strings"

	. "github.com/uubk/gnxi-kit/v2/cli/conf" //nolint:staticcheck // the grammar reads as a table with the constructors unqualified
)

// clock is printed by an older product (L3 guide p284).
func clock() *Node {
	return Container("clock", "", printed,
		Flag("summer-time", "clock summer-time", Evidenced(Captured)),
		Container("timezone", "clock timezone {region} {zone}", Evidenced(Captured),
			Leaf("region", "", Enum("gmt", "us")),
			Leaf("zone", "", String),
		),
	)
}

// enable holds the passwords of the privilege levels, which the switch
// takes again like a username's (command reference p392-396).
func enable() *Node {
	password := func(level string) *Node {
		return Leaf(level+"-password", "enable "+level+"-password {}", Key, Secret(secretMask), typed,
			Overwrites(), Remove("no enable "+level+"-password"))
	}
	return Container("enable", "",
		Flag("aaa-console", "enable aaa console"),
		// Needed by ARP inspection and DHCP snooping in a VRF (security
		// guide p399, p404).
		Flag("acl-per-port-per-vlan", "enable acl-per-port-per-vlan", Reload(), Notes(reloadNotes)),
		password("super-user"),
		password("port-config"),
		password("read-only"),
	)
}

// LoginPassword returns the configured password of user, including any encryption prefix.
func LoginPassword(tree Tree, user string) string {
	users, _ := tree["username"].([]Tree)
	for _, entry := range users {
		if entry["name"] == user {
			password, _ := entry["password"].(string)
			return password
		}
	}
	return ""
}

// EnablePassword returns the configured super-user password.
func EnablePassword(tree Tree) string {
	enable, _ := tree["enable"].(Tree)
	password, _ := enable["super-user-password"].(string)
	return password
}

// ClearPassword returns the text of a password the switch can authenticate
// with, where value is neither masked nor encrypted.
func ClearPassword(value string) (string, bool) {
	value = strings.TrimPrefix(value, "0 ")
	return value, value != "" && value != secretMask && !Key.Encrypted(value)
}

// SCPDisabled is the value of /ip/ssh/scp that keeps the switch from taking
// a file over SCP (security guide p.100).
const SCPDisabled = "disable"

// ssh is the SSH server (command reference p571-586). Its yes/no settings
// are taken to print only where they differ from the default.
func ssh() *Node {
	yesNo := Enum("yes", "no")
	return Container("ssh", "", typed,
		Leaf("authentication-retries", "ip ssh authentication-retries {}", Uint(1, 5)),
		Leaf("idle-time", "ip ssh idle-time {}", uint16Type),
		Leaf("key-authentication", "ip ssh key-authentication {}", yesNo),
		Leaf("password-authentication", "ip ssh password-authentication {}", yesNo),
		Leaf("permit-empty-password", "ip ssh permit-empty-password {}", yesNo),
		Leaf("port", "ip ssh port {}", uint16Type),
		Leaf("scp", "ip ssh scp {}", Enum("enable", SCPDisabled)),
		Leaf("timeout", "ip ssh timeout {}", uint16Type),
	)
}

// syslogLevels are the levels of the local log buffer; all but debugging
// are on by default (command reference p740, p751).
var syslogLevels = Enum("alerts", "critical", "emergencies", "errors", "informational", "notifications", "warnings")

// The ICX6430 prints the facility and the hosts before "logging console",
// "no logging on" and "logging cli-command" after it, the hosts and the
// levels taken off the buffer sorted, a host with two blanks before its
// port; it refuses a host typed again, takes
// a level taken off again, and takes a new facility over the old. It takes
// "logging buffered debugging" and prints nothing for it. A host is a
// server by its address and port, 514 when not printed: the ICX6430 takes
// a port of an address it has as another server ("Error - duplicate log
// server: 198.51.100.50, udp port 514" for the address alone typed again).
// It answers "logging buffered" and its removal with the reload note, and
// takes a new size over the old.
func logging() *Node {
	return Container("logging", "", typed,
		Leaf("buffered", "logging buffered {}", Uint(1, 1000), Reload(), Notes(reloadNotes), RemoveNotes(reloadNotes),
			Evidenced(Captured), Overwrites()),
		// A level taken off the buffer prints as its "no" line.
		LeafList("buffered-off", "no logging buffered {}", syslogLevels, PerLine(), Sorted(),
			Repeats(RepeatTaken), Remove("logging buffered {}"), Evidenced(Captured)),
		Leaf("facility", "logging facility {}", String, Overwrites(), Evidenced(Captured)),
		List("host", "logging host {address} [  udp-port {udp-port}]", "address udp-port", Sorted(),
			Admits(logServerOnce), Evidenced(Captured),
			Leaf("address", "", IPv4),
			Leaf("udp-port", "", uint16Type, Unprinted("514")),
		),
		// Printed after "ip route" (stacking guide p197).
		Flag("console", "logging console", Evidenced(Captured)),
		Bool("on", "logging on", true, Evidenced(Captured)),
		Flag("cli-command", "logging cli-command", Evidenced(Captured)),
		Flag("persistence", "logging persistence", Evidenced(Captured)),
	)
}

// banner is the banners. A text of several lines is typed after "banner
// <kind> <delimiter>", which the switch answers with textRequest (admin
// guide p82). The ICX6430 prints the delimiter typed after "banner motd",
// the text, an empty line as the delimiter alone, and the delimiter at the
// end of the last line, without the blanks a line was typed with.
func banner() *Node {
	text := func(kind string, opts ...Option) *Node {
		return Leaf(kind, "banner "+kind+" {}", Delimited, append([]Option{Body(), Overwrites(),
			Remove("no banner " + kind), OpenNotes(textRequestNote)}, opts...)...)
	}
	return Container("banner", "", typed,
		text("exec", Evidenced(Captured)),
		text("incoming", Evidenced(Captured)),
		Flag("motd-require-enter-key", "banner motd require-enter-key", Evidenced(Captured)),
		text("motd", Evidenced(Captured)),
	)
}

// errdisable is the recovery of ports an error disabled (L2 guide p308,
// a printed fragment).
//
// The ICX6430 prints it after the VLANs, the causes sorted, and takes a
// cause typed again.
func errdisable() *Node {
	return Container("errdisable", "", printed,
		LeafList("recovery-cause", "errdisable recovery cause {}",
			Enum("all", "bpduguard", "loam-critical-event", "loop-detection", "packet-inerror-detect", "pvstplus-protect"),
			PerLine(), Sorted(), Repeats(RepeatTaken), Evidenced(Captured)),
		// The ICX6430 takes a new interval over the old.
		Leaf("recovery-interval", "errdisable recovery interval {}", Uint(10, 65535), Evidenced(Captured), Overwrites()),
	)
}

// webManagement is on for HTTP and off for HTTPS by default. The ICX6430
// answers the removal of HTTPS with a note.
func webManagement() *Node {
	return Container("web-management", "", typed,
		Bool("http", "web-management http", true, Evidenced(Captured)),
		Bool("https", "web-management https", false, Evidenced(Captured), RemoveNotes(httpsRemoveNotes)),
	)
}

// ntp is the NTP client and server, which replaces SNTP (admin guide p41,
// command reference p73-1573).
//
// The ICX6430 holds one line, NTP off ("disable") or its server off
// ("disable serve"). It takes "disable" over "disable serve" and prints
// "disable" alone, and keeps "disable" where "disable serve" is typed over
// it, without a word; "no disable" and "no disable serve" remove the line
// they name. It takes a new stratum over the old and prints the servers,
// then the peers, in the order made. The switch image knows no
// "source-interface" ("Invalid input -> source-interface ethernet
// 1/1/4"): its ports have no address.
func ntp() *Node {
	return Container("ntp", "ntp", Prompt("config-ntp"),
		Container("disable", "disable [serve {serve}]", Evidenced(Captured), Overwrites(), KeepsWhen(ntpDisableKept),
			Flag("serve", ""),
		),
		Flag("authenticate", "authenticate", Evidenced(Captured)),
		List("authentication-key", "authentication-key key-id {id} {type} {key}", "id", Evidenced(Captured),
			Remove("no authentication-key key-id {id}"), Admits(ntpOnce(ntpKeyExists)),
			Leaf("id", "", uint16Type),
			Leaf("type", "", Enum("md5", "sha1")),
			Leaf("key", "", Key, Secret(encryptedKey)),
		),
		Leaf("source-interface", "source-interface {}", Interface, typed, routerOnly),
		Leaf("access-control-vlan", "access-control vlan {}", VlanID, typed, Admits(ntpVLAN)),
		Container("master", "master [stratum {stratum}]", Evidenced(Captured), Overwrites(),
			Leaf("stratum", "", Uint(2, 15))),
		ntpAssociation("server"),
		ntpAssociation("peer"),
	)
}

// ntpAssociation is a server or a peer with its options (command reference
// p966, p1103). The ICX6430 prints none of the defaults of version, minpoll
// and maxpoll (4, 6 and 10, p1103), and warns on two lines of a key it does
// not hold.
func ntpAssociation(kind string) *Node {
	return List(kind, kind+" {address} [version {version}] [key {key}] [minpoll {minpoll}] [maxpoll {maxpoll}] [burst {burst}]",
		"address", Evidenced(Captured), Admits(ntpOnce(ntpAssociationExists)), Notes(ntpKeyNotes),
		Leaf("address", "", IP),
		Leaf("version", "", Uint(3, 4), typed, Unprinted("4")),
		Leaf("key", "", uint16Type, Evidenced(Captured)),
		Leaf("minpoll", "", Uint(4, 17), typed, Unprinted("6")),
		Leaf("maxpoll", "", Uint(4, 17), typed, Unprinted("10")),
		Flag("burst", "", Evidenced(Captured)),
	)
}

// ntpDisableKept keeps "disable", NTP off, where "disable serve" is typed
// over it.
func ntpDisableKept(held, line Tree) bool {
	_, serving := held["serve"]
	_, serve := line["serve"]
	return !serving && serve
}

// What the ICX6430 prints for NTP lines.
const (
	ntpKeyExists         = "Error: The key id %s is already present"
	ntpAssociationExists = "Error: The server/peer association entry is already present"
	ntpVLANMissing       = "Error: VLAN id %s is not configured."
	ntpKeyMissing        = "Warning: The key string is not configured for key %s.\n         This command will not be effective until the key is configured"
)

// ntpOnce refuses an entry of the NTP block that the block holds, by its
// keys, with text, which names the first key where it has a verb for it.
func ntpOnce(text string) func(n *Node, top, block Tree, v any) error {
	return func(n *Node, _, block Tree, v any) error {
		entries, _ := block[n.Name].([]Tree)
		e, _ := v.(Tree)
		if n.Entry(entries, e) == nil {
			return nil
		}
		if strings.Contains(text, "%s") {
			return refused(text, e[n.Keys[0]])
		}
		return refused("%s", text)
	}
}

// ntpVLAN admits the VLAN of NTP access control where it holds a port; the
// ICX6430 refused a VLAN without ports, which is taken for one that is not
// there too.
func ntpVLAN(_ *Node, top, _ Tree, v any) error {
	id, _ := v.(string)
	if ports, ok := vlanPorts(top, id); ok && len(ports) > 0 {
		return nil
	}
	return refused(ntpVLANMissing, id)
}

// ntpKeyNotes are the warning of a server or peer whose key the NTP block
// does not hold.
var ntpKeyNotes = Note{
	Lines: notePattern(`Warning: The key string is not configured for key [0-9]+\.`,
		`This command will not be effective until the key is configured`),
	Print: func(line string, block Tree) string {
		f := strings.Fields(line)
		i := slices.Index(f, "key")
		if i < 0 || i+1 >= len(f) {
			return ""
		}
		keys, _ := block["authentication-key"].([]Tree)
		if slices.ContainsFunc(keys, func(k Tree) bool { return k["id"] == f[i+1] }) {
			return ""
		}
		return fmt.Sprintf(ntpKeyMissing, f[i+1])
	},
}
