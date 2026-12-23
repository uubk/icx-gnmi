package fastiron

import (
	"fmt"
	"slices"
	"strings"

	. "github.com/uubk/gnxi-kit/v2/cli/conf" //nolint:staticcheck // the grammar reads as a table with the constructors unqualified
)

// Refusals and notes of the lines of a port and of a VLAN, in the words
// the ICX6430 printed them.
const (
	incorrectFailVLAN = "Error - Incorrect VLAN %s specified for port %s"
	sameDefaultVLAN   = "Error - Must not be same as global auth default Vlan %s"
	noCriticalVLAN    = "Error - Global Critical VLAN must be configured or specify the VLAN"
	taggedSecureMAC   = "Valid VLAN ID must be present for tagged port."
	noAuthFilter      = "Error - filter %s is not configured in the global table"
	dualModeSet       = "Port %s has already been configured as dual mode on VLAN %s"
	secureMACExists   = "MAC Address %s already exists on Port %s, VLAN %s"
	secureMACNoMember = "Port %s is not a member of VLAN %s"
	rstpOff           = "Error - IEEE 802-1w is not enabled"
	arpFlushed        = "Warning: ARP entries already learned on VLAN %s will be flushed."
	viewExists        = "View already exists\nError: Create SNMP view failed."
	badMIBSubtree     = "Invalid MIB subtree\nError: Create SNMP view failed."
	poolMask          = "Error - subnet mask cannot be 255.255.255.255 or 0.0.0.0"
	membershipTime    = "Membership time must be multiple of 20. Changed to %s"
	// The ICX6430 prints them for a port list it takes into a VLAN, and,
	// for one it takes out, where the VLAN is left without ports.
	addedPorts   = "Added %s port(s) %s to port-vlan %s."
	deletedPorts = "Deleted %s port(s) to port-vlan %s."
)

// failVLAN admits the restricted VLAN of a port that holds a port, as for
// the global one; the ICX6430 refused one without ports.
func failVLAN(_ *Node, top, port Tree, v any) error {
	id, _ := v.(string)
	if ports, ok := vlanPorts(top, id); ok && len(ports) > 0 {
		return nil
	}
	p, _ := port[leafPort].(string)
	return refused(incorrectFailVLAN, id, p)
}

// criticalVLANOnly admits a VLAN after the timeout action critical-vlan
// only; the ICX6430 refused one after success ("Invalid input -> 3001"),
// and critical-vlan without one where no global critical VLAN is set.
func criticalVLANOnly(_ *Node, top, _ Tree, v any) error {
	t, _ := v.(Tree)
	vid, ok := t["vlan"].(string)
	switch {
	case ok && t["action"] != "critical-vlan":
		return refused(invalidInput, vid)
	case !ok && t["action"] == "critical-vlan" && auth(top)["critical-vlan"] == nil:
		return refused(noCriticalVLAN)
	}
	return nil
}

// globalCriticalVLAN drops the VLAN of a port's timeout action that is the
// global critical VLAN, which the ICX6430 prints without it.
func globalCriticalVLAN(top, t Tree) {
	if vid, ok := t["vlan"].(string); ok && vid == auth(top)["critical-vlan"] {
		delete(t, "vlan")
	}
}

// notGlobalDefaultVLAN refuses the default VLAN of a port that is the
// global one.
func notGlobalDefaultVLAN(_ *Node, top, _ Tree, v any) error {
	if id, _ := v.(string); id == auth(top)["auth-default-vlan"] {
		return refused(sameDefaultVLAN, id)
	}
	return nil
}

// authFilter refuses the filter of a port: the grammar has no table of
// filters, and the ICX6430 refuses a filter the table lacks.
func authFilter(_ *Node, _, _ Tree, v any) error {
	id, _ := v.(Tree)["id"].(string)
	return refused(noAuthFilter, id)
}

// ignored takes a line and changes nothing, as the ICX6430 does with a
// line it takes and does not print.
func ignored(*Node, Tree, Tree, any) error { return &Ignored{} }

// ignoredWithFlexauth refuses a line of a port's flexible authentication
// where it is off (flexauth), and else takes it and changes nothing.
func ignoredWithFlexauth(n *Node, top, block Tree, v any) error {
	if err := flexauth(n, top, block, v); err != nil {
		return err
	}
	return &Ignored{}
}

// dualMode refuses dual mode on a port that has it, which the ICX6430
// names by its VLAN, 1 where it names none, and on a port tagged nowhere
// (taggedPort).
func dualMode(n *Node, top, port Tree, v any) error {
	dm, ok := port["dual-mode"].(Tree)
	if !ok {
		return taggedPort(n, top, port, v)
	}
	vid, _ := dm["vlan"].(string)
	if vid == "" {
		vid = defaultVLAN
	}
	p, _ := port[leafPort].(string)
	return refused(dualModeSet, p, vid)
}

