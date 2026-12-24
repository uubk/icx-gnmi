package state

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/oper"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
)

const (
	showInterfacesBrief = "show interfaces brief"
	showInterfaces      = "show interfaces"
	showLAGBrief        = "show lag brief"
)

// Names of nodes the code refers to.
const (
	nodeInterface = "interface"
	nodeLAG       = "lag"
	nodeCounters  = "counters"
	nodeRates     = "rates"
	leafName      = "name"
	leafIfIndex   = "if-index"
)

// Kinds of interface.
const (
	typeEthernet   = "ethernet"
	typeManagement = "management"
	typeVE         = "ve"
	typeOther      = "other"
)

const (
	stateUp   = "up"
	stateDown = "down"
	// disabledPrefix starts the state of a disabled port: "Disable" in the
	// table, "disabled" in "show interfaces".
	disabledPrefix = "disa"
	// stackingPort starts the line of "show interfaces" that tells of a
	// stacking port where another port has its VLANs.
	stackingPort = "Stacking Port"
)

// detailLeaves are the leaves of an interface that only "show interfaces"
// tells; a poll without it keeps them as the poll before read them.
var detailLeaves = []string{"mtu", "media-type", "vlan-mode", nodeCounters, nodeRates}

var interfacesModule, interfacesRoot = module("interfaces",
	"Status and counters of the interfaces of a FastIron switch, and its LAGs, as it reports them.",
	oper.List(nodeInterface, leafName, "Ports as the switch names them (1/1/1), the management port (mgmt1) and virtual interfaces (ve10)",
		oper.Leaf(leafName, oper.Str),
		oper.Leaf("type", conf.Enum(typeEthernet, typeManagement, typeVE, typeOther)),
		oper.Leaf(leafIfIndex, oper.Uint32, "The index SNMP and sFlow name a port by, from its unit, module and port; other interfaces have none"),
		oper.Leaf("admin-state", oper.Str, "down for a disabled port, else up"),
		oper.Leaf("oper-state", oper.Str, "up or down; another state of the link as the switch prints it, in lower case"),
		oper.Leaf("description", oper.Str, "The port name"),
		oper.Leaf("mac", oper.MAC),
		oper.Leaf("mtu", oper.Uint32),
		oper.Leaf("speed", oper.Str, "The speed of the link as printed, like 1G or 100M"),
		oper.Leaf("duplex", oper.Str, "full or half"),
		oper.Leaf("stp-state", oper.Str, "The spanning tree state as printed, in lower case"),
		oper.Leaf("lag-id", oper.Uint32, "The trunk the port is in"),
		oper.Boolean("tagged", "The port is tagged in a VLAN"),
		oper.Leaf("pvid", oper.VLAN, "The VLAN of untagged traffic"),
		oper.Leaf("priority", oper.Uint32),
		oper.Leaf("vlan-mode", oper.Str, "untagged, tagged, dual or stacking"),
		oper.Leaf("media-type", oper.Str),
		oper.Container(nodeCounters, oper.Leaves(oper.Counter,
			"rx-bytes", "rx-packets", "rx-broadcast-packets", "rx-multicast-packets", "rx-unicast-packets",
			"rx-errors", "rx-crc-errors", "rx-frame-errors", "rx-ignored", "rx-runts", "rx-giants", "rx-no-buffer",
			"tx-bytes", "tx-packets", "tx-broadcast-packets", "tx-multicast-packets", "tx-unicast-packets",
			"tx-errors", "tx-collisions", "tx-underruns")...),
		oper.Container(nodeRates, oper.Join(
			[]any{"Averages over the interval the switch prints them for, 300 seconds unless configured"},
			oper.Leaves(oper.Gauge64, "rx-bits-per-second", "rx-packets-per-second", "tx-bits-per-second", "tx-packets-per-second"))...),
	),
	oper.List(nodeLAG, leafName, "Link aggregation groups",
		oper.Leaf(leafName, oper.Str),
		oper.Leaf("type", oper.Str, "dynamic, static or keep-alive"),
		oper.Boolean("deployed"),
		oper.Leaf("lag-id", oper.Uint32, "The trunk of a deployed LAG"),
		oper.Leaf("primary-port", oper.Str),
		oper.LeafList("port", oper.Str),
	),
)

func interfaces(o Options) oper.Area {
	polls := 0
	return oper.Area{Name: "interfaces", Schema: interfacesModule, Every: 15 * time.Second, Read: func(ctx context.Context, q oper.Shower, prev conf.Tree) (conf.Tree, []string, error) {
		detail := o.DetailEvery > 0 && (prev == nil || polls%o.DetailEvery == 0)
		tree, skipped, err := readInterfaces(ctx, q, prev, detail)
		if err == nil {
			polls++
		}
		return tree, skipped, err
	}}

}

