package fastiron

import (
	. "github.com/uubk/gnxi-kit/v2/cli/conf" //nolint:staticcheck // the grammar reads as a table with the constructors unqualified
)

const (
	nodeSFlow      = "sflow"
	nodeMonitor    = "monitor"
	nodeMirror     = "mirror-port"
	leafDirection  = "direction"
	leafForwarding = "forwarding"
	maxCollectors  = 4
)

// Administration guide pp249–257. The configured rate, not the hardware rate.
func sflowSample() *Node {
	return Leaf("sample", "sflow sample {}", Uint(8, 1073741823))
}

func sflow() *Node {
	return Container(nodeSFlow, "", typed,
		List("destination", "sflow destination {address} [{udp-port}]", "address", Admits(collectorLimit),
			Leaf("address", "", IPv4), Leaf("udp-port", "", uint16Type)),
		Leaf("polling-interval", "sflow polling-interval {}", uint32Type),
		sflowSample(),
		Leaf("source-port", "sflow source-port {}", Uint(1025, 65535)),
		Flag(leafEnable, "sflow enable", AdmitsRemoval(noForwarding)),
		Leaf("agent-ip", "sflow agent-ip {}", IP),
	)
}

func portSFlow() *Node {
	return Container(nodeSFlow, "", typed,
		sflowSample(),
		Flag(leafForwarding, "sflow forwarding", Admits(sflowForwarding)),
	)
}

// Monitoring refusal messages are simulator diagnostics, not captures.
func collectorLimit(n *Node, top, _ Tree, _ any) error {
	collectors, _ := tree(top, nodeSFlow)[n.Name].([]Tree)
	if len(collectors) >= maxCollectors {
		return refused("Error: at most %d sFlow collectors", maxCollectors)
	}
	return nil
}

func sflowForwarding(_ *Node, top, _ Tree, _ any) error {
	if tree(top, nodeSFlow)[leafEnable] != true {
		return refused("Error: enable sFlow globally first")
	}
	return noMonitor(top)
}

// L2 guide pp231–234. Without a port region map, allow one destination
// and keep monitoring and sFlow forwarding separate across the switch.
func mirrorPort() *Node {
	return List(nodeMirror, "mirror-port ethernet {port} [{direction}]", leafPort, typed,
		Admits(singleMirror), AdmitsRemoval(noMonitor),
		Leaf(leafPort, "", Port), Leaf(leafDirection, "", Enum("input", "output")))
}

func monitor() *Node {
	return List(nodeMonitor, "monitor ethernet {port} {direction}", leafPort, typed,
		Admits(monitorTarget), Leaf(leafPort, "", Port), Leaf(leafDirection, "", Enum("in", "out", "both")))
}

func singleMirror(_ *Node, top, _ Tree, _ any) error {
	if mirrors, _ := top[nodeMirror].([]Tree); len(mirrors) != 0 {
		return refused("Error: only one mirror port supported")
	}
	return nil
}

func monitorTarget(_ *Node, top, port Tree, v any) error {
	target := v.(Tree)
	mirrors, _ := top[nodeMirror].([]Tree)
	if len(mirrors) != 1 || mirrors[0][leafPort] != target[leafPort] || target[leafPort] == port[leafPort] {
		return refused("Error: monitor requires a distinct configured mirror port")
	}
	dir := mirrors[0][leafDirection]
	if dir == "input" && target[leafDirection] != "in" || dir == "output" && target[leafDirection] != "out" {
		return refused("Error: monitor direction conflicts with mirror port")
	}
	return noForwarding(top)
}

func noMonitor(top Tree) error {
	ports, _ := tree(top, "interface")["ethernet"].([]Tree)
	for _, p := range ports {
		if monitors, _ := p[nodeMonitor].([]Tree); len(monitors) != 0 {
			return refused("Error: remove monitoring on %v first", p[leafPort])
		}
	}
	return nil
}

func noForwarding(top Tree) error {
	ports, _ := tree(top, "interface")["ethernet"].([]Tree)
	for _, p := range ports {
		if tree(p, nodeSFlow)[leafForwarding] == true {
			return refused("Error: remove sFlow forwarding on %v first", p[leafPort])
		}
	}
	return nil
}
