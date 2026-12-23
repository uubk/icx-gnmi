package state

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/oper"
	"github.com/uubk/gnxi-kit/v2/cli/oper/opertest"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
)

func TestInterfacesICX6430(t *testing.T) {
	q := icx6430()
	tree, skipped := opertest.Read(t, areaNamed(t, "interfaces", Options{DetailEvery: 2}), q, nil)
	if len(skipped) > 0 {
		t.Errorf("skipped %q", skipped)
	}
	opertest.Want(t, tree, map[string]string{
		"interface":                                           `"17 entries"`,
		"lag":                                                 `null`,
		"interface | name=1/1/1 | type":                       `"ethernet"`,
		"interface | name=1/1/1 | oper-state":                 `"up"`,
		"interface | name=1/1/1 | admin-state":                `"up"`,
		"interface | name=1/1/1 | description":                `"AP"`,
		"interface | name=1/1/1 | speed":                      `"100M"`,
		"interface | name=1/1/1 | duplex":                     `"full"`,
		"interface | name=1/1/1 | stp-state":                  `"forward"`,
		"interface | name=1/1/1 | tagged":                     `true`,
		"interface | name=1/1/1 | pvid":                       `"7"`,
		"interface | name=1/1/1 | priority":                   `"0"`,
		"interface | name=1/1/1 | vlan-mode":                  `"dual"`,
		"interface | name=1/1/1 | mtu":                        `"10200"`,
		"interface | name=1/1/1 | lag-id":                     `null`,
		"interface | name=1/1/1 | counters | rx-bytes":        `"877972304"`,
		"interface | name=1/1/1 | counters | rx-packets":      `"2865768"`,
		"interface | name=1/1/1 | counters | rx-errors":       `"11"`,
		"interface | name=1/1/1 | counters | rx-crc-errors":   `"3"`,
		"interface | name=1/1/1 | counters | tx-bytes":        `"4802271165"`,
		"interface | name=1/1/1 | counters | tx-packets":      `"27174612"`,
		"interface | name=1/1/1 | rates | tx-bits-per-second": `"6200"`,
		"interface | name=1/2/1 | description":                `"Uplink 1"`,
		"interface | name=1/1/1 | if-index":                   `"1"`,
		"interface | name=1/2/1 | if-index":                   `"65"`,
		"interface | name=1/3/2 | if-index":                   `"130"`,
		"interface | name=mgmt1 | if-index":                   `null`,
		"interface | name=1/1/4 | oper-state":                 `"down"`,
		"interface | name=1/1/4 | speed":                      `null`,
		"interface | name=mgmt1 | type":                       `"management"`,
		"interface | name=mgmt1 | pvid":                       `null`,
		"interface | name=mgmt1 | counters | rx-packets":      `"0"`,
	})
	if got := q.asked; !slices.Equal(got, []string{showInterfacesBrief, showInterfaces, showLAGBrief}) {
		t.Errorf("asked %q", got)
	}
}

func TestInterfacesICX6610(t *testing.T) {
	tree, skipped := opertest.Read(t, areaNamed(t, "interfaces", Options{DetailEvery: 2}), icx6610(), nil)
	if len(skipped) > 0 {
		t.Errorf("skipped %q", skipped)
	}
	opertest.Want(t, tree, map[string]string{
		"interface":                                      `"136 entries"`,
		"lag":                                            `"3 entries"`,
		"lag | name=core | type":                         `"dynamic"`,
		"lag | name=core | deployed":                     `true`,
		"lag | name=core | lag-id":                       `"3"`,
		"lag | name=core | primary-port":                 `"1/3/4"`,
		"lag | name=core | port":                         `["1/3/4","1/3/8","2/3/4","2/3/5"]`,
		"interface | name=1/1/2 | lag-id":                `"2"`,
		"interface | name=1/1/2 | pvid":                  `null`,
		"interface | name=1/1/2 | vlan-mode":             `"tagged"`,
		"interface | name=1/3/5 | admin-state":           `"down"`,
		"interface | name=1/3/5 | oper-state":            `"down"`,
		"interface | name=1/2/1 | speed":                 `"40G"`,
		"interface | name=1/2/1 | vlan-mode":             `"stacking"`,
		"interface | name=1/2/1 | media-type":            `"40Gig Fiber"`,
		"interface | name=1/2/1 | counters | rx-bytes":   `"381591114214"`,
		"interface | name=1/2/1 | counters | rx-errors":  `"19"`,
		"interface | name=2/2/3 | oper-state":            `"up"`,
		"interface | name=2/2/3 | counters | rx-packets": `"915017373"`,
		"interface | name=2/2/3 | mtu":                   `"1500"`,
		"interface | name=2/1/1 | if-index":              `"257"`,
		"interface | name=2/3/5 | if-index":              `"389"`,
		"interface | name=ve1242 | if-index":             `null`,
		"interface | name=ve1242 | type":                 `"ve"`,
		"interface | name=ve1242 | oper-state":           `"up"`,
		"interface | name=ve1242 | stp-state":            `null`,
		"interface | name=ve1 | oper-state":              `"down"`,
		"interface | name=mgmt1 | vlan-mode":             `"untagged"`,
	})
}

