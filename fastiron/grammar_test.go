package fastiron

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
)

const yangFile = "../yang/icx-fastiron.yang"

// Configurations in testdata. A capture is what a switch printed; a
// composed configuration is made from the samples of the 08.0.30 manuals
// and starts with composedHeader, which no switch prints.
const (
	capturesGlob   = "testdata/*.conf"
	composedGlob   = "testdata/manual/*.conf"
	composedHeader = "ver 08.0.30-from-manuals\n"
)

func files(t *testing.T, glob string) []string {
	t.Helper()
	files, err := filepath.Glob(glob)
	if err != nil || len(files) == 0 {
		t.Fatalf("no configurations at %s: %v", glob, err)
	}
	return files
}

func captures(t *testing.T) []string { return files(t, capturesGlob) }

// configurations is the captures and the composed configurations.
func configurations(t *testing.T) []string {
	return append(captures(t), files(t, composedGlob)...)
}

func read(t *testing.T, file string) string {
	t.Helper()
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestComposedHaveTheirHeader(t *testing.T) {
	for _, file := range captures(t) {
		if strings.HasPrefix(read(t, file), composedHeader) {
			t.Errorf("capture %s starts like a composed configuration", file)
		}
	}
	for _, file := range files(t, composedGlob) {
		if !strings.HasPrefix(read(t, file), composedHeader) {
			t.Errorf("composed %s does not start with %q", file, composedHeader)
		}
	}
}

// significant is the lines of a configuration that carry content, without
// the trailing blanks the switch prints after some lines.
func significant(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, " \r")
		if line != "" && line != "!" {
			out = append(out, line)
		}
	}
	return out
}

func TestConfigurationsRoundTrip(t *testing.T) {
	root := Grammar()
	for _, file := range configurations(t) {
		t.Run(filepath.Base(file), func(t *testing.T) {
			raw := read(t, file)
			tree, unparsed := conf.Parse(root, raw)
			for _, u := range unparsed {
				t.Errorf("line %d in %s has no command: %q", u.Line, u.Mode, u.Text)
			}

			rendered := conf.Render(root, tree)
			want, got := significant(raw), significant(rendered)
			for i := 0; i < len(want) || i < len(got); i++ {
				var w, g string
				if i < len(want) {
					w = want[i]
				}
				if i < len(got) {
					g = got[i]
				}
				if w != g {
					t.Fatalf("content line %d:\n switch: %q\n render: %q", i+1, w, g)
				}
			}

			// Without what the switch keeps by itself, and with it added
			// again, the capture is the same.
			if printed := conf.NewConfig(root, tree).Text(); printed != rendered {
				t.Errorf("the configuration prints as:\n%s\nwant:\n%s", printed, rendered)
			}

			again, unparsed := conf.Parse(root, rendered)
			if len(unparsed) != 0 || !reflect.DeepEqual(tree, again) {
				t.Errorf("parsing the rendered text gives a different tree")
			}

			data, err := conf.MarshalJSON(YANGModule(), root, tree)
			if err != nil {
				t.Fatal(err)
			}
			fromJSON, err := conf.UnmarshalJSON(YANGModule(), root, data)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(tree, fromJSON) {
				t.Errorf("the tree does not survive JSON")
			}
		})
	}
}

