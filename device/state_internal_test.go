package device

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/cli/gnmi"
	"github.com/uubk/icx-gnmi/v2/fastiron"
)

const stateYANG = "../yang/icx-gnmi-state.yang"

// statementRE finds the data nodes of a YANG module and the braces that
// nest them.
var statementRE = regexp.MustCompile(`(?m)^\s*(container|list|leaf-list|leaf)\s+([a-z0-9-]+)\s*\{|[{}]`)

// yangNodes lists the data nodes of the module text as paths.
func yangNodes(text string) []string {
	var out, stack []string
	for _, m := range statementRE.FindAllStringSubmatch(text, -1) {
		switch {
		case m[1] != "":
			stack = append(stack, m[2])
			names := slices.DeleteFunc(slices.Clone(stack), func(s string) bool { return s == "" })
			out = append(out, "/"+strings.Join(names, "/"))
		case m[0] == "{":
			stack = append(stack, "")
		default:
			stack = stack[:len(stack)-1]
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// grammarNodes lists the nodes below n as paths.
func grammarNodes(n *conf.Node, at string) []string {
	var out []string
	for _, c := range n.Children {
		p := at + "/" + c.Name
		out = append(out, p)
		out = append(out, grammarNodes(c, p)...)
	}
	return out
}

// The hand-written module holds the nodes of StateGrammar, and no others.
func TestStateGrammarIsTheModule(t *testing.T) {
	text, err := os.ReadFile(stateYANG)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(text), "module "+StateModule().Name+" {") ||
		!strings.Contains(string(text), `namespace "`+StateModule().Namespace+`"`) ||
		!strings.Contains(string(text), "prefix "+StateModule().Prefix+";") ||
		!strings.Contains(string(text), "organization \""+StateModule().Organization+"\";") ||
		!strings.Contains(string(text), "revision "+StateModule().Revision+";") {
		t.Errorf("%s does not declare module %s, its namespace, prefix, organization and revision", stateYANG, StateModule().Name)
	}
	root := StateGrammar()
	want := append([]string{"/" + root.Name}, grammarNodes(root, "/"+root.Name)...)
	slices.Sort(want)
	if got := yangNodes(string(text)); !slices.Equal(got, want) {
		t.Errorf("the module has the nodes\n%s\nthe grammar\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// A state tree with every leaf set is valid data of the module.
func TestStateValidatesAgainstYANG(t *testing.T) {
	yanglint, err := exec.LookPath("yanglint")
	if err != nil {
		t.Skip("yanglint is not installed")
	}
	root := fastiron.Grammar()
	now := time.Now()
	running, _ := conf.Parse(root, "system-max ip-route-default-vrf 3000\n")
	saved, _ := conf.Parse(root, "system-max ip-route-default-vrf 2000\n")
	s := New(root, Options{})
	s.snap = &gnmi.Snapshot{Tree: running, Time: now}
	s.saved, s.savedAt, s.baseline = saved, now, saved
	s.staleAt, s.staleSince, s.boot, s.unparsed = now, now, now.Add(-time.Hour), []string{"\x00a", "\x00b"}
	s.guard = guard{status: guardScheduled, until: now.Add(time.Hour)}
	tree := s.stateTree()
	if p, _ := tree[stReload].(conf.Tree)[stPending].([]string); len(p) != 1 {
		t.Fatalf("pending %v; want one setting", p)
	}
	data, err := conf.MarshalJSON(StateModule(), StateGrammar(), tree)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(yanglint, stateYANG, file).CombinedOutput(); err != nil {
		t.Fatalf("yanglint: %v\n%s\n%s", err, out, data)
	}
}

// A line the grammar has no command for, in the running configuration and
// not in the saved one, makes the two differ.
func TestSavedDiffersByUnparsedLines(t *testing.T) {
	root := fastiron.Grammar()
	text := "hostname sw\n"
	running, unparsed := conf.Parse(root, text+"no such command\n")
	saved, savedUnparsed := conf.Parse(root, text)
	s := New(root, Options{})
	s.snap, s.unparsed = &gnmi.Snapshot{Tree: running, Time: time.Now()}, unparsedLines(unparsed)
	s.saved, s.savedUnparsed = saved, unparsedLines(savedUnparsed)
	if !s.derive().differs {
		t.Error("the configurations do not differ")
	}
	s.savedUnparsed = s.unparsed
	s.derived = derived{}
	if s.derive().differs {
		t.Error("the configurations differ with the same lines")
	}
}
