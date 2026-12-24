package device

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	core "github.com/uubk/gnxi-kit/v2/cli/device"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/state"
)

// Show commands of the software.
const (
	cmdShowFlash = "show flash"
	cmdShowBoot  = "show boot-preference"
	cmdShowPoE   = "show inline power detail"
	// bootFlash starts an entry of the boot preference that names a code
	// flash, and bootSystem the config line that sets one (command
	// reference p.173).
	bootFlash  = "flash "
	bootSystem = "boot system flash "
)

var (
	// runningRE reads the software a unit runs from "show version": "UNIT
	// 1: compiled on Apr 23 2020 at 10:57:26 labeled as ICX64S08030u",
	// "(8563580 bytes) from Primary ICX64S08030u.bin" (an ICX6430 on
	// 08.0.30u).
	runningRE = regexp.MustCompile(`labeled as (\S+)\s*\n\s*\([0-9]+ bytes\) from (Primary|Secondary)\b`)
	// modelRE reads the hardware: "HW: Stackable ICX6430-C12".
	modelRE = regexp.MustCompile(`(?m)^\s*HW:.*?\b((?:ICX|FCX) ?[-A-Z0-9]+)`)
)

// Errors of Install and Activate.
var (
	// ErrInstalling reports that an image is being copied already: the
	// switch takes one SCP copy at a time (security guide p.101).
	ErrInstalling = errors.New("an image is being installed")
	// ErrIncompatible reports a file that does not fit the switch, or of
	// which the gateway cannot tell.
	ErrIncompatible = errors.New("the file does not fit the switch")
	// ErrTooLarge reports a file the switch has no room for.
	ErrTooLarge = errors.New("the file is larger than the switch has room for")
	// ErrNotInstalled reports software no flash of the switch holds.
	ErrNotInstalled = errors.New("no flash holds the software")
	// ErrNotShown reports a file the switch does not show after the copy.
	ErrNotShown = errors.New("the switch does not show what was copied")
)

// running is the software the switch runs, as "show version" told last.
type running struct {
	// label is the name the software is labeled as, flash the code flash
	// it was booted from, model the hardware; each empty where unknown.
	label, flash, model string
}

// activation is the software Activate made the one to boot, and what came
// of it at the restart after. Owned with mu.
type activation struct {
	label, flash string
	pending      bool
	failure      string
}

// settle judges the activation by the software the switch restarted into.
func (a *activation) settle(now running) {
	if !a.pending {
		return
	}
	a.pending, a.failure = false, ""
	if !strings.EqualFold(now.label, a.label) {
		a.failure = fmt.Sprintf("the switch restarted into %s from its %s flash, not into %s, which was activated in the %s flash",
			now.label, now.flash, a.label, a.flash)
	}
}

