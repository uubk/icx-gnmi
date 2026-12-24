package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	kitgnoi "github.com/uubk/gnxi-kit/v2/cli/gnoi"

	gpb "github.com/openconfig/gnmi/proto/gnmi"
	ospb "github.com/openconfig/gnoi/os"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/uubk/gnxi-kit/v2/gnmitest"
	"github.com/uubk/gnxi-kit/v2/metrics"
	"github.com/uubk/icx-gnmi/v2/sim"
)

// install runs an Install of image as version and returns what the gateway
// answered.
func install(t *testing.T, ctx context.Context, c ospb.OSClient, version string, image []byte, size uint64) []*ospb.InstallResponse {
	t.Helper()
	stream, err := c.Install(ctx)
	if err != nil {
		t.Fatal(err)
	}
	send := func(req *ospb.InstallRequest) {
		if err := stream.Send(req); err != nil && !errors.Is(err, io.EOF) {
			t.Fatalf("Send: %v", err)
		}
	}
	send(&ospb.InstallRequest{Request: &ospb.InstallRequest_TransferRequest{TransferRequest: &ospb.TransferRequest{Version: version, PackageSize: size}}})
	var out []*ospb.InstallResponse
	for {
		resp, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatalf("Install: %v after %v", err, out)
		}
		out = append(out, resp)
		if resp.GetTransferReady() == nil {
			continue
		}
		for chunk := range slices.Chunk(image, 1000) {
			send(&ospb.InstallRequest{Request: &ospb.InstallRequest_TransferContent{TransferContent: chunk}})
		}
		send(&ospb.InstallRequest{Request: &ospb.InstallRequest_TransferEnd{TransferEnd: &ospb.TransferEnd{}}})
	}
}

func last(msgs []*ospb.InstallResponse) *ospb.InstallResponse {
	if len(msgs) == 0 {
		return &ospb.InstallResponse{}
	}
	return msgs[len(msgs)-1]
}

