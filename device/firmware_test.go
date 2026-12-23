package device_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	core "github.com/uubk/gnxi-kit/v2/cli/device"

	"golang.org/x/crypto/ssh"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/uubk/gnxi-kit/v2/cli/gnmi"
	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/device"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

// versionFCX is "show version" of an ICX6610 stack of two on 08.0.30u,
// without its uptime.
const versionFCX = `  Copyright (c) 1996-2016 Brocade Communications Systems, Inc. All rights reserved.
    UNIT 2: compiled on Apr 23 2020 at 13:17:12 labeled as FCXR08030u
		(10545591 bytes) from Primary ICX6610-FCX/FCXR08030u.bin
        SW: Version 08.0.30uT7f3 
    UNIT 1: compiled on Apr 23 2020 at 13:17:12 labeled as FCXR08030u
 		(10545591 bytes) from Primary ICX6610-FCX/FCXR08030u.bin
        SW: Version 08.0.30uT7f3 
  Boot-Monitor Image size = 370695, Version:10.1.00T7f5 (grz10100)
  HW: Stackable ICX6610-48
`

// flashBench is a bench on a stack of two that started an hour ago, runs
// FCXR08030u from its primary flash, and takes files by SCP.
func flashBench(t *testing.T, opts device.Options, setup func(*sim.Flash)) *bench {
	t.Helper()
	var b *bench
	opts.Upload = func(ctx context.Context, u session.Upload) error {
		srv, err := b.sw.ListenSSH(sim.SSHOptions{User: "admin", Password: "pw"})
		if err != nil {
			return err
		}
		defer srv.Close()
		return session.SCP(ctx, session.SSH{Addr: srv.Addr(), User: "admin", Auth: session.PasswordAuth("pw"), HostKey: ssh.FixedHostKey(srv.HostKey())}, u)
	}
	b = newBench(t, "hostname sw\n!\nend\n", opts, func(b *bench) {
		b.sw.Version = versionFCX
		b.sw.Booted = time.Now().Add(-time.Hour)
		b.sw.Ports = []string{"1/1/1", "2/1/1"}
		b.sw.Oper = &sim.Oper{Model: "ICX6610-48", Stacks: true}
		b.sw.Flash = &sim.Flash{
			Primary:   sim.FlashImage{Label: "FCXR08030u", Version: "08.0.30uT7f3", Size: 5000},
			Secondary: sim.FlashImage{Label: "FCXR08030r", Version: "08.0.30rT7f3", Size: 4000},
			Free:      6000,
		}
		if setup != nil {
			setup(b.sw.Flash)
		}
	})
	b.wait(loaded)
	return b
}

// request is the request to install the file name, with acks.
func request(t *testing.T, name string, acks ...device.Ack) device.Request {
	t.Helper()
	p, err := device.ParsePackage(name)
	if err != nil {
		t.Fatal(err)
	}
	return device.Request{Package: p, Acks: acks}
}