// The index of a port is the one SNMP and sFlow name it by: 64 for each
// module, four modules for each unit.
func TestInterfacesIfIndex(t *testing.T) {
	for _, c := range []struct {
		name string
		want any
	}{
		{"1/1/1", "1"},
		{"1/1/64", "64"},
		{"1/1/65", nil},
		{"1/2/1", "65"},
		{"1/4/64", "256"},
		{"1/5/1", nil},
		{"2/1/1", "257"},
		{"3/2/7", "583"},
		{"0/1/1", nil},
		{"1/0/1", nil},
		{"1/1/0", nil},
		{"1/1/18446744073709551617", nil},
		{"mgmt1", nil},
		{"ve10", nil},
	} {
		var b builder
		entries := b.interfacesBrief(c.name + " Up Forward Full 1G None No 1 0 0200.0000.0001")
		if len(entries) != 1 || len(b.Skipped) > 0 {
			t.Fatalf("%s: %d entries, skipped %q", c.name, len(entries), b.Skipped)
		}
		if got := entries[0][leafIfIndex]; got != c.want {
			t.Errorf("%s: if-index %v, want %v", c.name, got, c.want)
		}
	}
}

func TestInterfacesIndexWithoutBriefRow(t *testing.T) {
	var b builder
	entries := b.interfacesDetail(nil, "10GigabitEthernet 2/2/3 is up, line protocol is up")
	if len(entries) != 1 || entries[0][leafIfIndex] != "323" {
		t.Errorf("detail alone: %v, want if-index 323", entries)
	}
}

// A poll without the detail keeps what the detail told, and reads the
// table again.
func TestInterfacesDetailEvery(t *testing.T) {
	q := icx6430()
	a := areaNamed(t, "interfaces", Options{DetailEvery: 3})
	first, _ := opertest.Read(t, a, q, nil)
	q.asked = nil
	tree := first
	for range 2 {
		tree, _ = opertest.Read(t, a, q, tree)
	}
	if got := q.asked; slices.Contains(got, showInterfaces) || len(got) != 4 {
		t.Errorf("two polls after the first asked %q", got)
	}
	opertest.Want(t, tree, map[string]string{
		"interface | name=1/1/1 | counters | rx-bytes": `"877972304"`,
		"interface | name=1/1/1 | mtu":                 `"10200"`,
		"interface | name=1/1/1 | oper-state":          `"up"`,
	})
	q.asked = nil
	opertest.Read(t, a, q, tree)
	if !slices.Contains(q.asked, showInterfaces) {
		t.Errorf("the third poll after the first asked %q", q.asked)
	}

	q.asked = nil
	never := areaNamed(t, "interfaces", Options{})
	tree, _ = opertest.Read(t, never, q, nil)
	if slices.Contains(q.asked, showInterfaces) || opertest.At(tree, "interface", "name=1/1/1", "counters") != nil {
		t.Errorf("without detail: asked %q", q.asked)
	}
}

