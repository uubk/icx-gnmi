package state

import (
	"errors"
	"testing"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/oper"
	"github.com/uubk/gnxi-kit/v2/cli/oper/opertest"
)

func TestVLANs(t *testing.T) {
	a := areaNamed(t, "vlans", Options{})
	for _, c := range []struct {
		q    *fixtures
		want map[string]string
	}{
		{icx6430(), map[string]string{
			"total": `"9"`, "maximum": `"64"`, "vlan": `"9 entries"`,
			"vlan | id=1 | name":          `"DEFAULT-VLAN"`,
			"vlan | id=1 | untagged":      `["1/2/1","1/2/2"]`,
			"vlan | id=1 | tagged":        `null`,
			"vlan | id=1 | dual-mode":     `["1/3/1","1/3/2"]`,
			"vlan | id=1 | spanning-tree": `true`,
			"vlan | id=1 | monitoring":    `false`,
			"vlan | id=1 | priority":      `"0"`,
			"vlan | id=2 | name":          `null`,
			"vlan | id=2 | tagged":        `["1/1/1","1/3/1","1/3/2"]`,
			"vlan | id=2 | untagged":      `["1/1/2"]`,
			"vlan | id=3 | untagged":      `["1/1/5","1/1/6","1/1/10"]`,
			"vlan | id=7 | dual-mode":     `["1/1/1"]`,
			"vlan | id=7 | untagged":      `null`,
			"vlan | id=4080 | tagged":     `["1/3/1","1/3/2"]`,
		}},
		// The untagged ports of a module fill four lines.
		{icx6610(), map[string]string{
			"total": `"3"`, "vlan": `"3 entries"`,
			"vlan | id=1 | untagged":    `["1/2/7","1/2/8","1/2/9","1/2/10","1/3/6","1/3/7","2/2/7","2/2/8","2/2/9","2/2/10","2/3/6","2/3/7","2/3/8"]`,
			"vlan | id=1242 | tagged":   `["1/1/2","1/1/48","1/3/1","1/3/2","1/3/3","1/3/4","1/3/5","1/3/8","2/1/2","2/1/48","2/3/1","2/3/2","2/3/3","2/3/4","2/3/5"]`,
			"vlan | id=1242 | untagged": `null`,
		}},
	} {
		tree, skipped := opertest.Read(t, a, c.q, nil)
		if len(skipped) > 0 {
			t.Errorf("%s: skipped %q", c.q.model, skipped)
		}
		opertest.Want(t, tree, c.want)
		if c.q.model == "icx6610" {
			if ports := opertest.At(tree, "vlan", "id=1243", "untagged").([]string); len(ports) != 92 || ports[45] != "1/1/47" || ports[91] != "2/1/47" {
				t.Errorf("VLAN 1243 has %d untagged ports: %q", len(ports), ports)
			}
		}
	}
}

