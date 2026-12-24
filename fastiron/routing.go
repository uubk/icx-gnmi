package fastiron

import (
	. "github.com/uubk/gnxi-kit/v2/cli/conf" //nolint:staticcheck // the grammar reads as a table with the constructors unqualified
)

// staticRoutes are the static routes. A route through an interface names
// it as "tunnel 1" (L3 guide p113); other kinds of interface are taken to
// be typed the same way.
func staticRoutes() *Node {
	return List("route", "ip route {prefix} {next-hop} [{distance}]", "prefix next-hop",
		Leaf("prefix", "", Prefix),
		Leaf("next-hop", "", Union(NextHop, Interface)),
		Leaf("distance", "", Uint(1, 255)),
	)
}

func vrf() *Node {
	return List("vrf", "vrf {name}", "name", Exit(exitVRF), Prompt("config-vrf-{name}"),
		Leaf("name", "", String),
		Leaf("rd", "rd {}", String, Once()),
		Container("ip", "", Leaf("router-id", "ip router-id {}", IPv4, Overwrites())),
		// The lines of an address family are printed at the depth of its own line.
		List("address-family", "address-family {afi} [max-route {max-route}]", "afi",
			Indent(0), Exit(exitAddressFamily),
			Leaf("afi", "", addressFamily),
			Leaf("max-route", "", uint32Type),
			Container("ip", "", staticRoutes()),
		),
	)
}
