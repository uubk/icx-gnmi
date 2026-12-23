package applycli

import (
	"context"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/cli/plan"
	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

// factory is the configuration of an ICX6430 without one.
const factory = `ver 08.0.30uT311
!
stack unit 1
  module 1 icx6430-24-port-management-module
  module 2 icx6430-sfp-4port-4g-module
!
!
end
`

// wantedText is the configuration to bring the switch to: with jumbo,
// which takes effect after a reload only, and a secret.
const wantedText = `ver 08.0.30uT311
!
stack unit 1
  module 1 icx6430-24-port-management-module
  module 2 icx6430-sfp-4port-4g-module
!
vlan 1 name DEFAULT-VLAN by port
!
vlan 20 name exampleCo-users by port
 tagged ethe 1/2/1
 untagged ethe 1/1/1 to 1/1/4
!
vlan 30 name exampleCo-mgmt by port
 tagged ethe 1/2/1
!
jumbo
hostname sw-exampleCo-a1
ip address 192.0.2.10 255.255.255.0
ip default-gateway 192.0.2.1
!
username exampleCo-admin password cl3ar-text
!
interface ethernet 1/1/1
 port-name exampleCo desk 1
!
end
`

const showVersion = `  Copyright (c) 1996-2016 Brocade Communications Systems, Inc. All rights reserved.
    UNIT 1: compiled on Apr 23 2020 at 10:57:26 labeled as ICX64S08030u
        SW: Version 08.0.30uT311
  HW: Stackable ICX6430-24
`

// newSwitch is a fake ICX6430 with the factory defaults that has run for an
// hour, and whose clock runs a thousand times as fast as the test's: its
// uptime, told in whole seconds, tells a reload.
func newSwitch(t *testing.T) *sim.Switch {
	start := time.Now()
	sw := &sim.Switch{
		Hostname: "ICX6430-24 Switch", RunningConfig: factory, Grammar: fastiron.Grammar(), Image: conf.SwitchImage, Notes: true,
		Version: showVersion, Booted: start,
		Now: func() time.Time { return start.Add(time.Hour + 1000*time.Since(start)) },
	}
	t.Cleanup(func() { sw.Console().Close() })
	return sw
}

func testOptions() options {
	return options{save: true, wait: time.Minute, retry: time.Millisecond}
}

// over is a way to reach the fake switch.
type over struct {
	name string
	dial func(sw *sim.Switch) func(context.Context) (io.ReadWriteCloser, error)
	opts session.Options
}

var ways = []over{
	{name: "console", opts: session.Options{Dialect: fastiron.Dialect(), Console: &session.Console{}},
		dial: func(sw *sim.Switch) func(context.Context) (io.ReadWriteCloser, error) {
			return func(context.Context) (io.ReadWriteCloser, error) { return sw.Console().Attach(), nil }
		}},
	{name: "ssh", dial: func(sw *sim.Switch) func(context.Context) (io.ReadWriteCloser, error) {
		return func(context.Context) (io.ReadWriteCloser, error) { return sw.Conn(sim.PrefixSSH), nil }
	}},
}

func parse(t *testing.T, text string) conf.Tree {
	t.Helper()
	tree, unparsed := conf.Parse(fastiron.Grammar(), text)
	if len(unparsed) > 0 {
		t.Fatalf("unparsed: %+v", unparsed)
	}
	return tree
}

// holds checks that text, a configuration the switch printed, is the one
// wanted.
func holds(t *testing.T, what, text string) {
	t.Helper()
	root := fastiron.Grammar()
	if diffs := plan.Verify(root, plan.Settable(root, parse(t, wantedText)), parse(t, text)); len(diffs) > 0 {
		t.Errorf("%s differs from the configuration wanted: %s", what, diffs)
	}
}

// runningOf reads the running configuration through a session of its own.
func runningOf(t *testing.T, sw *sim.Switch) string {
	t.Helper()
	s, err := session.New(t.Context(), sw.Conn(sim.PrefixSSH), session.Options{Dialect: fastiron.Dialect()})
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

func reloads(sw *sim.Switch) int {
	n := 0
	for _, c := range sw.Commands() {
		if c == "reload" {
			n++
		}
	}
	return n
}

// From the factory defaults to the configuration wanted, with the reload
// that jumbo needs in between, saved at the end.
func TestApplyWithReload(t *testing.T) {
	for _, way := range ways {
		t.Run(way.name, func(t *testing.T) {
			sw := newSwitch(t)
			var out strings.Builder
			o := testOptions()
			o.reload, o.reloadSet = true, true
			if err := run(t.Context(), o, parse(t, wantedText), way.dial(sw), way.opts, &out); err != nil {
				t.Fatalf("%v\n%s", err, out.String())
			}
			t.Log(out.String())
			if reloads(sw) != 1 || sw.Saves() != 2 {
				t.Errorf("%d reloads, %d saves; commands %q", reloads(sw), sw.Saves(), sw.Commands())
			}
			// Before the reload only jumbo was typed.
			lines := sw.Lines()
			if len(lines) == 0 || lines[0].Text != "jumbo" {
				t.Fatalf("lines %+v", lines)
			}
			if i := slices.Index(sw.Commands(), "reload"); i < 0 || !slices.Contains(sw.Commands()[:i], "write memory") {
				t.Errorf("no write memory before the reload: %q", sw.Commands())
			}
			holds(t, "the running configuration", runningOf(t, sw))
			holds(t, "the saved configuration", sw.Saved())
			if way.name == "console" && sw.Console().State() != sim.LoggedOut {
				t.Errorf("the console is left %s", sw.Console().State())
			}
			for _, want := range []string{"the switch is back", "holds the configuration wanted", "saved (write memory)"} {
				if !strings.Contains(out.String(), want) {
					t.Errorf("output lacks %q", want)
				}
			}
			if strings.Contains(out.String(), "cl3ar-text") {
				t.Error("the output shows a secret")
			}
		})
	}
}

func TestApplyChoices(t *testing.T) {
	cases := []struct {
		name string
		set  func(*options)
		// err is part of the error; empty for none.
		err string
		// typed tells that config lines were typed; saves and reloads count.
		typed          bool
		saves, reloads int
		// output is in what the command prints.
		output string
	}{
		{name: "a reload is needed and not stated", set: func(*options) {},
			err: "state -reload=true"},
		{name: "everything at once, not saved", set: func(o *options) { o.save, o.reloadSet = false, true },
			typed: true, output: "not saved (-save=false)"},
		{name: "everything at once, saved", set: func(o *options) { o.reloadSet = true },
			typed: true, saves: 1, output: "in effect after write memory and a reload only: \"jumbo\""},
		{name: "dry run", set: func(o *options) { o.dryRun = true },
			output: "then write memory, reload, and after it:"},
		{name: "dry run without a reload", set: func(o *options) { o.dryRun, o.reloadSet = true, true },
			output: "  vlan 20 name exampleCo-users by port\n   tagged ethe 1/2/1\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sw := newSwitch(t)
			var out strings.Builder
			o := testOptions()
			c.set(&o)
			err := run(t.Context(), o, parse(t, wantedText), ways[0].dial(sw), ways[0].opts, &out)
			if c.err == "" && err != nil || c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)) {
				t.Fatalf("run: %v; want %q\n%s", err, c.err, out.String())
			}
			if got := len(sw.Lines()) > 0; got != c.typed {
				t.Errorf("lines typed: %+v", sw.Lines())
			}
			if sw.Saves() != c.saves || reloads(sw) != c.reloads {
				t.Errorf("%d saves, %d reloads", sw.Saves(), reloads(sw))
			}
			if !strings.Contains(out.String(), c.output) {
				t.Errorf("output lacks %q:\n%s", c.output, out.String())
			}
			if c.typed {
				holds(t, "the running configuration", runningOf(t, sw))
			}
			if c.saves == 0 && sw.Saved() != runningOfFactory(t) {
				t.Errorf("the saved configuration changed:\n%s", sw.Saved())
			}
			if sw.Console().State() != sim.LoggedOut {
				t.Errorf("the console is left %s", sw.Console().State())
			}
		})
	}
}