func TestSTP(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	a := areaNamed(t, "stp", Options{Now: func() time.Time { return now }})

	// The ICX6430 runs 802.1W in eight VLANs and 802.1D in one.
	tree, skipped := opertest.Read(t, a, icx6430(), nil)
	if len(skipped) > 0 {
		t.Errorf("ICX6430: skipped %q", skipped)
	}
	const up, own = "vlan | id=1 | port | name=1/3/1 | ", "800002e0520000cf"
	opertest.Want(t, tree, map[string]string{
		"vlan":                                                     `"9 entries"`,
		"vlan | id=1 | protocol":                                   `"802.1W"`,
		"vlan | id=1 | bridge-id":                                  `"` + own + `"`,
		"vlan | id=1 | root-id":                                    `"700002e052000033"`,
		"vlan | id=1 | root":                                       `false`,
		"vlan | id=1 | root-port":                                  `"1/3/1"`,
		"vlan | id=1 | root-cost":                                  `"22000"`,
		"vlan | id=1 | designated-bridge":                          `"900002e05200002f"`,
		"vlan | id=1 | max-age":                                    `"20"`,
		"vlan | id=1 | hello-time":                                 `"2"`,
		"vlan | id=1 | forward-delay":                              `"15"`,
		"vlan | id=1 | topology-changes":                           `null`,
		"vlan | id=1 | port":                                       `"4 entries"`,
		up + "role":                                                `"root"`,
		up + "state":                                               `"forwarding"`,
		up + "priority":                                            `"128"`,
		up + "path-cost":                                           `"20000"`,
		up + "designated-cost":                                     `"2000"`,
		up + "designated-bridge":                                   `"900002e05200002f"`,
		up + "point-to-point":                                      `false`,
		up + "edge":                                                `false`,
		up + "forward-transitions":                                 `null`,
		"vlan | id=2 | root":                                       `true`,
		"vlan | id=2 | root-port":                                  `null`,
		"vlan | id=2 | root-id":                                    `"` + own + `"`,
		"vlan | id=2 | port | name=1/1/1 | role":                   `"designated"`,
		"vlan | id=2 | port | name=1/1/1 | path-cost":              `"200000"`,
		"vlan | id=2 | port | name=1/3/2 | role":                   `"disabled"`,
		"vlan | id=4080 | protocol":                                `"802.1D"`,
		"vlan | id=4080 | bridge-id":                               `"` + own + `"`,
		"vlan | id=4080 | root":                                    `true`,
		"vlan | id=4080 | topology-changes":                        `"3"`,
		"vlan | id=4080 | topology-change-epoch":                   `"1799702403"`,
		"vlan | id=4080 | max-age":                                 `"20"`,
		"vlan | id=4080 | port":                                    `"2 entries"`,
		"vlan | id=4080 | port | name=1/3/1 | state":               `"forwarding"`,
		"vlan | id=4080 | port | name=1/3/1 | priority":            `"128"`,
		"vlan | id=4080 | port | name=1/3/1 | path-cost":           `"4"`,
		"vlan | id=4080 | port | name=1/3/1 | forward-transitions": `"3"`,
		"vlan | id=4080 | port | name=1/3/1 | designated-root":     `"` + own + `"`,
		"vlan | id=4080 | port | name=1/3/1 | role":                `null`,
		"vlan | id=4080 | port | name=1/3/2 | state":               `"disabled"`,
	})

	// The stack runs the draft of 802.1W in its three VLANs.
	tree, skipped = opertest.Read(t, a, icx6610(), nil)
	if len(skipped) > 0 {
		t.Errorf("ICX6610: skipped %q", skipped)
	}
	opertest.Want(t, tree, map[string]string{
		"vlan":                                                     `"3 entries"`,
		"vlan | id=1 | protocol":                                   `"802.1W/D3"`,
		"vlan | id=1 | port":                                       `"13 entries"`,
		"vlan | id=1 | topology-changes":                           `"0"`,
		"vlan | id=1242 | root":                                    `true`,
		"vlan | id=1242 | bridge-id":                               `"800002e05200004a"`,
		"vlan | id=1242 | topology-changes":                        `"24"`,
		"vlan | id=1242 | topology-change-epoch":                   `"1799414055"`,
		"vlan | id=1242 | port":                                    `"15 entries"`,
		"vlan | id=1242 | port | name=1/3/3 | forward-transitions": `"6"`,
		"vlan | id=1242 | port | name=1/3/3 | path-cost":           `"2"`,
		"vlan | id=1242 | port | name=1/3/5 | state":               `"disabled"`,
		"vlan | id=1243 | port":                                    `"107 entries"`,
	})

	// A poll later the topology changed when it did.
	now = now.Add(2 * time.Second)
	next, _ := opertest.Read(t, a, icx6610(), tree)
	opertest.Want(t, next, map[string]string{"vlan | id=1242 | topology-change-epoch": `"1799414055"`})
	now = now.Add(time.Hour)
	next, _ = opertest.Read(t, a, icx6610(), next)
	opertest.Want(t, next, map[string]string{"vlan | id=1242 | topology-change-epoch": `"1799417657"`})
}

func TestMulticast(t *testing.T) {
	a := areaNamed(t, "multicast", Options{})
	if _, _, err := a.Read(t.Context(), icx6610(), nil); !errors.Is(err, oper.ErrUnconfigured) {
		t.Errorf("ICX6610 without IGMP snooping: %v", err)
	}
	tree, skipped := opertest.Read(t, a, icx6430(), nil)
	if len(skipped) > 0 {
		t.Errorf("skipped %q", skipped)
	}
	const g = "vlan | id=3 | group | address=224.0.1.187 | "
	opertest.Want(t, tree, map[string]string{
		"vlan":                      `"5 entries"`,
		"vlan | id=3 | groups":      `"2"`,
		"vlan | id=3 | group-ports": `"2"`,
		"vlan | id=3 | group":       `"2 entries"`,
		g + "port":                  `"1/3/1"`,
		g + "static":                `false`,
		g + "querier":               `true`,
		g + "mode":                  `"exclude"`,
		g + "sources":               `"0"`,
		"vlan | id=5 | group | address=239.255.255.250 | port": `"1/1/3"`,
		"vlan | id=6 | group": `"2 entries"`,
	})
}

func TestLoopDetection(t *testing.T) {
	a := areaNamed(t, "loop-detection", Options{})
	if _, _, err := a.Read(t.Context(), icx6610(), nil); !errors.Is(err, oper.ErrUnconfigured) {
		t.Errorf("ICX6610 without loop detection: %v", err)
	}
	tree, skipped := opertest.Read(t, a, icx6430(), nil)
	if len(skipped) > 0 {
		t.Errorf("skipped %q", skipped)
	}
	opertest.Want(t, tree, map[string]string{
		"interval":                              `"1000"`,
		"entry":                                 `"15 entries"`,
		"entry | name=1/1/1 | status":           `"tagged, UP"`,
		"entry | name=1/1/1 | error-disables":   `"0"`,
		"entry | name=1/1/1 | sent-packets":     `"7304436"`,
		"entry | name=1/1/1 | received-packets": `"0"`,
		"entry | name=1/1/2 | status":           `"untag, FORWARDING"`,
		"entry | name=1/1/9 | status":           `"untag, DISABLED"`,
		"entry | name=1/1/9 | sent-packets":     `"65781"`,
		"entry | name=1/3/2 | status":           `"tagged, DISABLED"`,
	})
}
