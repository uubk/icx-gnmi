package cli

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	kit "github.com/uubk/gnxi-kit/v2/cli/gateway"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/cli/plan"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/gateway"
	"github.com/uubk/icx-gnmi/v2/state"
)

func TestScript(t *testing.T) {
	cases := []struct {
		name   string
		config string
		want   string
		err    error
	}{
		{
			name: "reload-only settings first",
			config: "ver 08.0.30uT7f3\nvlan 10 by port\n untagged ethe 1/1/5\n!\nsystem-max ip-route-default-vrf 2000\n" +
				"hostname sw\nusername admin password hunter2\n",
			want: "configure terminal\nsystem-max ip-route-default-vrf 2000\nend\nwrite memory\n\n" +
				"configure terminal\nvlan 10 by port\nuntagged ethe 1/1/5\nexit\nhostname sw\nusername admin password hunter2\nend\nwrite memory\n",
		},
		{
			name:   "nothing that needs a reload",
			config: "hostname sw\n",
			want:   "configure terminal\nhostname sw\nend\nwrite memory\n",
		},
		{
			name:   "a banner of several lines",
			config: "banner motd $\nWelcome\n$\n  to the lab$\n",
			want:   "configure terminal\nbanner motd $\nWelcome\n\nto the lab$\nend\nwrite memory\n",
		},
		{name: "nothing"},
		{name: "a masked secret", config: "username admin password .....\n", err: plan.ErrMasked},
	}
	root := fastiron.Grammar()
	for _, c := range cases {
		tree, unparsed := conf.Parse(root, c.config)
		if len(unparsed) > 0 {
			t.Fatalf("%s: lines without a command: %+v", c.name, unparsed)
		}
		data, err := conf.MarshalJSON(fastiron.YANGModule(), root, tree)
		if err != nil {
			t.Fatal(err)
		}
		var out, errOut bytes.Buffer
		err = Run([]string{"script"}, bytes.NewReader(data), &out, &errOut)
		if !errors.Is(err, c.err) || (c.err == nil && err != nil) {
			t.Errorf("%s: Run: %v; want %v", c.name, err, c.err)
		}
		if out.String() != c.want {
			t.Errorf("%s: script:\n%s\nwant:\n%s", c.name, out.String(), c.want)
		}
	}
	var out, errOut bytes.Buffer
	if err := Run(nil, strings.NewReader(""), &out, &errOut); !errors.Is(err, errUsage) || !strings.Contains(errOut.String(), "script") {
		t.Errorf("Run without a command: %v, usage %q", err, errOut.String())
	}
}

func TestEvidence(t *testing.T) {
	var out, errOut bytes.Buffer
	if err := Run([]string{"evidence"}, strings.NewReader(""), &out, &errOut); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	counts := map[string]int{}
	for _, line := range lines[1:] {
		counts[strings.SplitN(line, "\t", 2)[0]]++
	}
	want := fmt.Sprintf("captured %d, printed %d, typed %d", counts["captured"], counts["printed"], counts["typed"])
	if lines[0] != want || counts["captured"] == 0 || counts["printed"] == 0 || counts["typed"] == 0 {
		t.Errorf("summary %q; the lines count %s", lines[0], want)
	}
	for _, want := range []string{"captured\t/hostname\thostname {}", "typed\t/interface/tunnel/tunnel/mode\ttunnel mode {}"} {
		if !strings.Contains(out.String(), want+"\n") {
			t.Errorf("no line %q", want)
		}
	}
}

func TestUncovered(t *testing.T) {
	inventory := strings.Join([]string{
		`{"name": "hostname", "page": 461, "modes": ["Global configuration mode"]}`,
		`{"name": "tagged ethernet", "page": 1645, "modes": ["VLAN configuration mode"]}`,
		`{"name": "tunnel mode gre ip", "page": 1685, "modes": ["Interface tunnel configuration mode"]}`,
		`{"name": "aaa authentication login", "page": 60, "modes": ["Global configuration mode"]}`,
		`{"name": "server (NTP)", "page": 1103, "modes": ["NTP configuration mode"]}`,
		`{"name": "show vlan", "page": 1530, "modes": ["Global configuration mode"]}`,
		`{"name": "reload", "page": 1, "modes": ["Privileged EXEC mode"]}`,
		`{"name": "ip pim-sparse", "page": 562, "modes": ["Interface configuration mode"]}`,
		`{"name": "ip pim border", "page": 557, "modes": ["Interface configuration mode"]}`,
		`{"name": "sflow enable", "page": 1113, "modes": ["Global configuration mode"]}`,
		`{"name": "tunnel mode gre", "page": 2, "modes": ["Interface tunnel configuration mode"]}`,
	}, "\n")
	var out, errOut bytes.Buffer
	if err := Run([]string{"uncovered"}, strings.NewReader(inventory), &out, &errOut); err != nil {
		t.Fatal(err)
	}
	want := "2 commands: ip pim-sparse 1, ip pim 1\n" +
		"ip pim-sparse\tip pim-sparse\tp562\nip pim\tip pim border\tp557\n"
	if out.String() != want {
		t.Errorf("uncovered:\n%s\nwant:\n%s", out.String(), want)
	}
	if err := Run([]string{"uncovered"}, strings.NewReader("{"), &out, &errOut); err == nil {
		t.Errorf("a broken inventory is taken")
	}
}

