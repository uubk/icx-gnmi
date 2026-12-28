package fastiron

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	. "github.com/uubk/gnxi-kit/v2/cli/conf" //nolint:staticcheck // the grammar reads as a table with the constructors unqualified
)

// snmpLevel is the security level of SNMPv3: authentication and privacy.
var snmpLevel = Enum("auth", "noauth", "priv")

// noLevel is the security level of a group of SNMPv1 or v2c, which has
// none: its line leaves the level out.
const noLevel = "none"

// groupLevel is the security level of a group, those of SNMPv3 in the
// order of their numbers in the SNMP access table (RFC 3415).
var groupLevel = Enum("noauth", "auth", "priv", noLevel)

// snmpTraps are the traps "snmp-server enable traps" names that are on by
// default (command reference p1553); mac-notification is off by default
// (p1556).
var snmpTraps = Enum("authentication", "cold-start", "fan-failure", "fan-speed-change", "link-down", "link-oam",
	"link-up", "mac-authentication", "metro-ring", "module-inserted", "module-removed", "new-root", "nlp-phy-40g",
	"power-supply-failure", "redundant-module", "temperature", "topology-change", "udld", "vsrp")

// snmpServer is the SNMP agent (command reference p1546-1571, admin guide
// p28, p150-161). Communities and the community of a host are printed
// after an encryption digit (admin guide p28, p151).
func snmpServer() *Node {
	return Container("snmp-server", "", typed,
		// A view of the MIB (p1571). The ICX6430 prints it before the
		// communities, the subtree by the name of its longest known
		// prefix ("mib-2" for 1.3.6.1.2.1, "mgmt.2" for 1.3.6.1.2.2), and
		// takes that name typed; it prints two blanks before the type, the
		// views in the order they were made, and refuses a view typed again
		// and a name it does not know ("Invalid MIB subtree").
		List("view", "snmp-server view {name} {subtree}  {type}", "name subtree", Evidenced(Captured), Admits(viewOnce),
			Leaf("name", "", String),
			Leaf("subtree", "", oidSubtree),
			Leaf("type", "", Enum("included", "excluded")),
		),
		// One line per community: read-write replaces read-only (p1546).
		// The ICX6430 masks the name, so that its communities print alike
		// and no line can name one of them. It prints a word after the
		// access in double quotes, where the manual has the ACL ('ro
		// "default"'); the word is no view: "view default" prints as such.
		// The word typed without quotes prints as "", typed in quotes as
		// typed, and a community typed without a word prints none, so the
		// word is held and typed with its quotes. What it is is not known.
		// Its removal is typed without that word: on the ICX6430 "no
		// snmp-server community <name> rw "default"" for a community it
		// lacks cleared the word of another one, which then printed as "".
		List("community", "snmp-server community {name} {access} [view {view}] [{acl}]", "name", Evidenced(Captured),
			Remove("no snmp-server community {name} {access}"),
			Leaf("name", "", Key, Secret(secretMask)),
			Leaf("access", "", Enum("ro", "rw")),
			Leaf("view", "", String, Evidenced(Captured)),
			Leaf("acl", "", quotedWord, Evidenced(Captured)),
		),
		// The ICX6430 prints the contact and the traps after the
		// communities, the location after "enable vlan", with the blanks
		// typed, and takes a new contact, location or holddown time over the
		// old, and a trap turned off again. It takes "enable traps
		// mac-notification" and prints nothing for it.
		Leaf("contact", "snmp-server contact {}", Text, Quoted(), Evidenced(Captured), Overwrites()),
		Container("enable-traps", "", Evidenced(Captured),
			Leaf("holddown-time", "snmp-server enable traps holddown-time {}", Uint(1, 600), Overwrites()),
			Flag("mac-notification", "snmp-server enable traps mac-notification", typed,
				Admits(func(*Node, Tree, Tree, any) error { return &Ignored{} })),
			// A trap turned off prints as its "no" line.
			LeafList("off", "no snmp-server enable traps {}", snmpTraps, PerLine(), Repeats(RepeatTaken),
				Remove("snmp-server enable traps {}")),
		),
		// The VLAN whose clients may reach the agent (p1551). The ICX6430
		// holds one, and takes a new one over it.
		Leaf("enable-vlan", "snmp-server enable vlan {}", VlanID, Evidenced(Captured), Overwrites()),
		Leaf("location", "snmp-server location {}", Text, Quoted(), Evidenced(Captured), Overwrites()),
		// A trap receiver: of SNMP v1 or v2c with a community, of v3 with a
		// security level and a user, each with a port after them (p1561).
		// The ICX6430 keys a host by its address and version: "version v2c"
		// typed where the address has a host of v1 adds a second host. A
		// line without a version is of v1, its removal too: "no snmp-server
		// host <address>" removes the host of v1 and answers "error: cannot
		// configure trap host" where the address has none; "no snmp-server
		// host <address> version v2c" removes that of v2c. The removal of a
		// host of v3 is typed with its level and user, as p1561 has it, a
		// guess. It prints the hosts by address and version, whatever the
		// order made (two of v1 typed either way round, v1 typed after v2c),
		// and a new one of v1 before one of v3 it had at a lower address:
		// that those of v3 come last is a guess, as is the order of another
		// version at another address, which fits the manual's listing
		// (acl-management.conf). It prints a host of v1 or v2c without a
		// community with one it masks, whose value is not known, and takes a
		// host typed again with another community. It refuses a community or
		// a port typed without a version ("Invalid input"), a security level
		// for v1 ("Invalid input -> <user>": the level is the community
		// there) and a port without a community ("Invalid input -> <port>":
		// "port" is the community there).
		List("host", "snmp-server host {address} [version {version} [{security-level} {user}] [{community}] [port {port}]]",
			"address version", Evidenced(Captured), Derive(maskedCommunity), Grouped(snmpV3Last), Sorted(), Overwrites(),
			Remove("no snmp-server host {address} [version {version} [{security-level} {user}]]"), RemoveAbsent(noTrapHost),
			Admits(hostSecurity),
			Leaf("address", "", IPv4),
			Leaf("version", "", Enum("v1", "v2c", "v3"), Implied("v1")),
			Leaf("security-level", "", snmpLevel),
			Leaf("user", "", String),
			Leaf("community", "", Key, Secret(secretMask)),
			Leaf("port", "", uint16Type, typed),
		),
		// A group of SNMPv3 users and its views (p1559, admin guide p153).
		// The switch prints the views read, write, notify, "none" for one
		// not given, where the manuals type notify first. The ICX6430 keys
		// a group of v3 by its security level too: "conftest v3 auth"
		// typed where "conftest v3 noauth" is adds a second group, whose
		// removal leaves the first. It refuses a group typed again
		// ("Error:  Access Entry already exists."), and a security level
		// but for v3 ("Invalid input -> auth"). It printed "default v3",
		// "conftest v1" and "conftest2 v2c" in that order, the last two
		// typed the other way round, and "conftest v3 noauth" before
		// "conftest v3 auth", typed the other way round. The grammar takes
		// the order of the index of the SNMP access table (RFC 3415): a
		// name by its length first, then the version and the level, each
		// by its number: a guess that fits. A group of v3 typed without a
		// level prints "noauth" (seen twice).
		List("group", "snmp-server group {name} {version} [{security-level}] [access {access}] "+
			"[read {read}] [write {write}] [notify {notify}]", "name version security-level", Evidenced(Captured),
			Admits(groupOnce), Grouped(nameLength), Sorted(), Fills(v3NoAuth),
			Leaf("name", "", String),
			Leaf("version", "", Enum("v1", "v2c", "v3")),
			Leaf("security-level", "", groupLevel, Unprinted(noLevel)),
			Leaf("access", "", String),
			Leaf("read", "", String),
			Leaf("write", "", String),
			Leaf("notify", "", String),
		),
		// An SNMPv3 user (p1569, admin guide p154-155, p161). A key typed
		// as a password the switch turns into a digest localized to its
		// engine ID (RFC 3414) and prints after "encrypted", the form in
		// which it is typed back; a client states the password
		// (HeldSNMPKeys compares it with the digest). The ICX6430 refuses
		// a user typed again ("Error:  User already exists.") and an SHA
		// digest of other than 40 hexadecimal digits; it printed a user of
		// a shorter name, "conftest" and "conftest2" in that order, the
		// last two typed the other way round: by length, then by name, as
		// the groups. The removal names the user, its group and "v3"
		// alone (p1569 has the rest optional).
		List("user", "snmp-server user {name} {group} v3 [access {access}] "+
			"[[encrypted] auth {auth} {auth-key} [priv [encrypted] {priv} {priv-key}]]", "name", Evidenced(Captured),
			Remove("no snmp-server user {name} {group} v3"),
			Admits(snmpUser), Grouped(nameLength), Sorted(),
			Leaf("name", "", String),
			Leaf("group", "", String),
			Leaf("access", "", Uint(1, 99), Evidenced(Captured)),
			Leaf(leafAuth, "", Enum(authMD5, authSHA)),
			Leaf(leafAuthKey, "", snmpPassword, Secret(secretMask)),
			Leaf(leafPriv, "", Enum("aes", "des")),
			Leaf(leafPrivKey, "", privPassword, Secret(secretMask)),
		),
		// The ICX6430 switch image does not know it ("Invalid input ->
		// trap-source ethernet 1/1/4").
		Leaf("trap-source", "snmp-server trap-source {}", Interface, routerOnly),
	)
}

