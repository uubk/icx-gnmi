// Package state reads the operational state of a switch: areas, each a
// module of read-only data with a function that turns what the switch
// prints for show commands into a tree of it, and a poller that keeps one
// area current.
//
// An area is added by writing its schema and its Read in a file of its own
// and naming it in Areas.
package state

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/oper"
	"github.com/uubk/gnxi-kit/v2/schema"
	"github.com/uubk/icx-gnmi/v2/fastiron"
)

// Options are what the areas are told.
type Options struct {
	// DetailEvery is how many polls of the interfaces lie between two that
	// read the counters of every port; 0 reads none.
	DetailEvery int
	// MaxMACs is the most entries of the MAC table that are served.
	MaxMACs int
	// MaxRoutes is the most routes of one address family of one routing
	// instance whose table is read; above it only the count is served, and
	// 0 reads no table.
	MaxRoutes int
	// Now gives the time; nil reads the time of day.
	Now func() time.Time
}

// Defaults of Options.
const (
	DefaultDetailEvery = 4
	DefaultMaxMACs     = 4096
	DefaultMaxRoutes   = 4096
)

func (o Options) now() time.Time {
	if o.Now != nil {
		return o.Now()
	}
	return time.Now()
}

// Areas returns the areas, in the order their models are served.
func Areas(o Options) []oper.Area {
	return []oper.Area{interfaces(o), lldp(), macTable(o), poe(), hardware(), bgp(o), ospf(),
		vlans(), stp(o), neighbors(), routes(o), system(), multicast(), loopDetection()}
}

// unknownPrefix starts the line an ICX6430 and an ICX6610 on 08.0.30u
// answer a command they do not know with.
const unknownPrefix = "Invalid input"

// Replies tells the answers of FastIron to a show command apart.
var Replies = oper.Replies{
	Error:   fastiron.ErrorLine,
	Unknown: func(line string) bool { return strings.HasPrefix(line, unknownPrefix) },
}

// ask runs a show command and returns what it prints. An answer whose first
// line is an error is a *oper.Refusal.
func ask(ctx context.Context, q oper.Shower, command string) (string, error) {
	return Replies.Ask(ctx, q, command)
}

// builder collects what was left out of an area's tree.
type builder struct {
	oper.Builder
}

// answer asks a command that tells a part of an area. ok is false where the
// switch refuses it: a command it does not know leaves its part out, as
// "show stack" on a switch that cannot stack, and any other refusal is
// noted as left out.
func (b *builder) answer(ctx context.Context, q oper.Shower, command string) (text string, ok bool, err error) {
	return Replies.Answer(ctx, &b.Builder, q, command)
}

// parts asks every command and has its answer read. An area none of whose
// commands the switch knows is not on this switch.
func (b *builder) parts(ctx context.Context, q oper.Shower, all ...oper.Part) error {
	return Replies.Parts(ctx, &b.Builder, q, all...)
}

// revision is the revision of the state modules.
const revision = "2026-12-01"

// prefix starts the names of the state modules.
const prefix = "icx"

// module returns the module icx-<area>-oper and its top container
// <area>-oper, which holds children.
func module(area, description string, children ...any) (*schema.Schema, *schema.Node) {
	return oper.Module(prefix, fastiron.Organization, revision, area, description, children...)
}

// portRE is the name of a stack port: unit, slot and port.
var portRE = regexp.MustCompile(`^([0-9]+)/([0-9]+)/([0-9]+)$`)

// comparePorts orders the names of ports by unit, slot and port, and what
// is no port as text after them.
func comparePorts(x, y string) int {
	a, okA := portNumbers(x)
	b, okB := portNumbers(y)
	switch {
	case okA && okB:
		return slices.Compare(a, b)
	case okA:
		return -1
	case okB:
		return 1
	}
	return strings.Compare(x, y)
}

func portNumbers(s string) ([]int, bool) {
	m := portRE.FindStringSubmatch(s)
	if m == nil {
		return nil, false
	}
	out := make([]int, 3)
	for i := range out {
		for _, d := range m[i+1] {
			out[i] = out[i]*10 + int(d-'0')
		}
	}
	return out, true
}
