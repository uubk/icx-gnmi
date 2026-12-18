package conformance

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/uubk/icx-gnmi/v2/fastiron"
)

const knownIssues = "../../KNOWN_ISSUES.md"

// Every item of KNOWN_ISSUES.md that is to be checked on a switch, all of
// its first section and every marked one, is claimed by a check or says
// why none can; and every claim names checks that exist.
func TestIssuesClaimed(t *testing.T) {
	data, err := os.ReadFile(knownIssues)
	if err != nil {
		t.Fatal(err)
	}
	var marked []string
	section, bullet := "", ""
	flush := func() {
		if bullet != "" && section == "## Not verified on a switch" && !markerRE.MatchString(bullet) {
			t.Errorf("an item of %q has no conformance marker: %.70q", section, bullet)
		}
		bullet = ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		switch {
		case strings.HasPrefix(line, "## "):
			flush()
			section = line
		case strings.HasPrefix(line, "- "):
			flush()
			bullet = line
		case strings.HasPrefix(line, "  ") && bullet != "":
			bullet += "\n" + line
		default:
			flush()
		}
		for _, m := range markerRE.FindAllStringSubmatch(line, -1) {
			marked = append(marked, m[1])
		}
	}
	flush()

	var ids []string
	for _, u := range catalogue(fastiron.Grammar()) {
		ids = append(ids, u.checks...)
	}
	ids = append(ids, readChecks...)
	var names []string
	for _, is := range issues {
		names = append(names, is.name)
		if !slices.Contains(marked, is.name) {
			t.Errorf("%s claims an item KNOWN_ISSUES.md does not mark", is.name)
		}
		if len(is.checks) == 0 && is.reason == "" {
			t.Errorf("%s has neither a check nor a reason", is.name)
		}
		for _, p := range is.checks {
			if !slices.ContainsFunc(ids, func(id string) bool { return globMatch(p, id) }) {
				t.Errorf("%s: no check matches %s", is.name, p)
			}
		}
	}
	for _, m := range marked {
		if !slices.Contains(names, m) {
			t.Errorf("KNOWN_ISSUES.md marks %s, which no check claims", m)
		}
	}
	if slices.Sort(marked); len(slices.Compact(slices.Clone(marked))) != len(marked) {
		t.Errorf("a marker stands twice: %v", marked)
	}
}
