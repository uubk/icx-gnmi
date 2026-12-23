package conformance

import (
	"fmt"
	"slices"
	"strings"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
)

// significant is the lines of configuration text that carry content:
// without blank lines, "!" lines, trailing blanks, and the lines the
// grammar does not know.
func significant(text string, unparsed []conf.Unparsed) []string {
	skip := map[int]bool{}
	for _, u := range unparsed {
		skip[u.Line] = true
	}
	var out []string
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, " \r")
		if line == "" || strings.TrimSpace(line) == "!" || skip[i+1] {
			continue
		}
		out = append(out, line)
	}
	return out
}

// hunk is lines that change between two texts, after the unchanged line
// before them.
type hunk struct {
	After   string
	Removed []string
	Added   []string
}

func (h hunk) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "after %q:", h.After)
	for _, l := range h.Removed {
		fmt.Fprintf(&b, "\n  - %s", l)
	}
	for _, l := range h.Added {
		fmt.Fprintf(&b, "\n  + %s", l)
	}
	return b.String()
}

func hunksString(hs []hunk) string {
	if len(hs) == 0 {
		return "no change"
	}
	parts := make([]string, len(hs))
	for i, h := range hs {
		parts[i] = h.String()
	}
	return strings.Join(parts, "\n")
}

func equalHunks(a, b []hunk) bool {
	return slices.EqualFunc(a, b, func(x, y hunk) bool {
		return x.After == y.After && slices.Equal(x.Removed, y.Removed) && slices.Equal(x.Added, y.Added)
	})
}

// sameLines reports whether two lists of hunks change the same lines,
// wherever they stand.
func sameLines(a, b []hunk) bool {
	collect := func(hs []hunk) (removed, added []string) {
		for _, h := range hs {
			removed = append(removed, h.Removed...)
			added = append(added, h.Added...)
		}
		slices.Sort(removed)
		slices.Sort(added)
		return removed, added
	}
	ar, aa := collect(a)
	br, ba := collect(b)
	return slices.Equal(ar, br) && slices.Equal(aa, ba)
}

// hunks lists what changes from a to b, by a longest common subsequence.
func hunks(a, b []string) []hunk {
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	ma, mb := a[pre:len(a)-suf], b[pre:len(b)-suf]
	// lcs[i][j] is the length of the longest common subsequence of ma[i:]
	// and mb[j:].
	lcs := make([][]int, len(ma)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(mb)+1)
	}
	for i := len(ma) - 1; i >= 0; i-- {
		for j := len(mb) - 1; j >= 0; j-- {
			if ma[i] == mb[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	var out []hunk
	var cur *hunk
	last := ""
	if pre > 0 {
		last = a[pre-1]
	}
	flush := func() {
		if cur != nil {
			out = append(out, *cur)
			cur = nil
		}
	}
	open := func() *hunk {
		if cur == nil {
			cur = &hunk{After: last}
		}
		return cur
	}
	i, j := 0, 0
	for i < len(ma) || j < len(mb) {
		switch {
		case i < len(ma) && j < len(mb) && ma[i] == mb[j]:
			flush()
			last = ma[i]
			i++
			j++
		case j < len(mb) && (i == len(ma) || lcs[i][j+1] >= lcs[i+1][j]):
			open().Added = append(open().Added, mb[j])
			j++
		default:
			open().Removed = append(open().Removed, ma[i])
			i++
		}
	}
	flush()
	return out
}