// readInterfaces reads the table of interfaces and the LAGs, and with
// detail the counters of every port; without, the leaves only the detail
// tells stay as prev holds them.
func readInterfaces(ctx context.Context, q oper.Shower, prev conf.Tree, detail bool) (conf.Tree, []string, error) {
	text, err := ask(ctx, q, showInterfacesBrief)
	if err != nil {
		return nil, nil, err
	}
	var b builder
	entries := b.interfacesBrief(text)
	if detail {
		if text, err = ask(ctx, q, showInterfaces); err != nil {
			return nil, nil, err
		}
		entries = b.interfacesDetail(entries, text)
	} else {
		old, _ := prev[nodeInterface].([]conf.Tree)
		for _, e := range entries {
			was := oper.Entry(old, leafName, e[leafName].(string))
			for _, name := range detailLeaves {
				if v, ok := was[name]; ok {
					e[name] = v
				}
			}
		}
	}
	tree := conf.Tree{}
	if len(entries) > 0 {
		tree[nodeInterface] = entries
	}
	text, err = ask(ctx, q, showLAGBrief)
	switch {
	case errors.Is(err, oper.ErrUnsupported):
		b.Skip(showLAGBrief + ": " + oper.ErrUnsupported.Error())
	case err != nil:
		return nil, nil, err
	default:
		if lags := b.lags(text); len(lags) > 0 {
			tree[nodeLAG] = lags
		}
	}
	return tree, b.Skipped, nil
}

// briefHeader starts the head of the table "show interfaces brief" prints,
// before the ports and again before the virtual interfaces.
const briefHeader = "Port "

// interfacesBrief reads the table of an ICX6430 and an ICX6610 on 08.0.30u:
//
//	Port       Link    State   Dupl Speed Trunk Tag Pvid Pri MAC             Name
//	1/1/1      Up      Forward Full 100M  None  Yes 7    0   0200.0000.0001  "AP"
//	ve10       Up      N/A     N/A  N/A   None  N/A N/A  N/A 0200.0000.0001
func (b *builder) interfacesBrief(text string) []conf.Tree {
	s := interfacesRoot.Child(nodeInterface)
	var entries []conf.Tree
	for _, l := range oper.Lines(text) {
		f := strings.Fields(l)
		if len(f) == 0 || strings.HasPrefix(l, briefHeader) {
			continue
		}
		if len(f) < 10 {
			b.Skip(showInterfacesBrief + ": " + l)
			continue
		}
		name := f[0]
		if oper.Entry(entries, leafName, name) != nil {
			b.Skip("interface " + name + " (again)")
			continue
		}
		e := b.interfaceEntry(name)
		link := strings.ToLower(f[1])
		admin, operState := stateUp, link
		if strings.HasPrefix(link, disabledPrefix) {
			admin, operState = stateDown, stateDown
		}
		e["admin-state"], e["oper-state"] = admin, operState
		for _, col := range []struct {
			leaf, value string
		}{
			{"stp-state", strings.ToLower(f[2])}, {"duplex", strings.ToLower(f[3])}, {"speed", f[4]},
			{"lag-id", f[5]}, {"pvid", f[7]}, {"priority", f[8]}, {"mac", f[9]},
		} {
			if !oper.None(col.value) {
				b.Put(e, s, col.leaf, col.value)
			}
		}
		switch strings.ToLower(f[6]) {
		case "yes":
			e["tagged"] = true
		case "no":
			e["tagged"] = false
		}
		// The name stands after the MAC address, in quotes when it holds
		// blanks or was typed in them.
		if i := strings.Index(l, f[9]); i >= 0 {
			if name := oper.Unquote(strings.TrimSpace(l[i+len(f[9]):])); name != "" {
				e["description"] = name
			}
		}
		entries = append(entries, e)
	}
	return entries
}

func (b *builder) interfaceEntry(name string) conf.Tree {
	e := conf.Tree{leafName: name, "type": interfaceType(name)}
	if index, ok := ifIndex(name); ok {
		b.Put(e, interfacesRoot.Child(nodeInterface), leafIfIndex, strconv.Itoa(index))
	}
	return e
}

// FastIron 08.0.30 numbers 64 interface indexes for each module, which no
// command changes, and a unit has four modules: 1/2/1 is 65 and 2/1/1 is 257.
const (
	ifIndexesPerModule = 64
	modulesPerUnit     = 4
)

