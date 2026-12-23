package state

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/uubk/gnxi-kit/v2/cli/oper"
	"github.com/uubk/gnxi-kit/v2/cli/oper/opertest"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
)

func TestNeighbors(t *testing.T) {
	a := areaNamed(t, "neighbors", Options{})

	// A switch image: the VLAN of an ARP entry, no VRF.
	q := icx6430()
	tree, skipped := opertest.Read(t, a, q, nil)
	if len(skipped) > 0 {
		t.Errorf("ICX6430: skipped %q", skipped)
	}
	const n4, n6 = "interface | name=1/3/1 | neighbor | address=198.19.6.1 | ", "interface | name=1/3/1 | neighbor | address=fe80::e0:52ff:fe00:29 | "
	opertest.Want(t, tree, map[string]string{
		"interface":                         `"1 entries"`,
		"interface | name=1/3/1 | neighbor": `"6 entries"`,
		"vrf":                               `null`,
		n4 + "family":                       `"inet"`,
		n4 + "lladdr":                       `"02e0.5200.0029"`,
		n4 + "state":                        `["VALID"]`,
		n4 + "type":                         `"dynamic"`,
		n4 + "vlan":                         `"6"`,
		n4 + "port":                         `["1/3/1"]`,
		n4 + "router":                       `null`,
		n6 + "family":                       `"inet6"`,
		n6 + "lladdr":                       `"02e0.5200.0029"`,
		n6 + "state":                        `["STALE"]`,
		n6 + "router":                       `true`,
		n6 + "vlan":                         `"6"`,
		n6 + "type":                         `null`,
	})
	if !slices.Equal(q.asked, []string{"show arp", "show ipv6 neighbor", showVRF}) {
		t.Errorf("asked %q", q.asked)
	}

	// The stack: the default instance, and a VRF whose neighbours are on a
	// LAG that ARP names by its ports and IPv6 by one of them.
	q = icx6610()
	tree, skipped = opertest.Read(t, a, q, nil)
	if len(skipped) > 0 {
		t.Errorf("ICX6610: skipped %q", skipped)
	}
	const lag = "vrf | name=blue | interface | name=1/3/4 | neighbor | "
	opertest.Want(t, tree, map[string]string{
		"interface": `"3 entries"`,
		"interface | name=2/3/3 | neighbor | address=198.51.100.1 | lladdr": `"02e0.5200.0009"`,
		"interface | name=2/3/3 | neighbor | address=198.51.100.1 | vlan":   `null`,
		"vrf":                                                                            `"1 entries"`,
		"vrf | name=blue | interface":                                                    `"4 entries"`,
		lag + "address=192.0.2.205 | port":                                               `["1/3/4","2/3/5"]`,
		lag + "address=192.0.2.205 | lladdr":                                             `"02e0.5200.0044"`,
		lag + "address=fe80::e0:52ff:fe00:44 | lladdr":                                   `"02e0.5200.0044"`,
		lag + "address=fe80::e0:52ff:fe00:44 | port":                                     `["1/3/4"]`,
		lag + "address=fe80::e0:52ff:fe00:44 | vlan":                                     `"1242"`,
		lag + "address=fe80::e0:52ff:fe00:38 | router":                                   `false`,
		lag + "address=2001:db8:1:a001:1000:1000:1000:10a4 | state":                      `["REACHABLE"]`,
		lag + "address=2001:db8:1:a001:1000:1000:1000:10a5 | state":                      `["DELAY"]`,
		"vrf | name=blue | interface | name=2/3/3 | neighbor":                            `"3 entries"`,
		"vrf | name=blue | interface | name=2/3/3 | neighbor | address=192.0.2.4 | type": `"dynamic"`,
	})
	total := 0
	for _, i := range opertest.At(tree, "vrf", "name=blue", "interface").([]conf.Tree) {
		total += len(i[nodeNeighbor].([]conf.Tree))
	}
	if total != 22+19 {
		t.Errorf("%d neighbours in the VRF; want 22 of ARP and 19 of IPv6", total)
	}
	// The inactive VRF is not asked.
	if len(q.asked) != 5 || slices.ContainsFunc(q.asked, func(c string) bool { return strings.Contains(c, "mgmt") }) {
		t.Errorf("asked %q", q.asked)
	}

	// An entry that is not resolved is left out without a word.
	var b builder
	if got := b.arp("No.   IP Address       MAC Address    Type     Age Port               Status\n" +
		"1     192.0.2.9        None           Dynamic  0    <none>            Pend  \n"); len(got) != 0 || len(b.Skipped) != 0 {
		t.Errorf("an unresolved entry: %v, skipped %q", got, b.Skipped)
	}
}

