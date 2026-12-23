package state

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
)

const (
	showLLDPNeighbors = "show lldp neighbors detail"
	// lldpOff is what the ICX6430 on 08.0.30u prints without "lldp run".
	lldpOff = "LLDP is not running"
)

const (
	nodeNeighbor   = "neighbor"
	nodeCapability = "capability"
)

var lldpModule, _ = module("lldp", "LLDP neighbours of a FastIron switch, as it reports them.",
	list(nodeInterface, leafName, "Ports that have LLDP neighbours",
		leaf(leafName, str),
		list(nodeNeighbor, leafName, "Neighbours, named by their system name; without one by their chassis id",
			leaf(leafName, str),
			list(nodeCapability, "type", "System capabilities, named as lldpd names them where it knows them",
				leaf("type", str),
				boolean("enabled")),
			leaf("chassis-descr", str, "The system description"),
			leaf("chassis-id", str),
			leaf("chassis-id-type", str, "mac, ifname, ip, local, or the subtype as the switch prints it"),
			leafList("mgmt-ip", str),
			leaf("port-descr", str),
			leaf("port-id", str),
			leaf("port-id-type", str, "mac, ifname, ip, local, or the subtype as the switch prints it"),
			leaf("port-ttl", str, "The time to live the neighbour advertises, in seconds"),
		)))

func lldp() Area {
	return Area{Name: "lldp", Schema: lldpModule, Every: time.Minute, Read: readLLDP}
}

func readLLDP(ctx context.Context, q Shower, _ conf.Tree) (conf.Tree, []string, error) {
	text, err := ask(ctx, q, showLLDPNeighbors)
	if err != nil {
		return nil, nil, err
	}
	if strings.Contains(text, lldpOff) {
		return nil, nil, errUnconfigured
	}
	var b builder
	tree := conf.Tree{}
	if entries := b.lldpNeighbors(text); len(entries) > 0 {
		tree[nodeInterface] = entries
	}
	return tree, b.skipped, nil
}

var (
	lldpPort     = regexp.MustCompile(`^Local port: (\S+)$`)
	lldpNeighbor = regexp.MustCompile(`^\s+Neighbor: `)
	// lldpItem is a line that starts an item of a neighbour: "+ Chassis ID
	// (MAC address): 0200.0000.0001", "+ System name : "sw"".
	lldpItem = regexp.MustCompile(`^\s+\+ ([^:(]+?)\s*(?:\(([^)]*)\))?\s*: ?(.*)$`)
	// lldpEnabled is the line below the system capabilities.
	lldpEnabled = regexp.MustCompile(`^\s+Enabled capabilities\s*: ?(.*)$`)
)

// lldpWrap ends a line of a value that goes on in the next.
const lldpWrap = `\`

// idTypes are the subtypes of a chassis or port id as the switch prints
// them, by the name lldpd gives them.
var idTypes = map[string]string{
	"MAC address": "mac", "interface name": "ifname", "network address": "ip", "locally assigned": "local",
}

// capabilityNames are the system capabilities as the switch prints them,
// by the name lldpd gives them.
var capabilityNames = map[string]string{
	"bridge": "Bridge", "router": "Router", "WLAN access point": "Wlan", "station only": "Station",
	"repeater": "Repeater", "telephone": "Telephone", "DOCSIS cable device": "Docsis", "other": "Other",
}

// lldpNeighbors reads "show lldp neighbors detail" of an ICX6610 on
// 08.0.30u: per port a "Local port:" line, per neighbour a "Neighbor:" line
// and items that start with "+"; a value too long for its line ends in a
// backslash and goes on in the next.
func (b *builder) lldpNeighbors(text string) []conf.Tree {
	var ports []conf.Tree
	var port, cur conf.Tree
	unknown := 0
	// finish names the neighbour and adds it to its port.
	finish := func() {
		if cur == nil {
			return
		}
		name, _ := cur[leafName].(string)
		if name == "" {
			name, _ = cur["chassis-id"].(string)
		}
		if name == "" {
			unknown++
			name = "unknown-" + strconv.Itoa(unknown)
		}
		held, _ := port[nodeNeighbor].([]conf.Tree)
		for base, i := name, 2; entry(held, leafName, name) != nil; i++ {
			name = base + "-" + strconv.Itoa(i)
		}
		cur[leafName] = name
		port[nodeNeighbor] = append(held, cur)
		cur = nil
	}
	ls := lines(text)
	for i := 0; i < len(ls); i++ {
		l := ls[i]
		if m := lldpPort.FindStringSubmatch(l); m != nil {
			finish()
			if port = entry(ports, leafName, m[1]); port == nil {
				port = conf.Tree{leafName: m[1]}
				ports = append(ports, port)
			}
			continue
		}
		if port == nil {
			if strings.TrimSpace(l) != "" {
				b.skip(showLLDPNeighbors + ": " + l)
			}
			continue
		}
		if lldpNeighbor.MatchString(l) {
			finish()
			cur = conf.Tree{}
			continue
		}
		m := lldpItem.FindStringSubmatch(l)
		if m == nil || cur == nil {
			// The lines below an item belong to it.
			continue
		}
		key, kind, value := m[1], m[2], m[3]
		for strings.HasSuffix(value, lldpWrap) && i+1 < len(ls) {
			i++
			value = strings.TrimSuffix(value, lldpWrap) + strings.TrimSpace(ls[i])
		}
		value = unquote(value)
		switch key {
		case "Chassis ID":
			cur["chassis-id"], cur["chassis-id-type"] = value, idType(kind)
		case "Port ID":
			cur["port-id"], cur["port-id-type"] = value, idType(kind)
		case "Time to live":
			cur["port-ttl"], _, _ = strings.Cut(value, " ")
		case "System name":
			cur[leafName] = value
		case "System description":
			cur["chassis-descr"] = value
		case "Port description":
			cur["port-descr"] = value
		case "Management address":
			ips, _ := cur["mgmt-ip"].([]string)
			cur["mgmt-ip"] = append(ips, value)
		case "System capabilities":
			enabled := ""
			if i+1 < len(ls) {
				if e := lldpEnabled.FindStringSubmatch(ls[i+1]); e != nil {
					enabled = e[1]
					i++
				}
			}
			if caps := capabilities(value, enabled); len(caps) > 0 {
				cur[nodeCapability] = caps
			}
		}
	}
	finish()
	// A port whose neighbours all went is not listed.
	kept := ports[:0]
	for _, p := range ports {
		if _, ok := p[nodeNeighbor]; ok {
			kept = append(kept, p)
		}
	}
	return kept
}

func idType(kind string) string {
	if t, ok := idTypes[kind]; ok {
		return t
	}
	return kind
}

// capabilities are the entries of the capabilities all lists, those of
// enabled marked so.
func capabilities(all, enabled string) []conf.Tree {
	names := func(list string) []string {
		var out []string
		for _, c := range strings.Split(list, ",") {
			if c = strings.TrimSpace(c); c != "" {
				if n, ok := capabilityNames[c]; ok {
					c = n
				}
				out = append(out, c)
			}
		}
		return out
	}
	on := names(enabled)
	var entries []conf.Tree
	for _, c := range names(all) {
		if entry(entries, "type", c) == nil {
			entries = append(entries, conf.Tree{"type": c, "enabled": slices.Contains(on, c)})
		}
	}
	return entries
}
