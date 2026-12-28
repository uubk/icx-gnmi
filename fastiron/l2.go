package fastiron

import (
	"fmt"
	"slices"
	"strings"

	. "github.com/uubk/gnxi-kit/v2/cli/conf" //nolint:staticcheck // the grammar reads as a table with the constructors unqualified
)

func stack() *Node {
	return Container("stack", "", Reload(),
		List("unit", "stack unit {id}", "id", Indent(2), Fixed(),
			Leaf("id", "", Uint(1, 12)),
			// The switch states the modules it finds.
			List("module", "module {id} {type}", "id", ReadOnly(),
				Leaf("id", "", Uint(1, 255)),
				Leaf("type", "", String),
			),
			Leaf("priority", "priority {}", Uint(0, 255), Overwrites(), Remove("no priority")),
			Container("stack-trunk", "stack-trunk {from} to {to}",
				Leaf("from", "", Port),
				Leaf("to", "", Port),
			),
			LeafList("stack-port", "stack-port {*}", Port, Remove("no stack-port"), Notes(stackPortNotes)),
		),
		Flag("enable", "stack enable", Notes(stackEnableNotes)),
		Leaf("mac", "stack mac {}", MAC),
	)
}

func lag() *Node {
	return List("lag", "lag {name} {type} id {id}", "name",
		Remove("no lag {name}"), Prompt("config-lag-{name}"),
		Leaf("name", "", String),
		Leaf("type", "", Enum("dynamic", "static")),
		Leaf("id", "", Uint(1, 256)),
		LeafList("ports", "ports {*}", Port, Ports("ethernet")),
		Leaf("primary-port", "primary-port {}", Port),
		Leaf("lacp-timeout", "lacp-timeout {}", Enum("short", "long"), Overwrites()),
		Flag("deploy", "deploy"),
		// The lines of a deployed LAG (command reference p337, p978, p1681).
		Leaf("trunk-threshold", "trunk-threshold {}", Uint(1, 8), typed),
		List("port-name", "", "port", typed,
			Leaf("port", "", Port),
			Leaf("name", "port-name {} ethernet {port}", String),
		),
		LeafList("disable", "disable {*}", Port, Ports("ethernet"), typed),
	)
}

// vlan is the VLANs, which the ICX6430 prints by their id, a new one too.
func vlan() *Node {
	return List("vlan", "vlan {id} [name {name}] by port", "id",
		Overwrites(), Remove("no vlan {id}"), Prompt("config-vlan-{id}"), Sorted(), Admits(unreservedVLAN),
		FixedWhen(func(vlan Tree) bool { return vlan["id"] == defaultVLAN }),
		Leaf("id", "", VlanID),
		Leaf("name", "", String),
		// The ICX6430 answers a port list it takes with a note, and one it
		// takes out with none where ports are left; where none are, with a
		// note, and it leaves the VLAN's mode.
		LeafList("tagged", "tagged {*}", Port, Ports(portKeyword), Notes(portsNotes), Admits(inDefaultVLAN),
			RemoveNotes(portsRemoveNotes), RemoveLeaves(noPortsLeft)),
		LeafList("untagged", "untagged {*}", Port, Ports(portKeyword), Notes(portsNotes), Admits(inDefaultVLAN),
			RemoveNotes(portsRemoveNotes), RemoveLeaves(noPortsLeft)),
		Leaf("router-interface", "router-interface ve {}", Uint(1, 4095), routerOnly),
		Container("spanning-tree", "",
			// A switch image runs STP in every VLAN by default (L2 guide
			// p235, p237): the ICX6430 switch image takes the line and
			// prints nothing, and warns of a VLAN without ports.
			Flag("enable", "spanning-tree", Admits(portsHeld(emptySTPVLAN)), routerOnly),
			Flag("rstp", "spanning-tree rstp"),
			Flag("ieee-802-1w", "spanning-tree 802-1w"),
			// The ICX6430 takes a new priority over the old, in a VLAN without
			// ports too; it takes the 802.1W priority of a VLAN that does not
			// run 802.1W, or has no ports, and prints nothing for it. Where the
			// VLAN runs 802.1W with ports it prints it after "spanning-tree
			// 802-1w" and takes a new one over the old.
			Leaf("priority", "spanning-tree priority {}", uint16Type0, Evidenced(Captured), Overwrites()),
			Leaf("ieee-802-1w-priority", "spanning-tree 802-1w priority {}", uint16Type0, Evidenced(Captured),
				Admits(rstpPriority), Overwrites()),
			// RSTP settings of a port in the VLAN (command reference p1578),
			// which the ICX6430 refuses in a VLAN that does not run 802.1W.
			// It prints one line per port, the port after "ethe", which it
			// takes typed, the ports sorted, and the settings in one line
			// (seen: "path-cost 20000 admin-edge-port", "priority 64
			// admin-edge-port"); the port alone is incomplete. A line typed
			// with path-cost or priority alone adds it to those held; one
			// with admin-pt2pt-mac alone replaced admin-edge-port; one with
			// admin-edge-port alone left path-cost and priority; one with
			// both flags printed admin-pt2pt-mac alone, as an interface takes
			// one of them (p1576): the grammar holds no port with both
			// (Fills). It types the whole line, which keeps path-cost and
			// priority (Stays); where path-cost and priority stand to each
			// other is a guess.
			List("ieee-802-1w-port", "spanning-tree 802-1w ethe {port} [path-cost {path-cost}] [priority {priority}] "+
				"[admin-edge-port {admin-edge-port}] [admin-pt2pt-mac {admin-pt2pt-mac}]", "port",
				Evidenced(Captured), Sorted(), Content(), Overwrites(), Admits(rstpOn), Fills(onePortLink),
				Leaf("port", "", Port),
				Flag("admin-edge-port", ""),
				Flag("admin-pt2pt-mac", ""),
				Leaf("path-cost", "", uint32Type, Stays()),
				Leaf("priority", "", UintStep(0, 240, 16), Stays()),
			),
		),
		webAuth(),
		// The VLAN of the management address of a switch image, and its
		// gateways, the lowest metric in use (command reference p318). The
		// switch prints two blanks after "default-gateway".
		Flag("management-vlan", "management-vlan", switchOnly),
		List("default-gateway", "default-gateway  {address} {metric}", "address", switchOnly,
			Leaf("address", "", IPv4),
			Leaf("metric", "", Uint(1, 5)),
		),
		// IGMP snooping of the VLAN (command reference p871-882). The ICX6430
		// takes a new version over the old.
		Container("multicast", "", Evidenced(Captured),
			// Snooping of this VLAN against the global "ip multicast". How
			// the ICX6430 combines the two is not seen.
			Leaf("mode", "multicast {}", Enum("active", "passive", "disable-multicast-snoop"), Overwrites(), Evidenced(Typed)),
			Leaf("version", "multicast version {}", Uint(2, 3), Overwrites()),
			Flag("tracking", "multicast tracking"),
			Flag("fast-leave-v2", "multicast fast-leave-v2"),
			// The ICX6430 prints "ethe", takes a port typed again, and
			// takes and drops ports the VLAN does not hold, with a warning.
			LeafList("router-port", "multicast router-port {*}", Port, Ports(portKeyword), Repeats(RepeatTaken),
				Admits(routerPortsHeld)),
		),
		// The ICX6430 ignores it in a VLAN without ports, and knows no
		// shutdown-disable in a VLAN ("Invalid input -> shutdown-disable").
		Flag("loop-detection", "loop-detection", Evidenced(Captured), Admits(portsHeld(""))),
	)
}