func TestLLDP(t *testing.T) {
	a := areaNamed(t, "lldp", Options{})
	if _, _, err := a.Read(t.Context(), icx6430(), nil); !errors.Is(err, oper.ErrUnconfigured) {
		t.Errorf("ICX6430 without LLDP: %v", err)
	}
	tree, skipped := opertest.Read(t, a, icx6610(), nil)
	if len(skipped) > 0 {
		t.Errorf("skipped %q", skipped)
	}
	const n = "interface | name=1/1/48 | neighbor | name=srv2.example.net | "
	opertest.Want(t, tree, map[string]string{
		"interface":           `"5 entries"`,
		n + "chassis-id":      `"02e0.5200.0003"`,
		n + "chassis-id-type": `"mac"`,
		n + "port-id":         `"02e0.5200.0005"`,
		n + "port-id-type":    `"mac"`,
		n + "port-ttl":        `"120"`,
		n + "port-descr":      `"eth3"`,
		n + "mgmt-ip":         `["203.0.113.200","fe80::e0:52ff:fe00:1"]`,
		n + "chassis-descr":   `"Debian GNU/Linux 12 (bookworm) Linux 6.1.0-00-amd64 #1 SMP PREEMPT_DYNAMIC Debian 6.1.000-0 (2026-01-01) x86_64"`,
		n + "capability":      `"4 entries"`,
		n + "capability | type=Station | enabled":                                 `true`,
		n + "capability | type=Router | enabled":                                  `false`,
		n + "capability | type=Wlan | enabled":                                    `false`,
		"interface | name=1/3/4 | neighbor | name=sw-exampleCo-a1 | port-id":      `"TenGigabitEthernet 0/42"`,
		"interface | name=1/3/4 | neighbor | name=sw-exampleCo-a1 | port-id-type": `"ifname"`,
		"interface | name=1/3/4 | neighbor | name=sw-exampleCo-a1 | mgmt-ip":      `["198.51.100.91"]`,
		"interface | name=1/3/4 | neighbor | name=sw-exampleCo-a1 | capability":   `null`,
	})
}

// Neighbours without a system name are named by their chassis id, and two
// of one name on a port told apart.
func TestLLDPNames(t *testing.T) {
	var b builder
	ports := b.lldpNeighbors(strings.Join([]string{
		"Local port: 1/1/1",
		"  Neighbor: 0200.0000.0001, TTL 100 seconds",
		"    + Chassis ID (MAC address): 0200.0000.0002",
		"  Neighbor: 0200.0000.0003, TTL 100 seconds",
		"    + Chassis ID (MAC address): 0200.0000.0002",
		"  Neighbor: 0200.0000.0004, TTL 100 seconds",
		"    + Port ID (locally assigned): 7",
		"",
		"Local port: 1/1/2",
		"something else",
	}, "\n"))
	if len(ports) != 1 {
		t.Fatalf("%d ports", len(ports))
	}
	var names []string
	for _, n := range ports[0][nodeNeighbor].([]conf.Tree) {
		names = append(names, n[leafName].(string))
	}
	if !slices.Equal(names, []string{"0200.0000.0002", "0200.0000.0002-2", "unknown-1"}) {
		t.Errorf("names %q", names)
	}
}

func TestMACTable(t *testing.T) {
	for _, c := range []struct {
		q     *fixtures
		limit int
		want  map[string]string
	}{
		{icx6430(), 100, map[string]string{
			"total-entries": `"34"`, "truncated": `false`, "entry": `"34 entries"`,
			"entry | mac=02e0.5200.0001 | vlan": `"7"`,
			"entry | mac=02e0.5200.0001 | port": `["1/1/1"]`,
			"entry | mac=02e0.5200.0001 | type": `"dynamic"`,
		}},
		{icx6610(), 100, map[string]string{
			"total-entries": `"48"`, "truncated": `false`, "entry": `"48 entries"`,
			"entry | mac=02e0.5200.0004 | port": `["1/1/48","2/1/48"]`,
			"entry | mac=02e0.5200.0004 | vlan": `"1243"`,
		}},
		{icx6610(), 10, map[string]string{"total-entries": `"48"`, "truncated": `true`, "entry": `"10 entries"`}},
	} {
		tree, skipped := opertest.Read(t, areaNamed(t, "mac", Options{MaxMACs: c.limit}), c.q, nil)
		if len(skipped) > 0 {
			t.Errorf("%s: skipped %q", c.q.model, skipped)
		}
		opertest.Want(t, tree, c.want)
	}
}

