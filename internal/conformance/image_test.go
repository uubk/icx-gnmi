package conformance

import (
	"context"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/gnxi-kit/v2/cli/transcript"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

// What an ICX6430 on its switch image printed, anonymised.
const (
	switchImageCapture = "../../fastiron/testdata/icx6430-switch-image.conf"
	switchImageVersion = "testdata/icx6430-show-version.txt"
	switchImagePorts   = "testdata/icx6430-show-interfaces-brief.txt"
	switchImageAddress = "192.0.2.5"
	// switchImageRead is the recording of the dry run on that switch.
	switchImageRead = "../../session/testdata/icx6430-switch-image.transcript"
)

func readFile(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestTargetSwitchImage(t *testing.T) {
	var got target
	got.learnVersion(readFile(t, switchImageVersion))
	got.learnPorts(readFile(t, switchImagePorts))
	want := target{
		Model: "ICX6430-C12", Image: "ICX64S08030u", Router: "switch", Version: "08.0.30uT311", Units: 1,
		Ports: []string{"1/1/1", "1/1/2", "1/1/3", "1/1/4", "1/1/5", "1/1/6", "1/1/7", "1/1/8", "1/1/9", "1/1/10", "1/1/11", "1/1/12",
			"1/2/1", "1/2/2", "1/3/1", "1/3/2"},
		Up: []string{"1/1/1", "1/1/2", "1/1/3", "1/1/7", "1/1/8", "1/1/12", "1/3/1"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%+v; want %+v", got, want)
	}
}

// A dry run on the ICX6430, played from its recording, and on a fake
// switch that frames and prints its capture the way it did, finds nothing
// to report in its reads, and runs nothing only a router image has.
func TestSwitchImageDryRun(t *testing.T) {
	t.Parallel()
	sw := switchImage(t)
	dials := map[string]func(context.Context) (io.ReadWriteCloser, error){
		"recording": func(context.Context) (io.ReadWriteCloser, error) { return transcript.Open(switchImageRead) },
		"sim":       dialer(sw),
	}
	for name, dial := range dials {
		t.Run(name, func(t *testing.T) { dryRun(t, dial) })
	}
}

// switchImage is a fake ICX6430 that holds the capture of one, saved, and
// lists its ports.
func switchImage(t *testing.T) *sim.Switch {
	var ports target
	ports.learnPorts(readFile(t, switchImagePorts))
	return &sim.Switch{
		Hostname: "sw", RunningConfig: readFile(t, switchImageCapture), Grammar: fastiron.Grammar(),
		Version: readFile(t, switchImageVersion), Ports: ports.Ports,
	}
}

func dryRun(t *testing.T, dial func(context.Context) (io.ReadWriteCloser, error)) {
	o := options{dryRun: true, out: t.TempDir(), set: settings{
		Switch: switchImageAddress, Addresses: []string{switchImageAddress}, Peers: []string{"198.51.100.111"},
	}}
	var out strings.Builder
	rep, err := run(t.Context(), o, dial, session.Options{Dialect: fastiron.Dialect()}, &out)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Target.Router != "switch" {
		t.Fatalf("target %+v", rep.Target)
	}
	for _, name := range []string{"parse", "render", "order", "evidence", "framing-running", "framing-startup", "saved"} {
		result(t, rep, checkID(kindRead, name))
	}
	image := 0
	for _, r := range rep.Results {
		switch {
		case r.Kind == kindRead && r.Status != Held:
			t.Errorf("%s %s:\n%s", r.ID, r.Status, r.Observed)
		case strings.HasPrefix(r.Reason, notOnImage):
			image++
		case r.Kind == kindNode && r.Status == NotRun && strings.HasPrefix(r.Path, "/router"):
			t.Errorf("%s is not run for another reason: %s", r.ID, r.Reason)
		}
	}
	if image == 0 {
		t.Error("no check is left out as not on the image")
	}
	for _, line := range strings.Split(out.String(), "\n") {
		if strings.Contains(line, "units") {
			t.Log(line)
		}
	}
}