func TestRoutes(t *testing.T) {
	a := areaNamed(t, "routes", Options{MaxRoutes: 100})
	if _, _, err := a.Read(t.Context(), icx6430(), nil); !errors.Is(err, oper.ErrUnsupported) {
		t.Errorf("ICX6430, a switch image: %v", err)
	}
	q := icx6610()
	tree, skipped := opertest.Read(t, a, q, nil)
	if len(skipped) > 0 {
		t.Errorf("skipped %q", skipped)
	}
	const (
		v4      = "vrf | name=blue | family | name=inet | "
		v6      = "vrf | name=blue | family | name=inet6 | "
		bgp4    = v4 + "route | prefix=198.18.244.1/32 | entry | protocol=bgp | "
		static4 = v4 + "route | prefix=198.18.244.0/24 | entry | protocol=static | "
		bgp6    = v6 + "route | prefix=2001:db8:1:a000::/118 | entry | protocol=bgp | "
		direct6 = v6 + "route | prefix=2001:db8:1:a001:1000:1000:1000:1000/120 | entry | protocol=connected | "
	)
	opertest.Want(t, tree, map[string]string{
		"family":                                              `"2 entries"`,
		"family | name=inet | routes-total":                   `"2"`,
		"family | name=inet | table-omitted":                  `false`,
		"family | name=inet | route":                          `"2 entries"`,
		"family | name=inet | summary":                        `"5 entries"`,
		"family | name=inet | summary | type=connected | rib": `"1"`,
		"family | name=inet | summary | type=bgp | rib":       `"0"`,
		"family | name=inet | route | prefix=0.0.0.0/0 | entry | protocol=static | distance":                                         `"1"`,
		"family | name=inet | route | prefix=0.0.0.0/0 | entry | protocol=static | metric":                                           `"1"`,
		"family | name=inet | route | prefix=0.0.0.0/0 | entry | protocol=static | vrf-name":                                         `"default"`,
		"family | name=inet | route | prefix=0.0.0.0/0 | entry | protocol=static | next-hop | index=0 | ip":                          `"198.51.100.1"`,
		"family | name=inet | route | prefix=0.0.0.0/0 | entry | protocol=static | next-hop | index=0 | interface-name":              `"ve1243"`,
		"family | name=inet | route | prefix=198.51.100.0/24 | entry | protocol=connected | next-hop | index=0 | directly-connected": `true`,
		"family | name=inet6 | routes-total":                `"0"`,
		"family | name=inet6 | table-omitted":               `false`,
		"family | name=inet6 | route":                       `null`,
		"vrf":                                               `"1 entries"`,
		v4 + "routes-total":                                 `"26"`,
		v4 + "table-omitted":                                `false`,
		v4 + "route":                                        `"26 entries"`,
		v4 + "summary":                                      `null`,
		bgp4 + "code":                                       `"Be"`,
		bgp4 + "distance":                                   `"20"`,
		bgp4 + "metric":                                     `"100"`,
		bgp4 + "uptime":                                     `"7d1h"`,
		bgp4 + "vrf-name":                                   `"blue"`,
		bgp4 + "next-hop":                                   `"1 entries"`,
		bgp4 + "next-hop | index=0 | ip":                    `"192.0.2.201"`,
		bgp4 + "next-hop | index=0 | interface-name":        `"ve1242"`,
		bgp4 + "next-hop | index=0 | blackhole":             `null`,
		static4 + "code":                                    `"S"`,
		static4 + "distance":                                `"1"`,
		static4 + "metric":                                  `"16"`,
		static4 + "next-hop | index=0 | blackhole":          `true`,
		static4 + "next-hop | index=0 | directly-connected": `true`,
		static4 + "next-hop | index=0 | interface-name":     `null`,
		static4 + "next-hop | index=0 | ip":                 `null`,
		v6 + "routes-total":                                 `"13"`,
		v6 + "table-omitted":                                `false`,
		v6 + "route":                                        `"13 entries"`,
		v6 + "route | prefix=::/0 | entry | protocol=bgp | next-hop | index=0 | ip": `"2001:db8:1:a001:1000:1000:1000:1003"`,
		bgp6 + "code":                                       `"Be"`,
		bgp6 + "distance":                                   `"20"`,
		bgp6 + "uptime":                                     `"6d21h"`,
		bgp6 + "next-hop | index=0 | ip":                    `"2001:db8:1:a001:1000:1000:1000:1003"`,
		bgp6 + "next-hop | index=0 | interface-name":        `"ve1242"`,
		direct6 + "code":                                    `"C"`,
		direct6 + "next-hop | index=0 | directly-connected": `true`,
		direct6 + "next-hop | index=0 | ip":                 `null`,
		direct6 + "next-hop | index=0 | interface-name":     `"ve1242"`,
	})
	// The routes are in the order of their prefixes.
	routes := opertest.At(tree, "vrf", "name=blue", "family", "name=inet", "route").([]conf.Tree)
	if first, last := routes[0][leafPrefix], routes[25][leafPrefix]; first != "0.0.0.0/0" || last != "203.0.113.0/24" {
		t.Errorf("the routes run from %v to %v", first, last)
	}
	// The fixtures have no summary of IPv6: the table itself is asked.
	wantAsked := []string{"show ip route summary", "show ip route", "show ipv6 route summary", "show ipv6 route", showVRF,
		"show ip route vrf blue", "show ipv6 route vrf blue"}
	if !slices.Equal(q.asked, wantAsked) {
		t.Errorf("asked %q", q.asked)
	}
}