func TestPoE(t *testing.T) {
	a := areaNamed(t, "poe", Options{})
	tree, skipped := opertest.Read(t, a, icx6430(), nil)
	if len(skipped) > 0 {
		t.Errorf("skipped %q", skipped)
	}
	opertest.Want(t, tree, map[string]string{
		"capacity": `"68000"`, "free": `"31000"`, "port": `"4 entries"`,
		"port | name=1/1/1 | admin-state": `"on"`,
		"port | name=1/1/1 | oper-state":  `"on"`,
		"port | name=1/1/1 | consumed":    `"2300"`,
		"port | name=1/1/1 | allocated":   `"7000"`,
		"port | name=1/1/1 | pd-type":     `"802.3af"`,
		"port | name=1/1/1 | pd-class":    `"2"`,
		"port | name=1/1/1 | priority":    `"3"`,
		"port | name=1/1/1 | fault":       `null`,
		"port | name=1/1/2 | oper-state":  `"off"`,
		"port | name=1/1/2 | pd-type":     `null`,
		"port | name=1/1/2 | pd-class":    `null`,
		"port | name=1/1/2 | priority":    `"3"`,
		"port | name=1/1/4 | admin-state": `"on"`,
		"unit":                            `"1 entries"`,
		"unit | id=1 | firmware-version":  `"02.3.9.b036"`,
	})
	// An ICX6610 without PoE prints nothing.
	if tree, _ = opertest.Read(t, a, icx6610(), nil); len(tree) != 0 {
		t.Errorf("ICX6610: %v", tree)
	}
}

func TestHardwareICX6430(t *testing.T) {
	tree, skipped := opertest.Read(t, areaNamed(t, "hardware", Options{}), icx6430(), nil)
	// The ICX6430 does not know "show stack", "show stack stack-ports" and
	// "show license", and the fixtures have no "show version" of it: what
	// they tell is left out, and nothing is said not to fit.
	if len(skipped) > 0 {
		t.Errorf("skipped %q", skipped)
	}
	opertest.Want(t, tree, map[string]string{
		"boot-preference":                                        `["flash primary","flash secondary"]`,
		"unit | id=1 | stack-port":                               `null`,
		"unit | id=1 | license":                                  `null`,
		"unit | id=1 | flash-free":                               `"6828032"`,
		"unit | id=1 | image-file":                               `"3 entries"`,
		"unit | id=1 | image-file | name=primary | version":      `"08.0.30uT311"`,
		"unit | id=1 | image-file | name=primary | file":         `"ICX64S08030u.bin"`,
		"unit | id=1 | image-file | name=secondary | size":       `"8556328"`,
		"unit | id=1 | image-file | name=boot-monitor | version": `"10.1.05T310"`,
		"unit | id=1 | image-file | name=boot-monitor | file":    `null`,
		"unit":                       `"1 entries"`,
		"unit | id=1 | power-supply": `"1 entries"`,
		"unit | id=1 | power-supply | id=1 | status":             `"ok"`,
		"unit | id=1 | fan":                                      `null`,
		"unit | id=1 | temperature":                              `"2 entries"`,
		"unit | id=1 | temperature | sensor=Sensor A | current":  `"57.5"`,
		"unit | id=1 | temperature | sensor=Sensor A | warning":  `"80.0"`,
		"unit | id=1 | temperature | sensor=Sensor A | shutdown": `"83.0"`,
		"unit | id=1 | temperature | sensor=Sensor B | current":  `"56.5"`,
		"unit | id=1 | memory | total":                           `"268435456"`,
		"unit | id=1 | memory | dynamic-free":                    `"80584704"`,
		"unit | id=1 | memory | used":                            `"58"`,
		"cpu | busy-1-sec":                                       `"99"`,
		"cpu | busy-300-sec":                                     `"1"`,
		"media":                                                  `"16 entries"`,
		"media | port=1/3/1 | type":                              `"10GE SR 300m (XFP)"`,
		"media | port=1/3/2 | type":                              `"EMPTY"`,
	})
}

