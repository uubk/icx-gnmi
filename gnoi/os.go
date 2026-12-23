package gnoi

import (
	"context"
	"errors"
	"fmt"
	"strings"

	kit "github.com/uubk/gnxi-kit/v2/cli/gnoi"

	core "github.com/uubk/gnxi-kit/v2/cli/device"

	ospb "github.com/openconfig/gnoi/os"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/uubk/icx-gnmi/v2/device"
)

const (
	// maxImage bounds an image, which is held in memory until the switch
	// has it: an image of 08.0.30 is 9 to 11 MB, and no flash of an ICX
	// 6xxx holds more than 64 MB.
	maxImage = 64 << 20
)

// Install takes the file the request names by its version, which is the
// name of the file as the manuals name the files of a release, with or
// without its directory and suffix, and tells what it is: an application
// image ("ICX64S08030u.bin"), boot code ("kxz10105.bin") or PoE firmware
// ("icx64xx_poeplus_02.1.0.b004.fw"). A name that is none of them is
// INCOMPATIBLE, as is a file that does not fit the model, the software or
// the boot code of the switch, and one that needs an acknowledgement in the
// metadata AcknowledgeKey the call does not state.
//
// The file is taken whole before any of it goes to the switch, so that one
// cut short or with another hash than kit's HashKey tells never reaches it.
// The switch then gets it by SCP, which SyncProgress tells of, and Validated
// follows once the switch shows it: an image in the code flash it does not
// run, boot code in its boot flash, PoE firmware in the controller of the
// unit UnitKey names. What the switch holds already is Validated at once.
func (o *Software) Install(ctx context.Context, t *kit.Target, stream ospb.OS_InstallServer, req *ospb.TransferRequest) (int64, error) {
	if req.GetStandbySupervisor() {
		return 0, kit.Refuse(ospb.InstallError_NOT_SUPPORTED_ON_BACKUP, "a switch has no standby supervisor; a stack copies an image to its units itself")
	}
	pkg, err := device.ParsePackage(req.GetVersion())
	if err != nil {
		return 0, kit.Refuse(ospb.InstallError_INCOMPATIBLE, "%v", err)
	}
	if !o.installing.CompareAndSwap(false, true) {
		return 0, installFailure(device.ErrInstalling)
	}
	defer o.installing.Store(false)
	ask := device.Request{Package: pkg}
	if ask.Acks, err = acknowledged(ctx); err != nil {
		return 0, err
	}
	md, _ := metadata.FromIncomingContext(ctx)
	switch units := md.Get(UnitKey); len(units) {
	case 0:
	case 1:
		ask.Unit = strings.TrimSpace(units[0])
	default:
		return 0, status.Errorf(codes.InvalidArgument, "the metadata %s names %d units; PoE firmware goes to one at a time", UnitKey, len(units))
	}
	validated := func(description string) error { return kit.Validated(stream, pkg.Name, description) }
	held, err := o.Switch.Admit(ctx, ask)
	switch {
	case err != nil:
		return 0, installFailure(err)
	case held != "":
		return 0, validated(held + "; nothing was copied")
	}
	if err := stream.Send(&ospb.InstallResponse{Response: &ospb.InstallResponse_TransferReady{TransferReady: &ospb.TransferReady{}}}); err != nil {
		return 0, err
	}
	image, err := kit.Receive(stream, req.GetPackageSize(), maxImage)
	if err != nil {
		return 0, err
	}
	if err := kit.CheckHash(ctx, image); err != nil {
		return 0, err
	}
	copied, taken := kit.Progress(stream, len(image))
	done, err := o.Switch.Install(ctx, ask, image, copied)
	sent := taken()
	if t.Refresh != nil {
		t.Refresh()
	}
	switch {
	case err != nil:
		return sent, installFailure(err)
	case done.Already != "":
		return sent, validated(done.Already + "; nothing was copied")
	}
	units := strings.Join(done.Units, ", ")
	switch pkg.Kind {
	case device.PackageBootCode:
		return sent, validated(fmt.Sprintf("the boot flash of unit %s holds the boot code %s; the switch starts with it at its next reload, and nothing is to activate", units, done.Version))
	case device.PackagePoE:
		return sent, validated(fmt.Sprintf("the PoE controller of unit %s runs the firmware %s; nothing is to activate", units, done.Version))
	}
	return sent, validated(fmt.Sprintf("the %s flash of unit %s holds version %s, %d bytes; the boot code and the boot preference are as they were",
		done.Flash, units, done.Version, len(image)))
}