// An image is installed into the flash the switch does not run, shows in
// the state, is activated and booted, and is then the software Verify and
// the state tell of.
func TestOSInstallActivate(t *testing.T) {
	sw := flashed("sw")
	g := serveOperated(t, false, object{"state": "hardware=1h"}, simTarget(t, "lab", sw, nil))
	ctx := t.Context()
	g.value(t, "/fastiron/hostname")
	state := func(path string) string {
		resp, err := g.gnmi.Get(ctx, &gpb.GetRequest{Path: []*gpb.Path{gnmitest.Path(path)}, Encoding: gpb.Encoding_JSON_IETF})
		if err != nil {
			return err.Error()
		}
		return string(resp.GetNotification()[0].GetUpdate()[0].GetVal().GetJsonIetfVal())
	}
	const secondary = "/hardware-oper/unit[id=1]/image-file[name=secondary]/version"
	until(t, "the state does not tell of the flash", func() bool { return state(secondary) == `"08.0.30rT311"` })
	if v, err := g.os.Verify(ctx, &ospb.VerifyRequest{}); err != nil || v.GetVersion() != labelRunning || v.GetActivationFailMessage() != "" ||
		v.GetVerifyStandby().GetStandbyState().GetState() != ospb.StandbyState_UNSUPPORTED {
		t.Fatalf("Verify: %v, %v", v, err)
	}
	if resp, err := g.os.Activate(ctx, &ospb.ActivateRequest{Version: labelNew}); err != nil || resp.GetActivateError().GetType() != ospb.ActivateError_NON_EXISTENT_VERSION {
		t.Fatalf("Activate of software that is not installed: %v, %v", resp, err)
	}

	image := sim.Image(labelNew, versionNew, imageSize)
	sum := sha256.Sum256(image)
	msgs := install(t, metadata.AppendToOutgoingContext(ctx, kitgnoi.HashKey, hex.EncodeToString(sum[:])), g.os, labelNew+".bin", image, imageSize)
	if v := last(msgs).GetValidated(); v == nil || v.GetVersion() != labelNew || !strings.Contains(v.GetDescription(), "secondary flash of unit 1 holds version "+versionNew) {
		t.Fatalf("Install: %v", msgs)
	}
	// An image this small goes to the switch in one piece.
	if len(msgs) != 3 || msgs[0].GetTransferReady() == nil || msgs[1].GetSyncProgress().GetPercentageTransferred() != 100 {
		t.Errorf("Install told %v", msgs)
	}
	primary, standby, booted := sw.FlashState()
	if standby != (sim.FlashImage{Label: labelNew, Version: versionNew, Size: imageSize}) || primary.Label != labelRunning || booted != sim.FlashPrimary {
		t.Fatalf("the flash holds %+v and %+v, booted from %s", primary, standby, booted)
	}
	// The state tells of the image without waiting for its next read.
	until(t, "the state does not tell of the image: "+state(secondary), func() bool { return state(secondary) == `"`+versionNew+`"` })
	// Software a flash holds is not copied again.
	if msgs := install(t, ctx, g.os, labelNew, image, 0); len(msgs) != 1 || msgs[0].GetValidated() == nil {
		t.Errorf("Install of software the flash holds: %v", msgs)
	}

	// With changes that are not saved nothing is activated: it saves.
	if _, err := g.gnmi.Set(ctx, setHostname("changed")); err != nil {
		t.Fatal(err)
	}
	typed := len(sw.Lines())
	if _, err := g.os.Activate(ctx, &ospb.ActivateRequest{Version: labelNew}); status.Code(err) != codes.FailedPrecondition || len(sw.Lines()) != typed {
		t.Fatalf("Activate with changes that are not saved: %v; the switch took %v", err, sw.Lines()[typed:])
	}
	if _, err := g.gnmi.Set(ctx, &gpb.SetRequest{Update: []*gpb.Update{saveNow()}}); err != nil {
		t.Fatal(err)
	}
	if resp, err := g.os.Activate(ctx, &ospb.ActivateRequest{Version: labelNew, NoReboot: true}); err != nil || resp.GetActivateOk() == nil {
		t.Fatalf("Activate without a reboot: %v, %v", resp, err)
	}
	if got := typedText(sw.Lines()); !strings.HasSuffix(got, "boot system flash secondary\nend\n") || !strings.Contains(sw.Saved(), "boot sys fl sec") || typedCommand(sw, "reload") != 0 {
		t.Fatalf("the switch took %q, saved %q, and was told %v", got, sw.Saved(), sw.Commands())
	}
	until(t, "the state does not tell of the boot preference", func() bool { return state("/hardware-oper/boot-preference") == `["flash secondary"]` })
	if v, err := g.os.Verify(ctx, &ospb.VerifyRequest{}); err != nil || v.GetVersion() != labelRunning {
		t.Errorf("Verify before the reboot: %v, %v", v, err)
	}
	// Activating again types nothing, and reboots.
	lines := len(sw.Lines())
	if resp, err := g.os.Activate(ctx, &ospb.ActivateRequest{Version: labelNew}); err != nil || resp.GetActivateOk() == nil {
		t.Fatalf("Activate: %v, %v", resp, err)
	}
	g.restarted(t, ctx, 1)
	if len(sw.Lines()) != lines || typedCommand(sw, "reload") != 1 {
		t.Errorf("the switch took %v and was told %v", sw.Lines()[lines:], sw.Commands())
	}
	if v, err := g.os.Verify(ctx, &ospb.VerifyRequest{}); err != nil || v.GetVersion() != labelNew || v.GetActivationFailMessage() != "" {
		t.Errorf("Verify after the reboot: %v, %v", v, err)
	}
	if _, _, booted := sw.FlashState(); booted != sim.FlashSecondary {
		t.Errorf("the switch booted its %s flash", booted)
	}
	until(t, "the state does not tell of the software", func() bool { return state("/hardware-oper/unit[id=1]/image") == `"`+labelNew+`"` })
	if got := g.value(t, "/fastiron/hostname"); got != `"changed"` {
		t.Errorf("hostname %s after the reboot", got)
	}
	// The next image goes to the flash the switch now does not run.
	next := sim.Image("ICX64S08030w", "08.0.30wT311", 4000)
	if msgs := install(t, ctx, g.os, "ICX64S08030w", next, 0); last(msgs).GetValidated() == nil || !strings.Contains(last(msgs).GetValidated().GetDescription(), "primary flash") {
		t.Errorf("Install after the reboot: %v", msgs)
	}
	_, text := scrape(t, g.metrics, metrics.PathMetrics)
	for series, want := range map[string]float64{
		`icx_gnmi_operations_total{target="lab",operation="os_install",outcome="ok"}`:       3,
		`icx_gnmi_operations_total{target="lab",operation="os_activate",outcome="ok"}`:      2,
		`icx_gnmi_operations_total{target="lab",operation="os_activate",outcome="refused"}`: 2,
		`icx_gnmi_os_install_bytes_total{target="lab"}`:                                     imageSize + 4000,
	} {
		if got, ok := sample(text, series); !ok || got != want {
			t.Errorf("%s = %v, %t; want %v", series, got, ok, want)
		}
	}
}