// learnRunning takes the software the switch runs from "show version". A
// stack tells of each unit; the first is taken, as all run one image.
func (s *Switch) learnRunning(version string) {
	var r running
	if m := runningRE.FindStringSubmatch(version); m != nil {
		r.label, r.flash = m[1], strings.ToLower(m[2])
	}
	if m := modelRE.FindStringSubmatch(version); m != nil {
		r.model = strings.ReplaceAll(m[1], " ", "")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.software = r
}

// Firmware is the software of the switch: what it runs, what its flashes
// hold, and which it boots.
type Firmware struct {
	// Label is the name the running software is labeled as, like
	// ICX64S08030u; Flash the code flash it was booted from; Model the
	// hardware. Each is empty where "show version" does not tell.
	Label, Flash, Model string
	// Units are the flashes of the units, as "show flash" tells of them.
	Units []state.FlashUnit
	// Preference is the boot preference in effect, first the entry tried
	// first, as "flash primary"; Configured tells that the configuration
	// sets it.
	Preference []string
	Configured bool
	// ActivationFailure tells why the software activated last is not the
	// one the switch restarted into; empty where it is, or none was.
	ActivationFailure string
}

// Standby is the code flash the switch does not run, where the next image
// goes; empty where the one it runs is unknown.
func (f Firmware) Standby() string {
	switch f.Flash {
	case fastiron.FlashPrimary:
		return fastiron.FlashSecondary
	case fastiron.FlashSecondary:
		return fastiron.FlashPrimary
	}
	return ""
}

// held is the image of the flash name in each unit; ok is false where a
// unit shows none there.
func (f Firmware) held(name string) (images []state.FlashImage, ok bool) {
	for _, u := range f.Units {
		i := slices.IndexFunc(u.Images, func(img state.FlashImage) bool { return img.Name == name })
		if i < 0 {
			return nil, false
		}
		images = append(images, u.Images[i])
	}
	return images, len(images) > 0
}

// Holds tells whether the flash name of every unit holds the software
// label.
func (f Firmware) Holds(name, label string) bool {
	images, ok := f.held(name)
	return ok && !slices.ContainsFunc(images, func(img state.FlashImage) bool { return !strings.EqualFold(Label(img.File), label) })
}

// Firmware reads the software of the switch with "show version", "show
// flash" and "show boot-preference".
func (s *Switch) Firmware(ctx context.Context) (Firmware, error) {
	if err := s.Acquire(ctx); err != nil {
		return Firmware{}, err
	}
	defer s.Release()
	return s.firmware(ctx)
}

// firmware is Firmware with turn held.
func (s *Switch) firmware(ctx context.Context) (Firmware, error) {
	fresh := s.Open() == nil
	fw, err := s.readFirmware(ctx)
	if err != nil && !fresh && ctx.Err() == nil && s.Open() == nil {
		fw, err = s.readFirmware(ctx)
	}
	if err != nil {
		return Firmware{}, status.Errorf(codes.Unavailable, "cannot read the software of the switch: %v", err)
	}
	return fw, nil
}

func (s *Switch) readFirmware(ctx context.Context) (Firmware, error) {
	sess, err := s.Session(ctx)
	if err != nil {
		return Firmware{}, err
	}
	show := func(command string) (string, error) {
		text, err := sess.Exec(ctx, command)
		if err != nil {
			s.DropUnlessSynced(err)
		}
		return text, err
	}
	// The uptime is not needed: one without is no failure.
	version, _, err := sess.Version(ctx)
	if err != nil && !errors.Is(err, session.ErrUnknownOutput) {
		s.DropUnlessSynced(err)
		return Firmware{}, err
	}
	s.learnRunning(version)
	flash, err := show(cmdShowFlash)
	if err != nil {
		return Firmware{}, err
	}
	boot, err := show(cmdShowBoot)
	if err != nil {
		return Firmware{}, err
	}
	s.mu.Lock()
	fw := Firmware{Label: s.software.label, Flash: s.software.flash, Model: s.software.model, ActivationFailure: s.activation.failure}
	s.mu.Unlock()
	fw.Units, _ = state.ParseFlash(flash)
	configured, standard, _ := state.ParseBootPreference(boot)
	fw.Preference, fw.Configured = configured, len(configured) > 0
	if !fw.Configured {
		fw.Preference = standard
	}
	return fw, nil
}

// preferredFlash is the code flash the boot preference names first, empty
// where it names none or cannot be read. Called with turn held.
func (s *Switch) preferredFlash(ctx context.Context) string {
	fw, err := s.readFirmware(ctx)
	if err != nil || len(fw.Preference) == 0 {
		return ""
	}
	flash, ok := strings.CutPrefix(fw.Preference[0], bootFlash)
	if !ok || flash != fastiron.FlashPrimary && flash != fastiron.FlashSecondary {
		return ""
	}
	return flash
}

// Activate makes the code flash that holds the software label the one the
// switch boots: "boot system flash" in config mode, then "write memory",
// which the boot preference needs to outlast the reload; "show
// boot-preference" must then name the flash first. It reloads nothing, and
// returns the flash.
//
// As it saves the configuration, a running configuration that differs from
// the saved one is refused (FailedPrecondition), and so is a switch with a
// reload scheduled, or with a boot preference that names another source than
// a flash. Software no flash holds in every unit is ErrNotInstalled. An
// image of another kind or release than the one the switch runs is checked
// as Install checks it, against acks and the boot code the units hold.
func (s *Switch) Activate(ctx context.Context, label string, acks []Ack) (string, error) {
	if err := s.Acquire(ctx); err != nil {
		return "", err
	}
	defer s.Release()
	if s.RebootAwaited() {
		return "", core.ErrRestarting
	}
	if s.installing.Load() {
		return "", errCopying
	}
	fw, err := s.firmware(ctx)
	if err != nil {
		return "", err
	}
	flash := ""
	for _, name := range []string{fw.Standby(), fw.Flash} {
		if name != "" && fw.Holds(name, label) {
			flash = name
			break
		}
	}
	if flash == "" {
		return "", fmt.Errorf("%w %s in every unit: %+v", ErrNotInstalled, label, fw.Units)
	}
	p, err := ParsePackage(label)
	if err != nil {
		return "", err
	}
	if err := fw.admitsImage(p, acks); err != nil {
		return "", err
	}
	if !s.Asked(ctx) {
		return "", status.Error(codes.Unavailable, "the switch cannot be asked whether a reload is scheduled")
	}
	if s.GuardStatus() != core.GuardNone {
		return "", status.Errorf(codes.FailedPrecondition, "nothing is activated: %s", s.GuardState())
	}
	if _, err := s.Reread(ctx); err != nil {
		return "", status.Errorf(codes.Unavailable, "cannot read the configuration of the switch: %v", err)
	}
	s.ReadSaved(ctx)
	if differs, known := s.SavedState(); !known || differs {
		return "", status.Error(codes.FailedPrecondition,
			"activating saves the configuration, and the running configuration differs from the saved one, or the saved one cannot be read: save or undo the changes first")
	}
	// The configuration is to name the flash alone, unless the default
	// order starts with it already.
	want := bootFlash + flash
	var lines []session.Line
	if fw.Configured {
		for _, p := range fw.Preference {
			if !strings.HasPrefix(p, bootFlash) {
				return "", status.Errorf(codes.FailedPrecondition, "the boot preference names %q, which is left to the operator", p)
			}
			if p != want {
				lines = append(lines, session.Line{Text: "no " + bootSystem + strings.TrimPrefix(p, bootFlash)})
			}
		}
	}
	if !slices.Contains(fw.Preference, want) || !fw.Configured && fw.Preference[0] != want {
		lines = append(lines, session.Line{Text: bootSystem + flash})
	}
	if len(lines) > 0 {
		if err := core.TypedStatus(s.TypeConfig(ctx, lines), "the boot preference is not typed, and nothing is saved"); err != nil {
			return "", err
		}
		// The boot preference read back below checks what is saved.
		if err := s.WriteMemory(ctx, nil); err != nil {
			return "", status.Errorf(codes.Internal, "the boot preference is typed, but write memory failed, so a reload may not follow it: %v", err)
		}
		after, err := s.firmware(ctx)
		if err != nil {
			return "", err
		}
		if len(after.Preference) == 0 || after.Preference[0] != want {
			return "", status.Errorf(codes.Internal, "after %q and write memory the boot preference is %q, not %q first", bootSystem+flash, after.Preference, want)
		}
	}
	s.mu.Lock()
	s.activation = activation{label: label, flash: flash, pending: !strings.EqualFold(label, fw.Label) || flash != fw.Flash}
	s.mu.Unlock()
	s.LogOf(ctx).Warn("software activated: the switch boots it at its next reload", "image", label, "flash", flash)
	return flash, nil
}
