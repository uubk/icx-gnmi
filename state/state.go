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
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/uubk/gnxi-kit/v2/schema"
	"github.com/uubk/icx-gnmi/v2/conf"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/session"
)

// Shower runs a show command on the switch and returns what it prints.
type Shower interface {
	Show(ctx context.Context, command string) (string, error)
}

// Area is one kind of operational state.
type Area struct {
	// Name for logs and flags, like "interfaces".
	Name string
	*schema.Schema
	// Every is the time between two polls unless another one is asked for.
	Every time.Duration
	// Read asks the switch and returns the area's tree. prev is the tree of
	// the poll before, nil when there is none. skipped names what the
	// switch printed that did not fit the model and was left out.
	Read func(ctx context.Context, q Shower, prev conf.Tree) (tree conf.Tree, skipped []string, err error)
}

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
func Areas(o Options) []Area {
	return []Area{interfaces(o), lldp(), macTable(o), poe(), hardware(), bgp(o), ospf(),
		vlans(), stp(o), neighbors(), routes(o), system(), multicast(), loopDetection()}
}

// errUnconfigured is what a Read returns when the switch does not run what
// the area is about.
var errUnconfigured = errors.New("not configured")

// errUnsupported is what a Read returns when the switch has no command for
// the area: its image or model lacks it.
var errUnsupported = errors.New("not on this switch")

// refusal is the answer of a switch that does not run a command.
type refusal struct {
	command, text string
	// unknown tells that the switch does not know the command.
	unknown bool
}

func (r *refusal) Error() string { return fmt.Sprintf("%q: %s", r.command, r.text) }

// Is makes a refusal of a command the switch does not know an
// errUnsupported.
func (r *refusal) Is(target error) bool { return target == errUnsupported && r.unknown }

// unknownPrefix starts the line an ICX6430 and an ICX6610 on 08.0.30u
// answer a command they do not know with.
const unknownPrefix = "Invalid input"

// ask runs a show command and returns what it prints. An answer whose first
// line is an error is a *refusal.
func ask(ctx context.Context, q Shower, command string) (string, error) {
	text, err := q.Show(ctx, command)
	if err != nil {
		return "", err
	}
	for _, l := range strings.Split(text, "\n") {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		if session.ErrorLine(l) {
			return "", &refusal{command: command, text: l, unknown: strings.HasPrefix(l, unknownPrefix)}
		}
		break
	}
	return text, nil
}

// part is a command that tells a part of an area, and what reads its
// answer.
type part struct {
	command string
	read    func(text string)
}

// answer asks a command that tells a part of an area. ok is false where the
// switch refuses it: a command it does not know leaves its part out, as
// "show stack" on a switch that cannot stack, and any other refusal is
// noted as left out.
func (b *builder) answer(ctx context.Context, q Shower, command string) (text string, ok bool, err error) {
	text, err = ask(ctx, q, command)
	var refused *refusal
	switch {
	case errors.Is(err, errUnsupported):
		return "", false, nil
	case errors.As(err, &refused):
		b.skip(refused.Error())
		return "", false, nil
	case err != nil:
		return "", false, err
	}
	return text, true, nil
}

// parts asks every command and has its answer read. An area none of whose
// commands the switch knows is not on this switch.
func (b *builder) parts(ctx context.Context, q Shower, all ...part) error {
	known := false
	for _, p := range all {
		text, err := ask(ctx, q, p.command)
		var refused *refusal
		switch {
		case errors.Is(err, errUnsupported):
			continue
		case errors.As(err, &refused):
			b.skip(refused.Error())
		case err != nil:
			return err
		default:
			p.read(text)
		}
		known = true
	}
	if !known {
		return errUnsupported
	}
	return nil
}

// epochTolerance is how far a time worked out from how long ago the switch
// says it was may move between two polls and stay the one served: the
// switch prints whole seconds.
const epochTolerance = 5

// steadyEpoch is the time ago before now in seconds since 1970, or was,
// the one served before, where the two are within epochTolerance.
func steadyEpoch(now time.Time, ago time.Duration, was any) string {
	epoch := now.Add(-ago).Unix()
	if text, ok := was.(string); ok {
		if e, err := strconv.ParseInt(text, 10, 64); err == nil && max(e-epoch, epoch-e) <= epochTolerance {
			epoch = e
		}
	}
	return strconv.FormatInt(epoch, 10)
}

// revision is the revision of the state modules.
const revision = "2026-12-01"

// module returns the module icx-<area>-oper and its top container
// <area>-oper, which holds children.
func module(area, description string, children ...any) (*schema.Schema, *schema.Node) {
	top := area + "-oper"
	m := &schema.Schema{
		Module:       "icx-" + top,
		Namespace:    "urn:uubk:icx-" + top,
		Prefix:       top,
		Organization: fastiron.Organization,
		Description:  description,
		Revision:     revision,
		State:        true, Plain: true, Root: container(top, children...),
	}
	var usesMAC func(*schema.Node) bool
	usesMAC = func(n *schema.Node) bool {
		return n.YANGType == macT.Name+";" || slices.ContainsFunc(n.Children, usesMAC)
	}
	if usesMAC(m.Root) {
		m.Typedefs = map[string]string{macT.Name: macT.YANG}
	}
	return m.Bind(), m.Root
}

