package gateway

import (
	"os"
	"os/exec"
	"testing"

	kit "github.com/uubk/gnxi-kit/v2/cli/gateway"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
)

// The committed YANG modules of the gateway's own models are what their
// grammars generate, and valid.
func TestOwnYANGCurrent(t *testing.T) {
	yanglint, lintErr := exec.LookPath("yanglint")
	for _, m := range []struct {
		module conf.Module
		text   string
	}{
		{Kind().OwnModule(), conf.DataYANG(Kind().OwnModule(), Kind().OwnGrammar())},
		{Kind().StatusModule(), conf.StateYANG(Kind().StatusModule(), kit.StatusGrammar())},
	} {
		file := "../yang/" + m.module.Name + ".yang"
		want, err := os.ReadFile(file)
		if err != nil {
			t.Errorf("%v; run bazel run //:generate", err)
			continue
		}
		if m.text != string(want) {
			t.Errorf("%s is not what its grammar generates; run bazel run //:generate", file)
		}
		if lintErr != nil {
			continue
		}
		if out, err := exec.Command(yanglint, file).CombinedOutput(); err != nil || len(out) > 0 {
			t.Errorf("yanglint %s: %v\n%s", file, err, out)
		}
	}
	if lintErr != nil {
		t.Skip("yanglint is not installed")
	}
}
