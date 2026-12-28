package fastiron

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	. "github.com/uubk/gnxi-kit/v2/cli/conf" //nolint:staticcheck // the grammar reads as a table with the constructors unqualified
)

// Refusals that depend on other parts of the configuration, in the words
// the ICX6430 printed them.
const (
	noFlexauth       = "Error - Flexauth is not enabled"
	noDefaultVLAN    = "Error - Auth-Default-vlan-id must be configured before enabling MAC-Auth/Dot1x"
	noPortDot1x      = "Error - 802.1X is not enabled on port %s"
	noPortAuth       = "Error - For configuring auth-order in a interface, please enable mac-auth/dot1x"
	untaggedDualMode = "error - cannot set untagged port %s to dual mode"
	inactiveVLAN     = "ERROR: vlan %s not defined or active"
	emptyWebauthVLAN = "error - failed to create webauth vlan because ports were not configured in L2 vlan %s"
	noRAGuardPolicy  = "ERROR: RA-guard policy %s not found."
	ambiguous        = "Ambiguous input -> %s"
	invalidInput     = "Invalid input -> %s"
	copperPort       = "Port %s is 1G Copper and cannot support Optical Monitoring feature."
	emptySTPVLAN     = "Warning: VLAN %s invalid, add ports to VLAN and enable spanning-tree"
	noVLAN           = "Error - Vlan %s does not exist"
	reservedVLAN     = "Error - L2 VLAN %s is currently reserved for single stp vlan Please use a different VLAN ID"
	noRestrictedVLAN = "Error - Restricted VLAN is not configured"
	untaggedAuthPort = "Error - MAC-AUTH/Dot1x cannot be enabled on UNTAGGED port %s on non-system default vlan"
	// The RA guard of a VLAN ends the refusal with a full stop, DHCP
	// snooping and ARP inspection without.
	inactiveRAGuardVLAN = "ERROR: vlan %s not defined or active."
	routerPortsGone     = "Warning! multicast router-port %s  are not in VL%s, removed"
	secureMACFull       = "Error - Could not add Secure MAC to port %s"
	namedACLExists      = "A named %s access list with this name already exists."
	macAgeRange         = "Error - %s not equal to 0 or between 10 and 570"
	multicastLimitSet   = "Already Configured Multicast on this port"
	dhcpServerEnabled   = "DHCPS: DHCP Server is already enabled"
	jumboSetAlready     = "System already in Jumbo Mode!"
	logServerExists     = "Error - duplicate log server: %s, udp port %s"
	groupExists         = "Error:  Access Entry already exists."
	userExists          = "Error:  User already exists."
	authKeyLength       = "Error:  Auth key has to be %d hex characters long."
	incomplete          = "Incomplete command."
	portNameTooLong     = "Error - port name exceeded maximum %d"
)

// maxPortName is the longest port name the ICX6430 takes: 255 characters
// of ASCII; that it counts bytes of other text is a guess.
const maxPortName = 255

// Names of the nodes the refusals look up.
const (
	leafEnable  = "enable"
	leafPorts   = "ports"
	leafTagged  = "tagged"
	leafUntag   = "untagged"
	leafPolicy  = "policy"
	nodeDot1x   = "dot1x"
	nodeMACAuth = "mac-authentication"
)

func refused(format string, args ...any) error {
	return &PrintedError{Text: fmt.Sprintf(format, args...)}
}

// auth is the flexible authentication of top.
func auth(top Tree) Tree { return tree(top, "authentication") }

// flexauth admits a line of a port's flexible authentication only where
// 802.1X or MAC authentication is enabled.
func flexauth(_ *Node, top, _ Tree, _ any) error {
	a := auth(top)
	if tree(a, nodeDot1x)[leafEnable] == true || tree(a, nodeMACAuth)[leafEnable] == true {
		return nil
	}
	return refused(noFlexauth)
}

