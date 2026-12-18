package device_test

import (
	"os"
	"strings"
	"testing"

	gpb "github.com/openconfig/gnmi/proto/gnmi"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/uubk/icx-gnmi/v2/device"
	"github.com/uubk/icx-gnmi/v2/fastiron"
)

// A switch that runs a switch image refuses what only a router image has,
// before it types a line; what both have goes through.
func TestSetImage(t *testing.T) {
	running, err := os.ReadFile("../fastiron/testdata/icx6430-switch-image.conf")
	if err != nil {
		t.Fatal(err)
	}
	version, err := os.ReadFile("../internal/conformance/testdata/icx6430-show-version.txt")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		req  *gpb.SetRequest
		// refused is part of the error of a refused Set, empty for none.
		refused string
	}{
		{"a virtual interface", &gpb.SetRequest{Update: []*gpb.Update{update("/fastiron/interface/ve[id=6]", `{}`)}}, "/interface/ve"},
		{"a router id", &gpb.SetRequest{Update: []*gpb.Update{update("/fastiron/ip/router-id", `"192.0.2.9"`)}}, "/ip/router-id"},
		{"a VLAN", &gpb.SetRequest{Update: []*gpb.Update{update("/fastiron/vlan[id=9]", `{}`)}}, ""},
	}
	b := newBench(t, string(running), device.Options{Image: fastiron.ImageOf}, func(b *bench) { b.sw.Version = string(version) })
	b.wait(loaded)
	for _, c := range cases {
		_, err := b.c.Set(t.Context(), c.req)
		switch {
		case c.refused == "" && err != nil:
			t.Errorf("%s: %v", c.name, err)
		case c.refused != "" && (status.Code(err) != codes.InvalidArgument || !strings.Contains(err.Error(), c.refused) || !strings.Contains(err.Error(), "ICX64S08030u")):
			t.Errorf("%s: %v; want InvalidArgument naming %s and the image", c.name, err, c.refused)
		}
	}
	for _, l := range b.sw.Lines() {
		if !strings.HasPrefix(l.Text, "vlan 9") && l.Text != "exit" && l.Text != "end" {
			t.Errorf("the switch received %q", l.Text)
		}
	}
}
