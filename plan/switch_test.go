package plan_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/uubk/gnxi-kit/v2/cli/plan"
	"github.com/uubk/icx-gnmi/v2/fastiron"
)

// switchBase is part of the ICX6430 capture: a test port untagged in a VLAN
// other than the default one.
const switchBase = `ver 08.0.30uT311
vlan 1 name DEFAULT-VLAN by port
!
vlan 5 by port
 untagged ethe 1/1/3 to 1/1/4
!
vlan 3002 by port
!
hostname sw
interface ethernet 1/1/4
 port-name "Voice-2"
!
`

// A change the ICX6430 refuses, or takes and ignores, for a reason the model
// knows is refused before a line is typed, with the switch's words.
func TestSwitchRefusals(t *testing.T) {
	cases := []struct {
		name, add, want string
	}{
		{"802.1X on a port untagged in a VLAN other than the default one",
			"authentication\n auth-default-vlan 3002\n dot1x enable\n dot1x enable ethe 1/1/4\n!\n",
			"Error - MAC-AUTH/Dot1x cannot be enabled on UNTAGGED port 1/1/4 on non-system default vlan"},
		{"a restricted VLAN without ports",
			"authentication\n restricted-vlan 3002\n!\n", "Error - Vlan 3002 does not exist"},
		{"a default VLAN that is not there",
			"authentication\n auth-default-vlan 3001\n!\n", "Error - Vlan 3001 does not exist"},
		{"the failure action without a restricted VLAN",
			"authentication\n auth-fail-action restricted-vlan\n!\n", "Error - Restricted VLAN is not configured"},
		{"RA guard of a VLAN without ports",
			"ipv6 raguard policy p\n!\nipv6 raguard vlan 3002 policy p\n", "ERROR: vlan 3002 not defined or active."},
		{"a MAC age out of range",
			"mac-age 5\n", "Error - 5 not equal to 0 or between 10 and 570"},
		{"a second secure address over the maximum",
			"interface ethernet 1/1/4\n port security\n  secure-mac-address 0000.5e00.5301 5\n  secure-mac-address 0000.5e00.5302 5\n",
			"Error - Could not add Secure MAC to port 1/1/4"},
		{"a security level in a group of SNMPv1",
			"snmp-server group g v1 auth\n", "Invalid input -> auth"},
		{"a multicast router port the VLAN does not hold, taken and dropped",
			"vlan 3002 by port\n multicast router-port ethe 1/1/4\n!\n",
			"Warning! multicast router-port ethe 1/1/4  are not in VL3002, removed"},
		{"the RSTP priority of a VLAN without 802.1W, taken and not printed",
			"vlan 3002 by port\n spanning-tree 802-1w priority 8192\n!\n", "ignored"},
		{"MAC notification traps, taken and not printed",
			"snmp-server enable traps mac-notification\n", "ignored"},
	}
	root := fastiron.Grammar()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			desired := switchBase + c.add
			if strings.HasPrefix(c.add, "vlan 3002") || strings.HasPrefix(c.add, "interface ethernet 1/1/4") {
				desired = replaced(t, switchBase, strings.SplitN(c.add, "\n", 2)[0]+"\n", c.add)
			}
			_, err := plan.New(root, parse(t, switchBase), parse(t, desired))
			if !errors.Is(err, plan.ErrUnreachable) || !strings.Contains(err.Error(), c.want) {
				t.Errorf("New: %v; want %v with %q", err, plan.ErrUnreachable, c.want)
			}
		})
	}
}

// The ICX6430 takes a port name of up to 255 characters; double quotes
// around it do not count.
func TestSwitchPortNameLength(t *testing.T) {
	cases := []struct {
		name, portName, want string
	}{
		{"255 characters in double quotes", `"` + strings.Repeat("n", 255) + `"`, ""},
		{"256 characters", strings.Repeat("n", 256), "Error - port name exceeded maximum 255"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			desired := replaced(t, switchBase, `port-name "Voice-2"`, "port-name "+c.portName)
			_, err := plan.New(fastiron.Grammar(), parse(t, switchBase), parse(t, desired))
			if c.want == "" && err != nil {
				t.Errorf("New: %v; want a plan", err)
			}
			if c.want != "" && (!errors.Is(err, plan.ErrUnreachable) || !strings.Contains(err.Error(), c.want)) {
				t.Errorf("New: %v; want %v with %q", err, plan.ErrUnreachable, c.want)
			}
		})
	}
}

