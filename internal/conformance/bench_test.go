package conformance

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

const captureFile = "../../fastiron/testdata/icx6610-stack-vrf-bgp.conf"

// version6610 is what a test switch prints for "show version", shaped like
// the command reference example (p.1527).
const version6610 = `Copyright (c) 1996-2016 Brocade Communications Systems, Inc. All rights reserved.
  UNIT 1: compiled on Jan  1 2016 at 00:00:00 labeled as FCXR08030u
    (10000000 bytes) from Primary FCXR08030u.bin
      SW: Version 08.0.30uT7f3
  UNIT 2: compiled on Jan  1 2016 at 00:00:00 labeled as FCXR08030u
    (10000000 bytes) from Primary FCXR08030u.bin
      SW: Version 08.0.30uT7f3
  HW: Stackable ICX6610-48
==========================================================================
UNIT 1: SL 1: ICX6610-48 48-port Management Module
`

// The session of the tests: switch and peer addresses on the subnet of
// ve 1 of the capture, and four ports of its stack it does not name.
var (
	testAddress = "203.0.113.10"
	testPeer    = "203.0.113.50"
	testPorts   = []string{"1/2/7", "1/2/8", "1/2/9", "1/2/10"}
)

// subset is what most tests run: every named check, and the node checks of
// a few nodes of each kind.
var subset = []string{
	"known/*", "node/vlan/*", "node/hostname/*", "node/ntp/*", "node/ip/route/*", "node/ip/dns/*",
	"node/interface/ve/ip/address/*", "node/interface/ethernet/disable/*", "node/lag/ports/*",
	"node/router/bgp/vrf-address-family/neighbor/*", "node/username/*", "node/radius-server/key/*",
	"node/vrf/rd/*", "node/system-max/*",
}

func capture(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(captureFile)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func stackPorts() []string {
	var out []string
	for unit := 1; unit <= 2; unit++ {
		for slot, n := range map[int]int{1: 48, 2: 10, 3: 8} {
			for p := 1; p <= n; p++ {
				out = append(out, fmt.Sprintf("%d/%d/%d", unit, slot, p))
			}
		}
	}
	return out
}

// newSwitch is a fake 6610 stack that holds the capture, saved.
func newSwitch(t *testing.T) *sim.Switch {
	return &sim.Switch{
		Hostname: "sw", RunningConfig: capture(t), Grammar: fastiron.Grammar(), Notes: true,
		Version: version6610, Ports: stackPorts(),
	}
}

func testOptions(dir string, patterns ...string) options {
	return options{
		lab: true, out: dir,
		set: settings{
			Switch: testAddress, Addresses: []string{testAddress}, Peers: []string{testPeer},
			TestPorts: testPorts, Guard: defaultGuard, Select: selection{Patterns: patterns},
		},
	}
}

func dialer(sw *sim.Switch) func(context.Context) (io.ReadWriteCloser, error) {
	return func(context.Context) (io.ReadWriteCloser, error) { return sw.Conn(sim.PrefixSSH), nil }
}

// runOn runs the suite against sw with options o; out gets what it prints.
func runOn(ctx context.Context, t *testing.T, sw *sim.Switch, o options, out io.Writer) (*Report, error) {
	t.Helper()
	var b strings.Builder
	if out == nil {
		out = &b
	}
	rep, err := run(ctx, o, dialer(sw), session.Options{Dialect: fastiron.Dialect()}, out)
	if testing.Verbose() && b.Len() > 0 {
		t.Log(b.String())
	}
	return rep, err
}

func result(t *testing.T, rep *Report, id string) Result {
	t.Helper()
	for _, r := range rep.Results {
		if r.ID == id {
			return r
		}
	}
	t.Fatalf("no result %s", id)
	return Result{}
}

// running reads the running configuration of sw through a session of its
// own.
func running(t *testing.T, sw *sim.Switch) string {
	t.Helper()
	s, err := session.New(t.Context(), sw.Conn(sim.PrefixSSH), session.Options{Dialect: fastiron.Dialect(), EnablePassword: sw.EnablePassword})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	text, err := s.RunningConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return text
}

// backAtStart checks that the switch holds what it held before the run,
// read independently of the run, and that the run neither saved nor left a
// reload scheduled.
func backAtStart(t *testing.T, sw *sim.Switch, before string, rep *Report) {
	t.Helper()
	if len(rep.Residue) > 0 {
		t.Errorf("residue %q", rep.Residue)
	}
	if got := running(t, sw); got != before {
		t.Errorf("the switch is not back:\n%s", hunksString(hunks(significant(before, nil), significant(got, nil))))
	}
	if sw.Saves() != 0 {
		t.Errorf("the run saved the configuration %d times", sw.Saves())
	}
	if _, pending := sw.Reload(); pending {
		t.Error("a reload is left scheduled")
	}
}

// changedLines replays the config lines sw received on the model, from
// start, and calls each with the configuration after each line.
func changedLines(t *testing.T, sw *sim.Switch, start string, each func(line sim.Line, now conf.Tree)) {
	t.Helper()
	root := fastiron.Grammar()
	tree, _ := conf.Parse(root, start)
	lines := sw.Lines()
	replayLines(root, tree, lines, func(i int, now conf.Tree) { each(lines[i], now) })
}