// A table with more routes than the limit is not asked for, where the
// switch tells the number before; none is asked for with a limit of 0.
func TestRoutesLimit(t *testing.T) {
	for _, c := range []struct {
		limit int
		// omitted are the families of the VRF, IPv4 and IPv6, that are
		// served without their table; asked the commands.
		omitted4, omitted6 bool
		asked              int
	}{
		{26, false, false, 7},
		{25, true, false, 6},
		{12, true, true, 5},
		{1, true, true, 4},
		{0, true, true, 3},
	} {
		q := icx6610()
		tree, skipped := opertest.Read(t, areaNamed(t, "routes", Options{MaxRoutes: c.limit}), q, nil)
		if len(skipped) > 0 {
			t.Errorf("limit %d: skipped %q", c.limit, skipped)
		}
		checks := map[string]string{
			"vrf | name=blue | family | name=inet | routes-total":   `"26"`,
			"vrf | name=blue | family | name=inet6 | routes-total":  `"13"`,
			"vrf | name=blue | family | name=inet | table-omitted":  map[bool]string{true: `true`, false: `false`}[c.omitted4],
			"vrf | name=blue | family | name=inet6 | table-omitted": map[bool]string{true: `true`, false: `false`}[c.omitted6],
			"family | name=inet | routes-total":                     `"2"`,
			"family | name=inet | table-omitted":                    map[bool]string{true: `true`, false: `false`}[c.limit < 2],
		}
		if c.omitted4 {
			checks["vrf | name=blue | family | name=inet | route"] = `null`
		}
		opertest.Want(t, tree, checks)
		if len(q.asked) != c.asked {
			t.Errorf("limit %d: asked %q", c.limit, q.asked)
		}
	}
}

// Several paths to a prefix are the next hops of its route.
func TestRoutesPaths(t *testing.T) {
	var b builder
	found, _ := b.routes4(strings.Join([]string{
		"        Destination        Gateway         Port          Cost          Type Uptime",
		"1       192.0.2.0/24       198.51.100.1    ve 10         110/2         O    1d2h  ",
		"2       192.0.2.0/24       198.51.100.2    e 1/1/2       110/2         O    1d2h  ",
	}, "\n"), defaultVRF)
	six, _ := b.routes6(strings.Join([]string{
		"O    2001:db8::/64         fe80::1            ve 10         110/2          1d2h  ",
		"                           fe80::2            ve 11         110/2          1d2h  ",
	}, "\n"), defaultVRF)
	for _, routes := range [][]conf.Tree{found, six} {
		if len(routes) != 1 {
			t.Fatalf("%d routes", len(routes))
		}
		opertest.Want(t, routes[0], map[string]string{
			"entry":                            `"1 entries"`,
			"entry | protocol=ospf | next-hop": `"2 entries"`,
			"entry | protocol=ospf | next-hop | index=1 | ip":             map[bool]string{true: `"198.51.100.2"`, false: `"fe80::2"`}[routes[0][leafPrefix] == "192.0.2.0/24"],
			"entry | protocol=ospf | next-hop | index=0 | interface-name": `"ve10"`,
		})
	}
	opertest.Want(t, found[0], map[string]string{"entry | protocol=ospf | next-hop | index=1 | interface-name": `"1/1/2"`})
	if len(b.Skipped) > 0 {
		t.Errorf("skipped %q", b.Skipped)
	}
}
