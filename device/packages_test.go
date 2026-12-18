package device_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/uubk/icx-gnmi/v2/device"
	"github.com/uubk/icx-gnmi/v2/sim"
)

func TestParsePackage(t *testing.T) {
	cases := []struct {
		file string
		want device.Package
		// err is part of the error; empty for none.
		err string
	}{
		{file: "ICX64S08030u.bin", want: device.Package{Kind: device.PackageImage, Name: "ICX64S08030u", Platform: "ICX64", Release: "08030"}},
		{file: "ICX6610-FCX/FCXR08030u.bin", want: device.Package{Kind: device.PackageImage, Name: "FCXR08030u", Platform: "FCX", Router: true, Release: "08030"}},
		{file: "fcxs07400e", want: device.Package{Kind: device.PackageImage, Name: "fcxs07400e", Platform: "FCX", Release: "07400"}},
		{file: "kxz10105.bin", want: device.Package{Kind: device.PackageBootCode, Name: "kxz10105", Platform: "kxz", Version: "10.1.05"}},
		{file: "Boot/GRZ10100.BIN", want: device.Package{Kind: device.PackageBootCode, Name: "grz10100", Platform: "grz", Version: "10.1.00"}},
		{file: "icx64xx_poeplus_02.1.0.b004.fw", want: device.Package{Kind: device.PackagePoE, Name: "icx64xx_poeplus_02.1.0.b004", Platform: "icx64xx", Version: "02.1.0.b004"}},
		{file: "icx64xxc12_poeplus_02.03.09", want: device.Package{Kind: device.PackagePoE, Name: "icx64xxc12_poeplus_02.03.09", Platform: "icx64xxc12", Version: "02.03.09"}},
		{file: "fsx_poe_06.0.6.fw", want: device.Package{Kind: device.PackagePoE, Name: "fsx_poe_06.0.6", Platform: "fsx", Version: "06.0.6"}},
		{file: "08.0.30v", err: "does not tell what it is"},
		{file: "", err: "does not tell what it is"},
		{file: "image.bin", err: "does not tell what it is"},
		{file: "fxz08001b007.bin", err: "does not tell what it is"},
		{file: "kxz10105.fw", err: "whose file ends in .bin"},
		{file: "ICX64S08030u.fw", err: "whose file ends in .bin"},
		{file: "icx64xx_poeplus_02.1.0.b004.bin", err: "whose file ends in .fw"},
	}
	for _, c := range cases {
		got, err := device.ParsePackage(c.file)
		switch {
		case c.err == "" && (err != nil || got != c.want):
			t.Errorf("ParsePackage(%q) = %+v, %v; want %+v", c.file, got, err, c.want)
		case c.err != "" && (!errors.Is(err, device.ErrIncompatible) || !strings.Contains(err.Error(), c.err)):
			t.Errorf("ParsePackage(%q) = %v; want %q", c.file, err, c.err)
		}
	}
	if got := (device.Package{Kind: device.PackagePoE, Name: "fcx_poeplus_02.1.0.b004"}).File(); got != "fcx_poeplus_02.1.0.b004.fw" {
		t.Errorf("File() = %q", got)
	}
}

