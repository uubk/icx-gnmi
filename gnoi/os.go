package gnoi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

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
	// progressEvery is how many bytes come in between two messages of
	// progress, and syncEvery how many percent go to the switch.
	progressEvery = 1 << 20
	syncEvery     = 5
)

// software is gNOI OS.
type software struct {
	ospb.UnimplementedOSServer
	s *backend
}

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
// cut short or with another hash than HashKey tells never reaches it. The
// switch then gets it by SCP, which SyncProgress tells of, and Validated
// follows once the switch shows it: an image in the code flash it does not
// run, boot code in its boot flash, PoE firmware in the controller of the
// unit UnitKey names. What the switch holds already is Validated at once.
func (o *software) Install(stream ospb.OS_InstallServer) error {
	ctx := stream.Context()
	t := o.s.target
	first, err := stream.Recv()
	if err != nil {
		return err
	}
	req := first.GetTransferRequest()
	if req == nil {
		return status.Error(codes.InvalidArgument, "an Install starts with a transfer_request")
	}
	started := time.Now()
	sent, err := o.install(ctx, stream, t, req)
	op := core.Operation{Target: o.s.name, Kind: core.KindInstall, Outcome: core.OutcomeOf(err), Took: time.Since(started), Bytes: sent}
	var refusal installError
	if errors.As(err, &refusal) {
		op.Outcome = core.OperationFailed
		if sent == 0 {
			op.Outcome = core.OperationRefused
		}
		o.s.done(op)
		t.Log.Warn("software image not installed", "type", refusal.msg.GetType().String(), "detail", refusal.msg.GetDetail())
		return stream.Send(&ospb.InstallResponse{Response: &ospb.InstallResponse_InstallError{InstallError: refusal.msg}})
	}
	o.s.done(op)
	return err
}

// installError is an error told as an InstallError of the stream.
type installError struct{ msg *ospb.InstallError }

func (e installError) Error() string { return e.msg.GetDetail() }

func refuse(kind ospb.InstallError_Type, format string, args ...any) error {
	return installError{&ospb.InstallError{Type: kind, Detail: fmt.Sprintf(format, args...)}}
}

// install runs an Install after its first message and returns how many
// bytes the switch took.
func (o *software) install(ctx context.Context, stream ospb.OS_InstallServer, t *Target, req *ospb.TransferRequest) (int64, error) {
	if req.GetStandbySupervisor() {
		return 0, refuse(ospb.InstallError_NOT_SUPPORTED_ON_BACKUP, "a switch has no standby supervisor; a stack copies an image to its units itself")
	}
	pkg, err := device.ParsePackage(req.GetVersion())
	if err != nil {
		return 0, refuse(ospb.InstallError_INCOMPATIBLE, "%v", err)
	}
	if _, busy := o.s.installing.LoadOrStore(t.Switch, true); busy {
		return 0, installFailure(device.ErrInstalling)
	}
	defer o.s.installing.Delete(t.Switch)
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
	validated := func(description string) error {
		return stream.Send(&ospb.InstallResponse{Response: &ospb.InstallResponse_Validated{Validated: &ospb.Validated{Version: pkg.Name, Description: description}}})
	}
	held, err := t.Switch.Admit(ctx, ask)
	switch {
	case err != nil:
		return 0, installFailure(err)
	case held != "":
		return 0, validated(held + "; nothing was copied")
	}
	if err := stream.Send(&ospb.InstallResponse{Response: &ospb.InstallResponse_TransferReady{TransferReady: &ospb.TransferReady{}}}); err != nil {
		return 0, err
	}
	image, err := receive(stream, req.GetPackageSize())
	if err != nil {
		return 0, err
	}
	if err := checkHash(ctx, image); err != nil {
		return 0, err
	}
	var sent int64
	last := -syncEvery
	done, err := t.Switch.Install(ctx, ask, image, func(n int64) {
		sent = n
		if pct := int(n * 100 / int64(len(image))); pct >= last+syncEvery || pct == 100 && last != 100 {
			last = pct
			// A client that is gone ends the copy through ctx.
			_ = stream.Send(&ospb.InstallResponse{Response: &ospb.InstallResponse_SyncProgress{SyncProgress: &ospb.SyncProgress{PercentageTransferred: uint32(pct)}}})
		}
	})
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
		return refuse(ospb.InstallError_INSTALL_IN_PROGRESS, "%v", err)
	case errors.Is(err, device.ErrNotAcknowledged):
		return refuse(ospb.InstallError_INCOMPATIBLE, "%v in the metadata %s", err, AcknowledgeKey)
	case errors.Is(err, device.ErrIncompatible):
		return refuse(ospb.InstallError_INCOMPATIBLE, "%v", err)
	case errors.Is(err, device.ErrTooLarge):
		return refuse(ospb.InstallError_TOO_LARGE, "%v", err)
	case errors.Is(err, device.ErrNotShown):
		return refuse(ospb.InstallError_INTEGRITY_FAIL, "%v", err)
	}
	if _, ok := status.FromError(err); ok {
		return err
	}
	return refuse(ospb.InstallError_UNSPECIFIED, "%v", err)
}