func TestHardwareICX6610(t *testing.T) {
	tree, skipped := opertest.Read(t, areaNamed(t, "hardware", Options{}), icx6610(), nil)
	if len(skipped) > 0 {
		t.Errorf("skipped %q", skipped)
	}
	opertest.Want(t, tree, map[string]string{
		"model":                       `"ICX6610-48"`,
		"started":                     `"14:05:01 GMT+00 Mon Sep 07 2026"`,
		"unit":                        `"2 entries"`,
		"unit | id=1 | role":          `"standby"`,
		"unit | id=1 | state":         `"remote"`,
		"unit | id=1 | priority":      `"0"`,
		"unit | id=1 | configuration": `"static"`,
		"unit | id=1 | comment":       `"Ready"`,
		"unit | id=1 | mac":           `"02e0.5200.008c"`,
		"unit | id=2 | role":          `"active"`,
		"unit | id=2 | priority":      `"128"`,
		"unit | id=2 | model":         `"ICX6610-48"`,
		"unit | id=2 | image":         `"FCXR08030u"`,
		"unit | id=2 | version":       `"08.0.30uT7f3"`,
		"unit | id=2 | serial":        `"ABC1234D568"`,
		"unit | id=2 | uptime":        `"7088371"`,
		"unit | id=2 | module":        `"3 entries"`,
		"unit | id=2 | module | slot=2 | description":                 `"ICX6610-QSFP 10-port 160G Module"`,
		"unit | id=1 | power-supply":                                  `"2 entries"`,
		"unit | id=1 | power-supply | id=1 | status":                  `"failed"`,
		"unit | id=1 | power-supply | id=2 | status":                  `"ok"`,
		"unit | id=1 | power-supply | id=2 | type":                    `"AC - Regular"`,
		"unit | id=1 | fan":                                           `"2 entries"`,
		"unit | id=1 | fan | id=1 | status":                           `"ok"`,
		"unit | id=1 | fan | id=1 | speed":                            `"1"`,
		"unit | id=1 | fan | id=2 | status":                           `"not present"`,
		"unit | id=2 | temperature":                                   `"7 entries"`,
		"unit | id=2 | temperature | sensor=CPU | current":            `"52.5"`,
		"unit | id=2 | temperature | sensor=stacking card | shutdown": `"96.0"`,
		"unit | id=2 | memory | dynamic-total":                        `"450027520"`,
		"cpu | busy-5-sec":                                            `"1"`,
		"media":                                                       `"132 entries"`,
		"media | port=1/3/2 | type":                                   `"10GE Twinax 3m (SFP +)"`,
		"boot-preference":                                             `["flash primary","flash secondary"]`,
		"unit | id=1 | stack-port":                                    `"2 entries"`,
		"unit | id=1 | stack-port | id=1 | state":                     `"up"`,
		"unit | id=1 | stack-port | id=1 | ports":                     `"1/2/1-1/2/2"`,
		"unit | id=1 | stack-port | id=2 | state":                     `"down"`,
		"unit | id=1 | stack-port | id=2 | ports":                     `"1/2/6"`,
		"unit | id=2 | stack-up-port":                                 `["2/2/1","2/2/2","2/2/3","2/2/4","2/2/5"]`,
		"unit | id=1 | image-file | name=secondary | version":         `"07.4.00eT7f1"`,
		"unit | id=1 | image-file | name=secondary | file":            `"fcxs07400e.bin"`,
		"unit | id=2 | image-file | name=primary | file":              `"ICX6610-FCX/FCXR08030u.bin"`,
		"unit | id=2 | flash-free":                                    `"43384832"`,
		"unit | id=1 | license":                                       `"5 entries"`,
		"unit | id=2 | license":                                       `"6 entries"`,
		"unit | id=2 | license | index=2 | name":                      `"ICX6610-PREM-LIC-SW"`,
		"unit | id=2 | license | index=2 | mode":                      `"Node Lock"`,
		"unit | id=2 | license | index=2 | lid":                       `"abcDEFghIJM"`,
		"unit | id=2 | license | index=2 | status":                    `"Invalid"`,
		"unit | id=2 | license | index=2 | period":                    `"Unlimited"`,
		"unit | id=2 | license | index=4 | capacity":                  `"8"`,
		"unit | id=2 | license | index=4 | status":                    `"Active"`,
	})
}