// ifIndex is the interface index of a port. No show command prints it.
func ifIndex(port string) (int, bool) {
	m := portRE.FindStringSubmatch(port)
	if m == nil {
		return 0, false
	}
	var n [3]int
	for i, text := range m[1:] {
		v, err := strconv.ParseUint(text, 10, 16)
		if err != nil || v == 0 {
			return 0, false
		}
		n[i] = int(v)
	}
	unit, module, number := n[0], n[1], n[2]
	if module > modulesPerUnit || number > ifIndexesPerModule {
		return 0, false
	}
	return ((unit-1)*modulesPerUnit+module-1)*ifIndexesPerModule + number, true
}

// interfaceType tells the kind of an interface from its name in the table.
func interfaceType(name string) string {
	switch {
	case portRE.MatchString(name):
		return typeEthernet
	case strings.HasPrefix(name, "mgmt"):
		return typeManagement
	case strings.HasPrefix(name, "ve"):
		return typeVE
	}
	return typeOther
}

var (
	// detailHead is the first line of an interface in "show interfaces":
	// "GigabitEthernet1/1/1 is up, line protocol is up", "10GigabitEthernet
	// 2/2/3 is up, ...", "GigEthernetmgmt1 is down, ...", "ve1 is down, ...".
	detailHead = regexp.MustCompile(`^(\S+(?: \S+)?) is (\S+), line protocol is (\S+)$`)
	// queueRow is a row of the table of egress queues.
	queueRow = regexp.MustCompile(`^[0-9]+\s+[0-9]+\s+[0-9]+$`)

	detailMTU   = regexp.MustCompile(`^MTU ([0-9]+) bytes`)
	detailMedia = regexp.MustCompile(`^Interface type is (.+)$`)
	detailVLAN  = regexp.MustCompile(`port is (untagged|tagged|dual mode)`)
	detailRate  = regexp.MustCompile(`^[0-9]+ second (input|output) rate: ([0-9]+) bits/sec, ([0-9]+) packets/sec`)
)

// detailCounters are the lines of counters of an interface, with the
// leaves their numbers are, in order.
var detailCounters = []struct {
	re     *regexp.Regexp
	leaves []string
}{
	{regexp.MustCompile(`^([0-9]+) packets input, ([0-9]+) bytes, ([0-9]+) no buffer$`), []string{"rx-packets", "rx-bytes", "rx-no-buffer"}},
	{regexp.MustCompile(`^Received ([0-9]+) broadcasts, ([0-9]+) multicasts, ([0-9]+) unicasts$`), []string{"rx-broadcast-packets", "rx-multicast-packets", "rx-unicast-packets"}},
	{regexp.MustCompile(`^([0-9]+) input errors, ([0-9]+) CRC, ([0-9]+) frame, ([0-9]+) ignored$`), []string{"rx-errors", "rx-crc-errors", "rx-frame-errors", "rx-ignored"}},
	{regexp.MustCompile(`^([0-9]+) runts, ([0-9]+) giants$`), []string{"rx-runts", "rx-giants"}},
	{regexp.MustCompile(`^([0-9]+) packets output, ([0-9]+) bytes, ([0-9]+) underruns$`), []string{"tx-packets", "tx-bytes", "tx-underruns"}},
	{regexp.MustCompile(`^Transmitted ([0-9]+) broadcasts, ([0-9]+) multicasts, ([0-9]+) unicasts$`), []string{"tx-broadcast-packets", "tx-multicast-packets", "tx-unicast-packets"}},
	{regexp.MustCompile(`^([0-9]+) output errors, ([0-9]+) collisions$`), []string{"tx-errors", "tx-collisions"}},
}

// detailIgnored start the lines of an interface the model has no leaf for,
// or whose value the table of interfaces tells.
var detailIgnored = []string{
	"Port up for", "Port down for", "Hardware is", "Configured speed", "Configured mdi", "Member of", "Not a Member",
	"BPDU guard", "Link Error Dampening", "STP configured", "Openflow", "Flow Control", "Loop Detection",
	"Mirror ", "Mac-notification", "Not member of", "Port name is", "No port name", "Inter-Packet Gap",
	"Relay Agent Information", "Internet address is", "Egress queues:", "Queue counters",
}