// withFlexauth gives every line of n and below it the refusal of flexauth,
// after a refusal of its own: the ICX6430 refuses "dot1x port-control" on
// a port 802.1X is not enabled on so whether or not flexauth is.
func withFlexauth(n *Node) *Node {
	if n.Cmd != "" {
		own := n.Admits
		n.Admits = func(c *Node, top, block Tree, v any) error {
			if own != nil {
				if err := own(c, top, block, v); err != nil {
					return err
				}
			}
			return flexauth(c, top, block, v)
		}
	}
	for _, c := range n.Children {
		withFlexauth(c)
	}
	return n
}

// authEnabled is the ports 802.1X or MAC authentication is enabled on.
func authEnabled(top Tree, kind string) []string {
	ports, _ := tree(auth(top), kind)[leafPorts].([]string)
	return ports
}

// dot1xPort admits "dot1x port-control" on a port 802.1X is enabled on.
func dot1xPort(_ *Node, top, port Tree, _ any) error {
	p, _ := port[leafPort].(string)
	if slices.Contains(authEnabled(top, nodeDot1x), p) {
		return nil
	}
	return refused(noPortDot1x, p)
}

// authPort admits the order of the methods on a port that 802.1X or MAC
// authentication is enabled on.
func authPort(_ *Node, top, port Tree, _ any) error {
	p, _ := port[leafPort].(string)
	if slices.Contains(authEnabled(top, nodeDot1x), p) || slices.Contains(authEnabled(top, nodeMACAuth), p) {
		return nil
	}
	return refused(noPortAuth)
}

// defaultVLANSet admits 802.1X and MAC authentication once the default VLAN
// of authentication is set.
func defaultVLANSet(_ *Node, top, _ Tree, _ any) error {
	if _, ok := auth(top)["auth-default-vlan"]; ok {
		return nil
	}
	return refused(noDefaultVLAN)
}

// vlanPorts is the ports VLAN id holds, nil when there is no such VLAN.
// The default VLAN holds the ports no other VLAN holds untagged, which the
// switch does not print: it counts as holding one.
func vlanPorts(top Tree, id string) ([]string, bool) {
	if id == defaultVLAN {
		return []string{""}, true
	}
	vlans, _ := top["vlan"].([]Tree)
	i := slices.IndexFunc(vlans, func(v Tree) bool { return v[leafVLANID] == id })
	if i < 0 {
		return nil, false
	}
	tagged, _ := vlans[i][leafTagged].([]string)
	untagged, _ := vlans[i][leafUntag].([]string)
	return append(slices.Clone(tagged), untagged...), true
}

// taggedPort admits dual mode on a port tagged in a VLAN.
func taggedPort(_ *Node, top, port Tree, _ any) error {
	p, _ := port[leafPort].(string)
	if taggedAnywhere(top, p) {
		return nil
	}
	return refused(untaggedDualMode, p)
}

// activeVLAN admits a VLAN of DHCP snooping or ARP inspection that is there
// and holds a port.
func activeVLAN(_ *Node, top, _ Tree, v any) error {
	id, _ := v.(string)
	if ports, ok := vlanPorts(top, id); ok && len(ports) > 0 {
		return nil
	}
	return refused(inactiveVLAN, id)
}

// webauthPorts admits Web Authentication in a VLAN that holds a port.
func webauthPorts(_ *Node, top, vlan Tree, _ any) error {
	id, _ := vlan[leafVLANID].(string)
	if ports, _ := vlanPorts(top, id); len(ports) > 0 {
		return nil
	}
	return refused(emptyWebauthVLAN, id)
}

// raGuardPolicy admits the RA guard of a VLAN with a policy that is there.
func raGuardPolicy(_ *Node, top, _ Tree, v any) error {
	name, _ := v.(Tree)[leafPolicy].(string)
	policies, _ := tree(tree(top, "ipv6"), "raguard")[leafPolicy].([]Tree)
	if slices.ContainsFunc(policies, func(p Tree) bool { return p["name"] == name }) {
		return nil
	}
	return refused(noRAGuardPolicy, name)
}

// unambiguousSpeed admits a speed other than "1000-full", which the ICX6430
// takes for the start of "1000-full-master" and "1000-full-slave".
func unambiguousSpeed(_ *Node, _, _ Tree, v any) error {
	if v == "1000-full" {
		return refused(ambiguous, v)
	}
	return nil
}

