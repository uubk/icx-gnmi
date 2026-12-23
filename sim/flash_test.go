package sim_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
	"github.com/uubk/icx-gnmi/v2/state"
)

// A reload boots the flash it names, else the one the saved boot preference
// names, else the primary, and the other one where that does not start; the
// switch then tells of the software it runs.
func TestReloadBootsAFlash(t *testing.T) {
	const version = "    UNIT 1: compiled on Apr 23 2020 at 10:57:26 labeled as ICX64S08030u\n\t\t(4096 bytes) from Primary ICX64S08030u.bin\n        SW: Version 08.0.30uT311 \n"
	cases := []struct {
		name string
		// config are the lines typed in config mode, saved with save.
		config []string
		save   bool
		// reload is the command that schedules the reload.
		reload     string
		unbootable []string
		empty      bool
		want       string
	}{
		{name: "the default", reload: "reload after 00:00:01", want: sim.FlashPrimary},
		{name: "the flash the reload names", reload: "reload after 00:00:01 secondary", want: sim.FlashSecondary},
		{name: "the preference saved", config: []string{"boot system flash secondary"}, save: true, reload: "reload after 00:00:01", want: sim.FlashSecondary},
		{name: "a preference that is not saved", config: []string{"boot system flash secondary"}, reload: "reload after 00:00:01", want: sim.FlashPrimary},
		{name: "a preference removed", config: []string{"boot system flash secondary", "no boot system flash secondary"}, save: true, reload: "reload after 00:00:01", want: sim.FlashPrimary},
		{name: "the reload over the preference", config: []string{"boot system flash secondary"}, save: true, reload: "reload after 00:00:01 primary", want: sim.FlashPrimary},
		{name: "a flash that does not start", reload: "reload after 00:00:01 secondary", unbootable: []string{sim.FlashSecondary}, want: sim.FlashPrimary},
		{name: "an empty flash", reload: "reload after 00:00:01 secondary", empty: true, want: sim.FlashPrimary},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sw := &sim.Switch{Hostname: "sw", Version: version, Booted: time.Now().Add(-time.Hour), Flash: &sim.Flash{
				Primary:    sim.FlashImage{Label: "ICX64S08030u", Version: "08.0.30uT311", Size: 4096},
				Secondary:  sim.FlashImage{Label: "ICX64S08030v", Version: "08.0.30vT311", Size: 5000},
				Unbootable: c.unbootable,
			}}
			if c.empty {
				sw.Flash.Secondary = sim.FlashImage{}
			}
			ctx := t.Context()
			s, err := session.New(ctx, sw.Conn(sim.PrefixSSH), session.Options{Dialect: fastiron.Dialect()})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if len(c.config) > 0 {
				if err := s.EnterConfig(ctx); err != nil {
					t.Fatal(err)
				}
				var lines []session.Line
				for _, l := range c.config {
					lines = append(lines, session.Line{Text: l})
				}
				if _, err := s.Configure(ctx, lines); err != nil {
					t.Fatal(err)
				}
				if err := s.ExitConfig(ctx); err != nil {
					t.Fatal(err)
				}
			}
			if c.save {
				if err := s.WriteMemory(ctx); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := s.Exec(ctx, c.reload); err != nil {
				t.Fatal(err)
			}
			if !sw.Fire() {
				t.Fatal("no reload is scheduled")
			}
			if _, _, booted := sw.FlashState(); booted != c.want {
				t.Errorf("the switch booted its %s flash; want %s", booted, c.want)
			}
			s2, err := session.New(ctx, sw.Conn(sim.PrefixSSH), session.Options{Dialect: fastiron.Dialect()})
			if err != nil {
				t.Fatal(err)
			}
			defer s2.Close()
			text, _, err := s2.Version(ctx)
			label, from := "ICX64S08030u", "from Primary ICX64S08030u.bin"
			if c.want == sim.FlashSecondary {
				label, from = "ICX64S08030v", "from Secondary ICX64S08030v.bin"
			}
			if err != nil || !strings.Contains(text, "labeled as "+label) || !strings.Contains(text, from) {
				t.Errorf("show version: %v\n%s", err, text)
			}
			boot, err := s2.Exec(ctx, "show boot-preference")
			saved := c.save && len(c.config) == 1
			if err != nil || strings.Contains(boot, "Use Default") == saved || strings.Contains(boot, "(Configured):\n\tBoot system flash secondary") != saved {
				t.Errorf("show boot-preference: %v\n%s", err, boot)
			}
		})
	}
}