// interfacesDetail adds to entries what "show interfaces" tells of each
// interface, and the interfaces only it lists.
func (b *builder) interfacesDetail(entries []conf.Tree, text string) []conf.Tree {
	s := interfacesRoot.Child(nodeInterface)
	var cur conf.Tree
	sub := func(name string) conf.Tree {
		t, _ := cur[name].(conf.Tree)
		if t == nil {
			t = conf.Tree{}
			cur[name] = t
		}
		return t
	}
	for _, l := range oper.Lines(text) {
		if l == "" {
			continue
		}
		// The ICX6610 indents the head of some 10G ports.
		l = strings.TrimSpace(l)
		if m := detailHead.FindStringSubmatch(l); m != nil {
			name := detailName(m[1])
			if cur = oper.Entry(entries, leafName, name); cur == nil {
				cur = b.interfaceEntry(name)
				cur["admin-state"], cur["oper-state"] = stateUp, m[3]
				if strings.HasPrefix(m[2], disabledPrefix) {
					cur["admin-state"] = stateDown
				}
				entries = append(entries, cur)
			}
			continue
		}
		if cur == nil {
			b.Skip(showInterfaces + ": " + l)
			continue
		}
		if m := detailVLAN.FindStringSubmatch(l); m != nil {
			cur["vlan-mode"], _, _ = strings.Cut(m[1], " ")
			continue
		}
		if strings.HasPrefix(l, stackingPort) {
			cur["vlan-mode"] = "stacking"
			continue
		}
		if queueRow.MatchString(l) || slices.ContainsFunc(detailIgnored, func(p string) bool { return strings.HasPrefix(l, p) }) {
			continue
		}
		if m := detailMTU.FindStringSubmatch(l); m != nil {
			b.Put(cur, s, "mtu", m[1])
			continue
		}
		if m := detailMedia.FindStringSubmatch(l); m != nil {
			if m[1] != "unknown" {
				cur["media-type"] = m[1]
			}
			continue
		}
		if m := detailRate.FindStringSubmatch(l); m != nil {
			dir := map[string]string{"input": "rx", "output": "tx"}[m[1]]
			rates := sub(nodeRates)
			b.Put(rates, s.Child(nodeRates), dir+"-bits-per-second", m[2])
			b.Put(rates, s.Child(nodeRates), dir+"-packets-per-second", m[3])
			continue
		}
		known := false
		for _, c := range detailCounters {
			m := c.re.FindStringSubmatch(l)
			if m == nil {
				continue
			}
			counters := sub(nodeCounters)
			for i, name := range c.leaves {
				b.Put(counters, s.Child(nodeCounters), name, m[i+1])
			}
			known = true
			break
		}
		if !known {
			b.Skip(showInterfaces + ": " + l)
		}
	}
	return entries
}

// ethernetWord ends the kind of a port before its name in "show
// interfaces".
const ethernetWord = "Ethernet"

// detailName is the name of an interface as the table of interfaces has
// it, from the first words of its head in "show interfaces".
func detailName(head string) string {
	name := strings.ReplaceAll(head, " ", "")
	if i := strings.LastIndex(name, ethernetWord); i >= 0 {
		name = name[i+len(ethernetWord):]
	}
	return name
}

const (
	// lagHeader starts the head of the table of "show lag brief".
	lagHeader = "LAG "
	// lagRange joins the first and last port of a range in a port list.
	lagRange = "to"
)

// lags reads "show lag brief" of an ICX6610 on 08.0.30u; without a LAG the
// switch prints "No LAG available.".
//
//	LAG           Type   Deploy Trunk Primary  Port List
//	core          dynamic  Y    3     1/3/4    e 1/3/4 e 1/3/8 e 2/3/4 to 2/3/5
func (b *builder) lags(text string) []conf.Tree {
	s := interfacesRoot.Child(nodeLAG)
	var entries []conf.Tree
	table := false
	for _, l := range oper.Lines(text) {
		f := strings.Fields(l)
		switch {
		case strings.HasPrefix(l, lagHeader):
			table = true
			continue
		case !table || len(f) == 0:
			continue
		case len(f) < 5:
			b.Skip(showLAGBrief + ": " + l)
			continue
		}
		e := conf.Tree{leafName: f[0], "type": f[1], "deployed": f[2] == "Y"}
		if !oper.None(f[3]) {
			b.Put(e, s, "lag-id", f[3])
		}
		if !oper.None(f[4]) {
			e["primary-port"] = f[4]
		}
		if ports := expandPorts(f[5:]); len(ports) > 0 {
			e["port"] = ports
		}
		entries = append(entries, e)
	}
	return entries
}

// expandPorts lists the ports of a port list as the switch prints it: "e
// 1/3/4 e 2/3/4 to 2/3/5".
func expandPorts(words []string) []string {
	var out []string
	for i := 0; i < len(words); i++ {
		w := words[i]
		if w == lagRange && i+1 < len(words) && len(out) > 0 {
			from, ok1 := portNumbers(out[len(out)-1])
			to, ok2 := portNumbers(words[i+1])
			if ok1 && ok2 && from[0] == to[0] && from[1] == to[1] {
				for p := from[2] + 1; p <= to[2]; p++ {
					out = append(out, strconv.Itoa(from[0])+"/"+strconv.Itoa(from[1])+"/"+strconv.Itoa(p))
				}
			}
			i++
			continue
		}
		if portRE.MatchString(w) {
			out = append(out, w)
		}
	}
	return out
}
