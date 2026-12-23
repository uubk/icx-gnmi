package sim

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
)

// accessLists is what "show access-list all" prints: a line per IPv4
// access list it holds, printed or not, and its rules, as the command
// reference prints a numbered one (p1134); a named one is taken to print
// so with its name.
func (s *Switch) accessLists() string {
	cfg := s.config()
	s.mu.Lock()
	defer s.mu.Unlock()
	t := cfg.Tree()
	var lines []string
	list := func(kind, name string, rules []string) {
		lines = append(lines, fmt.Sprintf("%s IP access list %s (Total flows: N/A, Total packets: N/A, Total rule cam use: %d)",
			kind, name, len(rules)))
		for _, r := range rules {
			lines = append(lines, r+" (Flows: N/A, Packets: N/A, Rule cam use: 1)")
		}
	}
	numbered, _ := t["access-list"].([]conf.Tree)
	for _, a := range numbered {
		id, _ := a["id"].(string)
		rules, _ := a["rule"].([]string)
		kind := "Extended"
		if n, _ := strconv.Atoi(id); n < 100 {
			kind = "Standard"
		}
		list(kind, id, rules)
	}
	ip, _ := t["ip"].(conf.Tree)
	named, _ := ip["access-list"].([]conf.Tree)
	for _, a := range named {
		name, _ := a["name"].(string)
		typ, _ := a["type"].(string)
		rules, _ := a["rule"].([]string)
		list(strings.ToUpper(typ[:1])+typ[1:], name, rules)
	}
	return strings.Join(lines, "\n")
}
