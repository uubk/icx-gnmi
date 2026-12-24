package state

import (
	"context"
	"errors"
	"regexp"
	"strconv"

	"github.com/uubk/gnxi-kit/v2/cli/oper"
)

const showVRF = "show vrf"

// defaultVRF is how the default routing instance is named in the trees.
const defaultVRF = "default"

// vrf is a VRF of the switch.
type vrf struct {
	name string
	// v4 and v6 tell that the address family is active.
	v4, v6 bool
	// routes4 and routes6 count the routes of the families.
	routes4, routes6 int
}

// vrfRow is a VRF in "show vrf" of an ICX6610 on 08.0.30u:
//
//	Name                 Default RD          vrf|v4|v6 V4Routes V6Routes Interfaces
//	blue                 64496:1             A  | A| A       26       13 ve10
//	red                  (not set)           I  | I| I        0        0
var vrfRow = regexp.MustCompile(`^(\S+)\s+(?:\(not set\)|\S+)\s+([ADI])\s*\|\s*([ADI])\s*\|\s*([ADI])\s+([0-9]+)\s+([0-9]+)\s`)

// vrfActive marks a VRF, or an address family of it, that is in use.
const vrfActive = "A"

// vrfs lists the VRFs that are active. A switch that knows no VRFs has
// none.
func vrfs(ctx context.Context, q oper.Shower) ([]vrf, error) {
	text, err := ask(ctx, q, showVRF)
	var refused *oper.Refusal
	switch {
	case errors.As(err, &refused):
		return nil, nil
	case err != nil:
		return nil, err
	}
	var out []vrf
	for _, l := range oper.Lines(text) {
		if m := vrfRow.FindStringSubmatch(l + " "); m != nil && m[2] == vrfActive {
			v := vrf{name: m[1], v4: m[3] == vrfActive, v6: m[4] == vrfActive}
			v.routes4, _ = strconv.Atoi(m[5])
			v.routes6, _ = strconv.Atoi(m[6])
			out = append(out, v)
		}
	}
	return out, nil
}