// What a stack of two ICX6610 takes, by the software it runs, the boot code
// it holds and what the request acknowledges.
func TestAdmit(t *testing.T) {
	const (
		// The switch runs FCXR08030u with the boot code 10.1.00 unless a
		// case says otherwise.
		older     = "FCXR08020b"
		olderBoot = "07.4.00T7f5"
		newerBoot = "10.1.05T7f5"
	)
	cases := []struct {
		name string
		file string
		acks []device.Ack
		unit string
		// runs and boot are the software and the boot code of the switch,
		// poe the PoE firmware of its units.
		runs, boot string
		poe        map[string]string
		// held and err are parts of what Admit tells; refused is the
		// error an err is.
		held, err string
		refused   error
	}{
		{name: "an image of the release", file: "FCXR08030v"},
		{name: "in lower case", file: "fcxr08030v.bin"},
		{name: "an image a flash holds", file: "FCXR08030r", held: "the secondary flash holds FCXR08030r already"},
		{name: "another platform", file: "ICX64S08030v", err: "an image for ICX64", refused: device.ErrIncompatible},
		{name: "another platform acknowledged", file: "ICX64S08030v", acks: device.Acks(), err: "an image for ICX64", refused: device.ErrIncompatible},
		{name: "the other kind", file: "FCXS08030v", err: `other kind of image (router or switch), which speaks another configuration, and the switch (ICX6610-48) runs FCXR08030u; a request that means it acknowledges "image-kind"`, refused: device.ErrNotAcknowledged},
		{name: "the other kind acknowledged", file: "FCXS08030v", acks: []device.Ack{device.AckKind}},
		{name: "the other kind of another release", file: "FCXS08020b", acks: []device.Ack{device.AckKind}, err: `acknowledges "release"`, refused: device.ErrNotAcknowledged},
		{name: "an older release", file: "FCXR08020b", err: "is of release 08020", refused: device.ErrNotAcknowledged},
		{name: "an older release acknowledged", file: "FCXR08020b", acks: []device.Ack{device.AckRelease}},
		{name: "a release before 08.0.00", file: "FCXR07400e", acks: device.Acks(), err: "before 08.0.00", refused: device.ErrIncompatible},
		{name: "a newer release", file: "FCXR08040", err: "is of release 08040", refused: device.ErrNotAcknowledged},
		{name: "a newer release the gateway does not know", file: "FCXR08040", acks: device.Acks(), err: "does not know the boot code release 08040 runs with", refused: device.ErrIncompatible},
		{name: "a release its boot code is too old for", file: "FCXR08030u", acks: device.Acks(), runs: older, boot: olderBoot,
			err: "release 08030 runs with the boot code 10.1.00, and unit 1 holds 07.4.00: install grz10100.bin first", refused: device.ErrIncompatible},
		{name: "a release its boot code serves", file: "FCXR08030u", acks: []device.Ack{device.AckRelease}, runs: older},
		{name: "an image for a unit", file: "FCXR08030v", unit: "1", err: "a unit is named for PoE firmware alone", refused: device.ErrIncompatible},

		{name: "the boot code it holds", file: "grz10100.bin", held: "every unit holds the boot code 10.1.00 already"},
		{name: "boot code not acknowledged", file: "grz10100", boot: newerBoot, err: `does not start with a bad one; a request that means it acknowledges "boot-code"`, refused: device.ErrNotAcknowledged},
		{name: "boot code under another acknowledgement", file: "grz10100", boot: newerBoot, acks: []device.Ack{device.AckRelease, device.AckKind, device.AckPoE}, err: `acknowledges "boot-code"`, refused: device.ErrNotAcknowledged},
		{name: "boot code acknowledged", file: "grz10100", boot: newerBoot, acks: []device.Ack{device.AckBootCode}},
		{name: "boot code of another platform", file: "kxz10105", acks: device.Acks(), err: "no boot code of the ICX6610-48, whose is named grzxxxxx.bin", refused: device.ErrIncompatible},
		{name: "boot code the gateway does not know", file: "grz10105", acks: device.Acks(), err: "knows no release of FCX that runs with the boot code 10.1.05", refused: device.ErrIncompatible},
		{name: "boot code before an upgrade", file: "grz10100", acks: device.Acks(), runs: older, boot: olderBoot},
		{name: "boot code older than the one of a release unknown", file: "grz10100", acks: device.Acks(), runs: older, boot: newerBoot,
			err: "does not know the boot code release 08020 needs, which the switch runs, and loads none older than the 10.1.05 unit 1 holds", refused: device.ErrIncompatible},
		{name: "boot code for a unit", file: "grz10100", boot: newerBoot, acks: device.Acks(), unit: "2", err: "a unit is named for PoE firmware alone", refused: device.ErrIncompatible},

		{name: "PoE firmware for no unit of a stack", file: "fcx_poeplus_02.1.0.b004.fw", acks: device.Acks(), err: "has the units 1, 2: the request names one", refused: device.ErrIncompatible},
		{name: "PoE firmware for a unit it has not", file: "fcx_poeplus_02.1.0.b004.fw", acks: device.Acks(), unit: "3", err: `no unit "3"`, refused: device.ErrIncompatible},
		{name: "PoE firmware for a unit without PoE", file: "fcx_poeplus_02.1.0.b004.fw", acks: device.Acks(), unit: "2", poe: map[string]string{"1": "02.1.0"},
			err: "tells of no PoE firmware in unit 2", refused: device.ErrIncompatible},
		{name: "the PoE firmware it runs", file: "fcx_poeplus_02.1.0.b004.fw", unit: "1", poe: map[string]string{"1": "02.1.0"}, held: "unit 1 runs the firmware 02.1.0 already"},
		{name: "PoE firmware not acknowledged", file: "fcx_poeplus_02.1.0.b004.fw", unit: "1", poe: map[string]string{"1": "02.0.9"}, acks: []device.Ack{device.AckBootCode},
			err: `replaces the PoE firmware 02.0.9 of unit 1, which powers no port meanwhile; a request that means it acknowledges "poe-firmware"`, refused: device.ErrNotAcknowledged},
		{name: "PoE firmware acknowledged", file: "fcx_poeplus_02.1.0.b004.fw", unit: "1", poe: map[string]string{"1": "02.0.9"}, acks: []device.Ack{device.AckPoE}},
		{name: "PoE firmware of another product", file: "icx64xx_poeplus_02.1.0.b004.fw", unit: "1", poe: map[string]string{"1": "02.0.9"}, acks: device.Acks(),
			err: "no PoE firmware of the ICX6610-48, whose is named fcx_poeplus_x.fw", refused: device.ErrIncompatible},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := flashBench(t, device.Options{}, func(f *sim.Flash) {
				f.Boot, f.PoE = c.boot, c.poe
				if c.runs != "" {
					f.Primary.Label = c.runs
				}
			})
			req := request(t, c.file, c.acks...)
			req.Unit = c.unit
			held, err := b.dev.Admit(t.Context(), req)
			switch {
			case c.err == "" && (err != nil || !strings.Contains(held, c.held) || held != "" && c.held == ""):
				t.Errorf("Admit = %q, %v; want %q", held, err, c.held)
			case c.err != "" && (!errors.Is(err, c.refused) || !strings.Contains(err.Error(), c.err)):
				t.Errorf("Admit = %q, %v; want %v with %q", held, err, c.refused, c.err)
			}
		})
	}
}

