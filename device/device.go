// Package device is the switch of the gateway: the Switch of gnxi-kit's
// cli/device, which keeps and changes the configuration, with what a
// FastIron switch has beside it: its software (Firmware, Install, Activate)
// and its SSH keys (ClientKeys, SetClientKeys, HostKeys).
package device

import (
	"cmp"
	"context"
	"sync"
	"sync/atomic"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	core "github.com/uubk/gnxi-kit/v2/cli/device"
	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/fastiron"
)

const (
	// defaultFlashWait is longer than the 12 minutes a switch gives a flash
	// operation unless "flash-timeout" says otherwise (admin guide p.90).
	defaultFlashWait = 15 * time.Minute
	defaultFlashPoll = 5 * time.Second
	// defaultPoEWait is longer than the 20 minutes after which a unit gives
	// up programming PoE firmware (admin guide p.318).
	defaultPoEWait = 25 * time.Minute
)

// Options configure a Switch.
type Options struct {
	core.Options
	// Upload copies a file to the switch over a connection of its own, as
	// session.SCP does; without it no software image is installed.
	Upload func(context.Context, session.Upload) error
	// FlashWait is how long the switch may take to take an image and to
	// show it in every unit, and FlashPoll the time between two looks.
	FlashWait, FlashPoll time.Duration
	// PoEWait is how long a unit may take to program PoE firmware.
	PoEWait time.Duration
}

// Switch is one FastIron switch.
type Switch struct {
	*core.Switch
	opts Options
	// installing tells that an image is being copied to the switch.
	installing atomic.Bool

	mu sync.Mutex
	// software is what "show version" told of the software last, and
	// activation the image Activate made the one to boot.
	software   running
	activation activation
}

// errCopying refuses a reload while a file is copied to the switch: a reload
// cuts the copy off and leaves its flash half written, boot code included.
var errCopying = status.Error(codes.FailedPrecondition, "a file is being copied to the switch, and a reload now leaves its flash half written")

// New returns a Switch that reads the configuration below root once Run or
// Change is called.
func New(root *conf.Node, opts Options) *Switch {
	opts.FlashWait = cmp.Or(opts.FlashWait, defaultFlashWait)
	opts.FlashPoll = cmp.Or(opts.FlashPoll, defaultFlashPoll)
	opts.PoEWait = cmp.Or(opts.PoEWait, defaultPoEWait)
	s := &Switch{opts: opts}
	o := opts.Options
	o.Held = s.heldSNMPKeys
	o.Version = s.learnRunning
	o.Restarted = func() {
		s.mu.Lock()
		s.activation.settle(s.software)
		s.mu.Unlock()
		if opts.Restarted != nil {
			opts.Restarted()
		}
	}
	o.Busy = func() error {
		if s.installing.Load() {
			return errCopying
		}
		return nil
	}
	o.BootImage = s.preferredFlash
	o.Clock = parseClock
	s.Switch = core.New(root, o)
	return s
}

// Installing tells whether an image is being copied to the switch.
func (s *Switch) Installing() bool { return s.installing.Load() }

// heldSNMPKeys is desired with the SNMPv3 passwords the switch holds
// already as it prints them. The engine ID changes with the switch's, so it
// is read for each change that has a password to compare.
func (s *Switch) heldSNMPKeys(ctx context.Context, desired, before conf.Tree) (conf.Tree, error) {
	desired, err := fastiron.HeldSNMPKeys(desired, before, func() ([]byte, error) {
		sess, err := s.Session(ctx)
		if err != nil {
			return nil, err
		}
		id, err := fastiron.EngineID(ctx, sess)
		if err != nil {
			s.DropUnlessSynced(err)
		}
		return id, err
	})
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "cannot compare the SNMPv3 passwords with the digests the switch holds: %v", err)
	}
	return desired, nil
}

// StateModule names the YANG module of the state tree, which
// yang/icx-gnmi-state.yang holds.
func StateModule() conf.Module {
	return core.StateModule("icx-gnmi", "icxs", fastiron.Organization)
}