func TestFirmware(t *testing.T) {
	b := flashBench(t, device.Options{}, nil)
	fw, err := b.dev.Firmware(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if fw.Label != "FCXR08030u" || fw.Flash != fastiron.FlashPrimary || fw.Model != "ICX6610-48" || fw.Standby() != fastiron.FlashSecondary ||
		len(fw.Units) != 2 || fw.Configured || !slices.Equal(fw.Preference, []string{"flash primary", "flash secondary"}) {
		t.Errorf("the software is %+v", fw)
	}
	if !fw.Holds(fastiron.FlashSecondary, "fcxr08030R") || fw.Holds(fastiron.FlashSecondary, "FCXR08030u") || fw.Holds("tertiary", "FCXR08030r") {
		t.Errorf("what the flashes hold is not told: %+v", fw.Units)
	}
	for file, want := range map[string]string{"ICX6610-FCX/FCXR08030u.bin": "FCXR08030u", "fcxs07400e.BIN": "fcxs07400e", "FCXR08030u": "FCXR08030u", " a.bin ": "a"} {
		if got := device.Label(file); got != want {
			t.Errorf("Label(%q) = %q; want %q", file, got, want)
		}
	}
}

// An image is in place once every unit shows it, however long the switch
// takes to write it; one that never shows is an error.
func TestInstallAwaitsTheFlash(t *testing.T) {
	image := sim.Image("FCXR08030v", "08.0.30vT7f3", 8000)
	t.Run("shown after a while", func(t *testing.T) {
		b := flashBench(t, device.Options{FlashPoll: 5 * time.Millisecond}, func(f *sim.Flash) { f.Syncs = 3 })
		var sent int64
		done, err := b.dev.Install(t.Context(), request(t, "FCXR08030v"), image, func(n int64) { sent = n })
		if err != nil {
			t.Fatal(err)
		}
		if done.Flash != fastiron.FlashSecondary || done.Version != "08.0.30vT7f3" || !slices.Equal(done.Units, []string{"1", "2"}) || sent != 8000 {
			t.Errorf("installed %+v, %d bytes sent", done, sent)
		}
		if n := typedCount(b.sw, "show flash"); n < 4 {
			t.Errorf("the switch was asked %d times for its flash", n)
		}
		// The configuration is as it was: nothing boots the image yet.
		if len(b.sw.Lines()) != 0 || b.sw.Saves() != 0 {
			t.Errorf("the switch took %v and saved %d times", b.sw.Lines(), b.sw.Saves())
		}
	})
	t.Run("never shown", func(t *testing.T) {
		b := flashBench(t, device.Options{FlashPoll: 5 * time.Millisecond, FlashWait: 300 * time.Millisecond}, func(f *sim.Flash) { f.Syncs = 1 << 20 })
		if _, err := b.dev.Install(t.Context(), request(t, "FCXR08030v"), image, nil); !errors.Is(err, device.ErrNotShown) {
			t.Errorf("Install: %v; want ErrNotShown", err)
		}
	})
	t.Run("no room", func(t *testing.T) {
		b := flashBench(t, device.Options{}, nil)
		_, err := b.dev.Install(t.Context(), request(t, "FCXR08030v"), sim.Image("FCXR08030v", "08.0.30vT7f3", 10001), nil)
		if !errors.Is(err, device.ErrTooLarge) || !strings.Contains(err.Error(), "unit 1 has 10000 free") {
			t.Errorf("Install: %v; want ErrTooLarge", err)
		}
	})
	t.Run("one at a time, and no reload meanwhile", func(t *testing.T) {
		started, release := make(chan struct{}), make(chan struct{})
		opts := device.Options{Upload: func(ctx context.Context, _ session.Upload) error {
			close(started)
			<-release
			return errors.New("not copied")
		}}
		c := newBench(t, "hostname sw\n!\nend\n", opts, func(c *bench) {
			c.sw.Version, c.sw.Booted = versionFCX, time.Now().Add(-time.Hour)
			c.sw.Flash = &sim.Flash{Primary: sim.FlashImage{Label: "FCXR08030u", Version: "08.0.30uT7f3", Size: 5000}, Free: 10000}
		})
		c.wait(loaded)
		first := make(chan error, 1)
		go func() {
			_, err := c.dev.Install(t.Context(), request(t, "FCXR08030v"), image, nil)
			first <- err
		}()
		<-started
		if _, err := c.dev.Install(t.Context(), request(t, "FCXR08030v"), image, nil); !errors.Is(err, device.ErrInstalling) {
			t.Errorf("a second Install: %v; want ErrInstalling", err)
		}
		if err := c.dev.Reboot(t.Context(), core.RebootOptions{Force: true}); status.Code(err) != codes.FailedPrecondition {
			t.Errorf("Reboot during an Install: %v; want FailedPrecondition", err)
		}
		if _, err := c.dev.Activate(t.Context(), "FCXR08030u", nil); status.Code(err) != codes.FailedPrecondition {
			t.Errorf("Activate during an Install: %v; want FailedPrecondition", err)
		}
		if n := typedCount(c.sw, "reload"); n != 0 {
			t.Errorf("%d reloads typed during an Install", n)
		}
		close(release)
		if err := <-first; err == nil || !strings.Contains(err.Error(), "not copied") {
			t.Errorf("the first Install: %v", err)
		}
	})
}

func typedCount(sw *sim.Switch, command string) int {
	n := 0
	for _, c := range sw.Commands() {
		if c == command {
			n++
		}
	}
	return n
}

// Activate leaves the boot preference naming the flash of the software
// alone, saved, and types nothing where the switch boots it already.
func TestActivate(t *testing.T) {
	b := flashBench(t, device.Options{}, nil)
	ctx := t.Context()
	typed := func() string {
		var out []string
		for _, l := range b.sw.Lines() {
			if l.Text != "end" {
				out = append(out, l.Text)
			}
		}
		return strings.Join(out, "; ")
	}
	if _, err := b.dev.Activate(ctx, "FCXR08030v", nil); !errors.Is(err, device.ErrNotInstalled) {
		t.Fatalf("Activate of software no flash holds: %v", err)
	}
	// The software it runs, from the flash the default order starts with.
	if flash, err := b.dev.Activate(ctx, "FCXR08030u", nil); err != nil || flash != fastiron.FlashPrimary || typed() != "" || b.sw.Saves() != 0 {
		t.Fatalf("Activate of the software it runs: %q, %v; typed %q, %d saves", flash, err, typed(), b.sw.Saves())
	}
	if flash, err := b.dev.Activate(ctx, "FCXR08030r", nil); err != nil || flash != fastiron.FlashSecondary || typed() != "boot system flash secondary" || b.sw.Saves() != 1 {
		t.Fatalf("Activate of the other flash: %q, %v; typed %q, %d saves", flash, err, typed(), b.sw.Saves())
	}
	// Back: the preference of before goes, the new one comes.
	if flash, err := b.dev.Activate(ctx, "FCXR08030u", nil); err != nil || flash != fastiron.FlashPrimary ||
		typed() != "boot system flash secondary; no boot system flash secondary; boot system flash primary" || b.sw.Saves() != 2 {
		t.Fatalf("Activate back: %q, %v; typed %q, %d saves", flash, err, typed(), b.sw.Saves())
	}
	fw, err := b.dev.Firmware(ctx)
	if err != nil || !fw.Configured || !slices.Equal(fw.Preference, []string{"flash primary"}) {
		t.Errorf("the boot preference is %v, configured %t, %v", fw.Preference, fw.Configured, err)
	}
	// With a change that is not saved nothing is typed.
	b.behind("hostname other")
	if _, err := b.dev.Activate(ctx, "FCXR08030r", nil); status.Code(err) != codes.FailedPrecondition || b.sw.Saves() != 2 {
		t.Errorf("Activate with a change that is not saved: %v, %d saves", err, b.sw.Saves())
	}
}

// A reboot the switch does not come back from, one it refuses, and one
// cancelled on the switch are told as failed.
func TestRebootFails(t *testing.T) {
	t.Run("the switch stays away", func(t *testing.T) {
		b := flashBench(t, device.Options{RebootWait: 200 * time.Millisecond, RebootPoll: 10 * time.Millisecond}, nil)
		b.limit.Store(b.dials.Load())
		if err := b.dev.Reboot(t.Context(), core.RebootOptions{Message: "test"}); err != nil {
			t.Fatal(err)
		}
		// What was read before the reload is not served while it lasts.
		b.wait(func(s *gnmi.Snapshot) bool { return s == nil })
		deadline := time.Now().Add(5 * time.Second)
		for {
			st, err := b.dev.RebootStatus(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if !st.Active {
				if st.Outcome != core.RebootFailed || !strings.Contains(st.Failure, "not seen restarted within 200ms") || st.Count != 0 {
					t.Errorf("the reboot ended as %+v", st)
				}
				break
			}
			if st.Reason != "test" {
				t.Errorf("the reboot in progress is %+v", st)
			}
			if time.Now().After(deadline) {
				t.Fatalf("the reboot is still awaited: %+v", st)
			}
			time.Sleep(10 * time.Millisecond)
		}
	})
	t.Run("the switch refuses", func(t *testing.T) {
		b := flashBench(t, device.Options{}, nil)
		b.sw.Responses = map[string]sim.Response{"reload": {Output: "Error - not now", Reject: true}}
		if err := b.dev.Reboot(t.Context(), core.RebootOptions{}); status.Code(err) != codes.FailedPrecondition {
			t.Errorf("Reboot: %v; want FailedPrecondition", err)
		}
		if st, err := b.dev.RebootStatus(t.Context()); err != nil || st.Active || st.Outcome != core.RebootNone {
			t.Errorf("RebootStatus: %+v, %v", st, err)
		}
		b.cached()
	})
	t.Run("cancelled on the switch", func(t *testing.T) {
		b := flashBench(t, device.Options{}, nil)
		if err := b.dev.Reboot(t.Context(), core.RebootOptions{Delay: 10 * time.Minute}); err != nil {
			t.Fatal(err)
		}
		if err := b.session().CancelReload(t.Context()); err != nil {
			t.Fatal(err)
		}
		st, err := b.dev.RebootStatus(t.Context())
		if err != nil || st.Active || st.Outcome != core.RebootFailed || !strings.Contains(st.Failure, "cancelled on the switch") {
			t.Errorf("RebootStatus: %+v, %v", st, err)
		}
	})
	t.Run("a delay the switch does not take", func(t *testing.T) {
		b := flashBench(t, device.Options{}, nil)
		for _, d := range []time.Duration{-time.Second, fastiron.MaxReload + time.Minute} {
			if err := b.dev.Reboot(t.Context(), core.RebootOptions{Delay: d}); status.Code(err) != codes.InvalidArgument {
				t.Errorf("Reboot after %v: %v; want InvalidArgument", d, err)
			}
		}
		if n := typedCount(b.sw, "show reload"); n > 1 {
			t.Errorf("the switch was asked %d times", n)
		}
	})
}

// A switch whose configuration disables SCP gets no file: Admit and Install
// refuse before a byte is copied.
func TestInstallRefusedWithoutSCP(t *testing.T) {
	copied := false
	opts := device.Options{Upload: func(context.Context, session.Upload) error {
		copied = true
		return errors.New("copied")
	}}
	b := newBench(t, "hostname sw\n!\nip ssh scp disable\n!\nend\n", opts, func(c *bench) {
		c.sw.Version, c.sw.Booted = versionFCX, time.Now().Add(-time.Hour)
		c.sw.Flash = &sim.Flash{Primary: sim.FlashImage{Label: "FCXR08030u", Version: "08.0.30uT7f3", Size: 5000}, Free: 10000}
	})
	b.wait(loaded)
	if _, err := b.dev.Admit(t.Context(), request(t, "FCXR08030v")); status.Code(err) != codes.FailedPrecondition {
		t.Errorf("Admit: %v; want FailedPrecondition", err)
	}
	if _, err := b.dev.Install(t.Context(), request(t, "FCXR08030v"), sim.Image("FCXR08030v", "08.0.30vT7f3", 5000), nil); status.Code(err) != codes.FailedPrecondition || copied {
		t.Errorf("Install: %v, copied %t; want FailedPrecondition and no copy", err, copied)
	}
}

// A reload that is scheduled cuts a copy off: Install refuses to start one.
func TestInstallRefusedBeforeAReload(t *testing.T) {
	b := flashBench(t, device.Options{}, nil)
	if err := b.dev.Reboot(t.Context(), core.RebootOptions{Delay: 10 * time.Minute}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.dev.Install(t.Context(), request(t, "FCXR08030v"), sim.Image("FCXR08030v", "08.0.30vT7f3", 5000), nil); status.Code(err) != codes.FailedPrecondition {
		t.Errorf("Install: %v; want FailedPrecondition", err)
	}
	if got := b.sw.Flash.Secondary.Label; got == "FCXR08030v" {
		t.Errorf("the image is copied to the secondary flash")
	}
}
