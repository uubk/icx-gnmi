package gateway

import (
	"context"
	"strings"
	"testing"

	gpb "github.com/openconfig/gnmi/proto/gnmi"
	ospb "github.com/openconfig/gnoi/os"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/gnmitest"
	"github.com/uubk/icx-gnmi/v2/device"
	"github.com/uubk/icx-gnmi/v2/gnoi"
	"github.com/uubk/icx-gnmi/v2/sim"
)

// versionICX6450 is "show version" of an ICX6450 with PoE, as the manual
// prints one (admin guide p.86), without its uptime.
const versionICX6450 = `  Copyright (c) 1996-2016 Brocade Communications Systems, Inc. All rights reserved.
    UNIT 1: compiled on Apr 23 2020 at 10:57:26 labeled as ICX64S08030u
		(8563580 bytes) from Primary ICX64S08030u.bin
        SW: Version 08.0.30uT311
  Boot-Monitor Image size = 774980, Version:10.1.05T310 (kxz10105)
  HW: Stackable ICX6450-24P
`

// The boot code and the PoE firmware of the tests.
const (
	bootOld     = "10.1.01T310"
	bootFile    = "kxz10105.bin"
	bootShown   = "10.1.05T310"
	poeFile     = "icx64xx_poeplus_02.1.0.b004.fw"
	poeShown    = "02.1.0"
	bootVersion = "/hardware-oper/unit[id=1]/image-file[name=boot-monitor]/version"
)

// acking is ctx with what a call acknowledges.
func acking(ctx context.Context, acks ...device.Ack) context.Context {
	for _, a := range acks {
		ctx = metadata.AppendToOutgoingContext(ctx, gnoi.AcknowledgeKey, string(a))
	}
	return ctx
}

// refusedInstall checks that an Install ended in an InstallError of kind
// that says detail.
func refusedInstall(t *testing.T, what string, msgs []*ospb.InstallResponse, kind ospb.InstallError_Type, detail string) {
	t.Helper()
	if e := last(msgs).GetInstallError(); e == nil || e.GetType() != kind || !strings.Contains(e.GetDetail(), detail) || len(msgs) != 1 {
		t.Errorf("%s: %v; want %v with %q before any of the file is asked for", what, msgs, kind, detail)
	}
}

