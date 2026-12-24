package state_test

import (
	"os"
	"os/exec"
	"testing"

	"strings"

	"github.com/uubk/icx-gnmi/v2/state"
)

// The committed YANG module of every area is what its schema generates,
// and valid.
func TestGeneratedCurrent(t *testing.T) {
	yanglint, lintErr := exec.LookPath("yanglint")
	for _, a := range state.Areas(state.Options{}) {
		file := "../yang/" + a.Module + ".yang"
		want, err := os.ReadFile(file)
		if err != nil {
			t.Errorf("%v; run bazel run //:generate", err)
			continue
		}
		var got strings.Builder
		if err := a.YANG(&got); err != nil {
			t.Fatal(err)
		}
		if got.String() != string(want) {
			t.Errorf("%s is not what the schema generates; run bazel run //:generate", file)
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