// receive takes the image of an Install up to its transfer_end, and tells
// the client how much of it came. size is the size the request names, zero
// for none.
func receive(stream ospb.OS_InstallServer, size uint64) ([]byte, error) {
	if size > maxImage {
		return nil, refuse(ospb.InstallError_TOO_LARGE, "an image of %d bytes; the gateway takes up to %d", size, maxImage)
	}
	image := make([]byte, 0, size)
	told := 0
	for {
		msg, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			return nil, status.Error(codes.Aborted, "the stream ended before transfer_end; nothing was copied to the switch")
		}
		if err != nil {
			return nil, err
		}
		switch m := msg.GetRequest().(type) {
		case *ospb.InstallRequest_TransferContent:
			if len(image)+len(m.TransferContent) > maxImage {
				return nil, refuse(ospb.InstallError_TOO_LARGE, "an image of more than %d bytes", maxImage)
			}
			image = append(image, m.TransferContent...)
			if len(image)-told >= progressEvery {
				told = len(image)
				if err := stream.Send(&ospb.InstallResponse{Response: &ospb.InstallResponse_TransferProgress{TransferProgress: &ospb.TransferProgress{BytesReceived: uint64(told)}}}); err != nil {
					return nil, err
				}
			}
		case *ospb.InstallRequest_TransferEnd:
			switch {
			case len(image) == 0:
				return nil, refuse(ospb.InstallError_PARSE_FAIL, "an image without content")
			case size != 0 && uint64(len(image)) != size:
				return nil, refuse(ospb.InstallError_INTEGRITY_FAIL, "%d bytes came where package_size tells %d", len(image), size)
			}
			return image, nil
		default:
			return nil, status.Error(codes.InvalidArgument, "a transfer_request stands only at the start of an Install")
		}
	}
}

// checkHash checks image against the hash the metadata of the call tells,
// if any.
func checkHash(ctx context.Context, image []byte) error {
	md, _ := metadata.FromIncomingContext(ctx)
	want := md.Get(HashKey)
	if len(want) == 0 {
		return nil
	}
	sum := sha256.Sum256(image)
	if got := hex.EncodeToString(sum[:]); len(want) != 1 || !strings.EqualFold(strings.TrimSpace(want[0]), got) {
		return refuse(ospb.InstallError_INTEGRITY_FAIL, "the image of %d bytes has the SHA-256 %s, not the one the metadata %s tells", len(image), got, HashKey)
	}
	return nil
}

// Activate makes the application image the request names by its label the
// one the switch boots, with "boot system flash" and "write memory", and
// unless no_reboot is set restarts the switch as Reboot of System does. An
// image of another kind or release than the one the switch runs needs the
// acknowledgement Install needs, and the boot code its release runs with.
// Boot code and PoE firmware have nothing to activate (InvalidArgument):
// the switch starts with the boot code its boot flash holds at its next
// reload, and a unit runs its PoE firmware once Install has Validated it.
func (o *software) Activate(ctx context.Context, req *ospb.ActivateRequest) (*ospb.ActivateResponse, error) {
	t := o.s.target
	started := time.Now()
	resp, err := activate(ctx, t, req)
	op := core.Operation{Target: o.s.name, Kind: core.KindActivate, Outcome: core.OutcomeOf(err), Took: time.Since(started)}
	if resp.GetActivateError() != nil {
		op.Outcome = core.OperationRefused
	}
	o.s.done(op)
	return resp, err
}

func activate(ctx context.Context, t *Target, req *ospb.ActivateRequest) (*ospb.ActivateResponse, error) {
	failed := func(kind ospb.ActivateError_Type, detail string) (*ospb.ActivateResponse, error) {
		return &ospb.ActivateResponse{Response: &ospb.ActivateResponse_ActivateError{ActivateError: &ospb.ActivateError{Type: kind, Detail: detail}}}, nil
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
	flash, err := t.Switch.Activate(ctx, label, acks)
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
		err := t.Switch.Reboot(ctx, core.RebootOptions{Message: fmt.Sprintf("gNOI OS Activate of %s in the %s flash", label, flash)})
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
func (o *software) Verify(ctx context.Context, _ *ospb.VerifyRequest) (*ospb.VerifyResponse, error) {
	t := o.s.target
	fw, err := t.Switch.Firmware(ctx)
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