// Boot code goes to the boot flash and is there once every unit shows its
// version; a file that is not what its name says shows otherwise.
func TestInstallBootCode(t *testing.T) {
	opts := device.Options{FlashPoll: 5 * time.Millisecond, FlashWait: 5 * time.Second}
	newer := func(f *sim.Flash) { f.Boot = "10.1.05T7f5" }
	boot := request(t, "grz10100.bin", device.AckBootCode)
	t.Run("installed", func(t *testing.T) {
		b := flashBench(t, opts, newer)
		var sent int64
		done, err := b.dev.Install(t.Context(), boot, sim.BootCode("grz10100", "10.1.00T7f5", 3000), func(n int64) { sent = n })
		if err != nil || done.Version != "10.1.00T7f5" || !slices.Equal(done.Units, []string{"1", "2"}) || done.Flash != "" || sent != 3000 {
			t.Fatalf("Install: %+v, %v; %d bytes sent", done, err, sent)
		}
		if got, _ := b.sw.BootState(); got != "10.1.00T7f5" {
			t.Errorf("the switch holds the boot code %s", got)
		}
		primary, secondary, _ := b.sw.FlashState()
		if primary.Label != "FCXR08030u" || secondary.Label != "FCXR08030r" || len(b.sw.Lines()) != 0 || b.sw.Saves() != 0 || typedCount(b.sw, "reload") != 0 {
			t.Errorf("the code flashes hold %+v and %+v; the switch took %v", primary, secondary, b.sw.Lines())
		}
		// Once more, nothing is copied.
		if done, err := b.dev.Install(t.Context(), boot, sim.BootCode("grz10100", "10.1.00T7f5", 3000), nil); err != nil || done.Already == "" {
			t.Errorf("Install of the boot code it holds: %+v, %v", done, err)
		}
	})
	t.Run("not acknowledged", func(t *testing.T) {
		b := flashBench(t, opts, newer)
		_, err := b.dev.Install(t.Context(), request(t, "grz10100.bin"), sim.BootCode("grz10100", "10.1.00T7f5", 3000), nil)
		if got, _ := b.sw.BootState(); !errors.Is(err, device.ErrNotAcknowledged) || got != "10.1.05T7f5" {
			t.Errorf("Install: %v; the switch holds %s", err, got)
		}
	})
	t.Run("another boot code than it says", func(t *testing.T) {
		b := flashBench(t, opts, newer)
		_, err := b.dev.Install(t.Context(), boot, sim.BootCode("grz10100", "10.1.04T7f5", 3000), nil)
		if !errors.Is(err, device.ErrIncompatible) || !strings.Contains(err.Error(), "now holds the boot code 10.1.04T7f5, not 10.1.00") {
			t.Errorf("Install: %v", err)
		}
	})
	t.Run("an image under its name", func(t *testing.T) {
		b := flashBench(t, opts, newer)
		_, err := b.dev.Install(t.Context(), boot, sim.Image("FCXR08030v", "08.0.30vT7f3", 3<<20), nil)
		if got, _ := b.sw.BootState(); !errors.Is(err, device.ErrTooLarge) || got != "10.1.05T7f5" {
			t.Errorf("Install of 3 MB as boot code: %v; the switch holds %s", err, got)
		}
		_, err = b.dev.Install(t.Context(), boot, sim.Image("FCXR08030v", "08.0.30vT7f3", 3000), nil)
		if got, _ := b.sw.BootState(); err == nil || !strings.Contains(err.Error(), "File type check failed") || !strings.Contains(err.Error(), "do not reload") || got != "10.1.05T7f5" {
			t.Errorf("Install of an image as boot code: %v; the switch holds %s", err, got)
		}
	})
	t.Run("never shown", func(t *testing.T) {
		b := flashBench(t, device.Options{FlashPoll: 5 * time.Millisecond, FlashWait: 300 * time.Millisecond}, newer)
		// The switch takes the file and goes on showing the boot code of before.
		b.sw.Responses = map[string]sim.Response{"show flash": {Output: "Stack unit 1:\n  Compressed Boot-Monitor Image size = 370695, Version:10.1.05T7f5\n"}}
		if _, err := b.dev.Install(t.Context(), boot, sim.BootCode("grz10100", "10.1.00T7f5", 3000), nil); !errors.Is(err, device.ErrNotShown) {
			t.Errorf("Install: %v; want ErrNotShown", err)
		}
	})
}

