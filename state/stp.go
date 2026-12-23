package state

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
)

const (
	showSpan  = "show span"
	show8021w = "show 802-1w"

	nodePort       = "port"
	leafChangeTime = "topology-change-epoch"
	// protocol8021w is how the instances of "show 802-1w" are named; those
	// of "show span" are named as that prints them.
	protocol8021w = "802.1W"
	// rootPortSelf stands for the root port of the root bridge.
	rootPortSelf = "Root"
)

var stpModule, stpRoot = module("stp",
	"The spanning trees of a FastIron switch, as it reports them: an instance per VLAN that owns one, with its ports.",
	list(nodeVLAN, leafID, "Spanning tree instances by the VLAN that owns them",
		join([]any{
			leaf(leafID, vlanT),
			leaf("protocol", str, "802.1D, 802.1W/D3 or 802.1W"),
			leaf("bridge-id", str, "Priority and address of this bridge, in hex"),
			leaf("root-id", str, "Priority and address of the root bridge, in hex"),
			boolean("root", "This bridge is the root"),
			leaf("root-port", str, "The port towards the root; absent on the root"),
			leaf("designated-bridge", str, "The bridge towards the root, in hex; of 802.1W only"),
			leaf("topology-changes", counter, "Of 802.1D and 802.1W/D3 only"),
			leaf(leafChangeTime, uint32T, "When the topology changed last, in seconds since 1970; of 802.1D and 802.1W/D3 only"),
		},
			leaves(uint32T, "root-cost", "max-age", "hello-time", "forward-delay"),
			[]any{list(nodePort, leafName, "The ports of the instance",
				leaf(leafName, str),
				leaf("priority", uint32T),
				leaf("path-cost", uint32T),
				leaf("state", str, "forwarding, blocking, disabled and the like, as printed in lower case"),
				leaf("role", str, "root, designated, alternate, backup or disabled, as printed in lower case; of 802.1W only"),
				leaf("forward-transitions", counter, "Of 802.1D and 802.1W/D3 only"),
				leaf("designated-cost", uint32T),
				leaf("designated-root", str, "Of 802.1D and 802.1W/D3 only"),
				leaf("designated-bridge", str),
				boolean("point-to-point", "Of 802.1W only"),
				boolean("edge", "Of 802.1W only"),
			)})...))

func stp(o Options) Area {
	return Area{Name: "stp", Schema: stpModule, Every: time.Minute, Read: func(ctx context.Context, q Shower, prev conf.Tree) (conf.Tree, []string, error) {
		r := &stpReader{now: o.now()}
		r.old, _ = prev[nodeVLAN].([]conf.Tree)
		if err := r.parts(ctx, q, part{showSpan, r.span}, part{show8021w, r.rapid}); err != nil {
			return nil, nil, err
		}
		tree := conf.Tree{}
		if len(r.vlans) > 0 {
			byNumber(r.vlans, leafID)
			tree[nodeVLAN] = r.vlans
		}
		return tree, r.skipped, nil
	}}

}

// stpReader builds the instances from the two commands: a VLAN is in the
// one of its protocol.
type stpReader struct {
	builder
	now        time.Time
	old, vlans []conf.Tree
}

// instance returns the instance of the VLAN, new when there is none yet,
// and nil for what is no VLAN.
func (r *stpReader) instance(id string) conf.Tree {
	e := conf.Tree{}
	r.put(e, stpRoot.Child(nodeVLAN), leafID, id)
	id, ok := e[leafID].(string)
	if !ok {
		return nil
	}
	if had := entry(r.vlans, leafID, id); had != nil {
		return had
	}
	r.vlans = append(r.vlans, e)
	return e
}

var (
	spanOwner    = regexp.MustCompile(`^STP instance owned by VLAN ([0-9]+)`)
	spanProtocol = regexp.MustCompile(`^Global \S+ \(IEEE ([^)]+)\) Parameters:`)
	bridgeID     = regexp.MustCompile(`^[0-9a-f]{16}$`)
	rapidOwner   = regexp.MustCompile(`^--- VLAN ([0-9]+) `)
)

// stpIgnored start the lines of "show span" and "show 802-1w" that are
// heads of tables, or tell of a VLAN that runs the other protocol or none.
var stpIgnored = []string{
	"Spanning-tree is not configured", "IEEE 802-1w is not configured", "Port STP Parameters:", "Port IEEE 802.1W Parameters:",
	"Bridge IEEE 802.1W Parameters:", "VLAN Root", "ID ", "Hex", "Port ", "Num ", "Bridge ", "Identifier", "hex", "RootBridge", "<---",
}

func addPort(vlan, port conf.Tree) {
	ports, _ := vlan[nodePort].([]conf.Tree)
	vlan[nodePort] = append(ports, port)
}

