package device

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	core "github.com/uubk/gnxi-kit/v2/cli/device"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/state"
)

// Request is a file to install, and what the request says with it.
type Request struct {
	Package Package
	// Acks are what the request acknowledges.
	Acks []Ack
	// Unit is the stack unit PoE firmware is for, which is installed in one
	// unit at a time (admin guide p.320); empty for the only unit of a
	// switch that has one.
	Unit string
}

// Installed is what Install copied.
type Installed struct {
	// Already tells that the switch held the file before: nothing was
	// copied.
	Already string
	// Flash is the code flash that holds an application image, and Units
	// the units that show the file.
	Flash string
	Units []string
	// Version is its version as the switch tells it.
	Version string
}

// Admit checks req against the switch before any of the file is copied: the
// model, the software it runs, the boot code its units hold and what the
// request acknowledges. held tells that the switch holds the file already.
// Its errors are ErrIncompatible and ErrNotAcknowledged, or carry a status.
func (s *Switch) Admit(ctx context.Context, req Request) (held string, err error) {
	fw, err := s.Firmware(ctx)
	if err != nil {
		return "", err
	}
	_, held, err = s.admit(ctx, fw, req)
	if err == nil && held == "" {
		err = s.scpRefused()
	}
	return held, err
}

// unreloaded is the firmware of a switch that awaits no reload: one in the
// middle of a copy leaves its flash half written.
func (s *Switch) unreloaded(ctx context.Context) (Firmware, error) {
	if err := s.Acquire(ctx); err != nil {
		return Firmware{}, err
	}
	defer s.Release()
	if s.RebootAwaited() {
		return Firmware{}, core.ErrRestarting
	}
	fw, err := s.firmware(ctx)
	if err != nil {
		return Firmware{}, err
	}
	if !s.Asked(ctx) {
		return Firmware{}, status.Error(codes.Unavailable, "the switch cannot be asked whether a reload is scheduled")
	}
	if s.GuardStatus() != core.GuardNone {
		return Firmware{}, status.Errorf(codes.FailedPrecondition, "nothing is copied: %s", s.GuardState())
	}
	return fw, nil
}

// scpPath is where the configuration says whether the switch takes a file
// over SCP.
var scpPath = []conf.PathElem{{Name: "ip"}, {Name: "ssh"}, {Name: "scp"}}

// scpRefused is why the switch takes no file over SCP by the configuration
// served; nil where it does, or where none is served.
func (s *Switch) scpRefused() error {
	snap, _ := s.Current()
	if snap == nil {
		return nil
	}
	if r, err := conf.Resolve(s.Root(), snap.Tree, scpPath); err != nil || r.Value != fastiron.SCPDisabled {
		return nil
	}
	return status.Error(codes.FailedPrecondition, `the switch takes no file over SCP: its configuration holds "ip ssh scp disable"`)
}

