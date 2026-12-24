package state

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/oper"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
)

func ospfNeighborNodes() []any {
	return []any{
		oper.List(nodeNeighbor, "interface address", "OSPF neighbours by the interface they are on and their address",
			oper.Leaf(nodeInterface, oper.Str, "The interface as the switch prints it, like v10 or 1/1/8"),
			oper.Leaf(leafAddress, oper.Str, "The address of the neighbour"),
			oper.Leaf("local-address", oper.Str),
			oper.Leaf("router-id", oper.Str),
			oper.Leaf("state", oper.Str, "The state of the adjacency, like FULL"),
			oper.Leaf("role", oper.Str, "DR, BDR or OTHER, where the link elects"),
			oper.Leaf("priority", oper.Uint32),
			oper.Leaf("events", oper.Counter, "Changes of the state of the neighbour"),
			oper.Leaf("options", oper.Uint32),
			oper.Leaf("queue-count", oper.Uint32, "Entries of the lists of the database exchange"),
		),
	}
}

var ospfModule, ospfRoot = module("ospf",
	"OSPFv2 neighbours of a FastIron switch, as it reports them: the default routing instance at the top, every VRF below vrf.",
	append(ospfNeighborNodes(), oper.List(nodeVRF, leafName, "VRFs that run OSPF", append([]any{oper.Leaf(leafName, oper.Str)}, ospfNeighborNodes()...)...))...)

func ospf() oper.Area {
	return oper.Area{Name: "ospf", Schema: ospfModule, Every: time.Minute, Read: readOSPF}
}

// ospfCommand shows the neighbours of the VRF, the default one when empty.
func ospfCommand(vrf string) string {
	if vrf != "" {
		return "show ip ospf vrf " + vrf + " neighbor"
	}
	return "show ip ospf neighbor"
}

// readOSPF reads the neighbours of every instance. An ICX6610 on 08.0.30u
// answers "Error: OSPF not running in routing instance ..." where an
// instance runs none; a switch image does not know the command.
func readOSPF(ctx context.Context, q oper.Shower, _ conf.Tree) (conf.Tree, []string, error) {
	var b builder
	tree := conf.Tree{}
	running := false
	text, err := ask(ctx, q, ospfCommand(""))
	var refused *oper.Refusal
	switch {
	case errors.Is(err, oper.ErrUnsupported):
		return nil, nil, err
	case errors.As(err, &refused):
	case err != nil:
		return nil, nil, err
	default:
		running = true
		if entries := b.ospfNeighbors(text); len(entries) > 0 {
			tree[nodeNeighbor] = entries
		}
	}
	all, err := vrfs(ctx, q)
	if err != nil {
		return nil, nil, err
	}
	var entries []conf.Tree
	for _, v := range all {
		if !v.v4 {
			continue
		}
		text, err := ask(ctx, q, ospfCommand(v.name))
		if errors.As(err, &refused) {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		running = true
		if neighbors := b.ospfNeighbors(text); len(neighbors) > 0 {
			entries = append(entries, conf.Tree{leafName: v.name, nodeNeighbor: neighbors})
		}
	}
	if !running {
		return nil, nil, oper.ErrUnconfigured
	}
	if len(entries) > 0 {
		tree[nodeVRF] = entries
	}
	return tree, b.Skipped, nil
}

// ospfHeader starts the head of the table of neighbours.
const ospfHeader = "Port "

// ospfNeighbors reads "show ip ospf neighbor" as the layer 3 guide of
// 08.0.30 prints it (p. 272); no switch showed it:
//
//	Port  Address       Pri  State     Neigh Address  Neigh ID    Ev Op Cnt
//	v10   10.1.10.1     1    FULL/DR   10.1.10.2      10.65.12.1   5  2  0
func (b *builder) ospfNeighbors(text string) []conf.Tree {
	s := ospfRoot.Child(nodeNeighbor)
	var entries []conf.Tree
	table := false
	for _, l := range oper.Lines(text) {
		f := strings.Fields(l)
		switch {
		case strings.HasPrefix(l, ospfHeader):
			table = true
			continue
		case !table || len(f) == 0:
			continue
		}
		if len(f) < 9 || !isAddress(f[1]) || !isAddress(f[4]) {
			b.Skip("ospf neighbor: " + l)
			continue
		}
		e := conf.Tree{nodeInterface: f[0], "local-address": f[1], leafAddress: f[4], "router-id": f[5]}
		state, role, _ := strings.Cut(f[3], "/")
		e["state"] = state
		if role != "" {
			e["role"] = role
		}
		b.Put(e, s, "priority", f[2])
		b.Put(e, s, "events", f[6])
		b.Put(e, s, "options", f[7])
		b.Put(e, s, "queue-count", f[8])
		entries = append(entries, e)
	}
	return entries
}

func isAddress(s string) bool {
	_, err := netip.ParseAddr(s)
	return err == nil
}