// shortPortName admits a port name of at most maxPortName bytes, counted
// without the double quotes around it.
func shortPortName(n *Node, _, _ Tree, v any) error {
	if s, _ := v.(string); len(n.Shown(s)) > maxPortName {
		return refused(portNameTooLong, maxPortName)
	}
	return nil
}

// fiberPort admits optical monitoring on a port of a module that the
// starting configuration names a fiber one, or of one it does not name.
func fiberPort(_ *Node, top, port Tree, _ any) error {
	p, _ := port[leafPort].(string)
	var unit, module, n int
	if _, err := fmt.Sscanf(p, "%d/%d/%d", &unit, &module, &n); err != nil {
		return nil
	}
	units, _ := tree(top, "stack")["unit"].([]Tree)
	for _, u := range units {
		modules, _ := u["module"].([]Tree)
		for _, m := range modules {
			typ, _ := m["type"].(string)
			if u["id"] == fmt.Sprint(unit) && m["id"] == fmt.Sprint(module) && !fiber(typ) {
				return refused(copperPort, p)
			}
		}
	}
	return nil
}

// fiber reports whether a module type of "stack unit" names fiber ports.
func fiber(module string) bool {
	return slices.ContainsFunc([]string{"fiber", "sfp", "xfp"}, func(s string) bool { return strings.Contains(module, s) })
}

// portsHeld ignores a line of a VLAN without ports, as the ICX6430 does
// "spanning-tree" (with a warning) and "loop-detection".
func portsHeld(warning string) func(*Node, Tree, Tree, any) error {
	return func(_ *Node, top, vlan Tree, _ any) error {
		id, _ := vlan[leafVLANID].(string)
		if ports, _ := vlanPorts(top, id); len(ports) > 0 {
			return nil
		}
		text := ""
		if warning != "" {
			text = fmt.Sprintf(warning, id)
		}
		return &Ignored{Text: text}
	}
}

// reservedVLANs are the VLANs FastIron keeps for itself (L2 guides 08.0.30d
// to 08.0.92): 4087, 4090 and 4093 internally, 4091 and 4092 unless
// reserved-vlan-map moves them, which the grammar lacks, and 4094 for
// single STP. The ICX6430 refused "vlan 4094" with reservedVLAN; it listed
// 4091 and 4092 in "show reserved-vlan-map". The others are refused from
// the guides, in the same words, a guess.
var reservedVLANs = []string{"4087", "4090", "4091", "4092", "4093", "4094"}

// unreservedVLAN refuses a VLAN FastIron reserves.
func unreservedVLAN(_ *Node, _, _ Tree, v any) error {
	vlan, _ := v.(Tree)
	if id, _ := vlan[leafVLANID].(string); slices.Contains(reservedVLANs, id) {
		return refused(reservedVLAN, id)
	}
	return nil
}

// vlanThere admits a VLAN that is there, with ports or without.
func vlanThere(_ *Node, top, _ Tree, v any) error {
	id, _ := v.(string)
	if _, ok := vlanPorts(top, id); ok {
		return nil
	}
	return refused(noVLAN, id)
}

// activeAuthVLAN admits a restricted or critical VLAN that holds a port.
func activeAuthVLAN(_ *Node, top, _ Tree, v any) error {
	id, _ := v.(string)
	if ports, ok := vlanPorts(top, id); ok && len(ports) > 0 {
		return nil
	}
	return refused(noVLAN, id)
}

// restrictedVLANSet admits auth-fail-action once the restricted VLAN is set.
func restrictedVLANSet(_ *Node, top, _ Tree, _ any) error {
	if _, ok := auth(top)["restricted-vlan"]; ok {
		return nil
	}
	return refused(noRestrictedVLAN)
}

// untaggedElsewhere is the ports of ports a VLAN other than the default one
// holds untagged.
func untaggedElsewhere(top Tree, ports []string) []string {
	var out []string
	vlans, _ := top["vlan"].([]Tree)
	for _, p := range ports {
		if slices.ContainsFunc(vlans, func(v Tree) bool {
			untagged, _ := v[leafUntag].([]string)
			return v[leafVLANID] != defaultVLAN && slices.Contains(untagged, p)
		}) {
			out = append(out, p)
		}
	}
	return out
}