// The switch starts an image only with the boot code its release needs,
// takes boot code and PoE firmware by SCP where they are its own, and comes
// back as the kind of image it boots.
func TestBootCodeAndKind(t *testing.T) {
	const version = "    UNIT 1: compiled on Apr 23 2020 at 10:57:26 labeled as ICX64S08020b\n\t\t(4096 bytes) from Primary ICX64S08020b.bin\n        SW: Version 08.0.20bT311 \n" +
		"  Boot-Monitor Image size = 774980, Version:10.1.01T310 (kxz10101)\n  HW: Stackable ICX6450-24P\n"
	sw := &sim.Switch{Hostname: "sw", Version: version, Booted: time.Now().Add(-time.Hour), Grammar: fastiron.Grammar(), Image: conf.SwitchImage,
		RunningConfig: "hostname sw\n!\nip default-gateway 192.0.2.1\n!\nend\n",
		Flash: &sim.Flash{
			Primary:   sim.FlashImage{Label: "ICX64S08020b", Version: "08.0.20bT311", Size: 4096},
			Secondary: sim.FlashImage{Label: "ICX64R08030u", Version: "08.0.30uT313", Size: 5000},
			Boot:      "10.1.01T310", BootNeeds: map[string]string{"08030": "10.1.05"},
			PoE: map[string]string{"1": "02.0.9"}, PoEProduct: "icx64xx",
		}}
	srv, err := sw.ListenSSH(sim.SSHOptions{User: "admin", Password: "pw"})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	ctx := t.Context()
	target := session.SSH{Addr: srv.Addr(), User: "admin", Auth: session.PasswordAuth("pw"), HostKey: ssh.FixedHostKey(srv.HostKey())}
	copyTo := func(remote, name string, data []byte) error {
		return session.SCP(ctx, target, session.Upload{Remote: remote, Name: name, Size: int64(len(data)), Data: bytes.NewReader(data)})
	}
	reload := func() string {
		s, err := session.New(ctx, sw.Conn(sim.PrefixSSH), session.Options{Dialect: fastiron.Dialect()})
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		if _, err := s.Exec(ctx, "reload after 00:00:01 secondary"); err != nil {
			t.Fatal(err)
		}
		if !sw.Fire() {
			t.Fatal("no reload is scheduled")
		}
		_, _, booted := sw.FlashState()
		return booted
	}
	show := func(command string) string {
		s, err := session.New(ctx, sw.Conn(sim.PrefixSSH), session.Options{Dialect: fastiron.Dialect()})
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		text, err := s.Exec(ctx, command)
		if err != nil {
			t.Fatalf("%s: %v", command, err)
		}
		return text
	}
	// With boot code too old for it the image does not start.
	if booted := reload(); booted != sim.FlashPrimary {
		t.Fatalf("the switch booted its %s flash with the boot code 10.1.01", booted)
	}
	for name, c := range map[string]struct {
		remote, file string
		data         []byte
	}{
		"boot code of another platform": {"flash:bootrom", "grz10100.bin", sim.BootCode("grz10100", "10.1.00T7f5", 2000)},
		"an image as boot code":         {"flash:bootrom", "kxz10105.bin", sim.Image("ICX64S08030u", "08.0.30uT311", 2000)},
		"PoE firmware of another model": {"firmware:stackid:1", "fcx_poeplus_02.1.0.b004.fw", sim.PoEFirmware("fcx", "02.1.0", 2000)},
		"PoE firmware for no unit":      {"firmware:stackid:2", "icx64xx_poeplus_02.1.0.b004.fw", sim.PoEFirmware("icx64xx", "02.1.0", 2000)},
		"a place that is none":          {"firmware:1", "icx64xx_poeplus_02.1.0.b004.fw", sim.PoEFirmware("icx64xx", "02.1.0", 2000)},
	} {
		if err := copyTo(c.remote, c.file, c.data); !errors.Is(err, session.ErrSCP) {
			t.Errorf("%s: %v; want ErrSCP", name, err)
		}
	}
	if boot, poe := sw.BootState(); boot != "10.1.01T310" || poe["1"] != "02.0.9" {
		t.Fatalf("the switch holds %s and %v after what it refused", boot, poe)
	}
	if err := copyTo("flash:bootrom", "kxz10105.bin", sim.BootCode("kxz10105", "10.1.05T310", 2000)); err != nil {
		t.Fatal(err)
	}
	if err := copyTo("firmware:stackid:1", "icx64xx_poeplus_02.1.0.b004.fw", sim.PoEFirmware("icx64xx", "02.1.0", 2000)); err != nil {
		t.Fatal(err)
	}
	if text := show("show flash"); !strings.Contains(text, "Compressed Boot-Monitor Image size = 370695, Version:10.1.05T310") {
		t.Errorf("show flash:\n%s", text)
	}
	if text := show("show version"); !strings.Contains(text, "Boot-Monitor Image size = 774980, Version:10.1.05T310") {
		t.Errorf("show version:\n%s", text)
	}
	if got := state.ParsePoEFirmware(show("show inline power detail")); got["1"] != "02.1.0" || len(got) != 1 {
		t.Errorf("show inline power detail tells %v", got)
	}
	if text := show("show running-config"); !strings.Contains(text, "ip default-gateway 192.0.2.1") {
		t.Fatalf("the switch image prints\n%s", text)
	}
	// With it the image starts, and the switch is a router: it has lost the
	// line only a switch image knows.
	if booted := reload(); booted != sim.FlashSecondary {
		t.Fatalf("the switch booted its %s flash with the boot code 10.1.05", booted)
	}
	if text := show("show version"); !strings.Contains(text, "labeled as ICX64R08030u") {
		t.Errorf("show version:\n%s", text)
	}
	if text := show("show running-config"); strings.Contains(text, "default-gateway") || !strings.Contains(text, "hostname sw") {
		t.Errorf("the router image prints\n%s", text)
	}
}
