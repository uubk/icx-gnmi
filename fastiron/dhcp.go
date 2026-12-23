package fastiron

import (
	"slices"

	. "github.com/uubk/gnxi-kit/v2/cli/conf" //nolint:staticcheck // the grammar reads as a table with the constructors unqualified
)

// Refusals of the lines of a DHCP pool, in the words the ICX6430 printed
// them.
const (
	duplicateExcluded = "Error - Duplicate excluded IP address %s "
	duplicateRange    = "Error - Duplicate address range %s %s "
	badPoolNetwork    = "Error - Bad address pool subnet network and mask"
	routerConfigured  = "Error - Default router Ip address %s already configured"
	dnsConfigured     = "Error - Name server Ip address %s already configured"
	netbiosConfigured = "Error - netbios server Ip address %s already configured"
)

// dhcpServer is the DHCP server of the switch (L3 guide p86-95, command
// reference p500-505). The mode of a pool is config-dhcp-<name> (L3 guide
// p87, seen on the ICX6430). A pool serves addresses once deployed. The
// ICX6430 gives a new pool "lease 1 0 0" and "network 0.0.0.0 0.0.0.0", the
// network with its mask where the L3 guide types a prefix length (p91).
// It prints the lines of a pool in the order of their words, each line
// seen alone: bootfile, dhcp-default-router, dns-server, domain-name,
// excluded-address, lease, netbios-name-server, network,
// next-bootstrap-server; that deploy comes last is a guess.
// It takes a new domain name, next bootstrap server or boot file over the
// old.
//
// The ICX6430 refuses "ip dhcp-server enable" typed again, and answers its
// removal with an error line, though it stops the server. It refuses the
// network it gives a new pool typed ("Error - subnet mask cannot be
// 255.255.255.255 or 0.0.0.0"), and takes the network as address and mask
// as typed. It refuses deploy in a pool with that network.
func dhcpServer() *Node {
	return Container("dhcp-server", "", PrintedAfterSibling("dhcp-client-enable"),
		Flag("enable", "ip dhcp-server enable", Evidenced(Captured), Admits(dhcpServerOnce), RemoveNotes(dhcpServerRemoveNotes)),
		Flag("relay-agent-echo", "ip dhcp-server relay-agent-echo enable", Evidenced(Captured)),
		List("pool", "ip dhcp-server pool {name}", "name", Evidenced(Captured), Prompt("config-dhcp-{name}"), Fills(poolLease),
			Leaf("name", "", String),
			Leaf("bootfile", "bootfile {}", String, Overwrites()),
			// A line of addresses: the ICX6430 adds the addresses of another
			// to those it holds, on the line, refuses one it holds, and takes
			// the removal of them all. The guide types the addresses after a
			// comma and after a blank (p87, p90); the grammar takes blanks.
			LeafList("dhcp-default-router", "dhcp-default-router {*}", IPv4, Members(), Admits(poolAddressOnce(routerConfigured))),
			LeafList("dns-server", "dns-server {*}", IPv4, Members(), Admits(poolAddressOnce(dnsConfigured))),
			Leaf("domain-name", "domain-name {}", String, Overwrites()),
			List("excluded-address", "excluded-address {low} [{high}]", "low", Evidenced(Captured), Admits(excludedOnce),
				Leaf("low", "", IPv4),
				Leaf("high", "", IPv4),
			),
			// A new pool has a lease and a network (Fills), which the
			// manual's examples type over (L3 guide p87): they overwrite.
			Container("lease", "lease {days} {hours} {minutes}", Evidenced(Captured), Overwrites(),
				Leaf("days", "", Uint(0, 365)),
				Leaf("hours", "", Uint(0, 23)),
				Leaf("minutes", "", Uint(0, 59)),
			),
			LeafList("netbios-name-server", "netbios-name-server {*}", IPv4, Members(),
				Admits(poolAddressOnce(netbiosConfigured))),
			Leaf("network", "network {}", IPv4Interface, Evidenced(Captured), Admits(poolNetwork), Overwrites()),
			Leaf("next-bootstrap-server", "next-bootstrap-server {}", IPv4, Overwrites()),
			// Last, after the network it needs.
			Flag("deploy", "deploy", typed, Admits(poolDeployable)),
		),
	)
}

// poolLease gives a pool without a lease or a network those the ICX6430
// gives it.
func poolLease(_, pool Tree) {
	if _, ok := pool["lease"]; !ok {
		pool["lease"] = Tree{"days": "1", "hours": "0", "minutes": "0"}
	}
	if _, ok := pool["network"]; !ok {
		pool["network"] = defaultPoolNetwork
	}
}

// defaultPoolNetwork is the network the ICX6430 gives a new pool.
const defaultPoolNetwork = "0.0.0.0/0"

// poolDeployable refuses deploy in a pool with the network the switch gave
// it.
func poolDeployable(_ *Node, _, pool Tree, _ any) error {
	if pool["network"] == defaultPoolNetwork {
		return refused(badPoolNetwork)
	}
	return nil
}

// poolAddressOnce refuses an address the line of a pool holds, in the
// words of format.
func poolAddressOnce(format string) func(n *Node, _, pool Tree, v any) error {
	return func(n *Node, _, pool Tree, v any) error {
		held, _ := pool[n.Name].([]string)
		for _, a := range v.([]string) {
			if slices.Contains(held, a) {
				return refused(format, a)
			}
		}
		return nil
	}
}

// excludedOnce refuses an excluded address or range whose first address
// the pool excludes.
func excludedOnce(n *Node, _, pool Tree, v any) error {
	e, _ := v.(Tree)
	held, _ := pool[n.Name].([]Tree)
	if n.Entry(held, e) == nil {
		return nil
	}
	if high, ok := e["high"].(string); ok {
		return refused(duplicateRange, e["low"], high)
	}
	return refused(duplicateExcluded, e["low"])
}
