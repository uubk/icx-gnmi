package fastiron

import (
	"net"
	"strconv"
	"strings"

	. "github.com/uubk/gnxi-kit/v2/cli/conf" //nolint:staticcheck // the grammar reads as a table with the constructors unqualified
)

// aclRule is a line of an access list, a rule or a remark, kept as text.
// The order of the lines is that of the list.
var aclRule = Statement("permit", "deny", "remark")

// numberedACL is the access lists 1-99 (standard) and 100-199 (extended),
// one line per rule (security guide p131). The ICX6430 prints them after
// the interfaces, sorted, and refuses a rule of an extended list in a
// standard one.
func numberedACL() *Node {
	return List("access-list", "", "id", Evidenced(Captured), PrintedAfter("interface"), Sorted(),
		Leaf("id", "", Uint(1, 199)),
		LeafList("rule", "access-list {id} {}", aclRule, PerLine(), Ordered(), Admits(standardRule)),
	)
}

// standardRule admits in a standard access list, numbered up to 99 or
// named so, a rule that names the source alone: any, a host, or an
// address and mask.
func standardRule(_ *Node, _, acl Tree, v any) error {
	id, _ := acl["id"].(string)
	if n, err := strconv.Atoi(id); (err != nil || n > 99) && acl["type"] != "standard" {
		return nil
	}
	w := strings.Fields(v.(string))
	if len(w) < 2 || w[0] == "remark" || w[1] == "any" || w[1] == "host" || net.ParseIP(w[1]) != nil {
		return nil
	}
	return refused(invalidInput, strings.Join(w[2:], " "))
}

// namedACL is the named IPv4 access lists; the block is printed like an
// IPv6 one. The ICX6430 prints them after the interfaces, sorted by name,
// and no list without a rule; such a list is there all the same, and a
// list of the other type and its name is refused ("A named standard access
// list with this name already exists."). A standard list refuses a rule of
// an extended one ("Invalid input -> host 198.51.100.52 any"). The prompt
// of an extended one shows config-ext-nacl, without its name; that of a
// standard one is taken to show config-std-nacl.
func namedACL() *Node {
	return List("access-list", "ip access-list {type} {name}", "name", Evidenced(Captured), Content(), PrintedAfter("interface"),
		Sorted(), Admits(namedACLType), Prompt("config-*-nacl"),
		Leaf("type", "", Enum("standard", "extended")),
		Leaf("name", "", String),
		LeafList("rule", "{}", aclRule, PerLine(), Ordered(), Admits(standardRule)),
	)
}

// ipv6ACL is the IPv6 access lists (security guide p169), which the
// ICX6430 prints after the interfaces, one without a rule too.
func ipv6ACL() *Node {
	return List("access-list", "ipv6 access-list {name}", "name", Evidenced(Captured), PrintedAfter("interface"),
		Prompt("config-ipv6-access-list {name}"),
		Leaf("name", "", String),
		LeafList("rule", "{}", aclRule, PerLine(), Ordered()),
	)
}

// namedACLType admits a named list where none of its name has another type.
func namedACLType(_ *Node, top, _ Tree, v any) error {
	acl, _ := v.(Tree)
	lists, _ := tree(top, "ip")["access-list"].([]Tree)
	for _, l := range lists {
		if l["name"] == acl["name"] && l["type"] != acl["type"] {
			return refused(namedACLExists, l["type"])
		}
	}
	return nil
}
