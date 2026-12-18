package apply_test

import (
	"context"
	"fmt"
	"io"

	"github.com/uubk/icx-gnmi/v2/apply"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

// A fake switch stands in for the one that reach.Flags.Open dials; the tree
// wanted is the JSON a gNMI Get of the configuration gave before.
func ExampleApply() {
	fake := &sim.Switch{Hostname: "ICX6430-24 Switch", RunningConfig: "vlan 99 by port\n!\nend\n", Grammar: fastiron.Grammar()}
	sw := apply.Switch{Dial: func(context.Context) (io.ReadWriteCloser, error) { return fake.Conn(sim.PrefixSSH), nil }}

	want, err := apply.Desired([]byte(`{"icx-fastiron:fastiron": {"hostname": "sw-exampleCo-a1", "vlan": [{"id": 20, "name": "exampleCo-users"}]}}`))
	if err != nil {
		fmt.Println(err)
		return
	}
	steps := map[apply.Step]string{apply.Typed: "typed", apply.Held: "read back, as wanted", apply.Saved: "saved"}
	res, err := apply.Apply(context.Background(), sw, want, apply.Options{
		Save: apply.WriteMemory,
		Progress: apply.ProgressFunc(func(e apply.Event) {
			if s, ok := steps[e.Step]; ok {
				fmt.Println(s)
			}
		}),
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, l := range fake.Lines() {
		fmt.Println(">", l.Text)
	}
	fmt.Println(res.Lines, "lines, saved:", res.Saved)
	// Output:
	// typed
	// read back, as wanted
	// saved
	// > no vlan 99
	// > vlan 20 name exampleCo-users by port
	// > exit
	// > hostname sw-exampleCo-a1
	// > end
	// 4 lines, saved: true
}
