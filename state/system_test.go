package state

import (
	"testing"

	"github.com/uubk/gnxi-kit/v2/cli/oper/opertest"
)

func TestSystem(t *testing.T) {
	a := areaNamed(t, "system", Options{})
	tree, skipped := opertest.Read(t, a, icx6430(), nil)
	if len(skipped) > 0 {
		t.Errorf("ICX6430: skipped %q", skipped)
	}
	const ntp = "ntp-association | address=198.19.35.0 | "
	opertest.Want(t, tree, map[string]string{
		"ntp-association":       `"2 entries"`,
		ntp + "status":          `"synced"`,
		ntp + "configured":      `true`,
		ntp + "reference-clock": `"GPSa"`,
		ntp + "stratum":         `"1"`,
		ntp + "poll":            `"64"`,
		ntp + "reach":           `"377"`,
		ntp + "delay":           `"13.2270"`,
		ntp + "offset":          `"-0.3360"`,
		ntp + "dispersion":      `"2.3330"`,
		"ntp-association | address=198.19.35.4 | status": `"candidate"`,
		"session":                              `"2 entries"`,
		"session | line=console-1 | type":      `"console"`,
		"session | line=console-1 | user":      `"admin"`,
		"session | line=console-1 | own":       `false`,
		"session | line=console-1 | direction": `null`,
		"session | line=ssh-1 | type":          `"ssh"`,
		"session | line=ssh-1 | id":            `"1"`,
		"session | line=ssh-1 | direction":     `"inbound"`,
		"session | line=ssh-1 | user":          `"admin"`,
		"session | line=ssh-1 | address":       `"198.19.201.106"`,
		"session | line=ssh-1 | privilege":     `"super-user"`,
		"session | line=ssh-1 | vrf-name":      `"default"`,
		"session | line=ssh-1 | own":           `true`,
	})

	tree, skipped = opertest.Read(t, a, icx6610(), nil)
	if len(skipped) > 0 {
		t.Errorf("ICX6610: skipped %q", skipped)
	}
	opertest.Want(t, tree, map[string]string{
		"ntp-association": `"3 entries"`,
		// An address that fills its column, and a reference that is one.
		"ntp-association | address=100.100.238.196 | reference-clock": `"198.19.67.12"`,
		"ntp-association | address=100.100.238.196 | stratum":         `"2"`,
		"ntp-association | address=100.100.238.196 | offset":          `"-0.5514"`,
		"session":                         `"3 entries"`,
		"session | line=console-2 | user": `null`,
		"session | line=ssh-1 | vrf-name": `"blue"`,
		"session | line=ssh-1 | user":     `"root"`,
	})
}