func TestGenerate(t *testing.T) {
	dir := t.TempDir()
	if err := Generate(dir, false); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		fastiron.YANGModule().Name:         conf.YANG(fastiron.YANGModule(), fastiron.Grammar()),
		gateway.Kind().OwnModule().Name:    conf.DataYANG(gateway.Kind().OwnModule(), gateway.Kind().OwnGrammar()),
		gateway.Kind().StatusModule().Name: conf.StateYANG(gateway.Kind().StatusModule(), kit.StatusGrammar()),
	}
	for _, a := range state.Areas(state.Options{}) {
		var text strings.Builder
		if err := a.YANG(&text); err != nil {
			t.Fatal(err)
		}
		want[a.Module] = text.String()
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != len(want) {
		t.Fatalf("%d files, %v; want %d", len(files), err, len(want))
	}
	for name, text := range want {
		got, err := os.ReadFile(filepath.Join(dir, name+".yang"))
		if err != nil || string(got) != text {
			t.Errorf("%s.yang: %v, or not the module", name, err)
		}
	}
	// What the last release recorded lets the modules generate as they are.
	released, err := os.ReadFile(filepath.Join("../../yang", revisionsFile))
	if os.IsNotExist(err) {
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	dir = t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, revisionsFile), released, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Generate(dir, false); err != nil {
		t.Errorf("against yang/%s: %v", revisionsFile, err)
	}
}

// A module that changed since a release keeps no revision the release
// recorded: Generate refuses it and writes nothing. Between releases it
// records nothing.
func TestGenerateMovesRevisions(t *testing.T) {
	dir := t.TempDir()
	revisions := filepath.Join(dir, revisionsFile)
	if err := os.WriteFile(revisions, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Generate(dir, false); err != nil {
		t.Fatalf("Generate with an empty %s: %v", revisionsFile, err)
	}
	if err := Generate(dir, true); err != nil {
		t.Fatal(err)
	}
	recorded, err := os.ReadFile(revisions)
	if err != nil {
		t.Fatal(err)
	}
	line := fastiron.YANGModule().Name + " " + fastiron.YANGModule().Revision + " "
	at := strings.Index(string(recorded), line)
	if at < 0 {
		t.Fatalf("%s lacks %q", recorded, line)
	}
	// Another hash under the same revision: the module changed since.
	end := at + strings.IndexByte(string(recorded[at:]), '\n')
	changed := string(recorded[:at]) + line + strings.Repeat("0", 64) + string(recorded[end:])
	if err := os.WriteFile(revisions, []byte(changed), 0o644); err != nil {
		t.Fatal(err)
	}
	module := filepath.Join(dir, fastiron.YANGModule().Name+".yang")
	if err := os.Remove(module); err != nil {
		t.Fatal(err)
	}
	if err := Generate(dir, false); err == nil || !strings.Contains(err.Error(), fastiron.YANGModule().Name) {
		t.Errorf("Generate after a change under the released revision: %v; want it refused", err)
	}
	if _, err := os.Stat(module); !os.IsNotExist(err) {
		t.Errorf("a refused Generate wrote %s: %v", module, err)
	}
	// Under another revision the change is taken, and without release the
	// record stays.
	earlier := strings.Replace(changed, line, fastiron.YANGModule().Name+" 2000-01-01 ", 1)
	if err := os.WriteFile(revisions, []byte(earlier), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Generate(dir, false); err != nil {
		t.Errorf("Generate after a change under a new revision: %v", err)
	}
	if got, _ := os.ReadFile(revisions); string(got) != earlier {
		t.Errorf("Generate without release wrote %s", revisionsFile)
	}
}