// span reads "show span" of an ICX6430 and an ICX6610 stack on 08.0.30u,
// the instances of 802.1D and of the draft of 802.1W:
//
//	STP instance owned by VLAN 1242
//
//	Global RSTP (IEEE 802.1W/D3) Parameters:
//
//	VLAN Root             Root Root      Prio Max He- Ho- Fwd Last    Chg Bridge
//	 ID   ID              Cost Port      rity Age llo ld  dly Chang   cnt Address
//	                                     Hex  sec sec sec sec sec
//	1242 800002e05200004a 0    Root      8000 20  2   1   15  585945  24  02e05200004a
//
//	Port STP Parameters:
//
//	Port      Prio Path  State       Fwd    Design  Designated       Designated
//	Num       rity Cost              Trans  Cost    Root             Bridge
//	          Hex
//	1/1/2     80   4     FORWARDING  2      0       800002e05200004a 800002e05200004a
func (r *stpReader) span(text string) {
	s := stpRoot.Child(nodeVLAN)
	var cur conf.Tree
	protocol := ""
	for _, l := range lines(text) {
		f := strings.Fields(l)
		if m := spanOwner.FindStringSubmatch(l); m != nil {
			cur, protocol = r.instance(m[1]), ""
		} else if m := spanProtocol.FindStringSubmatch(l); m != nil {
			protocol = m[1]
			if cur != nil {
				cur["protocol"] = protocol
			}
		} else if len(f) == 12 && bridgeID.MatchString(f[1]) {
			// The row of the instance names its VLAN itself.
			if cur = r.instance(f[0]); cur == nil {
				r.skip(showSpan + ": " + l)
				continue
			}
			if protocol != "" {
				cur["protocol"] = protocol
			}
			cur["root-id"] = f[1]
			cur["bridge-id"] = strings.Repeat("0", max(0, 4-len(f[4]))) + f[4] + f[11]
			cur["root"] = f[3] == rootPortSelf
			if f[3] != rootPortSelf {
				cur["root-port"] = f[3]
			}
			r.put(cur, s, "root-cost", f[2])
			r.put(cur, s, "max-age", f[5])
			r.put(cur, s, "hello-time", f[6])
			r.put(cur, s, "forward-delay", f[8])
			r.put(cur, s, "topology-changes", f[10])
			if ago, err := strconv.Atoi(f[9]); err == nil {
				cur[leafChangeTime] = steadyEpoch(r.now, time.Duration(ago)*time.Second, entry(r.old, leafID, cur[leafID].(string))[leafChangeTime])
			}
		} else if len(f) == 8 && cur != nil && bridgeID.MatchString(f[6]) && bridgeID.MatchString(f[7]) {
			p := conf.Tree{leafName: f[0], "state": strings.ToLower(f[3]), "designated-root": f[6], "designated-bridge": f[7]}
			if prio, err := strconv.ParseUint(f[1], 16, 32); err == nil {
				p["priority"] = strconv.FormatUint(prio, 10)
			}
			r.put(p, s.Child(nodePort), "path-cost", f[2])
			r.put(p, s.Child(nodePort), "forward-transitions", f[4])
			r.put(p, s.Child(nodePort), "designated-cost", f[5])
			addPort(cur, p)
		} else if len(f) > 0 && !hasPrefix(strings.TrimSpace(l), stpIgnored) {
			r.skip(showSpan + ": " + l)
		}
	}
}

// rapidFlags are how "show 802-1w" prints what is true or false.
var rapidFlags = map[string]bool{"T": true, "F": false}

// rapid reads "show 802-1w" of an ICX6430 on 08.0.30u; the ICX6610 stack
// printed no instance.
//
//	--- VLAN 1 [ STP Instance owned by VLAN 1 ] ----------------------------
//
//	Bridge IEEE 802.1W Parameters:
//
//	Bridge           Bridge Bridge Bridge Force    tx
//	Identifier       MaxAge Hello  FwdDly Version  Hold
//	hex              sec    sec    sec             cnt
//	800002e0520000cf 20     2      15     Default  3
//
//	RootBridge       RootPath  DesignatedBri-   Root   Max Fwd Hel
//	Identifier       Cost      dge Identifier   Port   Age Dly lo
//	hex                        hex                     sec sec sec
//	700002e052000033 22000     900002e05200002f 1/3/1  20  15  2
//
//	Port IEEE 802.1W Parameters:
//
//	          <--- Config Params --><-------------- Current state ----------------->
//	Port      Pri PortPath P2P Edge Role       State       Designa-  Designated
//	Num           Cost     Mac Port                        ted cost  bridge
//	1/3/1     128 20000    F   F    ROOT       FORWARDING  2000      900002e05200002f
func (r *stpReader) rapid(text string) {
	s := stpRoot.Child(nodeVLAN)
	var cur conf.Tree
	for _, l := range lines(text) {
		f := strings.Fields(l)
		if m := rapidOwner.FindStringSubmatch(l); m != nil {
			if cur = r.instance(m[1]); cur != nil {
				cur["protocol"] = protocol8021w
			}
		} else if cur == nil {
			if len(f) > 0 && !hasPrefix(strings.TrimSpace(l), stpIgnored) {
				r.skip(show8021w + ": " + l)
			}
		} else if len(f) == 6 && bridgeID.MatchString(f[0]) {
			cur["bridge-id"] = f[0]
		} else if len(f) == 7 && bridgeID.MatchString(f[0]) && bridgeID.MatchString(f[2]) {
			cur["root-id"], cur["designated-bridge"] = f[0], f[2]
			cur["root"] = f[3] == rootPortSelf
			if f[3] != rootPortSelf {
				cur["root-port"] = f[3]
			}
			r.put(cur, s, "root-cost", f[1])
			r.put(cur, s, "max-age", f[4])
			r.put(cur, s, "forward-delay", f[5])
			r.put(cur, s, "hello-time", f[6])
		} else if len(f) == 9 && bridgeID.MatchString(f[8]) {
			p := conf.Tree{leafName: f[0], "role": strings.ToLower(f[5]), "state": strings.ToLower(f[6]), "designated-bridge": f[8]}
			r.put(p, s.Child(nodePort), "priority", f[1])
			r.put(p, s.Child(nodePort), "path-cost", f[2])
			r.put(p, s.Child(nodePort), "designated-cost", f[7])
			if v, ok := rapidFlags[f[3]]; ok {
				p["point-to-point"] = v
			}
			if v, ok := rapidFlags[f[4]]; ok {
				p["edge"] = v
			}
			addPort(cur, p)
		} else if len(f) > 0 && !hasPrefix(strings.TrimSpace(l), stpIgnored) {
			r.skip(show8021w + ": " + l)
		}
	}
}