func TestBGP(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	a := areaNamed(t, "bgp", Options{Now: func() time.Time { return now }})
	if _, _, err := a.Read(t.Context(), icx6430(), nil); !errors.Is(err, oper.ErrUnsupported) {
		t.Errorf("ICX6430, a switch image: %v", err)
	}
	q := icx6610()
	tree, skipped := opertest.Read(t, a, q, nil)
	if len(skipped) > 0 {
		t.Errorf("skipped %q", skipped)
	}
	const v4, v6 = "vrf | name=blue | neighbor | address=192.0.2.4 | ", "vrf | name=blue | neighbor | address=2001:db8:1:a001:1000:1000:1000:1003 | "
	opertest.Want(t, tree, map[string]string{
		"family":                                  `"2 entries"`,
		"family | name=ipv4_unicast | as":         `"64504"`,
		"family | name=ipv4_unicast | vrf-name":   `"default"`,
		"family | name=ipv4_unicast | router-id":  `"198.51.100.2"`,
		"family | name=ipv4_unicast | peer-count": `"0"`,
		"family | name=ipv6_unicast | rib-count":  `"0"`,
		"neighbor":                                `null`,
		"vrf":                                     `"1 entries"`,
		"vrf | name=blue | family | name=ipv4_unicast | peer-count":      `"13"`,
		"vrf | name=blue | family | name=ipv4_unicast | failed-peers":    `"2"`,
		"vrf | name=blue | family | name=ipv4_unicast | rib-count":       `"75"`,
		"vrf | name=blue | family | name=ipv4_unicast | displayed-peers": `"13"`,
		"vrf | name=blue | family | name=ipv4_unicast | vrf-name":        `"blue"`,
		"vrf | name=blue | family | name=ipv6_unicast | total-peers":     `"9"`,
		"vrf | name=blue | neighbor":                                     `"22 entries"`,
		v4 + "bgp-state":                                                 `"Established"`,
		v4 + "remote-as":                                                 `"64503"`,
		v4 + "local-as":                                                  `"64504"`,
		v4 + "nbr-external-link":                                         `true`,
		v4 + "remote-router-id":                                          `"203.0.113.4"`,
		v4 + "local-router-id":                                           `"192.0.2.1"`,
		v4 + "bgp-timer-hold-time-msecs":                                 `"90000"`,
		v4 + "bgp-timer-keep-alive-interval-msecs":                       `"30000"`,
		v4 + "bgp-timer-up-established-epoch":                            `"1799403536"`,
		v4 + "last-reset-due-to":                                         `"TCP Connection Closed by Remote"`,
		v4 + "host-local":                                                `"192.0.2.1"`,
		v4 + "host-foreign":                                              `"192.0.2.4"`,
		v4 + "port-local":                                                `"179"`,
		v4 + "message-stats | opens-sent":                                `"2"`,
		v4 + "message-stats | updates-recv":                              `"171"`,
		v4 + "message-stats | keepalives-sent":                           `"262659"`,
		v4 + "message-stats | total-recv":                                `"259780"`,
		v4 + "family | name=ipv4_unicast | accepted-prefix-counter":      `"6"`,
		v4 + "family | name=ipv4_unicast | sent-prefix-counter":          `"20"`,
		v4 + "family | name=ipv6_unicast":                                `null`,
		"vrf | name=blue | neighbor | address=192.0.2.2 | bgp-state":     `"Connect"`,
		"vrf | name=blue | neighbor | address=192.0.2.2 | bgp-timer-up-established-epoch":                      `null`,
		"vrf | name=blue | neighbor | address=192.0.2.2 | family | name=ipv4_unicast | to-send-prefix-counter": `"25"`,
		v6 + "bgp-state": `"Established"`,
		v6 + "remote-as": `"64500"`,
		v6 + "family | name=ipv6_unicast | accepted-prefix-counter": `"4"`,
		v6 + "host-local": `"2001:db8:1:a001:1000:1000:1000:1001"`,
	})
	// The default instance has no neighbours: their command is not asked.
	// The inactive VRF is not asked at all.
	for _, c := range q.asked {
		if c == "show ip bgp neighbors" || strings.Contains(c, "mgmt") {
			t.Errorf("asked %q", c)
		}
	}
	if len(q.asked) != 7 {
		t.Errorf("asked %q", q.asked)
	}

	// A second later the sessions came up when they did.
	now = now.Add(time.Second)
	next, _ := opertest.Read(t, a, q, tree)
	opertest.Want(t, next, map[string]string{v4 + "bgp-timer-up-established-epoch": `"1799403536"`})
	now = now.Add(time.Hour)
	next, _ = opertest.Read(t, a, q, next)
	opertest.Want(t, next, map[string]string{v4 + "bgp-timer-up-established-epoch": `"1799407137"`})
}