// webAuth is Web Authentication of a VLAN (command reference p147, p400,
// p1723), whose prompt names the VLAN ("config-vlan-10-webauth", seen on
// the ICX6430). The ICX6430 refuses it in a VLAN without ports.
func webAuth() *Node {
	return Container("webauth", "webauth", Admits(webauthPorts), Prompt("config-vlan-{id}-webauth"),
		Flag("enable", "enable"),
		Container("auth-mode", "",
			// The ICX6430 prints it with its methods; the line without them
			// it takes and prints nothing for, which the grammar leaves out.
			// It prints nothing for "auth-methods radius" either, the
			// default: such a block counts as absent (Fills).
			Container("username-password", "auth-mode username-password auth-methods {auth-methods*}",
				Content(), Fills(defaultAuthMethods),
				LeafList("auth-methods", "", Enum("local", "radius")),
			),
		),
	)
}

// defaultAuthMethods takes away the methods of Web Authentication where
// they are the default, RADIUS alone.
func defaultAuthMethods(_, t Tree) {
	if m, _ := t["auth-methods"].([]string); slices.Equal(m, []string{"radius"}) {
		delete(t, "auth-methods")
	}
}

// notInDefaultVLAN is how the ICX6430 refuses "tagged ethe 1/1/4 to 1/1/6"
// for ports untagged in other VLANs.
const notInDefaultVLAN = "error - port %s are not member of default vlan"

// inDefaultVLAN admits ports to a VLAN only where no VLAN other than the
// default one has them untagged: such a port has left the default VLAN, and
// the switch takes it into no other (seen for "tagged" on the ICX6430,
// guessed for "untagged"). A port of several VLANs is tagged in each, its
// untagged traffic set by dual-mode (L2 guide p.302, p.415).
func inDefaultVLAN(n *Node, top, vlan Tree, value any) error {
	ports, _ := value.([]string)
	vlans, _ := top["vlan"].([]Tree)
	var held []string
	for _, v := range vlans {
		if v["id"] == defaultVLAN || v["id"] == vlan["id"] {
			continue
		}
		untagged, _ := v["untagged"].([]string)
		for _, p := range ports {
			if slices.Contains(untagged, p) && !slices.Contains(held, p) {
				held = append(held, p)
			}
		}
	}
	if len(held) == 0 {
		return nil
	}
	line, _ := n.Line(vlan, held, false)
	_, list, _ := strings.Cut(line, " ")
	return &PrintedError{Text: fmt.Sprintf(notInDefaultVLAN, list)}
}
