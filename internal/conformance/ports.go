package conformance

import (
	"fmt"
	"slices"
	"strings"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/icx-gnmi/v2/fastiron"
)

// A test port may carry configuration: a check on it starts from the
// port's lines, and the restore after each unit takes it back to them, as
// it does the rest of the switch. A port without a link reaches nothing,
// so what is left to guard is what a port's configuration reaches beyond
// the port: the VLAN of the session, the LAGs, and the power it gives.

// checkPorts refuses test ports the switch lacks, that have a link, whose
// link the run cannot see or that are disabled, that a LAG of the starting
// configuration holds,
// that are in a VLAN that carries the session (unless allowed), or whose
// block holds a line the grammar does not know, which no way back can type.
func (r *runner) checkPorts() error {
	if len(r.set.TestPorts) > 0 && len(r.target.Ports) == 0 {
		return fmt.Errorf("%s gave no ports, so the link of the test ports is unknown: run without -test-ports", showPorts)
	}
	base := conf.Normalize(r.root, r.base.tree)
	for _, p := range r.set.TestPorts {
		switch {
		case !slices.Contains(r.target.Ports, p):
			return fmt.Errorf("test port %s: the switch lists no such port", p)
		case slices.Contains(r.target.Up, p):
			return fmt.Errorf("test port %s: its link is up, so something is connected", p)
		}
		if disabled(base, p) {
			return fmt.Errorf("test port %s: the starting configuration disables it, so its link tells nothing of what is connected", p)
		}
		if lag := lagOf(base, p); lag != "" {
			return fmt.Errorf("test port %s: LAG %s of the starting configuration holds it, so its configuration is that of the LAG's other ports", p, lag)
		}
		if v := sessionVLANOf(base, r.excl, p); v != "" && !r.set.SessionVLANPorts {
			return fmt.Errorf("test port %s: it is a member of VLAN %s, which carries the session; -allow-session-vlan-ports lets it be a test port all the same", p, v)
		}
		if line := unknownLineOf(r.base, p); line != "" {
			return fmt.Errorf("test port %s: its block holds %q, a line the grammar does not know, which no way back could type again", p, line)
		}
	}
	return nil
}

// disabled reports whether base disables port p.
func disabled(base conf.Tree, p string) bool {
	for _, e := range entries(tree(base, "interface"), "ethernet") {
		if e["port"] == p {
			off, _ := e["disable"].(bool)
			return off
		}
	}
	return false
}

// lagOf is the name of the LAG of base that holds port p, empty if none.
func lagOf(base conf.Tree, p string) string {
	for _, lag := range entries(base, "lag") {
		if ports, _ := lag["ports"].([]string); slices.Contains(ports, p) {
			name, _ := lag["name"].(string)
			return name
		}
	}
	return ""
}

// sessionVLANOf is the id of a VLAN the exclusions keep for the session
// whose lines make port p a member, tagged or untagged; empty if none. A
// port in the default VLAN only because no other VLAN has it untagged has
// no line there: a check that makes it untagged elsewhere takes it out of
// the default VLAN on the switch, and the restore puts it back.
func sessionVLANOf(base conf.Tree, excl []exclusion, p string) string {
	for _, x := range excl {
		if len(x.elems) != 1 || x.elems[0].Name != "vlan" || x.elems[0].Keys == nil {
			continue
		}
		id := x.elems[0].Keys["id"]
		for _, v := range entries(base, "vlan") {
			if v["id"] != id {
				continue
			}
			tagged, _ := v["tagged"].([]string)
			untagged, _ := v["untagged"].([]string)
			if slices.Contains(tagged, p) || slices.Contains(untagged, p) {
				return id
			}
		}
	}
	return ""
}

// unknownLineOf is a line of the block of port p in o that the grammar does
// not know, empty if none.
func unknownLineOf(o observed, p string) string {
	lines := strings.Split(o.text, "\n")
	for _, u := range o.unparsed {
		for i := min(u.Line, len(lines)) - 1; i >= 0; i-- {
			l := lines[i]
			if l == "" || l[0] == ' ' {
				continue
			}
			if f := strings.Fields(l); len(f) == 3 && f[0] == "interface" && f[1] == "ethernet" && f[2] == p {
				return strings.TrimSpace(u.Text)
			}
			break
		}
	}
	return ""
}

// carried are the ports the starting configuration names anywhere.
func carried(root *conf.Node, base conf.Tree) map[string]bool {
	named := map[string]bool{}
	var walk func(n *conf.Node, t conf.Tree)
	walk = func(n *conf.Node, t conf.Tree) {
		for _, c := range n.Children {
			switch v := t[c.Name].(type) {
			case conf.Tree:
				walk(c, v)
			case []conf.Tree:
				for _, e := range v {
					walk(c, e)
				}
			case string:
				if f := strings.Fields(v); c.Type == fastiron.Port || (c.Type == fastiron.Interface && f[0] == "ethernet") {
					named[f[len(f)-1]] = true
				}
			case []string:
				if c.Type == fastiron.Port {
					for _, p := range v {
						named[p] = true
					}
				}
			}
		}
	}
	walk(root, conf.Normalize(root, base))
	return named
}

// lagPolicy is the path of the LAGs, excluded where a test port carries
// configuration.
const lagPolicy = "/lag"

// portExclusions are the exclusions the test ports bring: the LAGs, where a
// test port carries configuration, since a deployed LAG gives its ports the
// configuration of the primary one (L2 guide p.130), which the way back may
// not undo. -allow lifts it.
func portExclusions(root *conf.Node, base conf.Tree, ports, allow []string) ([]exclusion, []string) {
	named := carried(root, base)
	var with []string
	for _, p := range ports {
		if named[p] {
			with = append(with, p)
		}
	}
	if len(with) == 0 {
		return nil, nil
	}
	if slices.Contains(allow, lagPolicy) {
		return nil, []string{lagPolicy + " is allowed by -allow, though test ports carry configuration"}
	}
	reason := fmt.Sprintf("test ports carry configuration (%s): a deployed LAG gives its ports the configuration of its primary port (L2 guide p.130), which the way back may not undo",
		strings.Join(with, ", "))
	return []exclusion{excluding(elems("lag"), reason, true)}, nil
}
