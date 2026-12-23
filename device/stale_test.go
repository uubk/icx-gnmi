package device_test

import (
	"context"
	"testing"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/cli/gnmi"
	"github.com/uubk/icx-gnmi/v2/device"
	"github.com/uubk/icx-gnmi/v2/fastiron"
)

// quiet is how long a test waits for a read that must not come.
const quiet = 200 * time.Millisecond

// Stale is answered by one read that starts after it: a change in progress
// reads the switch back anyway, and a burst of calls is one read.
func TestStale(t *testing.T) {
	const route = "ip route 192.0.2.0/24 198.51.100.9"
	cases := []struct {
		name string
		// during calls Stale this often during a change, after it this often
		// once the change is done.
		during, after int
		// reads is how many reads follow the change, at least and at most.
		min, max int
	}{
		{name: "during a change", during: 3, min: 0, max: 0},
		{name: "after a change", after: 1, min: 1, max: 1},
		{name: "a burst", after: 50, min: 1, max: 2},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := newBench(t, capture(t), device.Options{Interval: time.Hour}, nil)
			b.wait(loaded)
			before := b.sw.Reads()
			_, err := b.dev.Change(t.Context(), func(tree conf.Tree) (conf.Tree, error) {
				for range c.during {
					b.dev.Stale()
				}
				return conf.Delete(fastiron.Grammar(), tree, []conf.PathElem{{Name: "lldp"}})
			}, func(context.Context) error { return nil })
			if err != nil {
				t.Fatal(err)
			}
			// The change reads the switch before and after.
			changed := b.sw.Reads()
			if changed != before+2 {
				t.Fatalf("%d reads for the change; want 2", changed-before)
			}
			b.behind(route)
			for range c.after {
				b.dev.Stale()
			}
			if c.min > 0 {
				// The change made behind the device's back is served.
				b.wait(func(s *gnmi.Snapshot) bool {
					return s != nil && len(s.Tree["ip"].(conf.Tree)["route"].([]conf.Tree)) == 2
				})
			}
			time.Sleep(quiet)
			if n := b.sw.Reads() - changed; n < c.min || n > c.max {
				t.Errorf("%d reads after the change; want %d to %d", n, c.min, c.max)
			}
		})
	}
}

// The context of the then of a Change holds the turn only until Change
// returns: a Save with it afterwards waits for the turn and saves.
func TestChangeTurnEnds(t *testing.T) {
	b := newBench(t, capture(t), device.Options{Save: true}, nil)
	b.wait(loaded)
	var kept context.Context
	if _, err := b.dev.Change(t.Context(), func(tree conf.Tree) (conf.Tree, error) {
		return conf.Delete(fastiron.Grammar(), tree, []conf.PathElem{{Name: "lldp"}})
	}, func(ctx context.Context) error { kept = ctx; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := b.dev.Save(kept); err != nil || b.sw.Saves() != 2 {
		t.Errorf("Save after the Change: %v, %d saves; want 2", err, b.sw.Saves())
	}
}