// quotedWord is a word in double quotes, "" too.
var quotedWord = Pattern("quoted-word", `"[^" ]*"`)

// mibNames are the names of the MIB subtrees of SNMPv2-SMI (RFC 2578) by
// their object identifiers; the ICX6430 printed mib-2 and mgmt, the others
// are taken to print alike.
var mibNames = map[string]string{
	"1.3.6.1":       "internet",
	"1.3.6.1.1":     "directory",
	"1.3.6.1.2":     "mgmt",
	"1.3.6.1.2.1":   "mib-2",
	"1.3.6.1.3":     "experimental",
	"1.3.6.1.4":     "private",
	"1.3.6.1.4.1":   "enterprises",
	"1.3.6.1.5":     "security",
	"1.3.6.1.6":     "snmpV2",
	"1.3.6.1.6.3":   "snmpModules",
	"1.3.6.1.6.3.1": "snmpMIB",
}

// mibWords are the names a subtree may start with: those of mibNames and
// the groups of MIB-II (RFC 1213), which the switch is taken to know.
var mibWords = append(slices.Collect(maps.Values(mibNames)),
	"system", "interfaces", "at", "ip", "icmp", "tcp", "udp", "egp", "transmission", "snmp")

// oidSubtree is a subtree of a view: an object identifier, held as the
// switch prints it, with its longest prefix that has a name named; typed
// so too. A first part that is neither a number nor a name is refused.
var oidSubtree = Word(func(s string) (string, error) {
	parts := strings.Split(s, ".")
	for _, p := range parts[1:] {
		if _, err := strconv.ParseUint(p, 10, 32); err != nil {
			return "", fmt.Errorf("%q: %s", s, badMIBSubtree)
		}
	}
	if _, err := strconv.ParseUint(parts[0], 10, 32); err != nil && !slices.Contains(mibWords, parts[0]) {
		return "", fmt.Errorf("%q: %s", s, badMIBSubtree)
	}
	for i := len(parts); i > 0; i-- {
		if name, ok := mibNames[strings.Join(parts[:i], ".")]; ok {
			return strings.Join(append([]string{name}, parts[i:]...), "."), nil
		}
	}
	return s, nil
})