// admit is Admit on the software fw; unit is the unit PoE firmware is for.
func (s *Switch) admit(ctx context.Context, fw Firmware, req Request) (unit, held string, err error) {
	p := req.Package
	if req.Unit != "" && p.Kind != PackagePoE {
		return "", "", fmt.Errorf("%w: %s goes to every unit, which a stack sees to itself; a unit is named for PoE firmware alone", ErrIncompatible, p.Kind)
	}
	switch p.Kind {
	case PackageImage:
		if err := fw.admitsImage(p, req.Acks); err != nil {
			return "", "", err
		}
		for _, flash := range []string{fw.Flash, fw.Standby()} {
			if flash != "" && fw.Holds(flash, p.Name) {
				return "", fmt.Sprintf("the %s flash holds %s already", flash, p.Name), nil
			}
		}
		return "", "", nil
	case PackageBootCode:
		if err := fw.fitsBootCode(p); err != nil {
			return "", "", err
		}
		if fw.holdsBootCode(p.Version) {
			return "", fmt.Sprintf("every unit holds the boot code %s already", p.Version), nil
		}
		return "", "", acknowledged(req.Acks, AckBootCode, fmt.Sprintf("%s replaces the boot code of the %s, which does not start with a bad one", p.File(), fw.Model))
	case PackagePoE:
		if err := fw.fitsPoE(p); err != nil {
			return "", "", err
		}
		if unit, err = fw.unit(req.Unit); err != nil {
			return "", "", err
		}
		shown, err := s.poeFirmware(ctx)
		if err != nil {
			return "", "", err
		}
		have, ok := shown[unit]
		switch {
		case !ok:
			return "", "", fmt.Errorf("%w: %q tells of no PoE firmware in unit %s: %v", ErrIncompatible, cmdShowPoE, unit, shown)
		case poeShows(have, p.Version):
			return unit, fmt.Sprintf("the PoE controller of unit %s runs the firmware %s already", unit, have), nil
		}
		return unit, "", acknowledged(req.Acks, AckPoE, fmt.Sprintf("%s replaces the PoE firmware %s of unit %s, which powers no port meanwhile", p.File(), have, unit))
	}
	return "", "", fmt.Errorf("%w: a file of no kind", ErrIncompatible)
}

// unit is the unit a request names: asked, which the switch must have, or
// its only one.
func (f Firmware) unit(asked string) (string, error) {
	var ids []string
	for _, u := range f.Units {
		ids = append(ids, u.ID)
	}
	switch {
	case asked == "" && len(ids) == 1:
		return ids[0], nil
	case asked == "":
		return "", fmt.Errorf("%w: PoE firmware goes to one unit at a time, and the switch has the units %s: the request names one", ErrIncompatible, strings.Join(ids, ", "))
	case !slices.Contains(ids, asked):
		return "", fmt.Errorf("%w: the switch has no unit %q, but %s", ErrIncompatible, asked, strings.Join(ids, ", "))
	}
	return asked, nil
}

// poeFirmware reads the PoE firmware each unit runs with "show inline
// power detail"; a switch without PoE tells of none.
func (s *Switch) poeFirmware(ctx context.Context) (map[string]string, error) {
	if err := s.Acquire(ctx); err != nil {
		return nil, err
	}
	defer s.Release()
	sess, err := s.Session(ctx)
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "cannot read the PoE firmware of the switch: %v", err)
	}
	text, err := sess.Exec(ctx, cmdShowPoE)
	switch {
	case errors.Is(err, session.ErrRejected):
		return map[string]string{}, nil
	case err != nil:
		s.DropUnlessSynced(err)
		return nil, status.Errorf(codes.Unavailable, "cannot read the PoE firmware of the switch: %v", err)
	}
	return state.ParsePoEFirmware(text), nil
}