func TestYANGModuleIsGenerated(t *testing.T) {
	committed, err := os.ReadFile(yangFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(committed) != conf.YANG(YANGModule(), Grammar()) {
		t.Fatalf("%s is stale: run bazel run //:generate", yangFile)
	}
}

// The configurations, as JSON, are valid data of the generated module.
func TestConfigurationsValidateAgainstYANG(t *testing.T) {
	yanglint, err := exec.LookPath("yanglint")
	if err != nil {
		t.Skip("yanglint is not installed")
	}
	root := Grammar()
	for _, file := range configurations(t) {
		t.Run(filepath.Base(file), func(t *testing.T) {
			tree, _ := conf.Parse(root, read(t, file))
			data, err := conf.MarshalJSON(YANGModule(), root, tree)
			if err != nil {
				t.Fatal(err)
			}
			jsonFile := filepath.Join(t.TempDir(), "data.json")
			if err := os.WriteFile(jsonFile, data, 0o600); err != nil {
				t.Fatal(err)
			}
			out, err := exec.Command(yanglint, "-t", "config", yangFile, jsonFile).CombinedOutput()
			if err != nil {
				t.Fatalf("yanglint: %v\n%s", err, out)
			}
		})
	}
}

// Every line of a capture stands for a node known from a capture: a new
// capture that shows a line the grammar has from the manuals only raises
// that node's evidence.
func TestCapturesSetCapturedNodesOnly(t *testing.T) {
	root := Grammar()
	for _, file := range captures(t) {
		tree, _ := conf.Parse(root, read(t, file))
		for _, path := range lessThanCaptured(root, tree, "") {
			t.Errorf("%s sets %s, which is not Captured", file, path)
		}
	}
}

// lessThanCaptured lists the nodes with a command that tree sets and whose
// evidence is not Captured.
func lessThanCaptured(n *conf.Node, tree conf.Tree, path string) []string {
	var out []string
	for _, c := range n.Children {
		v, ok := tree[c.Name]
		if !ok {
			continue
		}
		at := path + "/" + c.Name
		if c.Cmd != "" && c.Evidence != conf.Captured {
			out = append(out, at)
		}
		switch v := v.(type) {
		case conf.Tree:
			out = append(out, lessThanCaptured(c, v, at)...)
		case []conf.Tree:
			for _, e := range v {
				out = append(out, lessThanCaptured(c, e, at)...)
			}
		}
	}
	return out
}

// captureImages is the kind of image each capture's switch runs, as its
// "show version" labels it.
var captureImages = map[string]conf.Image{
	"icx6430-switch-image.conf":  conf.SwitchImage,
	"icx6610-stack-vrf-bgp.conf": conf.RouterImage,
}

// A capture sets only nodes its image has.
func TestCapturesFitTheirImage(t *testing.T) {
	root := Grammar()
	for _, file := range captures(t) {
		img, ok := captureImages[filepath.Base(file)]
		if !ok {
			t.Errorf("%s: no image is known for it", file)
			continue
		}
		tree, _ := conf.Parse(root, read(t, file))
		for _, path := range conf.Missing(root, tree, img) {
			t.Errorf("%s sets %s, which the %s image lacks", file, path, img)
		}
	}
}

func TestImageOf(t *testing.T) {
	cases := []struct {
		version, label string
		img            conf.Image
	}{
		{"  UNIT 1: compiled on Apr 23 2020 at 10:57:26 labeled as ICX64S08030u\n", "ICX64S08030u", conf.SwitchImage},
		{"  UNIT 1: compiled on Jan  1 2016 at 00:00:00 labeled as FCXR08030u\n", "FCXR08030u", conf.RouterImage},
		{"labeled as SPR08030b1\n", "SPR08030b1", conf.RouterImage},
		{"labeled as XYZ08030\n", "XYZ08030", conf.AnyImage},
		{"no label\n", "", conf.AnyImage},
	}
	for _, c := range cases {
		if label, img := ImageOf(c.version); label != c.label || img != c.img {
			t.Errorf("ImageOf(%q) = %q, %v; want %q, %v", c.version, label, img, c.label, c.img)
		}
	}
}

// The modes the grammar names for the blocks a plan enters, as the ICX6430
// showed them.
func TestModes(t *testing.T) {
	root := Grammar()
	cases := []struct {
		node *conf.Node
		tree conf.Tree
		want string
	}{
		{root.Child("vlan"), conf.Tree{"id": "3001"}, "config-vlan-3001"},
		{root.Child("interface").Child("ethernet"), conf.Tree{"port": "1/1/4"}, "config-if-e*-1/1/4"},
		{root.Child("ip").Child("access-list"), conf.Tree{"type": "extended", "name": "conftest-ext"}, "config-*-nacl"},
	}
	for _, c := range cases {
		if got := c.node.Mode(c.tree); got != c.want {
			t.Errorf("%s: %q, want %q", c.node.Name, got, c.want)
		}
	}
}

// A hostname holds none of the characters by which a prompt shows the mode.
func TestHostname(t *testing.T) {
	typ := Grammar().Child("hostname").Type
	for _, v := range []string{"a>b", "sw(x)", "a#", "b)"} {
		if got, err := typ.Canonical(v); err == nil {
			t.Errorf("Canonical(%q) = %q; want an error", v, got)
		}
	}
	if got, err := typ.Canonical("sw-1.lab_2"); err != nil || got != "sw-1.lab_2" {
		t.Errorf("Canonical(sw-1.lab_2) = %q, %v", got, err)
	}
}

// The password of an account is no digit alone, which reads as the
// encryption of what follows it.
func TestUserPassword(t *testing.T) {
	typ := Grammar().Child("username").Child("password").Type
	if got, err := typ.Canonical("5"); err == nil {
		t.Errorf("Canonical(5) = %q; want an error", got)
	}
	for _, v := range []string{"lab-pw-1", "55", "8 $Wm9vYmFy"} {
		if got, err := typ.Canonical(v); err != nil || got != v {
			t.Errorf("Canonical(%q) = %q, %v", v, got, err)
		}
	}
}
