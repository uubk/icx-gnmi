package conformance

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/icx-gnmi/v2/fastiron"
)

// port is a test port the instance has not taken.
func (b *builder) port(st *state) (string, error) {
	for _, p := range b.ports {
		if !slices.Contains(st.ports, p) {
			st.ports = append(st.ports, p)
			return p, nil
		}
	}
	return "", errNoValue{"a port", fmt.Sprintf("it takes more test ports than the %d given (-test-ports)", len(b.ports))}
}

// candidates are the values to try for c, best first: the fixed ones, the
// pool's, then numbers and addresses next to those.
func (b *builder) candidates(c *conf.Node) []string {
	var out []string
	for _, v := range b.fixed[c] {
		if canon, err := c.Type.Canonical(v); err == nil {
			out = append(out, canon)
		}
	}
	switch {
	case c.Type == conf.String, c.Type.FreeText():
		// Any text is of these types: only what stands at the node is a
		// value for it.
		out = append(out, b.pool.Seen(c)...)
	default:
		out = append(out, b.pool.Values(c)...)
		out = append(out, c.Type.Values()...)
	}
	if c.Type == fastiron.Interface {
		for _, p := range b.ports {
			out = append(out, "ethernet "+p)
		}
	}
	for _, v := range slices.Clone(out) {
		for _, w := range variants(v) {
			if !slices.Contains(out, w) {
				out = append(out, w)
			}
		}
	}
	return out
}

// usable reports whether v can stand at c on the switch at all; a default
// the switch does not print stands for nothing.
func (b *builder) usable(c *conf.Node, v string, st *state) bool {
	if (v == c.Mask && c.Secret) || (v == c.Unprinted && c.Kind == conf.KLeaf) {
		return false
	}
	if _, err := c.Type.Canonical(v); err != nil {
		return false
	}
	switch c.Type {
	case fastiron.Port:
		return false
	case fastiron.Interface:
		f := strings.Fields(v)
		if kind := b.root.Child("interface").Child(f[0]); kind == nil || !kind.Has(b.image) {
			return false
		}
		return f[0] != "ethernet" || (slices.Contains(b.ports, f[1]) && !slices.Contains(st.ports, f[1]))
	case conf.IPv4Interface, conf.IPv6Interface, conf.Prefix:
		p, err := netip.ParsePrefix(v)
		if err != nil || p.Bits() == 0 || slices.ContainsFunc(b.avoid, p.Masked().Contains) {
			return false
		}
		if c.Name != "address" {
			return true
		}
		clash := func(q netip.Prefix) bool { return q.Masked().Overlaps(p.Masked()) }
		return !slices.ContainsFunc(b.taken, clash) && !slices.ContainsFunc(st.prefixes, clash)
	case conf.IP, conf.IPv4, conf.IPv6, conf.NextHop:
		a, err := netip.ParseAddr(v)
		return err != nil || !slices.Contains(b.avoid, a)
	}
	return true
}

// fresh reports whether v is a value the starting configuration does not
// hold at c, and the instance has not taken.
func (b *builder) fresh(c *conf.Node, v string, st *state) bool {
	if slices.Contains(b.used.Seen(c), v) || slices.Contains(st.chosen[c], v) {
		return false
	}
	return c.Type != conf.VlanID || (!slices.Contains(b.vlans, v) && !slices.Contains(st.vlans, v))
}

func (b *builder) take(c *conf.Node, v string, st *state) {
	st.chosen[c] = append(st.chosen[c], v)
	if p, err := netip.ParsePrefix(v); err == nil && c.Name == "address" {
		st.prefixes = append(st.prefixes, p)
	}
	if c.Type == conf.VlanID {
		st.vlans = append(st.vlans, v)
	}
}

// value picks a value for leaf c: a fresh one, or with lax any that fits.
func (b *builder) value(c *conf.Node, st *state, lax bool) (string, error) {
	if c.Type == fastiron.Port {
		return b.port(st)
	}
	var fallback string
	for _, v := range b.candidates(c) {
		switch {
		case !b.usable(c, v, st):
		case b.fresh(c, v, st):
			b.take(c, v, st)
			return v, nil
		case fallback == "":
			fallback = v
		}
	}
	if lax && fallback != "" {
		b.take(c, fallback, st)
		return fallback, nil
	}
	return "", errNoValue{c.Name, "the lab fragment and the starting configuration hold no fresh value"}
}

// labValue picks the first value of c that fits, fresh or not.
func (b *builder) labValue(c *conf.Node, st *state) (string, error) {
	for _, v := range b.candidates(c) {
		if b.usable(c, v, st) {
			b.take(c, v, st)
			return v, nil
		}
	}
	return "", errNoValue{c.Name, "the lab fragment and the starting configuration hold no value"}
}

// other is a value for c other than v, for a change of value: a fresh
// one if there is one.
func (b *builder) other(c *conf.Node, v string, st *state) (string, bool) {
	all := append(b.candidates(c), variants(v)...)
	for _, fresh := range []bool{true, false} {
		for _, w := range all {
			if w == v || !b.usable(c, w, st) || (fresh && !b.fresh(c, w, st)) {
				continue
			}
			if canon, err := c.Type.Canonical(w); err == nil && canon != v {
				b.take(c, canon, st)
				return canon, true
			}
		}
	}
	return "", false
}