// Install copies the file data of req to the switch with Options.Upload,
// over a connection beside the session, and waits until the switch shows
// it. copied is told how much of it the switch has taken.
//
// An application image goes to the code flash the switch does not run, and
// is there once "show flash" tells of it in every unit with its size and
// its label. The boot preference is left alone: Activate sets it. Boot code
// goes to the boot flash, and is there once "show flash" tells its version
// in every unit; the switch starts with it at its next reload. PoE firmware
// goes to the PoE controller of one unit, which the unit then programs, and
// is there once "show inline power detail" tells its version.
//
// The session is held only to ask: changes and reads go on meanwhile.
func (s *Switch) Install(ctx context.Context, req Request, data []byte, copied func(sent int64)) (Installed, error) {
	if s.opts.Upload == nil {
		return Installed{}, errors.New("the gateway has no way to copy a file to the switch")
	}
	if !s.installing.CompareAndSwap(false, true) {
		return Installed{}, ErrInstalling
	}
	defer s.installing.Store(false)
	// The copy runs beside the turn: one the gateway retires meanwhile
	// sees installing set, or this sees it retired.
	if why := s.Retirement(); why != nil {
		return Installed{}, why.Err()
	}
	wait := s.opts.FlashWait
	if req.Package.Kind == PackagePoE {
		wait = s.opts.PoEWait
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	fw, err := s.unreloaded(ctx)
	if err != nil {
		return Installed{}, err
	}
	unit, held, err := s.admit(ctx, fw, req)
	if err != nil || held != "" {
		return Installed{Already: held}, err
	}
	if err := s.scpRefused(); err != nil {
		return Installed{}, err
	}
	p, size := req.Package, int64(len(data))
	up := session.Upload{Name: p.File(), Size: size, Data: bytes.NewReader(data), Progress: copied}
	log := s.LogOf(ctx).With("file", up.Name, "bytes", size)
	switch p.Kind {
	case PackageBootCode:
		if size > maxBootCode {
			return Installed{}, fmt.Errorf("%w: %d bytes are no boot code, which is under %d", ErrTooLarge, size, maxBootCode)
		}
		up.Remote = scpBootCode
		log.Warn("copying boot code to the switch: it must not lose power or reload until it shows it")
		if err := s.opts.Upload(ctx, up); err != nil {
			log.Error("the boot code was not copied; the boot flash may hold none now", "error", err)
			return Installed{}, fmt.Errorf("copying the boot code: %w; the boot flash may hold none now: do not reload the switch or cut its power, "+
				"read \"show flash\" and load the boot code again", err)
		}
		done, err := s.awaitBootCode(ctx, fw, p)
		if err != nil {
			log.Error("the boot code copied does not show", "error", err)
			return Installed{}, err
		}
		log.Warn("the switch holds the boot code, and starts with it at its next reload", "version", done.Version, "units", done.Units)
		return done, nil
	case PackagePoE:
		up.Remote = scpFirmware + unit
		log = log.With("unit", unit)
		log.Warn("copying PoE firmware to the switch: the unit powers no port until it has programmed it")
		if err := s.opts.Upload(ctx, up); err != nil {
			log.Error("the PoE firmware was not copied", "error", err)
			return Installed{}, fmt.Errorf("copying the PoE firmware: %w; what \"show inline power detail\" tells of unit %s is to be read", err, unit)
		}
		done, err := s.awaitPoE(ctx, unit, p)
		if err != nil {
			log.Error("the PoE firmware copied does not show", "error", err)
			return Installed{}, err
		}
		log.Info("the unit runs the PoE firmware", "version", done.Version)
		return done, nil
	}
	flash := fw.Standby()
	if flash == "" {
		return Installed{}, errors.New("\"show version\" does not tell which code flash the switch runs, so the other one is unknown")
	}
	if err := fw.room(flash, size); err != nil {
		return Installed{}, err
	}
	up.Remote = scpFlash + flash
	log = log.With("flash", flash)
	log.Warn("copying a software image to the switch")
	if err := s.opts.Upload(ctx, up); err != nil {
		log.Warn("the image was not copied; its flash may be empty now", "error", err)
		return Installed{}, fmt.Errorf("copying the image: %w; the %s flash may be empty now, which \"show flash\" tells", err, flash)
	}
	done, err := s.awaitImage(ctx, flash, p.Name, size)
	if err != nil {
		log.Warn("the image copied does not show", "error", err)
		return Installed{}, err
	}
	log.Info("the switch holds the image", "version", done.Version, "units", done.Units)
	return done, nil
}

// room checks that every unit has room for size bytes in the flash name,
// taking the image there to make room for the new one.
func (f Firmware) room(name string, size int64) error {
	for _, u := range f.Units {
		free, err := strconv.ParseInt(u.Free, 10, 64)
		if err != nil {
			continue
		}
		for _, img := range u.Images {
			if n, err := strconv.ParseInt(img.Size, 10, 64); err == nil && img.Name == name {
				free += n
			}
		}
		if size > free {
			return fmt.Errorf("%w: %d bytes, and unit %s has %d free with its %s flash emptied", ErrTooLarge, size, u.ID, free, name)
		}
	}
	return nil
}

// awaitImage waits until the flash name of every unit shows an image of
// size bytes: the switch writes the flash after it took the file, and a
// stack copies it to its units (upgrade guide p.30). The image must then be
// the software label.
func (s *Switch) awaitImage(ctx context.Context, name, label string, size int64) (Installed, error) {
	var last string
	for {
		fw, err := s.Firmware(ctx)
		if err == nil {
			images, ok := fw.held(name)
			ready := ok && !slices.ContainsFunc(images, func(img state.FlashImage) bool { return img.Size != strconv.FormatInt(size, 10) })
			if ready && !fw.Holds(name, label) {
				return Installed{}, fmt.Errorf("%w: the %s flash holds %s, not %s", ErrIncompatible, name, images[0].File, label)
			}
			if ready {
				return Installed{Flash: name, Version: images[0].Version, Units: fw.unitIDs()}, nil
			}
			last = fmt.Sprintf("%+v", fw.Units)
		} else {
			last = err.Error()
		}
		select {
		case <-ctx.Done():
			return Installed{}, fmt.Errorf("%w in its %s flash with %d bytes in every unit within %v; last: %s", ErrNotShown, name, size, s.opts.FlashWait, last)
		case <-time.After(s.opts.FlashPoll):
		}
	}
}

func (f Firmware) unitIDs() []string {
	var ids []string
	for _, u := range f.Units {
		ids = append(ids, u.ID)
	}
	return ids
}

// awaitBootCode waits until every unit shows the boot code of p, as "show
// flash" does once it is written (upgrade guide p.28). A unit that shows
// another one than before and than p holds what the file was, whatever its
// name: ErrIncompatible.
func (s *Switch) awaitBootCode(ctx context.Context, before Firmware, p Package) (Installed, error) {
	old := map[string]string{}
	for _, u := range before.Units {
		old[u.ID] = u.Boot()
	}
	var last string
	for {
		fw, err := s.Firmware(ctx)
		if err == nil {
			if fw.holdsBootCode(p.Version) {
				return Installed{Version: fw.Units[0].Boot(), Units: fw.unitIDs()}, nil
			}
			for _, u := range fw.Units {
				if have, _ := bootVersion(u.Boot()); u.Boot() != "" && u.Boot() != old[u.ID] && have != p.Version {
					return Installed{}, fmt.Errorf("%w: unit %s now holds the boot code %s, not %s: the file was not what its name says, and the switch must not reload with it",
						ErrIncompatible, u.ID, u.Boot(), p.Version)
				}
			}
			last = fmt.Sprintf("%+v", fw.Units)
		} else {
			last = err.Error()
		}
		select {
		case <-ctx.Done():
			return Installed{}, fmt.Errorf("%w: the boot code %s in every unit within %v; last: %s", ErrNotShown, p.Version, s.opts.FlashWait, last)
		case <-time.After(s.opts.FlashPoll):
		}
	}
}

// awaitPoE waits until unit shows the PoE firmware of p: the unit programs
// its controller for 6 to 12 minutes after it took the file, and gives up
// after 20 (admin guide p.318 to 321).
func (s *Switch) awaitPoE(ctx context.Context, unit string, p Package) (Installed, error) {
	var last string
	for {
		shown, err := s.poeFirmware(ctx)
		if err == nil {
			if poeShows(shown[unit], p.Version) {
				return Installed{Version: shown[unit], Units: []string{unit}}, nil
			}
			last = fmt.Sprintf("%v", shown)
		} else {
			last = err.Error()
		}
		select {
		case <-ctx.Done():
			return Installed{}, fmt.Errorf("%w: the PoE firmware %s in unit %s within %v; last: %s", ErrNotShown, p.Version, unit, s.opts.PoEWait, last)
		case <-time.After(s.opts.FlashPoll):
		}
	}
}
