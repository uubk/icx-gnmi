package fastiron

import (
	"net/netip"
	"slices"

	. "github.com/uubk/gnxi-kit/v2/cli/conf" //nolint:staticcheck // the grammar reads as a table with the constructors unqualified
)

// Node and leaf names of the BGP part of the grammar.
const (
	nodeAddressFamily    = "address-family"
	nodeVRFAddressFamily = "vrf-address-family"
	nodeNeighbor         = "neighbor"
	leafAFI              = "afi"
	leafVRF              = "vrf"
	leafAddress          = "address"
	leafActivate         = "activate"
	afiIPv4              = "ipv4"
	afiIPv6              = "ipv6"
)

func bgp() *Node {
	return Container("bgp", "router bgp", Derive(deriveBGP), Notes(bgpNotes), RemoveNotes(bgpRemoveNotes),
		Leaf("local-as", "local-as {}", ASN, Overwrites()),
		// Both families are there with the protocol, and the prompt of the
		// IPv4 one is that of "router bgp".
		List("address-family", "address-family {afi} unicast", "afi",
			bgpAddressFamily(Fixed(), SameMode(), Leaf("afi", "", addressFamily))...,
		),
		// A YANG key is never optional, so the families of a VRF are a list of their own.
		List("vrf-address-family", "address-family {afi} unicast vrf {vrf}", "afi vrf",
			bgpAddressFamily(Leaf("afi", "", addressFamily), Leaf("vrf", "", String))...,
		),
	)
}

// bgpAddressFamily is the content of an address family block, after its keys.
func bgpAddressFamily(keys ...any) []any {
	return append(keys,
		Indent(0), Exit(exitAddressFamily),
		Leaf("local-as", "local-as {}", ASN, Overwrites()),
		// The switch lists a neighbor of the other family here as well,
		// with "no neighbor ... activate" and nothing else.
		List("neighbor", "", "address", Remove("no neighbor {address} remote-as"), Derived(crossListed),
			Leaf("address", "", IP),
			Leaf("remote-as", "neighbor {address} remote-as {}", ASN, Overwrites()),
			Bool("activate", "neighbor {address} activate", true),
		),
		List("redistribute", "redistribute {source}", "source",
			Leaf("source", "", Enum("connected", "static", "ospf", "rip")),
		),
	)
}

// afiOf is the address family an address belongs to.
func afiOf(address any) string {
	s, _ := address.(string)
	if a, err := netip.ParseAddr(s); err == nil && a.Is6() {
		return afiIPv6
	}
	return afiIPv4
}

// crossListed tells the neighbor entries the switch writes by itself: in
// each address family, a neighbor of the other family of the same VRF,
// not activated and with nothing else.
func crossListed(family, neighbor Tree) bool {
	return neighbor[leafActivate] == false && len(neighbor) == 2 &&
		afiOf(neighbor[leafAddress]) != family[leafAFI]
}

// deriveBGP adds what the switch keeps in "router bgp" by itself: both
// global address families, and the neighbors of each family cross-listed in
// the other family of the same VRF where that family is configured.
func deriveBGP(bgp Tree) {
	global, _ := bgp[nodeAddressFamily].([]Tree)
	for _, afi := range []string{afiIPv4, afiIPv6} {
		if !slices.ContainsFunc(global, func(f Tree) bool { return f[leafAFI] == afi }) {
			global = append(global, Tree{leafAFI: afi})
		}
	}
	slices.SortStableFunc(global, func(a, b Tree) int {
		return afiRank(a) - afiRank(b)
	})
	bgp[nodeAddressFamily] = global
	crossList(global)

	perVRF, _ := bgp[nodeVRFAddressFamily].([]Tree)
	var vrfs []any
	for _, f := range perVRF {
		if !slices.Contains(vrfs, f[leafVRF]) {
			vrfs = append(vrfs, f[leafVRF])
		}
	}
	for _, vrf := range vrfs {
		var families []Tree
		for _, f := range perVRF {
			if f[leafVRF] == vrf {
				families = append(families, f)
			}
		}
		crossList(families)
	}
}

func afiRank(family Tree) int {
	if family[leafAFI] == afiIPv6 {
		return 1
	}
	return 0
}

// crossList lists the neighbors of each of families in the others.
func crossList(families []Tree) {
	configured := make([][]Tree, len(families))
	for i, f := range families {
		configured[i], _ = f[nodeNeighbor].([]Tree)
	}
	for i, into := range families {
		neighbors := slices.Clone(configured[i])
		for j := range families {
			for _, n := range configured[j] {
				listed := slices.ContainsFunc(neighbors, func(e Tree) bool { return e[leafAddress] == n[leafAddress] })
				if i != j && !listed && afiOf(n[leafAddress]) != into[leafAFI] {
					neighbors = append(neighbors, Tree{leafAddress: n[leafAddress], leafActivate: false})
				}
			}
		}
		if len(neighbors) > 0 {
			into[nodeNeighbor] = neighbors
		}
	}
}
