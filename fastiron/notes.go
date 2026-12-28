package fastiron

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	. "github.com/uubk/gnxi-kit/v2/cli/conf" //nolint:staticcheck // the grammar reads as a table with the constructors unqualified
)

// Notes the switch prints when a command succeeds. Pages are those of the
// command reference unless a guide is named.
const (
	// L3 guide p.557.
	reloadRequired = "Reload required.  Please write memory and then reload or power cycle."
	// L3 guide p.358.
	bgpWithoutAS = "BGP4: Please configure 'local-as' parameter in order to enable BGP4."
	// L3 guide p.358, over two lines as printed there.
	bgpErased = "router bgp mode now disabled and runtime configuration is erased. All bgp config data will be lost when \nwriting to flash!"
	// L3 guide p.232 and p.291, after the router.
	ospfErased = " mode now disabled. All ospf config data will be lost when writing to flash!"
	// p.1591.
	stackEnabled = "Enable stacking. This unit actively participates in stacking"
	// p.1594, for one port.
	oneStackPort = "Set only one stacking port "
	// Admin guide p82, after "banner motd $".
	textRequest = "Enter TEXT message, End with the character '%s'."
)

// The local AS of "router bgp" and the key of a VLAN, which notes depend on.
const (
	leafLocalAS = "local-as"
	leafVLANID  = "id"
)

func notePattern(patterns ...string) []*regexp.Regexp {
	out := make([]*regexp.Regexp, len(patterns))
	for i, p := range patterns {
		out[i] = regexp.MustCompile("^" + p + "$")
	}
	return out
}

// always is a Print that prints text whatever the line.
func always(text string) func(string, Tree) string {
	return func(string, Tree) string { return text }
}

// textRequestNote is the switch asking for a text of several lines, which
// ends with the delimiter that ends the line.
var textRequestNote = Note{
	Lines: notePattern(regexp.QuoteMeta(textRequest[:strings.Index(textRequest, "'")+1]) + `.'\.`),
	Print: func(line string, _ Tree) string { return fmt.Sprintf(textRequest, line[len(line)-1:]) },
}

// L3 guide p.557, p.560, p.113: the totals of the route values come before
// the reload note.
var systemMaxNotes = Note{
	Lines: notePattern(
		regexp.QuoteMeta(reloadRequired),
		`Total max configured ipv[46] routes are [0-9]+`,
		`- Max ipv[46] routes configured for default VRF are [0-9]+`,
		`- Max ipv[46] routes available for all non-default VRFs are [0-9]+`,
		`ip-route and ip6-route values changed\.`,
		`ip6?-route: [0-9]+`,
	),
	Print: always(reloadRequired),
}

// reloadNotes is the reload note alone, which the security guide prints
// with one blank after the first sentence (p399, p404).
var reloadNotes = Note{
	Lines: notePattern(`Reload required\.  ?Please write memory and then reload or power cycle\.`),
	Print: always(reloadRequired),
}

// "router bgp" without a local AS.
var bgpNotes = Note{
	Lines: notePattern(regexp.QuoteMeta(bgpWithoutAS)),
	Print: func(_ string, bgp Tree) string {
		if bgp != nil && bgp[leafLocalAS] == nil {
			return bgpWithoutAS
		}
		return ""
	},
}

// "no router bgp", on one line or two.
var bgpRemoveNotes = Note{
	Lines: notePattern(
		`router bgp mode now disabled and runtime configuration is erased\.(?: All bgp config data will be lost when(?: writing to flash!)?)?`,
		`writing to flash!`,
	),
	Print: always(bgpErased),
}

// ospfRemoveNotes is the note of "no <router>".
func ospfRemoveNotes(router string) Note {
	return Note{
		Lines: notePattern(regexp.QuoteMeta(router + ospfErased)),
		Print: always(router + ospfErased),
	}
}

var stackEnableNotes = Note{
	Lines: notePattern(regexp.QuoteMeta(stackEnabled)),
	Print: always(stackEnabled),
}