// runningOfFactory is the factory configuration as the fake switch prints
// it.
func runningOfFactory(t *testing.T) string {
	t.Helper()
	return runningOf(t, &sim.Switch{RunningConfig: factory, Grammar: fastiron.Grammar(), Image: conf.SwitchImage})
}

// A switch that holds another configuration is brought to the one wanted,
// what it has beyond it removed; a second run finds it there.
func TestApplyOverOldConfiguration(t *testing.T) {
	sw := newSwitch(t)
	sw.RunningConfig = strings.Replace(factory, "!\nend", "vlan 99 name exampleCo-old by port\n untagged ethe 1/1/1\n!\njumbo\nhostname old-exampleCo\n!\nend", 1)
	o := testOptions()
	for i := range 2 {
		before := len(sw.Lines())
		var out strings.Builder
		if err := run(t.Context(), o, parse(t, wantedText), ways[0].dial(sw), ways[0].opts, &out); err != nil {
			t.Fatalf("run %d: %v\n%s", i, err, out.String())
		}
		// The second run types the secret again, which the switch does not
		// show, and nothing else.
		for _, l := range sw.Lines()[before:] {
			if i > 0 && !strings.Contains(l.Text, "password") && l.Text != "end" {
				t.Errorf("run %d typed %q", i, l.Text)
			}
		}
		holds(t, "the running configuration", runningOf(t, sw))
		holds(t, "the saved configuration", sw.Saved())
	}
	if strings.Contains(runningOf(t, sw), "vlan 99") || reloads(sw) != 0 {
		t.Errorf("VLAN 99 stays, or the switch reloaded (%d)", reloads(sw))
	}
}

