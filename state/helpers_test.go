package state

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/uubk/gnxi-kit/v2/cli/oper"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	kit "github.com/uubk/gnxi-kit/v2/tree"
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

// read reads the area from q and checks that its tree is one of its model.
func read(t *testing.T, a oper.Area, q oper.Shower, prev conf.Tree) (conf.Tree, []string) {
	t.Helper()
	tree, skipped, err := a.Read(t.Context(), q, prev)
	if err != nil {
		t.Fatalf("%s: %v", a.Name, err)
	}
	data, err := json.Marshal(map[string]conf.Tree{a.Root.Name: tree})
	if err != nil {
		t.Fatalf("%s: %v", a.Name, err)
	}
	back, err := kit.Build(a.Root, data)
	if err != nil {
		t.Fatalf("%s: the tree is not of the model: %v", a.Name, err)
	}
	native, err := kit.FromNative[conf.Tree](a.Root, tree)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(kit.RootJSON(back, true), kit.RootJSON(native, true)) {
		t.Errorf("%s: the tree changes when it is written and read:\n%s", a.Name, data)
	}
	return tree, skipped
}

// at is the value at path in tree: names of members, and "key=value" for
// the entry of a list; nil when there is none.
func at(tree conf.Tree, path ...string) any {
	var v any = tree
	for _, p := range path {
		switch x := v.(type) {
		case conf.Tree:
			v = x[p]
		case []conf.Tree:
			key, value, _ := strings.Cut(p, "=")
			e := oper.Entry(x, key, value)
			if e == nil {
				return nil
			}
			v = e
		default:
			return nil
		}
	}
	return v
}

// want checks values of tree, given as a path of words and the value in
// JSON.
func want(t *testing.T, tree conf.Tree, checks map[string]string) {
	t.Helper()
	paths := make([]string, 0, len(checks))
	for p := range checks {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	for _, p := range paths {
		got, err := json.Marshal(plain(at(tree, strings.Split(p, " | ")...)))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != checks[p] {
			t.Errorf("%s = %s, want %s", p, got, checks[p])
		}
	}
}

// plain is v with the entries of a list as their number, so that a check
// can count them.
func plain(v any) any {
	if entries, ok := v.([]conf.Tree); ok {
		return fmt.Sprintf("%d entries", len(entries))
	}
	return v
}