// What the ICX6430 prints for a line otherwise than it was typed, as it
// printed it: the desired state verifies against it, and plans no line.
func TestSwitchNormalises(t *testing.T) {
	cases := []struct {
		name, typed, printed string
		// again is a line a plan types on every run all the same.
		again string
	}{
		{"a RADIUS host with an authentication port", "radius-server host 198.51.100.40 auth-port 1645\n",
			"radius-server host 198.51.100.40 auth-port 1645 acct-port 1813 default\n", ""},
		{"a RADIUS host with the default ports", "radius-server host 198.51.100.40 auth-port 1812\n",
			"radius-server host 198.51.100.40\n", ""},
		{"a TACACS+ host with an authentication port", "tacacs-server host 198.51.100.49 auth-port 4949\n",
			"tacacs-server host 198.51.100.49 auth-port 4949 default\n", ""},
		{"a DHCP pool", "ip dhcp-server pool p\n!\n", "ip dhcp-server pool p\n lease 1 0 0\n network 0.0.0.0 0.0.0.0\n!\n", ""},
		{"IGMP snooping with a query interval", "ip multicast query-interval 60\n",
			"ip multicast query-interval 60\nip multicast age-interval 140\n", ""},
		{"a view by its object identifier", "snmp-server view v 1.3.6.1.2.1 included\n",
			"snmp-server view v mib-2  included\n", ""},
		{"a secure address without a VLAN on a port untagged in VLAN 5",
			"interface ethernet 1/1/4\n port security\n  secure-mac-address 0000.5e00.5301\n",
			"interface ethernet 1/1/4\n port security\n  secure-mac-address 0000.5e00.5301 5\n", ""},
		{"802.1X settings, printed without the authentication line",
			"authentication\n dot1x max-req 3\n dot1x timeout tx-period 20\n!\n",
			" dot1x max-req 3\n dot1x timeout tx-period 20\n!\n", ""},
		{"a password override, printed encrypted after the digit 1",
			"authentication\n mac-authentication password-override conftest-key\n!\n",
			" mac-authentication password-override 1 $dGVzdC1rZXk\n!\n",
			"mac-authentication password-override conftest-key"},
		{"a logging host on the default port", "logging host 198.51.100.50 udp-port 514\n",
			"logging host 198.51.100.50\n", ""},
		{"a defaulted authentication order", "authentication\n auth-default-vlan 3002\n auth-order dot1x mac-auth\n!\n",
			"authentication\n auth-default-vlan 3002\n!\n", ""},
		{"an SNMP host without a version", "snmp-server host 198.51.100.163\n",
			"snmp-server host 198.51.100.163 version v1 .....\n", "snmp-server host 198.51.100.163"},
	}
	root := fastiron.Grammar()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			desired, printed := parse(t, switchBase+c.typed), parse(t, switchBase+c.printed)
			if d := plan.Verify(root, desired, printed); len(d) > 0 {
				t.Errorf("Verify: %s", d)
			}
			p, err := plan.New(root, printed, desired)
			if err != nil {
				t.Fatal(err)
			}
			typed := strings.Join(lines(p), "\n")
			if (c.again == "") != (typed == "") || !strings.Contains(typed, c.again) {
				t.Errorf("New types %q; want %q", typed, c.again)
			}
		})
	}
}

// What the ICX6430 takes over a value it holds, and the lines it answers
// with a note: a plan types the line alone, and the note does not stop it.
func TestSwitchChanges(t *testing.T) {
	const held = "jumbo\nip multicast active\nip multicast leave-wait-time 4\nsnmp-server enable vlan 1\nweb-management https\n"
	cases := []struct {
		name string
		// edit is a pair of old and new text in held.
		edit []string
		// want is the plan there, back the plan from there.
		want, back string
	}{
		{"another VLAN of the SNMP agent", []string{"enable vlan 1", "enable vlan 3001"},
			"snmp-server enable vlan 3001", "snmp-server enable vlan 1"},
		{"IGMP snooping passive over active", []string{"multicast active", "multicast passive"},
			"ip multicast passive", "ip multicast active"},
		{"another leave wait time", []string{"leave-wait-time 4", "leave-wait-time 3"},
			"ip multicast leave-wait-time 3", "ip multicast leave-wait-time 4"},
		{"jumbo, with a note either way", []string{"jumbo\n", ""}, "no jumbo", "jumbo"},
		{"HTTPS, with a note on its removal", []string{"web-management https\n", ""},
			"no web-management https", "web-management https"},
	}
	root := fastiron.Grammar()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			there := switchBase + replaced(t, held, c.edit...)
			for _, way := range []struct{ from, to, want string }{
				{switchBase + held, there, c.want}, {there, switchBase + held, c.back},
			} {
				p, err := plan.New(root, parse(t, way.from), parse(t, way.to))
				if err != nil {
					t.Fatal(err)
				}
				if got := strings.Join(lines(p), "\n"); got != way.want {
					t.Errorf("New types %q; want %q", got, way.want)
				}
				// The fake switch prints the notes.
				if _, err := newBench(t, way.from).apply(parse(t, way.to)); err != nil {
					t.Error(err)
				}
			}
		})
	}
}