// authPorts admits 802.1X or MAC authentication on ports once the default
// VLAN of authentication is set, on ports no VLAN but the default one holds
// untagged; the ICX6430 refuses each such port with a line of its own.
func authPorts(n *Node, top, block Tree, v any) error {
	if err := defaultVLANSet(n, top, block, v); err != nil {
		return err
	}
	ports, _ := v.([]string)
	held := untaggedElsewhere(top, ports)
	if len(held) == 0 {
		return nil
	}
	lines := make([]string, len(held))
	for i, p := range held {
		lines[i] = fmt.Sprintf(untaggedAuthPort, p)
	}
	return refused("%s", strings.Join(lines, "\n"))
}

// activeRAGuardVLAN admits the RA guard of a VLAN that holds a port, with
// a policy that is there.
func activeRAGuardVLAN(n *Node, top, block Tree, v any) error {
	id, _ := v.(Tree)["vlan"].(string)
	if ports, ok := vlanPorts(top, id); !ok || len(ports) == 0 {
		return refused(inactiveRAGuardVLAN, id)
	}
	return raGuardPolicy(n, top, block, v)
}

// routerPortsHeld ignores multicast router ports the VLAN does not hold,
// with the warning the ICX6430 prints, which names the ports as typed.
func routerPortsHeld(n *Node, top, vlan Tree, v any) error {
	id, _ := vlan[leafVLANID].(string)
	ports, _ := v.([]string)
	held, _ := vlanPorts(top, id)
	if !slices.ContainsFunc(ports, func(p string) bool { return !slices.Contains(held, p) }) {
		return nil
	}
	line, _ := n.Line(vlan, ports, false)
	_, list, _ := strings.Cut(line, "router-port ")
	return &Ignored{Text: fmt.Sprintf(routerPortsGone, list, id)}
}

// rstpPriority ignores the RSTP priority of a VLAN that does not run
// 802.1W or holds no port, as the ICX6430 takes it and prints nothing; that
// it prints it in a VLAN with both is a guess.
func rstpPriority(_ *Node, top, vlan Tree, _ any) error {
	id, _ := vlan[leafVLANID].(string)
	if ports, _ := vlanPorts(top, id); tree(vlan, "spanning-tree")["ieee-802-1w"] == true && len(ports) > 0 {
		return nil
	}
	return &Ignored{}
}

// macAge admits a MAC age of 0 or 10 to 570 seconds, as the ICX6430 does,
// of the range the grammar takes from the manual.
func macAge(_ *Node, _, _ Tree, v any) error {
	s, _ := v.(string)
	if n, err := strconv.Atoi(s); err == nil && n != 0 && (n < 10 || n > 570) {
		return refused(macAgeRange, s)
	}
	return nil
}

// multicastLimitOnce refuses "multicast limit" on a port that has it, as the
// ICX6430 does.
func multicastLimitOnce(_ *Node, _, port Tree, _ any) error {
	if _, ok := tree(port, "limit")["multicast-limit"]; ok {
		return refused(multicastLimitSet)
	}
	return nil
}

// dhcpServerOnce refuses "ip dhcp-server enable" where the server is on.
func dhcpServerOnce(_ *Node, top, _ Tree, _ any) error {
	if tree(tree(top, "ip"), "dhcp-server")[leafEnable] == true {
		return refused(dhcpServerEnabled)
	}
	return nil
}

// jumboOnce refuses "jumbo" where it is set, as the ICX6430 does.
func jumboOnce(_ *Node, top, _ Tree, _ any) error {
	if top["jumbo"] == true {
		return refused(jumboSetAlready)
	}
	return nil
}

// logServerOnce refuses a logging host it has, by address and port.
func logServerOnce(n *Node, top, _ Tree, v any) error {
	h, _ := v.(Tree)
	hosts, _ := tree(top, "logging")["host"].([]Tree)
	if n.Entry(hosts, h) != nil {
		return refused(logServerExists, h["address"], h["udp-port"])
	}
	return nil
}
