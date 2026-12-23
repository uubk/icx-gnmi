package state

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/uubk/gnxi-kit/v2/cli/oper"
)

// fixtures answers show commands from files of testdata; a command without
// one is answered as a switch that does not know it. It counts the
// commands.
type fixtures struct {
	// model starts the names of the files.
	model string
	// files names the file of a command where it is not the command with
	// "-" for blanks.
	files map[string]string

	mu    sync.Mutex
	asked []string
}

func (f *fixtures) Show(_ context.Context, command string) (string, error) {
	f.mu.Lock()
	f.asked = append(f.asked, command)
	f.mu.Unlock()
	name, ok := f.files[command]
	if !ok {
		name = strings.ReplaceAll(command, " ", "-")
	}
	data, err := os.ReadFile("testdata/" + f.model + "-" + name + ".txt")
	if os.IsNotExist(err) {
		return unknownPrefix + " -> " + strings.TrimPrefix(command, "show ") + "\nType ? for a list\n", nil
	}
	return string(data), err
}

// The fixtures of the two switches the captures are of. The VRF of the
// ICX6610 stack is called blue, and its files have no name in them.
func icx6430() *fixtures { return &fixtures{model: "icx6430"} }

func icx6610() *fixtures {
	return &fixtures{model: "icx6610", files: map[string]string{
		"show ip bgp vrf blue summary":     "show-ip-bgp-vrf-summary",
		"show ip bgp vrf blue neighbors":   "show-ip-bgp-vrf-neighbors",
		"show ipv6 bgp vrf blue summary":   "show-ipv6-bgp-vrf-summary",
		"show ipv6 bgp vrf blue neighbors": "show-ipv6-bgp-vrf-neighbors",
		"show ip ospf vrf blue neighbor":   "show-ip-ospf-vrf-neighbor",
		"show arp vrf blue":                "show-arp-vrf",
		"show ipv6 neighbor vrf blue":      "show-ipv6-neighbor-vrf",
		"show ip route vrf blue":           "show-ip-route-vrf",
		"show ipv6 route vrf blue":         "show-ipv6-route-vrf",
	}}
}

// areaNamed is the area called name, with the default options.
func areaNamed(t *testing.T, name string, o Options) oper.Area {
	t.Helper()
	for _, a := range Areas(o) {
		if a.Name == name {
			return a
		}
	}
	t.Fatalf("no area %q", name)
	return oper.Area{}
}
