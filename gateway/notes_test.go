package gateway

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	kit "github.com/uubk/gnxi-kit/v2/cli/gateway"

	gpb "github.com/openconfig/gnmi/proto/gnmi"

	kitaccess "github.com/uubk/gnxi-kit/v2/access"
	"github.com/uubk/gnxi-kit/v2/cli/reach"
	"github.com/uubk/gnxi-kit/v2/gnmitest"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

// Lines the ICX6430 answers with a note, and values it takes over those it
// holds: each Set goes through and types its line alone.
func TestSwitchNotesAndOverwrites(t *testing.T) {
	t.Parallel()
	const (
		user     = "admin"
		password = "switchpw"
	)
	text, err := os.ReadFile(captureFile)
	if err != nil {
		t.Fatal(err)
	}
	sw := &sim.Switch{Hostname: "sw", RunningConfig: string(text), Grammar: fastiron.Grammar(), Notes: true}
	target := listen(t, sw, sim.SSHOptions{User: user, Password: password})
	secrets := switchSecrets(t, password)
	c := start(t, kit.Options{
		Places: kitaccess.Flags{Secrets: secrets},
		Reach: reach.Flags{
			Target:         reach.Hop{Addr: target.Addr(), User: user, Password: switchPasswordKey, HostKey: authorizedKey(target.HostKey())},
			CommandTimeout: 5 * time.Second,
		},
		Reread: time.Hour,
	}, nil)
	getHostname(t, c)

	const (
		jumbo     = "/fastiron/jumbo"
		https     = "/fastiron/web-management/https"
		vlan      = "/fastiron/snmp-server/enable-vlan"
		mode      = "/fastiron/ip/multicast/mode"
		leaveWait = "/fastiron/ip/multicast/leave-wait-time"
	)
	cases := []struct {
		// json is the value set at path; without one the path is deleted.
		name, path, json string
		// line is the one line of configuration the Set types.
		line string
		// read is the JSON of path after the Set, where it has a value.
		read string
	}{
		{"jumbo", jumbo, "[null]", "jumbo", "[null]"},
		{"jumbo away", jumbo, "", "no jumbo", ""},
		{"HTTPS", https, "true", "web-management https", "true"},
		{"HTTPS away", https, "false", "no web-management https", ""},
		{"a VLAN of the SNMP agent", vlan, "1", "snmp-server enable vlan 1", "1"},
		{"another over it", vlan, "3001", "snmp-server enable vlan 3001", "3001"},
		{"IGMP snooping active", mode, `"active"`, "ip multicast active", `"active"`},
		{"passive over it", mode, `"passive"`, "ip multicast passive", `"passive"`},
		{"a leave wait time", leaveWait, "4", "ip multicast leave-wait-time 4", "4"},
		{"another over it", leaveWait, "3", "ip multicast leave-wait-time 3", "3"},
	}
	for _, tc := range cases {
		before := len(sw.Lines())
		req := &gpb.SetRequest{Delete: []*gpb.Path{gnmitest.Path(tc.path)}}
		if tc.json != "" {
			req = &gpb.SetRequest{Update: []*gpb.Update{{Path: gnmitest.Path(tc.path),
				Val: &gpb.TypedValue{Value: &gpb.TypedValue_JsonIetfVal{JsonIetfVal: []byte(tc.json)}}}}}
		}
		if _, err := c.Set(t.Context(), req); err != nil {
			t.Fatalf("%s: Set: %v", tc.name, err)
		}
		var typed []string
		for _, l := range sw.Lines()[before:] {
			typed = append(typed, l.Text)
		}
		if !slices.Contains(typed, tc.line) ||
			slices.ContainsFunc(typed, func(l string) bool { return l != tc.line && strings.HasPrefix(l, "no ") }) {
			t.Errorf("%s: typed %q; want %q and no removal", tc.name, typed, tc.line)
		}
		if tc.read == "" {
			continue
		}
		if got := get(t, c, tc.path); got != tc.read {
			t.Errorf("%s: reads %s; want %s", tc.name, got, tc.read)
		}
	}
}