// secureMAC admits a secure address where the port is in its VLAN and
// there is room for it (secureMACRoom), and refuses one the port has. The
// ICX6430 refused one without a VLAN on a port tagged in a VLAN and
// untagged in none but the default one.
func secureMAC(n *Node, top, block Tree, v any) error {
	e, _ := v.(Tree)
	port := portOf(top, block)
	vid, _ := e["vlan"].(string)
	if vid == "" {
		vid = untaggedVLAN(top, port)
		if vid == "" && taggedAnywhere(top, port) {
			return refused("%s\n%s", taggedSecureMAC, fmt.Sprintf(secureMACFull, port))
		}
	}
	if ports, _ := vlanPorts(top, vid); vid != "" && !slices.Contains(ports, port) {
		return refused("%s\n%s", fmt.Sprintf(secureMACNoMember, port, vid), fmt.Sprintf(secureMACFull, port))
	}
	macs, _ := block["secure-mac-address"].([]Tree)
	if slices.ContainsFunc(macs, func(m Tree) bool { return m["mac"] == e["mac"] }) {
		return refused("%s\n%s", fmt.Sprintf(secureMACExists, e["mac"], port, vid), fmt.Sprintf(secureMACFull, port))
	}
	return secureMACRoom(n, top, block, v)
}

// untaggedVLAN is the VLAN other than the default one that holds port
// untagged, empty if none.
func untaggedVLAN(top Tree, port string) string {
	vlans, _ := top["vlan"].([]Tree)
	for _, v := range vlans {
		if untagged, _ := v[leafUntag].([]string); v[leafVLANID] != defaultVLAN && slices.Contains(untagged, port) {
			id, _ := v[leafVLANID].(string)
			return id
		}
	}
	return ""
}

// taggedAnywhere reports whether a VLAN holds port tagged.
func taggedAnywhere(top Tree, port string) bool {
	vlans, _ := top["vlan"].([]Tree)
	return slices.ContainsFunc(vlans, func(v Tree) bool {
		tagged, _ := v[leafTagged].([]string)
		return slices.Contains(tagged, port)
	})
}

// rstpOn admits the RSTP setting of a port in a VLAN that runs 802.1W.
func rstpOn(_ *Node, _, vlan Tree, _ any) error {
	if tree(vlan, "spanning-tree")["ieee-802-1w"] == true {
		return nil
	}
	return refused(rstpOff)
}

// onePortLink keeps admin-pt2pt-mac alone of the two flags of a port's RSTP
// line, as the ICX6430 does where the line gives both.
func onePortLink(_, port Tree) {
	if port["admin-pt2pt-mac"] == true {
		delete(port, "admin-edge-port")
	}
}

// noPortsLeft reports whether a VLAN holds no port.
func noPortsLeft(vlan Tree) bool {
	return vlan[leafTagged] == nil && vlan[leafUntag] == nil
}

// portsNotes are what "tagged" and "untagged" print.
var portsNotes = Note{
	Lines: notePattern(`(?:added|Added) (?:un)?tagged port(?:\(s\))? (?:ethe|ethernet) [0-9/ a-z]+ to port-vlan ?[0-9]+\.`),
	Print: func(line string, vlan Tree) string {
		f := strings.Fields(line)
		id, _ := vlan[leafVLANID].(string)
		return fmt.Sprintf(addedPorts, f[0], strings.Join(f[1:], " "), id)
	},
}

// portsRemoveNotes are what "no tagged" and "no untagged" print where the
// VLAN is left without ports; vlan is the VLAN the line left then.
var portsRemoveNotes = Note{
	Lines: notePattern(`Deleted (?:un)?tagged port\(s\) to port-vlan [0-9]+\.`),
	Print: func(line string, vlan Tree) string {
		if !noPortsLeft(vlan) {
			return ""
		}
		id, _ := vlan[leafVLANID].(string)
		return fmt.Sprintf(deletedPorts, strings.Fields(line)[1], id)
	},
}

// arpInspectionNotes are what "ip arp inspection vlan" prints.
var arpInspectionNotes = Note{
	Lines: notePattern(`Warning: ARP entries already learned on VLAN [0-9]+ will be flushed\.`),
	Print: func(line string, _ Tree) string {
		f := strings.Fields(line)
		return fmt.Sprintf(arpFlushed, f[len(f)-1])
	},
}

// membershipNotes are what "ip multicast age-interval" prints for an age
// that is no multiple of 20, which the switch rounds up.
var membershipNotes = Note{
	Lines: notePattern(`Membership time must be multiple of 20\. Changed to [0-9]+`),
	Print: func(line string, _ Tree) string {
		f := strings.Fields(line)
		typed := f[len(f)-1]
		v, err := multicastAgeType.Canonical(typed)
		if err != nil || v == typed {
			return ""
		}
		return fmt.Sprintf(membershipTime, v)
	},
}

// viewOnce refuses an SNMP view the switch has.
func viewOnce(n *Node, top, _ Tree, v any) error {
	views, _ := tree(top, "snmp-server")["view"].([]Tree)
	if n.Entry(views, v.(Tree)) != nil {
		return refused("%s", viewExists)
	}
	return nil
}

// poolNetwork refuses the network of a pool with the mask 0.0.0.0 or
// 255.255.255.255, which the switch gives a new pool itself.
func poolNetwork(_ *Node, _, _ Tree, v any) error {
	if s, _ := v.(string); strings.HasSuffix(s, "/0") || strings.HasSuffix(s, "/32") {
		return refused("%s", poolMask)
	}
	return nil
}
