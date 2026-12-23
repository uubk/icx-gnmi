package fastiron

import (
	. "github.com/uubk/gnxi-kit/v2/cli/conf" //nolint:staticcheck // the grammar reads as a table with the constructors unqualified
)

// The command reference has no OSPF command: the lines are those of the L3
// guide (p231-317).
var (
	// areaID is an OSPF area, a number or in dotted form, kept as written
	// (L3 guide p232).
	areaID     = Pattern("ospf-area", `[0-9]+|[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+`)
	ospfMetric = Uint(1, 16777215)
	// redistributed are the sources OSPF takes routes from (L3 guide p249).
	redistributed = Enum("bgp", "connected", "rip", "static")
	ospfSeconds   = Uint(0, 65535)
	// lsaFilter is what "ip ospf database-filter" blocks (L3 guide p241).
	lsaFilter = Enum("all", "all-external", "all-external allow-default", "all-external allow-default-and-type4",
		"all-summary-external", "all-summary-external allow-default", "all-summary-external allow-default-and-type4")
)

const (
	routerOSPF   = "router ospf"
	routerOSPFv3 = "ipv6 router ospf"
)

// ospf is OSPFv2 of the default VRF. The manual prints its block before the
// interfaces that name its areas (L3 guide p575).
func ospf() *Node {
	return Container("ospf", routerOSPF, append([]any{Prompt("config-ospf-router"), printed,
		RemoveNotes(ospfRemoveNotes(routerOSPF))}, ospfBody()...)...)
}

// ospfVRF is OSPFv2 of a VRF. The manual names its mode both
// config-ospf-router-vrf-<name> (L3 guide p237) and config-ospf-router
// (p266), so it gives no prompt; the note of its removal is taken to be
// that of the default VRF's.
func ospfVRF() *Node {
	return List("ospf-vrf", routerOSPF+" vrf {vrf}", "vrf", append([]any{typed,
		RemoveNotes(ospfRemoveNotes(routerOSPF)), Leaf("vrf", "", String)}, ospfBody()...)...)
}

func ospfBody() []any {
	return []any{
		// The switch prints the areas in the order they were made (L3 guide p284).
		// A stub area and an NSSA take a cost (L3 guide p233, p235).
		List("area", "area {id} [stub {stub}] [nssa {nssa}] [no-summary {no-summary}]", "id",
			Leaf("id", "", areaID),
			Leaf("stub", "", ospfMetric, typed),
			Leaf("nssa", "", ospfMetric, typed),
			Flag("no-summary", "", typed),
		),
		// The removal takes the advertise flag and the cost or leaves both
		// out (L3 guide p237).
		List("range", "area {area} range {prefix} [{advertise}] [cost {cost}]", "area prefix", typed,
			Remove("no area {area} range {prefix}"),
			Leaf("area", "", areaID),
			Leaf("prefix", "", IPv4Interface),
			Leaf("advertise", "", Enum("advertise", "not-advertise")),
			Leaf("cost", "", ospfMetric),
		),
		List("virtual-link", "area {area} virtual-link {router-id}", "area router-id",
			Leaf("area", "", areaID),
			Leaf("router-id", "", IPv4),
		),
		// A neighbor of a non-broadcast interface (L3 guide p265).
		LeafList("neighbor", "neighbor {}", IPv4, PerLine(), typed),
		defaultOriginate(),
		List("redistribute", "redistribute {source} [route-map {route-map}]", "source", typed,
			Leaf("source", "", redistributed),
			Leaf("route-map", "", String),
		),
		Leaf("distribute-list", "distribute-list route-map {} in", String, typed),
		Leaf("auto-cost", "auto-cost reference-bandwidth {}", Uint(1, 4294967), typed,
			Remove("no auto-cost reference-bandwidth")),
		Leaf("default-metric", "default-metric {}", uint16Type, typed),
		Container("distance", "", typed,
			Leaf("external", "distance external {}", Uint(1, 255)),
			Leaf("inter-area", "distance inter-area {}", Uint(1, 255)),
			Leaf("intra-area", "distance intra-area {}", Uint(1, 255)),
		),
		Leaf("metric-type", "metric-type {}", Enum("type1", "type2"), typed),
		// Both values are typed every time (L3 guide p260, p306).
		Container("timers-spf", "timers spf {delay} {hold-time}", typed,
			Leaf("delay", "", ospfSeconds),
			Leaf("hold-time", "", ospfSeconds),
		),
		Container("timer-throttle-spf", "timer throttle spf {initial-delay} {hold-time} {max-hold-time}", typed,
			Leaf("initial-delay", "", ospfSeconds),
			Leaf("hold-time", "", ospfSeconds),
			Leaf("max-hold-time", "", ospfSeconds),
		),
		Container("graceful-restart", "", typed,
			Flag("enable", "graceful-restart"),
			Leaf("restart-time", "graceful-restart restart-time {}", Uint(10, 1800)),
			Flag("helper-disable", "graceful-restart helper-disable"),
		),
		Flag("default-passive-interface", "default-passive-interface", typed),
	}
}

