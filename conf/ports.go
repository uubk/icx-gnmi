package conf

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// The keywords FastIron puts before a port or a port range. It prints
// "ethe" in a VLAN and "ethernet" in a LAG, and accepts both.
var portKeywords = []string{"ethe", "ethernet"}

const portRangeWord = "to"

// maxPortNumber is the largest unit, slot or port number taken. A stack of
// ICX switches numbers far lower; the bound keeps a port range small.
const maxPortNumber = 999

type port struct{ unit, slot, num int }

func parsePort(s string) (port, error) {
	parts := strings.Split(s, "/")
	if len(parts) != 3 {
		return port{}, fmt.Errorf("%q is not a port", s)
	}
	var n [3]int
	for i, p := range parts {
		// Atoi also takes a sign.
		v, err := strconv.Atoi(p)
		if err != nil || p[0] < '0' || p[0] > '9' || v > maxPortNumber {
			return port{}, fmt.Errorf("%q is not a port", s)
		}
		n[i] = v
	}
	return port{n[0], n[1], n[2]}, nil
}

func (p port) String() string { return fmt.Sprintf("%d/%d/%d", p.unit, p.slot, p.num) }

func (p port) compare(q port) int {
	return slices.Compare([]int{p.unit, p.slot, p.num}, []int{q.unit, q.slot, q.num})
}

// parsePorts reads "ethe 1/1/1 ethe 1/1/3 to 1/1/47" into single ports.
func parsePorts(words []string) ([]string, error) {
	var out []string
	for i := 0; i < len(words); {
		if !slices.Contains(portKeywords, words[i]) || i+1 >= len(words) {
			return nil, fmt.Errorf("port list: unexpected %q", words[i])
		}
		first, err := parsePort(words[i+1])
		if err != nil {
			return nil, err
		}
		last := first
		i += 2
		if i+1 < len(words) && words[i] == portRangeWord {
			if last, err = parsePort(words[i+1]); err != nil {
				return nil, err
			}
			if last.unit != first.unit || last.slot != first.slot || last.num < first.num {
				return nil, fmt.Errorf("port list: bad range %s to %s", first, last)
			}
			i += 2
		}
		for n := first.num; n <= last.num; n++ {
			out = append(out, port{first.unit, first.slot, n}.String())
		}
	}
	return out, nil
}

// sortedPorts is the ports of values in order, each once.
func sortedPorts(values []string) []port {
	ports := make([]port, 0, len(values))
	for _, v := range values {
		if p, err := parsePort(v); err == nil {
			ports = append(ports, p)
		}
	}
	slices.SortFunc(ports, port.compare)
	return slices.Compact(ports)
}

// formatPorts writes ports in order, a run of neighbours as one range.
func formatPorts(values []string, keyword string) []string {
	ports := sortedPorts(values)

	var out []string
	for i := 0; i < len(ports); {
		j := i
		for j+1 < len(ports) && ports[j+1] == (port{ports[j].unit, ports[j].slot, ports[j].num + 1}) {
			j++
		}
		out = append(out, keyword, ports[i].String())
		if j > i {
			out = append(out, portRangeWord, ports[j].String())
		}
		i = j + 1
	}
	return out
}
