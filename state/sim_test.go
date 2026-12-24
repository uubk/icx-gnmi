package state

import (
	"errors"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/uubk/gnxi-kit/v2/cli/oper"
	"github.com/uubk/gnxi-kit/v2/cli/oper/opertest"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

// simSwitch is a fake switch with the configuration of a capture and
// operational state.
func simSwitch(t *testing.T, file string, image conf.Image, ports []string, oper *sim.Oper) *sim.Switch {
	t.Helper()
	text, err := os.ReadFile("../fastiron/testdata/" + file)
	if err != nil {
		t.Fatal(err)
	}
	return &sim.Switch{Hostname: "sw", RunningConfig: string(text), Grammar: fastiron.Grammar(), Image: image, Ports: ports, Oper: oper}
}

// routerConf is the configuration of the fake switch with a router image.
const routerConf = "icx6610-stack-vrf-bgp.conf"

// forwarding names the VRF of an interface in a configuration.
var forwarding = regexp.MustCompile(`(?m)^ vrf forwarding (\S+)$`)

// simVRFName is the VRF routerConf has interfaces in.
func simVRFName(t *testing.T) string {
	t.Helper()
	text, err := os.ReadFile("../fastiron/testdata/" + routerConf)
	if err != nil {
		t.Fatal(err)
	}
	m := forwarding.FindSubmatch(text)
	if m == nil {
		t.Fatal("the configuration has no interface in a VRF")
	}
	return string(m[1])
}

func simSession(t *testing.T, sw *sim.Switch) *session.Session {
	t.Helper()
	s, err := session.New(t.Context(), sw.Conn(sim.PrefixSSH), session.Options{Dialect: fastiron.Dialect()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// What the fake switch prints, the areas read without a line left out.
func TestSimSwitchImage(t *testing.T) {
	sw := simSwitch(t, "icx6430-switch-image.conf", conf.SwitchImage,
		[]string{"1/1/1", "1/1/2", "1/1/3", "1/1/4", "1/2/1", "1/3/1"},
		&sim.Oper{Model: "ICX6430-C12", Up: []string{"1/1/1", "1/3/1"},
			MACs: []sim.MACEntry{{MAC: "0200.0000.0001", Port: "1/1/1", VLAN: 7}, {MAC: "0200.0000.0002", Port: "1/3/1", VLAN: 2}},
			Neighbors: []sim.Neighbor{{Address: "192.0.2.1", MAC: "0200.0000.0002", Port: "1/3/1", VLAN: 6},
				{Address: "fe80::1", MAC: "0200.0000.0002", Port: "1/3/1", VLAN: 6}},
			Groups: []sim.Group{{VLAN: 3, Address: "239.255.255.250", Port: "1/3/1"}, {VLAN: 5, Address: "239.255.255.250", Port: "1/1/3"}}})
	s := simSession(t, sw)
	trees := map[string]conf.Tree{}
	for _, a := range Areas(Options{DetailEvery: 1, MaxMACs: 10, MaxRoutes: 100}) {
		tree, skipped, err := a.Read(t.Context(), s, nil)
		switch a.Name {
		case "bgp", "ospf", "routes":
			if !errors.Is(err, oper.ErrUnsupported) {
				t.Errorf("%s on a switch image: %v", a.Name, err)
			}
			continue
		case "lldp":
			if !errors.Is(err, oper.ErrUnconfigured) {
				t.Errorf("lldp without lldp run: %v", err)
			}
			continue
		}
		if err != nil || len(skipped) > 0 {
			t.Errorf("%s: %v, skipped %q", a.Name, err, skipped)
		}
		trees[a.Name] = tree
	}
	opertest.Want(t, trees["interfaces"], map[string]string{
		"interface":                                      `"7 entries"`,
		"interface | name=1/1/1 | oper-state":            `"up"`,
		"interface | name=1/1/1 | description":           `"AP"`,
		"interface | name=1/1/1 | tagged":                `true`,
		"interface | name=1/1/1 | pvid":                  `"7"`,
		"interface | name=1/1/1 | vlan-mode":             `"dual"`,
		"interface | name=1/1/1 | counters | rx-packets": `"1000"`,
		"interface | name=1/1/2 | oper-state":            `"down"`,
		"interface | name=1/1/2 | pvid":                  `"2"`,
		"interface | name=1/1/2 | counters | rx-packets": `"0"`,
		"interface | name=mgmt1 | type":                  `"management"`,
	})
	opertest.Want(t, trees["mac"], map[string]string{"total-entries": `"2"`, "entry | mac=0200.0000.0001 | port": `["1/1/1"]`})
	opertest.Want(t, trees["poe"], map[string]string{
		"port": `"3 entries"`, "free": `"61000"`,
		"port | name=1/1/1 | oper-state": `"on"`, "port | name=1/1/3 | oper-state": `"off"`,
	})
	opertest.Want(t, trees["hardware"], map[string]string{
		"unit": `"1 entries"`, "media": `"6 entries"`, "cpu | busy-1-sec": `"1"`,
		"unit | id=1 | temperature | sensor=Sensor A | warning": `"80.0"`,
		"unit | id=1 | fan | id=1 | speed":                      `"1"`,
		"unit | id=1 | image-file":                              `"3 entries"`,
		"unit | id=1 | stack-port":                              `null`,
		"boot-preference":                                       `["flash primary","flash secondary"]`,
	})
	opertest.Want(t, trees["vlans"], map[string]string{
		"vlan":                    `"10 entries"`,
		"vlan | id=2 | tagged":    `["1/1/1","1/3/1"]`,
		"vlan | id=2 | untagged":  `["1/1/2"]`,
		"vlan | id=7 | dual-mode": `["1/1/1"]`,
		"vlan | id=7 | tagged":    `["1/3/1"]`,
		"vlan | id=5 | untagged":  `["1/1/3","1/1/4"]`,
	})
	opertest.Want(t, trees["stp"], map[string]string{
		"vlan":                                       `"10 entries"`,
		"vlan | id=2 | protocol":                     `"802.1W"`,
		"vlan | id=2 | root":                         `true`,
		"vlan | id=2 | port":                         `"3 entries"`,
		"vlan | id=2 | port | name=1/3/1 | role":     `"designated"`,
		"vlan | id=2 | port | name=1/1/2 | state":    `"disabled"`,
		"vlan | id=4080 | protocol":                  `"802.1D"`,
		"vlan | id=4080 | topology-changes":          `"1"`,
		"vlan | id=4080 | port | name=1/3/1 | state": `"forwarding"`,
	})
	opertest.Want(t, trees["neighbors"], map[string]string{
		"interface | name=1/3/1 | neighbor":                              `"2 entries"`,
		"interface | name=1/3/1 | neighbor | address=192.0.2.1 | vlan":   `"6"`,
		"interface | name=1/3/1 | neighbor | address=192.0.2.1 | lladdr": `"0200.0000.0002"`,
		"interface | name=1/3/1 | neighbor | address=fe80::1 | state":    `["REACHABLE"]`,
	})
	opertest.Want(t, trees["system"], map[string]string{
		"ntp-association": `"2 entries"`,
		"ntp-association | address=203.0.113.128 | status": `"synced"`,
		"session":                    `"2 entries"`,
		"session | line=ssh-1 | own": `true`,
	})
	opertest.Want(t, trees["multicast"], map[string]string{
		"vlan": `"2 entries"`, "vlan | id=5 | group | address=239.255.255.250 | port": `"1/1/3"`,
	})
	opertest.Want(t, trees["loop-detection"], map[string]string{
		"entry": `"6 entries"`, "entry | name=1/1/1 | status": `"tagged, UP"`, "entry | name=1/1/2 | status": `"untag, DISABLED"`,
	})
}

func TestSimRouterImage(t *testing.T) {
	simVRF := simVRFName(t)
	sw := simSwitch(t, routerConf, conf.RouterImage,
		[]string{"1/1/1", "1/1/2", "1/3/4", "1/3/5", "2/1/1", "2/1/2", "2/3/4", "2/3/5"},
		&sim.Oper{Model: "ICX6610-48", Stacks: true, Up: []string{"1/1/2", "2/3/4", "1/3/5"}, Idle: []string{"192.0.2.2"},
			LLDP: []sim.LLDPNeighbor{{Port: "1/1/2", Name: "sw-exampleCo-a1", ChassisID: "0200.0000.0009", PortID: "TenGigabitEthernet 0/42", Address: "198.51.100.91"}},
			Neighbors: []sim.Neighbor{{Address: "198.51.100.1", MAC: "0200.0000.0003", Port: "2/1/1"},
				{Address: "192.0.2.4", MAC: "0200.0000.0004", Port: "1/3/4*2/3/5", VRF: simVRF},
				{Address: "2001:db8:1:a001:1000:1000:1000:1003", MAC: "0200.0000.0004", Port: "1/3/4*2/3/5", VRF: simVRF, VLAN: 1242}},
			Licenses: []sim.License{{Unit: 1, Name: "ICX6610-10G-LIC-POD", ID: "abcDEFghIJL", Status: "Active"},
				{Unit: 2, Name: "ICX6610-ADV-LIC-SW", ID: "abcDEFghIJL", Status: "Active"}}})
	sw.Version = "  HW: Stackable ICX6610-48\n"
	s := simSession(t, sw)
	trees := map[string]conf.Tree{}
	for _, a := range Areas(Options{DetailEvery: 1, MaxMACs: 10, MaxRoutes: 100}) {
		tree, skipped, err := a.Read(t.Context(), s, nil)
		switch a.Name {
		case "ospf", "multicast", "loop-detection":
			if !errors.Is(err, oper.ErrUnconfigured) {
				t.Errorf("%s, which is not configured: %v", a.Name, err)
			}
			continue
		}
		if err != nil || len(skipped) > 0 {
			t.Errorf("%s: %v, skipped %q", a.Name, err, skipped)
		}
		trees[a.Name] = tree
	}
	vrf := opertest.At(trees["bgp"], "vrf").([]conf.Tree)[0][leafName].(string)
	const lag = "lag | name="
	lags := opertest.At(trees["interfaces"], "lag").([]conf.Tree)
	first := lags[0][leafName].(string)
	opertest.Want(t, trees["interfaces"], map[string]string{
		"interface":                            `"12 entries"`,
		"lag":                                  `"3 entries"`,
		lag + first + " | port":                `["1/3/4","1/3/8","2/3/4","2/3/5"]`,
		lag + first + " | lag-id":              `"3"`,
		"interface | name=1/3/4 | lag-id":      `"3"`,
		"interface | name=1/3/5 | admin-state": `"down"`,
		"interface | name=1/3/5 | oper-state":  `"down"`,
		"interface | name=2/3/4 | pvid":        `null`,
		"interface | name=ve1242 | oper-state": `"up"`,
		"interface | name=ve1 | oper-state":    `"down"`,
	})
	opertest.Want(t, trees["lldp"], map[string]string{
		"interface | name=1/1/2 | neighbor | name=sw-exampleCo-a1 | port-id": `"TenGigabitEthernet 0/42"`,
		"interface | name=1/1/2 | neighbor | name=sw-exampleCo-a1 | mgmt-ip": `["198.51.100.91"]`,
	})
	opertest.Want(t, trees["hardware"], map[string]string{
		"model": `"ICX6610-48"`, "unit": `"2 entries"`, "unit | id=1 | role": `"active"`, "unit | id=2 | state": `"remote"`,
	})
	opertest.Want(t, trees["bgp"], map[string]string{
		"family": `"2 entries"`, "neighbor": `null`, "vrf": `"1 entries"`,
		"vrf | name=" + vrf + " | neighbor":                                                                                                      `"22 entries"`,
		"vrf | name=" + vrf + " | family | name=ipv4_unicast | failed-peers":                                                                     `"1"`,
		"vrf | name=" + vrf + " | neighbor | address=192.0.2.2 | bgp-state":                                                                      `"Connect"`,
		"vrf | name=" + vrf + " | neighbor | address=192.0.2.4 | bgp-state":                                                                      `"Established"`,
		"vrf | name=" + vrf + " | neighbor | address=192.0.2.4 | port-foreign":                                                                   `"179"`,
		"vrf | name=" + vrf + " | neighbor | address=2001:db8:1:a001:1000:1000:1000:1002 | family | name=ipv6_unicast | accepted-prefix-counter": `"2"`,
	})
	if len(trees["poe"]) != 0 || len(trees["mac"]) != 2 {
		t.Errorf("poe %v, mac %v", trees["poe"], trees["mac"])
	}
	opertest.Want(t, trees["hardware"], map[string]string{
		"unit | id=1 | stack-port | id=1 | ports":           `"1/2/1-1/2/2"`,
		"unit | id=1 | stack-port | id=2 | state":           `"down"`,
		"unit | id=2 | stack-up-port":                       `["2/2/1","2/2/2"]`,
		"unit | id=2 | license | index=1 | name":            `"ICX6610-ADV-LIC-SW"`,
		"unit | id=2 | image-file | name=primary | version": `"08.0.30uT7f3"`,
	})
	opertest.Want(t, trees["vlans"], map[string]string{
		"vlan":                      `"3 entries"`,
		"vlan | id=1242 | tagged":   `["1/1/2","1/3/4","1/3/5","2/1/2","2/3/4","2/3/5"]`,
		"vlan | id=1243 | untagged": `["1/1/1","2/1/1"]`,
	})
	opertest.Want(t, trees["stp"], map[string]string{
		"vlan": `"3 entries"`, "vlan | id=1242 | protocol": `"802.1W/D3"`, "vlan | id=1242 | port": `"6 entries"`,
		"vlan | id=1242 | port | name=1/1/2 | state": `"forwarding"`,
	})
	onLAG := "vrf | name=" + simVRF + " | interface | name=1/3/4 | neighbor | "
	opertest.Want(t, trees["neighbors"], map[string]string{
		"interface | name=2/1/1 | neighbor | address=198.51.100.1 | lladdr": `"0200.0000.0003"`,
		onLAG + "address=192.0.2.4 | port":                                  `["1/3/4","2/3/5"]`,
		onLAG + "address=2001:db8:1:a001:1000:1000:1000:1003 | vlan":        `"1242"`,
		onLAG + "address=2001:db8:1:a001:1000:1000:1000:1003 | port":        `["1/3/4"]`,
	})
	v4, v6 := "vrf | name="+simVRF+" | family | name=inet | ", "vrf | name="+simVRF+" | family | name=inet6 | "
	opertest.Want(t, trees["routes"], map[string]string{
		"family | name=inet | routes-total":                                                                             `"3"`,
		"family | name=inet | summary | type=static | rib":                                                              `"1"`,
		"family | name=inet | summary | type=connected | rib":                                                           `"2"`,
		"family | name=inet | route | prefix=0.0.0.0/0 | entry | protocol=static | next-hop | index=0 | ip":             `"198.51.100.1"`,
		"family | name=inet | route | prefix=0.0.0.0/0 | entry | protocol=static | next-hop | index=0 | interface-name": `"ve1243"`,
		"family | name=inet6 | routes-total":                                                                            `"0"`,
		v4 + "routes-total":                                                                                             `"2"`,
		v4 + "route | prefix=192.0.2.0/24 | entry | protocol=connected | next-hop | index=0 | interface-name":           `"ve1242"`,
		v4 + "route | prefix=203.0.113.128/25 | entry | protocol=static | next-hop | index=0 | blackhole":               `true`,
		v4 + "route | prefix=203.0.113.128/25 | entry | protocol=static | metric":                                       `"16"`,
		v6 + "routes-total": `"1"`,
		v6 + "route | prefix=2001:db8:1:a001:1000:1000:1000:1000/120 | entry | protocol=connected | next-hop | index=0 | interface-name": `"ve1242"`,
	})
	opertest.Want(t, trees["system"], map[string]string{"ntp-association": `"3 entries"`, "session": `"3 entries"`})
}

// columns are the offsets at which the words of a line start.
func columns(line string) []int {
	var out []int
	for i := range line {
		if line[i] != ' ' && (i == 0 || line[i-1] == ' ') {
			out = append(out, i)
		}
	}
	return out
}

// columnCase names a line the fake switch prints for a command and the
// line of a capture it is to look like: row and in are parts of the two.
type columnCase struct {
	command, row, fixture, in string
}

// sameColumns checks that the lines of the fake switch have their columns
// where the captures have them, and their length.
func sameColumns(t *testing.T, s oper.Shower, cases []columnCase) {
	t.Helper()
	for _, c := range cases {
		text, err := s.Show(t.Context(), c.command)
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile("testdata/" + c.fixture)
		if err != nil {
			t.Fatal(err)
		}
		pick := func(text, part string) string {
			for _, l := range strings.Split(text, "\n") {
				if strings.Contains(l+" ", part) {
					return l
				}
			}
			t.Fatalf("%s: no line with %q", c.command, part)
			return ""
		}
		got, want := pick(text, c.row), pick(string(data), c.in)
		if !slices.Equal(columns(got), columns(want)) || len(got) != len(want) {
			t.Errorf("%s:\n%q of the fake switch\n%q of the capture", c.command, got, want)
		}
	}
}

// The rows of the tables the fake switch prints have their columns where
// the captures of the switches have them.
func TestSimColumns(t *testing.T) {
	vrf := simVRFName(t)
	sw := simSwitch(t, routerConf, conf.RouterImage, []string{"1/1/1", "1/1/2", "1/3/4", "2/3/1", "2/3/2", "2/3/3", "2/3/4", "2/3/5"},
		&sim.Oper{Model: "ICX6610-48", Stacks: true, Up: []string{"1/1/2"}, MACs: []sim.MACEntry{{MAC: "0200.0000.0001", Port: "1/1/2", VLAN: 1242}},
			Neighbors: []sim.Neighbor{{Address: "198.51.100.1", MAC: "0200.0000.0003", Port: "1/1/1"},
				{Address: "192.0.2.4", MAC: "0200.0000.0004", Port: "1/3/4*2/3/5", VRF: vrf},
				{Address: "2001:db8:1:a001:1000:1000:1000:1003", MAC: "0200.0000.0004", Port: "1/3/4*2/3/5", VRF: vrf, VLAN: 1242}},
			Licenses: []sim.License{{Unit: 1, Name: "ICX6610-10G-LIC-POD", ID: "abcDEFghIJL", Status: "Active"}}})
	sameColumns(t, simSession(t, sw), []columnCase{
		{showInterfacesBrief, "1/1/2 ", "icx6610-show-interfaces-brief.txt", "1/1/2 "},
		{showInterfacesBrief, "ve1242 ", "icx6610-show-interfaces-brief.txt", "ve1242 "},
		{showInterfacesBrief, "mgmt1 ", "icx6610-show-interfaces-brief.txt", "mgmt1 "},
		{showLAGBrief, " e 1/1/2 e 2/1/2", "icx6610-show-lag-brief.txt", " e 1/1/2 e 2/1/2"},
		{showMACAddress, "0200.0000.0001 ", "icx6610-show-mac-address.txt", " 2/3/3 "},
		{showStack, " active ", "icx6610-show-stack.txt", " active "},
		{showVRF, "(not set)", "icx6610-show-vrf.txt", "(not set)"},
		{"show ip bgp vrf " + vrf + " summary", " 192.0.2.4 ", "icx6610-show-ip-bgp-vrf-summary.txt", " 192.0.2.4 "},
		{"show ipv6 bgp vrf " + vrf + " summary", ":1003 ", "icx6610-show-ipv6-bgp-vrf-summary.txt", ":1003 "},
		{showVLAN, "PORT-VLAN 1242,", "icx6610-show-vlan.txt", "PORT-VLAN 1242,"},
		{showVLAN, "   Tagged Ports: (U2/M3) ", "icx6610-show-vlan.txt", "   Tagged Ports: (U2/M3) "},
		{showVLAN, "     Monitoring:", "icx6610-show-vlan.txt", "     Monitoring:"},
		{showSpan, "1242 8000", "icx6610-show-span.txt", "1242 8000"},
		{showSpan, "1/1/2 ", "icx6610-show-span.txt", "1/1/2 "},
		{showSpan, "1/3/4 ", "icx6610-show-span.txt", "1/3/5 "},
		{showStackPorts, "1   up (", "icx6610-show-stack-stack-ports.txt", "1   up ("},
		{showLicense, " ICX6610-10G-LIC-POD ", "icx6610-show-license.txt", " ICX6610-10G-LIC-POD "},
		{showFlash, "Pri Code", "icx6610-show-flash.txt", "Sec Code size = 10538092"},
		{showNTP, "*~", "icx6610-show-ntp-associations.txt", "*~"},
		{showNTP, "+~", "icx6610-show-ntp-associations.txt", "*~"},
		{showWho, "established, privilege", "icx6610-show-who.txt", "established, privilege"},
		{showWho, "you are connecting", "icx6610-show-who.txt", "you are connecting"},
		{"show arp", " 198.51.100.1 ", "icx6610-show-arp.txt", " 198.51.100.1 "},
		{"show arp vrf " + vrf, " 192.0.2.4 ", "icx6610-show-arp-vrf.txt", " 192.0.2.101 "},
		{"show ipv6 neighbor vrf " + vrf, ":1003 ", "icx6610-show-ipv6-neighbor-vrf.txt", ":1003 "},
		{"show ip route", " 0.0.0.0/0 ", "icx6610-show-ip-route.txt", " 0.0.0.0/0 "},
		{"show ip route vrf " + vrf, " 192.0.2.0/24 ", "icx6610-show-ip-route-vrf.txt", " 192.0.2.0/24 "},
		{"show ip route vrf " + vrf, " drop ", "icx6610-show-ip-route-vrf.txt", " drop "},
		{"show ipv6 route vrf " + vrf, "1000:1000/120", "icx6610-show-ipv6-route-vrf.txt", "1000:1000/120"},
		{"show ipv6 route vrf " + vrf, " :: ", "icx6610-show-ipv6-route-vrf.txt", " :: "},
		{"show ip route summary", " connected, ", "icx6610-show-ip-route-summary.txt", " connected, "},
	})
}

func TestSimColumnsSwitchImage(t *testing.T) {
	sw := simSwitch(t, "icx6430-switch-image.conf", conf.SwitchImage, []string{"1/1/1", "1/1/2", "1/1/3", "1/3/1"},
		&sim.Oper{Model: "ICX6430-C12", Up: []string{"1/1/1", "1/3/1"},
			Neighbors: []sim.Neighbor{{Address: "192.0.2.1", MAC: "0200.0000.0002", Port: "1/3/1", VLAN: 6},
				{Address: "fe80::1", MAC: "0200.0000.0002", Port: "1/3/1", VLAN: 6}},
			Groups: []sim.Group{{VLAN: 3, Address: "239.255.255.250", Port: "1/3/1"}}})
	sameColumns(t, simSession(t, sw), []columnCase{
		{showVLAN, " Untagged Ports: (U1/M1) ", "icx6430-show-vlan.txt", " Untagged Ports: (U1/M1) "},
		{showVLAN, " DualMode Ports: (U1/M1) ", "icx6430-show-vlan.txt", " DualMode Ports: (U1/M1) "},
		{show8021w, "--- VLAN 2 ", "icx6430-show-802-1w.txt", "--- VLAN 2 "},
		{show8021w, " Default ", "icx6430-show-802-1w.txt", " Default "},
		{show8021w, " Root   20 ", "icx6430-show-802-1w.txt", " Root   20 "},
		{show8021w, "1/3/1 ", "icx6430-show-802-1w.txt", "1/3/1     128 "},
		{show8021w, "1/1/2 ", "icx6430-show-802-1w.txt", "1/2/1 "},
		{showSpan, "4080 8000", "icx6430-show-span.txt", "4080 8000"},
		{"show arp", " 192.0.2.1 ", "icx6430-show-arp.txt", " 198.19.6.1 "},
		{"show ipv6 neighbor", " fe80::", "icx6430-show-ipv6-neighbor.txt", " fe80::"},
		{showMulticast, "VL3 :", "icx6430-show-ip-multicast-group.txt", "VL3 :"},
		{showMulticast, " 239.255.255.250 ", "icx6430-show-ip-multicast-group.txt", " 239.255.255.250 "},
		{showLoopDetection, " 1/1/1 ", "icx6430-show-loop-detection-status.txt", " 1/1/1 "},
		{showLoopDetection, " 1/1/2 ", "icx6430-show-loop-detection-status.txt", " 1/1/4 "},
	})
}