// A line the switch refuses stops the command, which says where, saves
// nothing and logs the console out.
func TestApplyRefused(t *testing.T) {
	sw := newSwitch(t)
	sw.Deviate.Refuse = map[string]string{"ip default-gateway 192.0.2.1": "Error - no such gateway"}
	o := testOptions()
	o.reloadSet = true
	var out strings.Builder
	err := run(t.Context(), o, parse(t, wantedText), ways[0].dial(sw), ways[0].opts, &out)
	if err == nil || !strings.Contains(err.Error(), "ip default-gateway 192.0.2.1") || !strings.Contains(err.Error(), "nothing was saved") {
		t.Fatalf("run: %v", err)
	}
	if sw.Saves() != 0 || sw.Console().State() != sim.LoggedOut {
		t.Errorf("%d saves, console %s", sw.Saves(), sw.Console().State())
	}
}

// What the image of the switch lacks is refused before a line is typed.
func TestApplyWrongImage(t *testing.T) {
	sw := newSwitch(t)
	want := strings.Replace(wantedText, "!\nend", "ip route 198.51.100.0/24 192.0.2.1\n!\nend", 1)
	err := run(t.Context(), testOptions(), parse(t, want), ways[0].dial(sw), ways[0].opts, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "switch image") || len(sw.Lines()) > 0 {
		t.Fatalf("run: %v; lines %+v", err, sw.Lines())
	}
}

func TestWanted(t *testing.T) {
	root := fastiron.Grammar()
	tree := parse(t, wantedText)
	data, err := conf.MarshalJSON(fastiron.YANGModule(), root, tree)
	if err != nil {
		t.Fatal(err)
	}
	for name, input := range map[string]string{"JSON": "\n " + string(data), "text": wantedText} {
		got, err := wanted([]byte(input), io.Discard)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if diffs := plan.Verify(root, tree, got); len(diffs) > 0 {
			t.Errorf("%s: %s", name, diffs)
		}
	}
	var stderr strings.Builder
	if _, err := wanted([]byte("hostname a\nno such line\n"), &stderr); err == nil || !strings.Contains(stderr.String(), "no such line") {
		t.Errorf("a line without a command: %v, %q", err, stderr.String())
	}
}

func TestParseFlags(t *testing.T) {
	const serial = "-serial /dev/ttyUSB0 "
	cases := []struct {
		args string
		err  string
	}{
		{serial + "-save=true", ""},
		{serial + "-save=false file.json", ""},
		{serial + "-save -reload", ""},
		{serial + "-dry-run", ""},
		{serial, "-save is required"},
		{serial + "-save=false -reload=true", "needs -save=true"},
		{serial + "-save=true a b", "unexpected arguments"},
		{serial + "-save=true -reload-wait 0", "-reload-wait"},
		{"-save=true", "-switch <host> or -serial <device> is required"},
		{"-switch 192.0.2.1 -user u -password-secret pw -host-key k -save=true", ""},
		{"-switch 192.0.2.1 -save=true", "-switch needs -user"},
	}
	for _, c := range cases {
		_, err := parseFlags(strings.Fields(c.args), io.Discard)
		if c.err == "" && err != nil || c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)) {
			t.Errorf("parseFlags(%q) = %v; want %q", c.args, err, c.err)
		}
	}
}
