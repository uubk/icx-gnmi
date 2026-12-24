package conformance

import (
	"cmp"
	"net/netip"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
)

// descend orders the values of n in holder, which are new, descending.
func descend(n *conf.Node, holder conf.Tree, values []any) {
	key := func(v any) string {
		if e, ok := v.(conf.Tree); ok {
			s, _ := e[n.Keys[0]].(string)
			return s
		}
		s, _ := v.(string)
		return s
	}
	desc := func(a, b any) int { return -compareValues(key(a), key(b)) }
	slices.SortFunc(values, desc)
	switch {
	case n.Kind == conf.KList:
		old := entries(holder, n.Name)
		kept := old[:len(old)-len(values)]
		holder[n.Name] = append(slices.Clone(kept), toTrees(values)...)
	case n.Kind == conf.KLeafList:
		old, _ := holder[n.Name].([]string)
		kept := slices.Clone(old[:len(old)-len(values)])
		for _, v := range values {
			kept = append(kept, v.(string))
		}
		holder[n.Name] = kept
	}
}

func toTrees(values []any) []conf.Tree {
	out := make([]conf.Tree, len(values))
	for i, v := range values {
		out[i] = v.(conf.Tree)
	}
	return out
}

// compareValues compares numbers as numbers, ports and addresses by their
// parts, and the rest as text.
func compareValues(a, b string) int {
	pa, pb := splitNumbers(a), splitNumbers(b)
	if len(pa) == len(pb) && len(pa) > 0 {
		return slices.Compare(pa, pb)
	}
	return cmp.Compare(a, b)
}

func splitNumbers(s string) []int {
	var out []int
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == '/' || r == '.' || r == ':' }) {
		n, err := strconv.Atoi(f)
		if err != nil {
			return nil
		}
		out = append(out, n)
	}
	return out
}

func keysOf(list *conf.Node, e conf.Tree) map[string]string {
	out := map[string]string{}
	for _, k := range list.Keys {
		out[k], _ = e[k].(string)
	}
	return out
}

// holderAt is the tree at path in t, made where missing.
func holderAt(t conf.Tree, path []conf.PathElem) conf.Tree {
	for _, e := range path {
		if e.Keys == nil {
			sub, ok := t[e.Name].(conf.Tree)
			if !ok {
				sub = conf.Tree{}
				t[e.Name] = sub
			}
			t = sub
			continue
		}
		list := entries(t, e.Name)
		i := slices.IndexFunc(list, func(x conf.Tree) bool { return hasKeys(x, e.Keys) })
		if i < 0 {
			entry := conf.Tree{}
			for k, v := range e.Keys {
				entry[k] = v
			}
			t[e.Name] = append(list, entry)
			i = len(list)
		}
		t = entries(t, e.Name)[i]
	}
	return t
}

// same reports whether two configurations are the same to the model.
func same(root *conf.Node, a, b conf.Tree) bool {
	return reflect.DeepEqual(conf.Normalize(root, a), conf.Normalize(root, b))
}

// lookupHolder is the tree at path in t, if t has one.
func lookupHolder(t conf.Tree, path []conf.PathElem) (conf.Tree, bool) {
	for _, e := range path {
		if e.Keys == nil {
			sub, ok := t[e.Name].(conf.Tree)
			if !ok {
				return nil, false
			}
			t = sub
			continue
		}
		i := slices.IndexFunc(entries(t, e.Name), func(x conf.Tree) bool { return hasKeys(x, e.Keys) })
		if i < 0 {
			return nil, false
		}
		t = entries(t, e.Name)[i]
	}
	return t, true
}

// hasKeys reports whether entry e has the key values keys.
func hasKeys(e conf.Tree, keys map[string]string) bool {
	for k, v := range keys {
		if s, _ := e[k].(string); s != v {
			return false
		}
	}
	return true
}

// variants are values next to v: a number one more or less, the next
// address, the last number of a name one more, or "2" added to a name.
func variants(v string) []string {
	if n, err := strconv.ParseUint(v, 10, 64); err == nil {
		return []string{strconv.FormatUint(n+1, 10), strconv.FormatUint(max(n, 1)-1, 10)}
	}
	if p, err := netip.ParsePrefix(v); err == nil {
		return []string{netip.PrefixFrom(p.Addr().Next(), p.Bits()).String()}
	}
	if a, err := netip.ParseAddr(v); err == nil {
		return []string{a.Next().String()}
	}
	if all := number.FindAllStringIndex(v, -1); all != nil {
		loc := all[len(all)-1]
		if n, err := strconv.ParseUint(v[loc[0]:loc[1]], 10, 64); err == nil {
			return []string{v[:loc[0]] + strconv.FormatUint(n+1, 10) + v[loc[1]:]}
		}
	}
	switch {
	case v == "":
		return nil
	case strings.Contains(v, " "):
		return []string{v + " 2"}
	}
	return []string{v + "2"}
}

var number = regexp.MustCompile(`[0-9]+`)