// noTrapHost is how the ICX6430 refuses the removal of a host it lacks.
const noTrapHost = "error: cannot configure trap host"

// snmpV3Last puts the hosts of SNMPv3 after the others.
func snmpV3Last(host Tree) int {
	if host["version"] == "v3" {
		return 1
	}
	return 0
}

// nameLength orders entries by the length of their name.
func nameLength(e Tree) int {
	name, _ := e["name"].(string)
	return len(name)
}

// maskedCommunity prints a host of v1 or v2c without a community as the
// ICX6430 does: with a community it masks.
func maskedCommunity(host Tree) {
	for _, name := range []string{"security-level", "user", "community"} {
		if _, ok := host[name]; ok {
			return
		}
	}
	if host["version"] != "v3" {
		host["community"] = secretMask
	}
}

// v3NoAuth gives a group its security level: "noauth" to one of SNMPv3
// without one.
func v3NoAuth(_, group Tree) {
	group["security-level"] = levelOf(group)
}

// levelOf is the security level of a group: "noauth" for one of SNMPv3
// without one.
func levelOf(group Tree) string {
	level, _ := group["security-level"].(string)
	if group["version"] == "v3" && (level == "" || level == noLevel) {
		return "noauth"
	}
	return cmp.Or(level, noLevel)
}