// The note is printed for a line with one port.
var stackPortNotes = Note{
	Lines: notePattern(regexp.QuoteMeta(oneStackPort) + `[0-9]+/[0-9]+/[0-9]+`),
	Print: func(line string, _ Tree) string {
		if f := strings.Fields(line); len(f) == 2 {
			return oneStackPort + f[1]
		}
		return ""
	},
}

// Notes the ICX6430 prints, as it printed them.
const (
	// For "voice-vlan <id>" on a port the VLAN does not hold.
	voiceVLANWarning = "Warning: port %s does not belong to vlan %s"
	// For "no broadcast limit" with an unknown-unicast or multicast limit
	// set, twice per such line.
	limitGone = `Note - "%s limit" will not take effect with this command disabled.`
	// For "broadcast limit" with a rate the ICX6430 on 08.0.30u does not keep:
	// it keeps the rate rounded up to a multiple of 8192.
	limitRounded = "Note - Broadcast Limit value is being rounded up to %d on port %s."
	// For "no ip dhcp-server enable": the switch stops the server all the
	// same.
	dhcpServerStopped = "Error :UDP Port 67 is not programmed"
	// For "jumbo" and for "no jumbo".
	jumboSet  = "Jumbo mode setting requires a reload to take effect!"
	jumboGone = "Jumbo mode setting changes requires a reload to take effect!"
	// For "no web-management https".
	sslClientStays = "Note: ip ssl client continues to be in enabled mode if enabled"
	leafPort       = "port"
)

var voiceVLANNotes = Note{
	Lines: notePattern(`Warning: port [0-9]+/[0-9]+/[0-9]+ does not belong to vlan [0-9]+`),
	Print: func(line string, port Tree) string {
		p, _ := port[leafPort].(string)
		return fmt.Sprintf(voiceVLANWarning, p, strings.TrimPrefix(line, "voice-vlan "))
	},
}

// broadcastStep is the step the ICX6430 rounds a broadcast limit up to.
const broadcastStep = 8192

var limitRoundNotes = Note{
	Lines: notePattern(`Note - Broadcast Limit value is being rounded up to [0-9]+ on port [0-9]+/[0-9]+/[0-9]+\.`),
	Print: func(line string, port Tree) string {
		f := strings.Fields(line)
		rate, err := strconv.ParseUint(f[len(f)-1], 10, 32)
		if err != nil || rate%broadcastStep == 0 {
			return ""
		}
		return fmt.Sprintf(limitRounded, (rate/broadcastStep+1)*broadcastStep, port["port"])
	},
}

var limitRemoveNotes = Note{
	Lines: notePattern(strings.Replace(regexp.QuoteMeta(limitGone), "%s", "(?:multicast|unknown-unicast)", 1)),
	Print: func(_ string, port Tree) string {
		var out []string
		for _, kind := range []string{"multicast", "unknown-unicast"} {
			if _, ok := tree(port, "limit")[kind+"-limit"]; ok {
				out = append(out, fmt.Sprintf(limitGone, kind), fmt.Sprintf(limitGone, kind))
			}
		}
		return strings.Join(out, "\n")
	},
}

var designatedProtectRemoveNotes = Note{
	Lines: notePattern(`STP: VLAN [0-9]+ Designated-protect port [0-9]+/[0-9]+/[0-9]+, inconsistent state removed`),
}

var dhcpServerRemoveNotes = Note{
	Lines: notePattern(regexp.QuoteMeta(dhcpServerStopped)),
	Print: always(dhcpServerStopped),
}

// jumboNotes allows the reload note too, which the ICX6430 does not print
// for it.
var jumboNotes = Note{
	Lines: append(notePattern(regexp.QuoteMeta(jumboSet)), reloadNotes.Lines...),
	Print: always(jumboSet),
}

var jumboRemoveNotes = Note{
	Lines: notePattern(regexp.QuoteMeta(jumboGone)),
	Print: always(jumboGone),
}

var httpsRemoveNotes = Note{
	Lines: notePattern(regexp.QuoteMeta(sslClientStays)),
	Print: always(sslClientStays),
}

// tree is the block t holds under name, nil when it holds none.
func tree(t Tree, name string) Tree {
	sub, _ := t[name].(Tree)
	return sub
}