func list(name, keys, doc string, children ...any) *schema.Node {
	n := container(name, children...)
	n.Kind = schema.List
	n.NonPresence = false
	n.Keys = strings.Fields(keys)
	n.Help = doc
	return n
}

func container(name string, children ...any) *schema.Node {
	n := &schema.Node{Name: name, Kind: schema.Container, NonPresence: true}
	for _, c := range children {
		switch c := c.(type) {
		case string:
			n.Help = c
		case *schema.Node:
			n.Children = append(n.Children, c)
		default:
			panic("invalid state schema child")
		}
	}
	return n
}

func leaf(name string, t *conf.Type, doc ...string) *schema.Node {
	n := &schema.Node{Name: name, Kind: schema.Leaf, Help: strings.Join(doc, " "), Normalize: t.Canonical, YANGType: t.YANG}
	if t.Name != "" {
		n.YANGType = t.Name + ";"
	}
	switch {
	case t == counter:
		n.Type.Base = schema.Counter64
	case t.Numeric:
		n.Type.Base = schema.Uint32
	case t.Scalar() == conf.ScalarUint:
		n.Type.Base = schema.Uint64
	case t.Scalar() == conf.ScalarDecimal:
		n.Type.Base = schema.Decimal
	}
	return n
}

// leaves are leaves of one type, as children of a node.
func leaves(t *conf.Type, names ...string) []any {
	out := make([]any, len(names))
	for i, name := range names {
		out[i] = leaf(name, t)
	}
	return out
}

// join is the children of a node from several lists of them.
func join(parts ...[]any) []any { return slices.Concat(parts...) }

func boolean(name string, doc ...string) *schema.Node {
	return &schema.Node{Name: name, Kind: schema.Leaf, Type: schema.Type{Base: schema.Boolean}, Help: strings.Join(doc, " ")}
}

func leafList(name string, t *conf.Type, doc ...string) *schema.Node {
	n := leaf(name, t, doc...)
	n.Kind = schema.LeafList
	return n
}

// Types of leaves.
var (
	str     = conf.Verbatim
	uint32T = conf.Uint32
	counter = conf.Counter64
	gauge64 = conf.Uint64
	percent = conf.Uint(0, 100)
	degrees = conf.Decimal(1)
	macT    = conf.MAC
	vlanT   = conf.Uint(1, 4095)
)

var anyNumber = regexp.MustCompile(`[0-9]+`)

// maxSkipped bounds what one poll names as left out.
const maxSkipped = 12

// builder collects what was left out of an area's tree.
type builder struct {
	skipped []string
}

// skip notes what was left out. Numbers in it read as "N", so that a line
// with a counter is one note however the counter stands.
func (b *builder) skip(what string) {
	what = anyNumber.ReplaceAllString(strings.Join(strings.Fields(what), " "), "N")
	if len(b.skipped) < maxSkipped && !slices.Contains(b.skipped, what) {
		b.skipped = append(b.skipped, what)
	}
}

// put sets the leaf name of t, an entry or container of n, to v. An empty v
// sets nothing; one that is not of the leaf's type is left out.
func (b *builder) put(t conf.Tree, n *schema.Node, name, v string) {
	if v == "" {
		return
	}
	c := n.Child(name)
	if c == nil {
		panic("state: " + n.Name + " has no leaf " + name)
	}
	canonical, err := c.Canonical(v)
	if err != nil {
		b.skip(fmt.Sprintf("%s %s %q", n.Name, name, v))
		return
	}
	t[name] = canonical
}

// lines are the lines of text without the blanks at their end.
func lines(text string) []string {
	out := strings.Split(text, "\n")
	for i, l := range out {
		out[i] = strings.TrimRight(l, " \t\r")
	}
	return out
}

// unquote is s without a pair of double quotes around it.
func unquote(s string) string {
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		return s[1 : len(s)-1]
	}
	return s
}

// none are the words the switch prints where a column holds no value.
func none(s string) bool {
	switch strings.ToLower(s) {
	case "", "none", "n/a":
		return true
	}
	return false
}

// entry returns the entry of entries whose leaf key is value, nil when
// there is none.
func entry(entries []conf.Tree, key, value string) conf.Tree {
	for _, e := range entries {
		if e[key] == value {
			return e
		}
	}
	return nil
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

// byNumber orders entries by the number in their leaf key.
func byNumber(entries []conf.Tree, key string) {
	slices.SortStableFunc(entries, func(x, y conf.Tree) int {
		a, _ := strconv.Atoi(fmt.Sprint(x[key]))
		b, _ := strconv.Atoi(fmt.Sprint(y[key]))
		return a - b
	})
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