// Boot code is written for an administrator who acknowledges it, where it
// is the boot code of the model and of a release the gateway knows; the
// switch then shows it, and so does the state.
func TestOSBootCode(t *testing.T) {
	sw := flashed("sw")
	sw.Flash.Boot = bootOld
	g := serveOperated(t, true, object{"state": "hardware=1h"}, simTarget(t, "lab", sw, nil))
	ctx := by(t.Context(), tokenAdmin)
	state := func(path string) string {
		resp, err := g.gnmi.Get(ctx, &gpb.GetRequest{Path: []*gpb.Path{gnmitest.Path(path)}, Encoding: gpb.Encoding_JSON_IETF})
		if err != nil {
			return err.Error()
		}
		return string(resp.GetNotification()[0].GetUpdate()[0].GetVal().GetJsonIetfVal())
	}
	until(t, "the state does not tell of the boot code", func() bool { return state(bootVersion) == `"`+bootOld+`"` })
	code := sim.BootCode("kxz10105", bootShown, 3000)
	ack := acking(ctx, device.AckBootCode)

	refused := []struct {
		name    string
		ctx     context.Context
		version string
		detail  string
	}{
		{"not acknowledged", ctx, bootFile, `replaces the boot code of the ICX6430-C12, which does not start with a bad one; a request that means it acknowledges "boot-code" in the metadata x-gnoi-acknowledge`},
		{"another acknowledgement", acking(ctx, device.AckPoE, device.AckRelease, device.AckKind), bootFile, `acknowledges "boot-code"`},
		{"of another platform", ack, "grz10100.bin", "no boot code of the ICX6430-C12, whose is named kxzxxxxx.bin"},
		{"of a version the gateway does not know", ack, "kxz10106.bin", "knows no release of ICX64 that runs with the boot code 10.1.06"},
		{"of another family of switches", ack, "spz10105.bin", "no boot code of the ICX6430-C12"},
		{"for a unit", metadata.AppendToOutgoingContext(ack, gnoi.UnitKey, "1"), bootFile, "a unit is named for PoE firmware alone"},
	}
	for _, c := range refused {
		refusedInstall(t, c.name, install(t, c.ctx, g.os, c.version, code, 0), ospb.InstallError_INCOMPATIBLE, c.detail)
	}
	// An acknowledgement the gateway does not know may be a misspelt one.
	stream, err := g.os.Install(metadata.AppendToOutgoingContext(ctx, gnoi.AcknowledgeKey, "bootcode"))
	if err != nil {
		t.Fatal(err)
	}
	if err := stream.Send(&ospb.InstallRequest{Request: &ospb.InstallRequest_TransferRequest{TransferRequest: &ospb.TransferRequest{Version: bootFile}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := stream.Recv(); status.Code(err) != codes.InvalidArgument || !strings.Contains(err.Error(), `acknowledges "bootcode"`) {
		t.Errorf("Install with an acknowledgement that is none: %v; want InvalidArgument", err)
	}
	// Writing boot code takes the role admin.
	stream, err = g.os.Install(acking(by(t.Context(), tokenWrite), device.AckBootCode))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := stream.Recv(); status.Code(err) != codes.PermissionDenied {
		t.Errorf("Install of boot code by a caller that may only Set: %v; want PermissionDenied", err)
	}
	// A file too large for boot code never reaches the boot flash.
	if e := last(install(t, ack, g.os, bootFile, sim.Image(labelNew, versionNew, 3<<20), 0)).GetInstallError(); e.GetType() != ospb.InstallError_TOO_LARGE {
		t.Errorf("Install of 3 MB as boot code: %v", e)
	}
	if boot, _ := sw.BootState(); boot != bootOld {
		t.Fatalf("the switch holds the boot code %s after what was refused", boot)
	}

	msgs := install(t, ack, g.os, bootFile, code, 3000)
	v := last(msgs).GetValidated()
	if v == nil || v.GetVersion() != "kxz10105" || !strings.Contains(v.GetDescription(), "the boot flash of unit 1 holds the boot code "+bootShown+"; the switch starts with it at its next reload") {
		t.Fatalf("Install: %v", msgs)
	}
	if boot, _ := sw.BootState(); boot != bootShown {
		t.Errorf("the switch holds the boot code %s", boot)
	}
	primary, standby, booted := sw.FlashState()
	if primary.Label != labelRunning || standby.Label != labelStandby || booted != sim.FlashPrimary || len(sw.Lines()) != 0 || sw.Saves() != 0 || typedCommand(sw, "reload") != 0 {
		t.Errorf("the code flashes hold %+v and %+v; the switch took %v and was told %v", primary, standby, sw.Lines(), sw.Commands())
	}
	until(t, "the state does not tell of the boot code: "+state(bootVersion), func() bool { return state(bootVersion) == `"`+bootShown+`"` })
	// Boot code the switch holds is not written again, acknowledged or not.
	if msgs := install(t, ctx, g.os, "kxz10105", code, 0); len(msgs) != 1 || !strings.Contains(msgs[0].GetValidated().GetDescription(), "already; nothing was copied") {
		t.Errorf("Install of the boot code it holds: %v", msgs)
	}
	// Nothing is to activate, and Verify tells of the image alone.
	if _, err := g.os.Activate(ctx, &ospb.ActivateRequest{Version: bootFile}); status.Code(err) != codes.InvalidArgument || !strings.Contains(err.Error(), "nothing to activate") {
		t.Errorf("Activate of boot code: %v; want InvalidArgument", err)
	}
	if v, err := g.os.Verify(ctx, &ospb.VerifyRequest{}); err != nil || v.GetVersion() != labelRunning {
		t.Errorf("Verify: %v, %v", v, err)
	}
	for _, want := range []string{`msg="the switch holds the boot code, and starts with it at its next reload"`, "file=kxz10105.bin", "by=root"} {
		if !strings.Contains(g.log.String(), want) {
			t.Errorf("the log lacks %q:\n%s", want, g.log.String())
		}
	}
}

// An image of another release and of the other kind is installed and
// activated for a request that acknowledges both, once the boot code its
// release runs with is there; the switch comes back as a router, and the
// gateway serves it as one.
func TestOSReleaseAndKind(t *testing.T) {
	const (
		older  = "ICX64S08020b"
		router = "ICX64R08030u"
	)
	sw := flashed("sw")
	sw.Version = versionICX6450
	sw.Oper.Model = "ICX6450-24P"
	sw.Image = conf.SwitchImage
	sw.Flash.Primary = sim.FlashImage{Label: older, Version: "08.0.20bT311", Size: 4096}
	sw.Flash.Boot = bootOld
	sw.Flash.BootNeeds = map[string]string{"08030": "10.1.05"}
	g := serveOperated(t, false, object{"state": "hardware=1h"}, simTarget(t, "lab", sw, nil))
	ctx := t.Context()
	g.value(t, "/fastiron/hostname")
	routerID := &gpb.SetRequest{Update: []*gpb.Update{{Path: gnmitest.Path("/fastiron/ip/router-id"), Val: &gpb.TypedValue{Value: &gpb.TypedValue_StringVal{StringVal: "192.0.2.9"}}}}}
	if _, err := g.gnmi.Set(ctx, routerID); status.Code(err) != codes.InvalidArgument || !strings.Contains(err.Error(), "switch image "+older) {
		t.Fatalf("Set of a router id on a switch image: %v", err)
	}
	image := sim.Image(router, "08.0.30uT313", imageSize)
	both := acking(ctx, device.AckKind, device.AckRelease)
	refusedInstall(t, "not acknowledged", install(t, ctx, g.os, router, image, 0), ospb.InstallError_INCOMPATIBLE, `acknowledges "image-kind" in the metadata x-gnoi-acknowledge`)
	refusedInstall(t, "the kind acknowledged alone", install(t, acking(ctx, device.AckKind), g.os, router, image, 0), ospb.InstallError_INCOMPATIBLE,
		`is of release 08030, and the switch (ICX6450-24P) runs `+older+`; a request that means it acknowledges "release"`)
	refusedInstall(t, "without the boot code", install(t, both, g.os, router, image, 0), ospb.InstallError_INCOMPATIBLE,
		"release 08030 runs with the boot code 10.1.05, and unit 1 holds 10.1.01: install kxz10105.bin first")
	refusedInstall(t, "a release before 08.0.00", install(t, both, g.os, "ICX64S07400", image, 0), ospb.InstallError_INCOMPATIBLE, "downgrade_to")
	refusedInstall(t, "a release the gateway knows no boot code of", install(t, both, g.os, "ICX64R08040", image, 0), ospb.InstallError_INCOMPATIBLE, "guesses none")
	if _, standby, _ := sw.FlashState(); standby.Label != labelStandby {
		t.Fatalf("the flash holds %+v after what was refused", standby)
	}

	if msgs := install(t, acking(ctx, device.AckBootCode), g.os, bootFile, sim.BootCode("kxz10105", bootShown, 3000), 0); last(msgs).GetValidated() == nil {
		t.Fatalf("Install of the boot code: %v", msgs)
	}
	if msgs := install(t, both, g.os, router+".bin", image, 0); last(msgs).GetValidated() == nil {
		t.Fatalf("Install: %v", msgs)
	}
	if _, err := g.os.Activate(ctx, &ospb.ActivateRequest{Version: router}); status.Code(err) != codes.FailedPrecondition || !strings.Contains(err.Error(), "x-gnoi-acknowledge") || len(sw.Lines()) != 0 {
		t.Fatalf("Activate without the acknowledgements: %v; the switch took %v", err, sw.Lines())
	}
	if resp, err := g.os.Activate(both, &ospb.ActivateRequest{Version: router}); err != nil || resp.GetActivateOk() == nil {
		t.Fatalf("Activate: %v, %v", resp, err)
	}
	g.restarted(t, ctx, 1)
	if v, err := g.os.Verify(ctx, &ospb.VerifyRequest{}); err != nil || v.GetVersion() != router || v.GetActivationFailMessage() != "" {
		t.Errorf("Verify after the reboot: %v, %v", v, err)
	}
	if _, _, booted := sw.FlashState(); booted != sim.FlashSecondary {
		t.Errorf("the switch booted its %s flash", booted)
	}
	// The gateway takes the switch for the router it now is.
	if _, err := g.gnmi.Set(ctx, routerID); err != nil {
		t.Errorf("Set of a router id on the router image: %v", err)
	}
	if got := typedText(sw.Lines()); !strings.Contains(got, "ip router-id 192.0.2.9\n") {
		t.Errorf("the switch took %q", got)
	}
	until(t, "the state does not tell of the software", func() bool {
		return getState(t, g.gnmi, "/hardware-oper/unit[id=1]/image") == `"`+router+`"`
	})
}

// With boot code older than its release needs the image of a flash does
// not start, and Verify says so: what the gateway refuses to do, a switch
// that was given the image by hand does.
func TestOSImageWithoutItsBootCode(t *testing.T) {
	sw := flashed("sw")
	sw.Version = versionICX6450
	sw.Oper.Model = "ICX6450-24P"
	sw.Flash.Primary = sim.FlashImage{Label: "ICX64S08020b", Version: "08.0.20bT311", Size: 4096}
	sw.Flash.Secondary = sim.FlashImage{Label: labelRunning, Version: "08.0.30uT311", Size: 4000}
	sw.Flash.Boot = bootOld
	sw.Flash.BootNeeds = map[string]string{"08030": "10.1.05"}
	g := serveOperated(t, false, nil, simTarget(t, "lab", sw, nil))
	ctx := acking(t.Context(), device.AckRelease)
	g.value(t, "/fastiron/hostname")
	_, err := g.os.Activate(ctx, &ospb.ActivateRequest{Version: labelRunning})
	if status.Code(err) != codes.FailedPrecondition || !strings.Contains(err.Error(), "install kxz10105.bin first") || len(sw.Lines()) != 0 || typedCommand(sw, "reload") != 0 {
		t.Errorf("Activate of an image the boot code is too old for: %v; the switch took %v", err, sw.Lines())
	}
}

// PoE firmware is written to the unit named, for a request that
// acknowledges it, where the manual names one for the model.
func TestOSPoEFirmware(t *testing.T) {
	sw := flashed("sw")
	sw.Version = versionICX6450
	sw.Oper.Model = "ICX6450-24P"
	sw.RunningConfig = "hostname sw\n!\ninterface ethernet 1/1/1\n inline power\n!\nend\n"
	sw.Flash.Boot = bootShown
	sw.Flash.PoE, sw.Flash.PoEProduct = map[string]string{"1": "02.0.9"}, "icx64xx"
	g := serveOperated(t, false, object{"state": "poe=1h"}, simTarget(t, "lab", sw, nil))
	ctx := t.Context()
	g.value(t, "/fastiron/hostname")
	const firmware = "/poe-oper/unit[id=1]/firmware-version"
	if got := getState(t, g.gnmi, firmware); got != `"02.0.9"` {
		t.Fatalf("the state tells of the PoE firmware %s", got)
	}
	file := sim.PoEFirmware("icx64xx", poeShown, 2000)
	ack := acking(ctx, device.AckPoE)
	refusedInstall(t, "not acknowledged", install(t, ctx, g.os, poeFile, file, 0), ospb.InstallError_INCOMPATIBLE,
		`replaces the PoE firmware 02.0.9 of unit 1, which powers no port meanwhile; a request that means it acknowledges "poe-firmware" in the metadata x-gnoi-acknowledge`)
	refusedInstall(t, "of another product", install(t, ack, g.os, "fcx_poeplus_02.1.0.b004.fw", file, 0), ospb.InstallError_INCOMPATIBLE, "no PoE firmware of the ICX6450-24P, whose is named icx64xx_poeplus_x.fw")
	refusedInstall(t, "of the compact model", install(t, ack, g.os, "icx64xxc12_poeplus_02.03.09.fw", file, 0), ospb.InstallError_INCOMPATIBLE, "no PoE firmware of the ICX6450-24P")
	refusedInstall(t, "for a unit it has not", install(t, metadata.AppendToOutgoingContext(ack, gnoi.UnitKey, "2"), g.os, poeFile, file, 0), ospb.InstallError_INCOMPATIBLE, `no unit "2"`)
	if _, poe := sw.BootState(); poe["1"] != "02.0.9" {
		t.Fatalf("the unit runs %v after what was refused", poe)
	}
	msgs := install(t, metadata.AppendToOutgoingContext(ack, gnoi.UnitKey, "1"), g.os, poeFile, file, 0)
	if v := last(msgs).GetValidated(); v == nil || v.GetVersion() != "icx64xx_poeplus_02.1.0.b004" || !strings.Contains(v.GetDescription(), "the PoE controller of unit 1 runs the firmware "+poeShown) {
		t.Fatalf("Install: %v", msgs)
	}
	if _, poe := sw.BootState(); poe["1"] != poeShown {
		t.Errorf("the unit runs %v", poe)
	}
	until(t, "the state does not tell of the PoE firmware", func() bool { return getState(t, g.gnmi, firmware) == `"`+poeShown+`"` })
	if msgs := install(t, ctx, g.os, poeFile, file, 0); len(msgs) != 1 || msgs[0].GetValidated() == nil {
		t.Errorf("Install of the firmware it runs: %v", msgs)
	}
	if _, err := g.os.Activate(ctx, &ospb.ActivateRequest{Version: poeFile}); status.Code(err) != codes.InvalidArgument || !strings.Contains(err.Error(), "nothing to activate") {
		t.Errorf("Activate of PoE firmware: %v; want InvalidArgument", err)
	}
	primary, standby, _ := sw.FlashState()
	if boot, _ := sw.BootState(); boot != bootShown || primary.Label != labelRunning || standby.Label != labelStandby || len(sw.Lines()) != 0 {
		t.Errorf("the switch holds %s, %+v and %+v, and took %v", boot, primary, standby, sw.Lines())
	}

	// The manual names no firmware for the ICX6430-C12: none is guessed.
	c12 := flashed("c12")
	c12.Flash.Boot = bootShown
	c12.Flash.PoE, c12.Flash.PoEProduct = map[string]string{"1": "02.0.9"}, "icx64xxc12"
	h := serveOperated(t, false, nil, simTarget(t, "lab", c12, nil))
	h.value(t, "/fastiron/hostname")
	for _, name := range []string{poeFile, "icx64xxc12_poeplus_02.03.09.fw"} {
		refusedInstall(t, name+" on an ICX6430-C12", install(t, ack, h.os, name, file, 0), ospb.InstallError_INCOMPATIBLE, "the manual names no PoE firmware for the ICX6430-C12")
	}
}