// installFailure is the error of an Install as its stream tells it: an
// InstallError for what the device refuses or fails at, and the error as
// it is where it carries a status.
func installFailure(err error) error {
	switch {
	case errors.Is(err, device.ErrInstalling):
		return kit.Refuse(ospb.InstallError_INSTALL_IN_PROGRESS, "%v", err)
	case errors.Is(err, device.ErrNotAcknowledged):
		return kit.Refuse(ospb.InstallError_INCOMPATIBLE, "%v in the metadata %s", err, AcknowledgeKey)
	case errors.Is(err, device.ErrIncompatible):
		return kit.Refuse(ospb.InstallError_INCOMPATIBLE, "%v", err)
	case errors.Is(err, device.ErrTooLarge):
		return kit.Refuse(ospb.InstallError_TOO_LARGE, "%v", err)
	case errors.Is(err, device.ErrNotShown):
		return kit.Refuse(ospb.InstallError_INTEGRITY_FAIL, "%v", err)
	}
	if _, ok := status.FromError(err); ok {
		return err
	}
	return kit.Refuse(ospb.InstallError_UNSPECIFIED, "%v", err)
}

// Activate makes the application image the request names by its label the
// one the switch boots, with "boot system flash" and "write memory", and
// unless no_reboot is set restarts the switch as Reboot of System does. An
// image of another kind or release than the one the switch runs needs the
// acknowledgement Install needs, and the boot code its release runs with.
// Boot code and PoE firmware have nothing to activate (InvalidArgument):
// the switch starts with the boot code its boot flash holds at its next
// reload, and a unit runs its PoE firmware once Install has Validated it.
func (o *Software) Activate(ctx context.Context, t *kit.Target, req *ospb.ActivateRequest) (*ospb.ActivateResponse, error) {
	failed := func(kind ospb.ActivateError_Type, detail string) (*ospb.ActivateResponse, error) {
		return kit.ActivateFailed(kind, detail), nil
	}
	switch {
	case req.GetStandbySupervisor():
		return failed(ospb.ActivateError_NOT_SUPPORTED_ON_BACKUP, "a switch has no standby supervisor")
	case req.GetBootConfig() != nil:
		return nil, status.Error(codes.InvalidArgument, "boot_config is not supported: the switch boots its saved configuration")
	}
	pkg, err := device.ParsePackage(req.GetVersion())
	switch {
	case err != nil:
		return failed(ospb.ActivateError_NON_EXISTENT_VERSION, err.Error())
	case pkg.Kind == device.PackageBootCode:
		return nil, status.Errorf(codes.InvalidArgument, "%s is boot code, which has nothing to activate: the switch starts with the boot code its boot flash holds at its next reload", pkg.Name)
	case pkg.Kind != device.PackageImage:
		return nil, status.Errorf(codes.InvalidArgument, "%s is %s, which has nothing to activate: Install has it running once it is Validated", pkg.Name, pkg.Kind)
	}
	acks, err := acknowledged(ctx)
	if err != nil {
		return nil, err
	}
	label := pkg.Name
	flash, err := o.Switch.Activate(ctx, label, acks)
	if t.Refresh != nil {
		t.Refresh()
	}
	switch {
	case errors.Is(err, device.ErrNotInstalled):
		return failed(ospb.ActivateError_NON_EXISTENT_VERSION, err.Error())
	case errors.Is(err, device.ErrNotAcknowledged):
		return nil, status.Errorf(codes.FailedPrecondition, "nothing is activated: %v in the metadata %s", err, AcknowledgeKey)
	case errors.Is(err, device.ErrIncompatible):
		return nil, status.Errorf(codes.FailedPrecondition, "nothing is activated: %v", err)
	case err != nil:
		return nil, err
	}
	if !req.GetNoReboot() {
		err := o.Switch.Reboot(ctx, core.RebootOptions{Message: fmt.Sprintf("gNOI OS Activate of %s in the %s flash", label, flash)})
		if err != nil {
			st, _ := status.FromError(err)
			return nil, status.Errorf(st.Code(), "%s is activated in the %s flash, but the switch is not restarted: %s", label, flash, st.Message())
		}
	}
	return &ospb.ActivateResponse{Response: &ospb.ActivateResponse_ActivateOk{ActivateOk: &ospb.ActivateOK{}}}, nil
}

// Verify tells the label of the application image the switch runs and,
// where the image activated last is not the one it restarted into, why. It
// tells nothing of boot code and PoE firmware: Validated of their Install
// is what verifies them, and the state serves their versions.
func (o *Software) Verify(ctx context.Context, _ *kit.Target, _ *ospb.VerifyRequest) (*ospb.VerifyResponse, error) {
	fw, err := o.Switch.Firmware(ctx)
	if err != nil {
		return nil, err
	}
	if fw.Label == "" {
		return nil, status.Error(codes.Unavailable, "\"show version\" does not tell the label of the software")
	}
	return &ospb.VerifyResponse{
		Version:               fw.Label,
		ActivationFailMessage: fw.ActivationFailure,
		VerifyStandby: &ospb.VerifyStandby{State: &ospb.VerifyStandby_StandbyState{
			StandbyState: &ospb.StandbyState{State: ospb.StandbyState_UNSUPPORTED},
		}},
	}, nil
}