func TestOSPF(t *testing.T) {
	a := areaNamed(t, "ospf", Options{})
	if _, _, err := a.Read(t.Context(), icx6430(), nil); !errors.Is(err, oper.ErrUnsupported) {
		t.Errorf("ICX6430, a switch image: %v", err)
	}
	if _, _, err := a.Read(t.Context(), icx6610(), nil); !errors.Is(err, oper.ErrUnconfigured) {
		t.Errorf("ICX6610 without OSPF: %v", err)
	}
	// The table of the layer 3 guide.
	var b builder
	entries := b.ospfNeighbors(strings.Join([]string{
		"Port  Address       Pri  State     Neigh Address  Neigh ID    Ev Op Cnt ",
		"v10   192.0.2.1     1    FULL/DR   192.0.2.2      203.0.113.1  5  2  0",
		"1/1/8 198.51.100.1  0    FULL      198.51.100.2   203.0.113.2  6  2  0",
		"what is this",
	}, "\n"))
	tree := conf.Tree{nodeNeighbor: entries}
	opertest.Want(t, tree, map[string]string{
		"neighbor":                                 `"2 entries"`,
		"neighbor | interface=v10 | address":       `"192.0.2.2"`,
		"neighbor | interface=v10 | local-address": `"192.0.2.1"`,
		"neighbor | interface=v10 | router-id":     `"203.0.113.1"`,
		"neighbor | interface=v10 | state":         `"FULL"`,
		"neighbor | interface=v10 | role":          `"DR"`,
		"neighbor | interface=v10 | priority":      `"1"`,
		"neighbor | interface=v10 | events":        `"5"`,
		"neighbor | interface=1/1/8 | role":        `null`,
	})
	if len(b.Skipped) != 1 {
		t.Errorf("skipped %q", b.Skipped)
	}
}

