package fastiron

import (
	. "github.com/uubk/gnxi-kit/v2/cli/conf" //nolint:staticcheck // the grammar reads as a table with the constructors unqualified
)

// spanningTree is the single spanning tree of all VLANs (command reference
// p1574-1584), typed only.
func spanningTree() *Node {
	return Container("spanning-tree", "", typed,
		Flag("single", "spanning-tree single"),
		Flag("single-rstp", "spanning-tree single rstp"),
		Flag("single-802-1w", "spanning-tree single 802-1w"),
		Leaf("single-priority", "spanning-tree single priority {}", uint16Type0),
		Leaf("single-802-1w-priority", "spanning-tree single 802-1w priority {}", uint16Type0),
	)
}

// mstp is MSTP (command reference p853-868), typed only. Its port lists are
// taken to print like a VLAN's.
func mstp() *Node {
	return Container("mstp", "", typed,
		Leaf("scope", "mstp scope {}", Enum("all", "pvst")),
		Leaf("name", "mstp name {}", String),
		Leaf("revision", "mstp revision {}", uint16Type0),
		Leaf("force-version", "mstp force-version {}", Uint(0, 3)),
		Leaf("forward-delay", "mstp forward-delay {}", Uint(4, 30)),
		Leaf("hello-time", "mstp hello-time {}", Uint(1, 10)),
		Leaf("max-age", "mstp max-age {}", Uint(6, 40)),
		Leaf("max-hops", "mstp max-hops {}", Uint(1, 40)),
		List("instance", "", "id",
			Leaf("id", "", Uint(0, 4094)),
			LeafList("vlan", "mstp instance {id} vlan {}", VlanID, PerLine()),
			Leaf("priority", "mstp instance {id} priority {}", uint16Type0),
		),
		LeafList("admin-edge-port", "mstp admin-edge-port {*}", Port, Ports(portKeyword)),
		LeafList("admin-pt2pt-mac", "mstp admin-pt2pt-mac {*}", Port, Ports(portKeyword)),
		LeafList("disable", "mstp disable {*}", Port, Ports(portKeyword)),
		Flag("edge-port-auto-detect", "mstp edge-port-auto-detect"),
		Flag("start", "mstp start"),
	)
}

// portSTP is the spanning tree protections a port prints before inline
// power. The ICX6430 notes that the designated protection goes.
func portSTP() *Node {
	return Container("stp", "", typed,
		Flag("root-protect", "spanning-tree root-protect", Evidenced(Captured)),
		Flag("designated-protect", "spanning-tree designated-protect", Evidenced(Captured),
			RemoveNotes(designatedProtectRemoveNotes)),
	)
}
