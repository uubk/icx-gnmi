package main

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/uubk/icx-gnmi/v2/apply"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

func TestRestore(t *testing.T) {
	fake := &sim.Switch{Hostname: "sw", RunningConfig: "vlan 99 by port\n!\nend\n", Grammar: fastiron.Grammar()}
	sw := apply.Switch{Dial: func(context.Context) (io.ReadWriteCloser, error) { return fake.Conn(sim.PrefixSSH), nil }}
	var out strings.Builder
	if err := restore(t.Context(), sw, []byte(`{"icx-fastiron:fastiron": {"hostname": "sw-exampleCo-a1"}}`), true, &out); err != nil {
		t.Fatal(err)
	}
	if got, want := out.String(), "2 lines typed\nthe switch holds the configuration\nsaved\n"; got != want {
		t.Errorf("output %q; want %q", got, want)
	}
	if fake.Saves() != 1 || !strings.Contains(fake.Saved(), "hostname sw-exampleCo-a1") || strings.Contains(fake.Saved(), "vlan 99") {
		t.Errorf("%d saves of:\n%s", fake.Saves(), fake.Saved())
	}
}