// Lines no parser knows are named, a bounded number of them and each kind
// once, and nothing fails.
func TestUnknownLines(t *testing.T) {
	var garbage strings.Builder
	for i := range 200 {
		garbage.WriteString(strings.Repeat("x", i%7+1) + " line " + strings.Repeat("9", i%5+1) + "\n")
	}
	text := garbage.String()
	for _, parse := range []func(b *builder){
		func(b *builder) { b.interfacesBrief(text) },
		func(b *builder) { b.interfacesDetail(nil, text) },
		func(b *builder) {
			b.interfacesDetail(b.interfacesBrief("1/1/1 Up Forward Full 1G None No 1 0 0200.0000.0001"), "GigabitEthernet1/1/1 is up, line protocol is up\n"+text)
		},
		func(b *builder) { b.lags("LAG           Type   Deploy Trunk Primary  Port List\n" + text) },
		func(b *builder) { b.lldpNeighbors(text) },
		func(b *builder) { b.macTable(text, 10) },
		func(b *builder) { b.bgpSummary("  Neighbor Address  AS#\n" + text) },
		func(b *builder) { b.bgpNeighbors(text) },
		func(b *builder) { b.ospfNeighbors("Port  Address\n" + text) },
		func(b *builder) {
			r := &hardwareReader{tree: conf.Tree{}}
			for _, read := range []func(string){r.version, r.stack, r.stackPorts, r.chassis, r.memory, r.cpu, r.media, r.flash, r.boot, r.licenses} {
				read(text)
			}
			b.Skipped = r.Skipped
		},
		func(b *builder) { b.vlans("PORT-VLAN 1, Name x, Priority level0, Spanning tree On\n" + text) },
		func(b *builder) {
			r := &stpReader{}
			r.span("STP instance owned by VLAN 1\n" + text)
			r.rapid("--- VLAN 2 [ STP Instance owned by VLAN 2 ] ---\n" + text)
			b.Skipped = r.Skipped
		},
		func(b *builder) { b.arp(text) },
		func(b *builder) { b.ipv6Neighbors(text) },
		func(b *builder) { b.routes4(text, defaultVRF) },
		func(b *builder) { b.routes6("Be   ::/0   2001:db8::1\n"+text, defaultVRF) },
		func(b *builder) { b.routeSummary(conf.Tree{}, text) },
		func(b *builder) { b.ntp(text) },
		func(b *builder) { b.who("SSH connections (inbound):\n" + text) },
		func(b *builder) { b.multicastGroups("VL3 : 2 groups, 2 group-port\n" + text) },
		func(b *builder) { b.loopDetection(text) },
	} {
		var b builder
		parse(&b)
		if len(b.Skipped) > oper.MaxSkipped {
			t.Errorf("%d lines named", len(b.Skipped))
		}
	}
}

// "show inline power detail" as the command reference prints it (p.1224),
// shortened: no switch was seen to print it.
const manualPoEDetail = `
Power Supply Data On stack 1:
++++++++++++++++++
Power Supply #1:
        Max Curr:    7.5 Amps
        Voltage:    54.0 Volts
        Capacity:    410 Watts
        POE Details Info. On Stack 1 :
General PoE Data:
+++++++++++++++++
Firmware
Version
--------
02.1.0
Cumulative Port State Data:
+++++++++++++++++++++++++++
#Ports    #Ports           #Ports       #Ports           #Ports            #Ports             #Ports
Admin-On     Admin-Off     Oper-On      Oper-Off      Off-Denied     Off-No-PD       Off-Fault
----------------------------------------------------------------------------
45                   3                    0               48                 0
45                    0
Power Supply Data On stack 2:
++++++++++++++++++
Power Supply Data:
++++++++++++++++++
Power Supply #1:
        Max Curr:    7.5 Amps
POE Details Info. On Stack 2 :
General PoE Data:
+++++++++++++++++
Firmware
Version
--------
02.03.09
Slot     #Ports      #Ports      #Ports      Power               Power              Power
            Pri: 1      Pri: 2      Pri: 3      Consumption   Allocation      Budget
-----------------------------------------------------------------------
3           0              0              48             513.468 W        739.200 W       65535.0 W
Power Supply Data On stack 3:
++++++++++++++++++
Power Supply #1:
        Max Curr:    7.5 Amps
`

func TestParsePoEFirmware(t *testing.T) {
	got := ParsePoEFirmware(manualPoEDetail)
	if len(got) != 2 || got["1"] != "02.1.0" || got["2"] != "02.03.09" {
		t.Errorf("the firmware of the units is %v", got)
	}
	// A switch alone may head nothing with its unit.
	if got := ParsePoEFirmware("General PoE Data:\n+++++++++++++++++\nFirmware\nVersion\n--------\n02.1.0\n"); len(got) != 1 || got["1"] != "02.1.0" {
		t.Errorf("without a unit: %v", got)
	}
	if got := ParsePoEFirmware("Invalid input -> detail\nType ? for a list\n"); len(got) != 0 {
		t.Errorf("of no PoE: %v", got)
	}
}