// ospfv3 is OSPF for IPv6, which takes its router id from "ip router-id".
func ospfv3() *Node {
	return Container("ospfv3", routerOSPFv3, append([]any{Prompt("config-ospf6-router"), printed,
		RemoveNotes(ospfRemoveNotes(routerOSPFv3))}, ospfv3Body()...)...)
}

// ospfv3VRF is OSPF for IPv6 of a VRF (L3 guide p291), typed only.
func ospfv3VRF() *Node {
	return List("ospfv3-vrf", routerOSPFv3+" vrf {vrf}", "vrf", append([]any{typed,
		RemoveNotes(ospfRemoveNotes(routerOSPFv3)), Leaf("vrf", "", String)}, ospfv3Body()...)...)
}

func ospfv3Body() []any {
	return []any{
		List("area", "area {id}", "id", Leaf("id", "", areaID)),
		defaultOriginate(),
		// OSPFv3 takes a metric and its type (L3 guide p299).
		List("redistribute", "redistribute {source} [metric {metric}] [metric-type {metric-type}] [route-map {route-map}]",
			"source", typed,
			Leaf("source", "", redistributed),
			Leaf("metric", "", ospfMetric),
			Leaf("metric-type", "", Enum("type1", "type2")),
			Leaf("route-map", "", String),
		),
	}
}

// defaultOriginate is "default-information-originate", whose removal takes
// none of its options (L3 guide p253, p305).
func defaultOriginate() *Node {
	return Container("default-information-originate",
		"default-information-originate [always {always}] [metric {metric}] [metric-type {metric-type}]",
		typed, Remove("no default-information-originate"),
		Flag("always", ""),
		Leaf("metric", "", ospfMetric),
		Leaf("metric-type", "", Enum("type1", "type2")),
	)
}

// ipOSPF is the OSPFv2 lines of a routed interface (L3 guide p238-241).
// known is the evidence of the lines the manual prints, the others are
// typed.
func ipOSPF(known Evidence) *Node {
	return Container("ospf", "",
		Leaf("area", "ip ospf area {}", areaID, Evidenced(known)),
		Flag("active", "ip ospf active", typed),
		Leaf("auth-change-wait-time", "ip ospf auth-change-wait-time {}", Uint(0, 14400), typed),
		// The switch prints the key encrypted after an encryption digit (L3 guide p238).
		Leaf("authentication-key", "ip ospf authentication-key {}", Key, Secret(encryptedKey), Evidenced(known),
			Remove("no ip ospf authentication-key")),
		Leaf("cost", "ip ospf cost {}", uint16Type, typed),
		Leaf("database-filter", "ip ospf database-filter {} out", lsaFilter, typed),
		Leaf("dead-interval", "ip ospf dead-interval {}", uint16Type, typed),
		Leaf("hello-interval", "ip ospf hello-interval {}", uint16Type, typed),
		// One line per key id, the key printed encrypted like the
		// authentication key (L3 guide p239, which prints the line garbled).
		List("md5-authentication", "", "key-id", typed,
			Leaf("key-id", "", Uint(1, 255)),
			Leaf("key", "ip ospf md5-authentication key-id {key-id} key {}", Key, Secret(encryptedKey),
				Remove("no ip ospf md5-authentication key-id {key-id}")),
		),
		Leaf("md5-key-activation-wait-time", "ip ospf md5-authentication key-activation-wait-time {}",
			Uint(0, 14400), typed),
		Flag("mtu-ignore", "ip ospf mtu-ignore", typed),
		Leaf("network", "ip ospf network {}", Enum("broadcast", "non-broadcast", "point-to-point"), typed),
		Flag("passive", "ip ospf passive", typed),
		Leaf("priority", "ip ospf priority {}", Uint(0, 255), Evidenced(known)),
		Leaf("retransmit-interval", "ip ospf retransmit-interval {}", Uint(0, 3600), typed),
		Leaf("transmit-delay", "ip ospf transmit-delay {}", Uint(0, 3600), typed),
	)
}

// ipv6OSPF is the OSPFv3 lines of a routed interface (L3 guide p308-309).
func ipv6OSPF(known Evidence) *Node {
	return Container("ospf", "",
		Leaf("area", "ipv6 ospf area {}", areaID, Evidenced(known)),
		Flag("active", "ipv6 ospf active", typed),
		Leaf("cost", "ipv6 ospf cost {}", uint16Type, typed),
		Leaf("dead-interval", "ipv6 ospf dead-interval {}", Uint(1, 2147483647), typed),
		Leaf("hello-interval", "ipv6 ospf hello-interval {}", uint16Type, typed),
		Flag("mtu-ignore", "ipv6 ospf mtu-ignore", typed),
		// The guide types "broadcast" and gives "point-to-multipoint" in
		// the syntax (p309).
		Leaf("network", "ipv6 ospf network {}", Enum("broadcast", "point-to-multipoint"), typed),
		Flag("passive", "ipv6 ospf passive", typed),
		Leaf("priority", "ipv6 ospf priority {}", Uint(0, 255), typed),
		Leaf("retransmit-interval", "ipv6 ospf retransmit-interval {}", Uint(0, 3600), typed),
		Leaf("transmit-delay", "ipv6 ospf transmit-delay {}", Uint(0, 3600), typed),
	)
}
