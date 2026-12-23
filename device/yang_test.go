package device_test

import (
	"os"
	"testing"

	core "github.com/uubk/gnxi-kit/v2/cli/device"
	"github.com/uubk/icx-gnmi/v2/device"
	"github.com/uubk/icx-gnmi/v2/fastiron"
)

// The module under yang/ is the one the state tree is served as.
func TestStateModuleIsCurrent(t *testing.T) {
	const file = "../yang/icx-gnmi-state.yang"
	text, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if string(text) != core.StateYANG(device.StateModule(), fastiron.YANGModule().Name) {
		t.Errorf("%s is not the state module of the gateway", file)
	}
}