// PoE firmware goes to one unit, which programs it for a while.
func TestInstallPoE(t *testing.T) {
	opts := device.Options{FlashPoll: 5 * time.Millisecond, PoEWait: 5 * time.Second}
	old := func(f *sim.Flash) {
		f.PoE, f.PoEProduct, f.Programs = map[string]string{"1": "02.0.9", "2": "02.0.9"}, "fcx", 3
	}
	req := request(t, "fcx_poeplus_02.1.0.b004.fw", device.AckPoE)
	req.Unit = "2"
	t.Run("installed", func(t *testing.T) {
		b := flashBench(t, opts, old)
		done, err := b.dev.Install(t.Context(), req, sim.PoEFirmware("fcx", "02.1.0", 2000), nil)
		if err != nil || done.Version != "02.1.0" || !slices.Equal(done.Units, []string{"2"}) {
			t.Fatalf("Install: %+v, %v", done, err)
		}
		if _, poe := b.sw.BootState(); poe["1"] != "02.0.9" || poe["2"] != "02.1.0" {
			t.Errorf("the units run %v", poe)
		}
		if n := typedCount(b.sw, "show inline power detail"); n < 5 {
			t.Errorf("the switch was asked %d times for its PoE firmware", n)
		}
	})
	t.Run("of another product", func(t *testing.T) {
		b := flashBench(t, opts, old)
		_, err := b.dev.Install(t.Context(), req, sim.PoEFirmware("icx64xx", "02.1.0", 2000), nil)
		if _, poe := b.sw.BootState(); err == nil || !strings.Contains(err.Error(), "File type check failed") || poe["2"] != "02.0.9" {
			t.Errorf("Install: %v; the units run %v", err, poe)
		}
	})
	t.Run("never programmed", func(t *testing.T) {
		b := flashBench(t, device.Options{FlashPoll: 5 * time.Millisecond, PoEWait: 300 * time.Millisecond}, func(f *sim.Flash) {
			old(f)
			f.Programs = 1 << 20
		})
		if _, err := b.dev.Install(t.Context(), req, sim.PoEFirmware("fcx", "02.1.0", 2000), nil); !errors.Is(err, device.ErrNotShown) {
			t.Errorf("Install: %v; want ErrNotShown", err)
		}
	})
}