// groupOnce admits a group that is not there, with a security level in a
// group of SNMPv3 only.
func groupOnce(_ *Node, top, _ Tree, v any) error {
	g, _ := v.(Tree)
	groups, _ := tree(top, "snmp-server")["group"].([]Tree)
	if slices.ContainsFunc(groups, func(e Tree) bool {
		return e["name"] == g["name"] && e["version"] == g["version"] && levelOf(e) == levelOf(g)
	}) {
		return refused(groupExists)
	}
	if level := levelOf(g); level != noLevel && g["version"] != "v3" {
		return refused(invalidInput, level)
	}
	return nil
}

// The leaves of an SNMPv3 user that HeldSNMPKeys reads.
const (
	leafAuth    = "auth"
	leafAuthKey = "auth-key"
	leafPriv    = "priv"
	leafPrivKey = "priv-key"
	authMD5     = "md5"
	authSHA     = "sha"
)

// snmpPassword is the password of an SNMPv3 authentication key: at least 8
// characters (admin guide p155), at most 16 for MD5 and 20 for SHA (command
// reference of 08.0.90). The digest is longer.
var snmpPassword = Localized(secretMask, 8, 20)

// privPassword is the password of an SNMPv3 privacy key: the ICX6430 on
// 08.0.30 refuses an AES one of more than 16 characters ("Priv password
// cannot be more than 16 characters"); that DES has the same limit is a
// guess.
var privPassword = Localized(secretMask, 8, 16)

// isDigest reports whether key, a key of an SNMPv3 user, is a digest.
func isDigest(key string) bool { return snmpPassword.Encrypted(key) }

// authDigits are the hexadecimal digits of an authentication digest: the
// ICX6430 refused an SHA digest of 32 ("Error:  Auth key has to be 40 hex
// characters long."); that MD5 takes 32 is the length of its digest.
var authDigits = map[string]int{authMD5: 32, authSHA: 40}

// snmpUser refuses an SNMPv3 user the switch holds, and a digest of the
// wrong length for its algorithm.
func snmpUser(_ *Node, top, _ Tree, v any) error {
	u, _ := v.(Tree)
	users, _ := tree(top, "snmp-server")["user"].([]Tree)
	if slices.ContainsFunc(users, func(e Tree) bool { return e["name"] == u["name"] }) {
		return refused(userExists)
	}
	auth, _ := u[leafAuth].(string)
	if key, ok := u[leafAuthKey].(string); ok && authDigits[auth] > 0 && isDigest(key) && len(key) != authDigits[auth] {
		return refused(authKeyLength, authDigits[auth])
	}
	return nil
}

// hostSecurity admits a trap receiver with a security level and user only
// for v3, which needs them, and a port only after a community or a user;
// it ignores a line with a port after a community.
func hostSecurity(_ *Node, _, _ Tree, v any) error {
	h, _ := v.(Tree)
	user, named := h["user"].(string)
	_, community := h["community"]
	switch {
	case h["version"] == "v3" && !named:
		return refused(incomplete)
	case h["version"] != "v3" && named:
		return refused(invalidInput, user)
	}
	port, ok := h["port"].(string)
	switch {
	case ok && !named && !community:
		return refused(invalidInput, port)
	case ok && community:
		// The ICX6430 took "port 80" after the community of a host of v1
		// it held without one, and printed the host as before.
		return &Ignored{}
	}
	return nil
}
