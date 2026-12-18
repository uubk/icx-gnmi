package device

import (
	"errors"
	"strings"
	"testing"

	"github.com/uubk/icx-gnmi/v2/state"
)

func TestVersionBefore(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"10.1.00", "10.1.05", true},
		{"10.1.05", "10.1.00", false},
		{"10.1.05", "10.1.05", false},
		{"07.4.00", "10.1.00", true},
		{"10.1.9", "10.1.10", true},
		{"10.1", "10.1.00", true},
	} {
		if got := versionBefore(c.a, c.b); got != c.want {
			t.Errorf("versionBefore(%q, %q) = %t", c.a, c.b, got)
		}
	}
}

func TestPoEShows(t *testing.T) {
	for _, c := range []struct {
		shown, version string
		want           bool
	}{
		{"02.1.0", "02.1.0.b004", true},
		{"02.1.0.b004", "02.1.0.b004", true},
		{"02.1", "02.1.0.b004", true},
		{"02.1.1", "02.1.0.b004", false},
		{"02.1.0", "02.1.05", false},
		{"02.3.9.b036", "02.3.9.b035", false},
		{"", "02.1.0", false},
	} {
		if got := poeShows(c.shown, c.version); got != c.want {
			t.Errorf("poeShows(%q, %q) = %t", c.shown, c.version, got)
		}
	}
}

// What the gateway takes a model for, and what it does not know.
func TestFamilies(t *testing.T) {
	unit := func(id, boot string) state.FlashUnit {
		return state.FlashUnit{ID: id, Images: []state.FlashImage{{Name: state.FlashBoot, Version: boot}}}
	}
	boot := Package{Kind: PackageBootCode, Name: "kxz10105", Platform: "kxz", Version: "10.1.05"}
	cases := []struct {
		name string
		fw   Firmware
		// err is part of the error of fitsBootCode; empty for none.
		err string
	}{
		{name: "an ICX6450", fw: Firmware{Model: "ICX6450-24", Label: "ICX64R08030u", Units: []state.FlashUnit{unit("1", "10.1.01T310")}}},
		{name: "a stack of several platforms", fw: Firmware{Model: "ICX6450-24", Label: "ICX64R08030u", Units: []state.FlashUnit{unit("1", "10.1.01T310"), unit("2", "10.1.00T7f5")}},
			err: "unit 2 shows the boot code 10.1.00T7f5, and that of a ICX64 ends in T310"},
		{name: "a unit without boot code", fw: Firmware{Model: "ICX6450-24", Label: "ICX64R08030u", Units: []state.FlashUnit{{ID: "1"}}}, err: "tells no boot code of unit 1"},
		{name: "no unit", fw: Firmware{Model: "ICX6450-24", Label: "ICX64R08030u"}, err: "tells of no unit"},
		{name: "a model the gateway does not know", fw: Firmware{Model: "ICX7450-24", Label: "SPR08030u", Units: []state.FlashUnit{unit("1", "10.1.05T215")}}, err: `no boot code and no firmware of the model "ICX7450-24"`},
		{name: "no model", fw: Firmware{Label: "ICX64R08030u", Units: []state.FlashUnit{unit("1", "10.1.01T310")}}, err: `of the model ""`},
		{name: "software of another platform than the model", fw: Firmware{Model: "ICX6450-24", Label: "FCXR08030u", Units: []state.FlashUnit{unit("1", "10.1.01T310")}}, err: "no image of ICX64"},
	}
	for _, c := range cases {
		err := c.fw.fitsBootCode(boot)
		if c.err == "" && err != nil || c.err != "" && (!errors.Is(err, ErrIncompatible) || !strings.Contains(err.Error(), c.err)) {
			t.Errorf("%s: %v; want %q", c.name, err, c.err)
		}
	}
	for model, want := range map[string]string{
		"ICX6430-24P": "icx64xx", "ICX6450-48P": "icx64xx", "ICX6450-C12-PD": "icx64xxc12", "ICX6430-C12": "", "ICX6610-48P": "fcx", "FCX648S-HPOE": "fcx",
	} {
		fam, ok := familyOf(model)
		if got := fam.firmwareFor(model); !ok || got != want {
			t.Errorf("the PoE firmware of the %s is named after %q, %t; want %q", model, got, ok, want)
		}
	}
	// A router image on an ICX6430 is none, acknowledged or not.
	fw := Firmware{Model: "ICX6430-24", Label: "ICX64S08030u", Units: []state.FlashUnit{unit("1", "10.1.05T310")}}
	router := Package{Kind: PackageImage, Name: "ICX64R08030u", Platform: "ICX64", Router: true, Release: "08030"}
	if err := fw.admitsImage(router, Acks()); !errors.Is(err, ErrIncompatible) || !strings.Contains(err.Error(), "does not run") {
		t.Errorf("a router image on an ICX6430: %v", err)
	}
	fw.Model = "ICX6450-24"
	if err := fw.admitsImage(router, []Ack{AckKind}); err != nil {
		t.Errorf("a router image on an ICX6450: %v", err)
	}
}