// An image that does not fit, does not arrive whole or is not what it says
// is refused, where possible before the flash is touched; one the switch
// does not boot is told of after the reboot.
func TestOSInstallFailures(t *testing.T) {
	good := sim.Image(labelNew, versionNew, imageSize)
	untouched := sim.FlashImage{Label: labelStandby, Version: "08.0.30rT311", Size: 4000}
	cases := []struct {
		name    string
		version string
		image   []byte
		size    uint64
		hash    string
		flash   func(*sim.Flash)
		kind    ospb.InstallError_Type
		detail  string
		// standby is what the flash the switch does not run holds after.
		standby sim.FlashImage
	}{
		{name: "another platform", version: "FCXR08030u", image: good, kind: ospb.InstallError_INCOMPATIBLE, detail: "an image for FCX", standby: untouched},
		{name: "a router image", version: "ICX64R08030v", image: good, kind: ospb.InstallError_INCOMPATIBLE, detail: "a router image, which the ICX6430-C12 does not run", standby: untouched},
		{name: "another release", version: "ICX64S08040", image: good, kind: ospb.InstallError_INCOMPATIBLE,
			detail: `is of release 08040, and the switch (ICX6430-C12) runs ICX64S08030u; a request that means it acknowledges "release" in the metadata x-gnoi-acknowledge`, standby: untouched},
		{name: "a file of no kind", version: "8.0.30v", image: good, kind: ospb.InstallError_INCOMPATIBLE, detail: "does not tell what it is", standby: untouched},
		{name: "a file of no kind with a suffix", version: "firmware.bin", image: good, kind: ospb.InstallError_INCOMPATIBLE, detail: "does not tell what it is", standby: untouched},
		{name: "another hash", version: labelNew, image: good, hash: strings.Repeat("0", 64), kind: ospb.InstallError_INTEGRITY_FAIL, detail: "SHA-256", standby: untouched},
		{name: "cut short", version: labelNew, image: good, size: imageSize + 1, kind: ospb.InstallError_INTEGRITY_FAIL, detail: "package_size", standby: untouched},
		{name: "no room", version: labelNew, image: sim.Image(labelNew, versionNew, 12000), kind: ospb.InstallError_TOO_LARGE, detail: "10000 free", standby: untouched},
		{name: "the connection drops", version: labelNew, image: good, flash: func(f *sim.Flash) { f.DropAfter = 3000 },
			kind: ospb.InstallError_UNSPECIFIED, detail: "secondary flash may be empty"},
		{name: "not an image", version: labelNew, image: []byte(strings.Repeat("garbage ", 400)), kind: ospb.InstallError_UNSPECIFIED, detail: "File type check failed"},
		{name: "another image than it says", version: labelNew, image: sim.Image("ICX64S08030w", "08.0.30wT311", imageSize),
			kind: ospb.InstallError_INCOMPATIBLE, detail: "holds ICX64S08030w.bin, not " + labelNew, standby: sim.FlashImage{Label: "ICX64S08030w", Version: "08.0.30wT311", Size: imageSize}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sw := flashed("sw")
			if c.flash != nil {
				c.flash(sw.Flash)
			}
			g := serveOperated(t, false, nil, simTarget(t, "lab", sw, nil))
			ctx := t.Context()
			g.value(t, "/fastiron/hostname")
			if c.hash != "" {
				ctx = metadata.AppendToOutgoingContext(ctx, kitgnoi.HashKey, c.hash)
			}
			msgs := install(t, ctx, g.os, c.version, c.image, c.size)
			if e := last(msgs).GetInstallError(); e == nil || e.GetType() != c.kind || !strings.Contains(e.GetDetail(), c.detail) {
				t.Errorf("Install: %v; want %v with %q", msgs, c.kind, c.detail)
			}
			primary, standby, booted := sw.FlashState()
			if standby != c.standby || primary.Label != labelRunning || booted != sim.FlashPrimary {
				t.Errorf("the flash holds %+v and %+v, booted from %s; want %+v in the second", primary, standby, booted, c.standby)
			}
			if v, err := g.os.Verify(t.Context(), &ospb.VerifyRequest{}); err != nil || v.GetVersion() != labelRunning {
				t.Errorf("Verify: %v, %v", v, err)
			}
			// Nothing but a boot preference would make the switch boot it.
			if len(sw.Lines()) != 0 || sw.Saves() != 0 {
				t.Errorf("the switch took %v and saved %d times", sw.Lines(), sw.Saves())
			}
		})
	}

	t.Run("the image does not boot", func(t *testing.T) {
		sw := flashed("sw")
		sw.Flash.Unbootable = []string{sim.FlashSecondary}
		g := serveOperated(t, false, nil, simTarget(t, "lab", sw, nil))
		ctx := t.Context()
		g.value(t, "/fastiron/hostname")
		if msgs := install(t, ctx, g.os, labelNew, good, 0); last(msgs).GetValidated() == nil {
			t.Fatalf("Install: %v", msgs)
		}
		if resp, err := g.os.Activate(ctx, &ospb.ActivateRequest{Version: labelNew}); err != nil || resp.GetActivateOk() == nil {
			t.Fatalf("Activate: %v, %v", resp, err)
		}
		g.restarted(t, ctx, 1)
		v, err := g.os.Verify(ctx, &ospb.VerifyRequest{})
		if err != nil || v.GetVersion() != labelRunning || !strings.Contains(v.GetActivationFailMessage(), "restarted into "+labelRunning+" from its primary flash, not into "+labelNew) {
			t.Errorf("Verify: %v, %v", v, err)
		}
	})
}

// A second Install for a switch is refused before it sends its file, while
// the first one waits for its own.
func TestOSInstallOneAtATime(t *testing.T) {
	sw := flashed("sw")
	g := serveOperated(t, false, nil, simTarget(t, "lab", sw, nil))
	g.value(t, "/fastiron/hostname")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	first, err := g.os.Install(ctx)
	if err != nil {
		t.Fatal(err)
	}
	req := &ospb.TransferRequest{Version: labelNew, PackageSize: imageSize}
	if err := first.Send(&ospb.InstallRequest{Request: &ospb.InstallRequest_TransferRequest{TransferRequest: req}}); err != nil {
		t.Fatal(err)
	}
	if resp, err := first.Recv(); err != nil || resp.GetTransferReady() == nil {
		t.Fatalf("the first Install: %v, %v; want TransferReady", resp, err)
	}
	second := install(t, t.Context(), g.os, labelNew, nil, imageSize)
	if len(second) != 1 || second[0].GetInstallError().GetType() != ospb.InstallError_INSTALL_IN_PROGRESS {
		t.Errorf("the second Install: %v; want INSTALL_IN_PROGRESS alone", second)
	}
}
