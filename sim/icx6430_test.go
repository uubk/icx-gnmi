package sim_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

// What the ICX6430 printed for lines of the conformance runs, as the fake
// switch prints it with the grammar.
func TestICX6430Answers(t *testing.T) {
	const (
		sha32 = "0f1e2d3c4b5a69788796a5b4c3d2e1f0"
		sha40 = sha32 + "0f1e2d3c"
	)
	authVLANs := []string{"vlan 3004 by port", "tagged ethe 1/1/6", "exit", "vlan 3002 by port", "exit",
		"authentication", "critical-vlan 3004", "auth-default-vlan 3002", "dot1x enable", "dot1x enable ethe 1/1/4", "exit",
		"interface ethernet 1/1/4"}
	cases := []struct {
		name string
		// lines are typed in order; the last one prints output.
		lines  []string
		output string
		// running holds these lines, in this order, and none of absent.
		running, absent []string
	}{
		{name: "an NTP server again", lines: []string{"ntp", "server 192.0.2.1", "server 192.0.2.1"},
			output: "Error: The server/peer association entry is already present\n"},
		{name: "an NTP peer again", lines: []string{"ntp", "peer 192.0.2.1", "peer 192.0.2.1"},
			output: "Error: The server/peer association entry is already present\n"},
		{name: "an NTP key again", lines: []string{"ntp", "authentication-key key-id 80 md5 k", "authentication-key key-id 80 md5 k"},
			output: "Error: The key id 80 is already present\n"},
		{name: "an NTP server with a key not held", lines: []string{"ntp", "server 192.0.2.1 key 80"},
			output:  "Warning: The key string is not configured for key 80.\n         This command will not be effective until the key is configured\n",
			running: []string{" server 192.0.2.1 key 80"}},
		{name: "an NTP server with a key held", lines: []string{"ntp", "authentication-key key-id 80 md5 k", "server 192.0.2.1 key 80"}},
		{name: "NTP defaults", lines: []string{"ntp", "server 192.0.2.1 version 4 minpoll 6 maxpoll 10", "peer 192.0.2.2 version 3 minpoll 5"},
			running: []string{"ntp", " server 192.0.2.1", " peer 192.0.2.2 version 3 minpoll 5"}},
		{name: "NTP off over its server off", lines: []string{"ntp", "disable serve", "disable"}, running: []string{"ntp", " disable", "!"}},
		{name: "its server off over NTP off", lines: []string{"ntp", "disable", "disable serve"}, running: []string{"ntp", " disable", "!"}},
		{name: "its server off after NTP on", lines: []string{"ntp", "disable", "no disable", "disable serve"}, running: []string{"ntp", " disable serve", "!"}},
		{name: "NTP serving again", lines: []string{"ntp", "disable serve", "no disable serve", "server 192.0.2.1"}, running: []string{"ntp", " server 192.0.2.1", "!"}},
		{name: "a new stratum over the old", lines: []string{"ntp", "master stratum 3", "master stratum 4"}, running: []string{" master stratum 4"}},
		{name: "NTP access control of a VLAN without ports", lines: []string{"vlan 3001 by port", "exit", "ntp", "access-control vlan 3001"},
			output: "Error: VLAN id 3001 is not configured.\n"},
		{name: "name servers added", lines: []string{"ip dns server-address 192.0.2.53 192.0.2.54", "ip dns server-address 192.0.2.54 192.0.2.55"},
			running: []string{"ip dns server-address 192.0.2.53 192.0.2.54 192.0.2.55"}},
		{name: "a name server away", lines: []string{"ip dns server-address 192.0.2.53 192.0.2.54", "no ip dns server-address 192.0.2.53"},
			running: []string{"ip dns server-address 192.0.2.54"}},
		{name: "an SNMPv3 group without a level", lines: []string{"snmp-server group conftest v3"},
			running: []string{"snmp-server group conftest v3 noauth"}},
		{name: "an SNMPv3 group at another level", lines: []string{"snmp-server group conftest v3 auth", "snmp-server group conftest v3 noauth"},
			running: []string{"snmp-server group conftest v3 noauth", "snmp-server group conftest v3 auth"}},
		{name: "an SNMPv3 group again at its level",
			lines:  []string{"snmp-server group conftest v3 noauth", "snmp-server group conftest v3 auth", "snmp-server group conftest v3 noauth"},
			output: "Error:  Access Entry already exists.\n"},
		{name: "an SNMPv3 group again without a level", lines: []string{"snmp-server group conftest v3 noauth", "snmp-server group conftest v3"},
			output: "Error:  Access Entry already exists.\n"},
		{name: "an SNMPv3 group away at one level",
			lines:   []string{"snmp-server group conftest v3 noauth", "snmp-server group conftest v3 auth", "no snmp-server group conftest v3 auth"},
			running: []string{"snmp-server group conftest v3 noauth"}, absent: []string{"snmp-server group conftest v3 auth"}},
		{name: "an SNMPv1 group beside one of v3", lines: []string{"snmp-server group conftest v3 priv", "snmp-server group conftest v1"},
			running: []string{"snmp-server group conftest v1", "snmp-server group conftest v3 priv"}},
		{name: "an SNMP user again", lines: []string{"snmp-server user u g v3", "snmp-server user u g v3"},
			output: "Error:  User already exists.\n"},
		{name: "an SHA digest of 32 digits", lines: []string{"snmp-server user u g v3 encrypted auth sha " + sha32},
			output: "Error:  Auth key has to be 40 hex characters long.\n"},
		{name: "an SHA digest of 40 digits", lines: []string{"snmp-server user u g v3 encrypted auth sha " + sha40}},
		{name: "SNMP users by length and name", lines: []string{"snmp-server user conftest2 g v3", "snmp-server user conftest g v3", "snmp-server user u g v3"},
			running: []string{"snmp-server user u g v3", "snmp-server user conftest g v3", "snmp-server user conftest2 g v3"}},
		{name: "a port of an SNMP host after its community",
			lines:   []string{"snmp-server host 192.0.2.1 version v1 public", "snmp-server host 192.0.2.1 version v1 public port 80"},
			running: []string{"snmp-server host 192.0.2.1 version v1 ....."}},
		{name: "both RSTP flags of a port",
			lines:   []string{"vlan 10 by port", "tagged ethe 1/1/1", "spanning-tree 802-1w", "spanning-tree 802-1w ethe 1/1/1 admin-edge-port admin-pt2pt-mac"},
			running: []string{" spanning-tree 802-1w ethe 1/1/1 admin-pt2pt-mac"}},
		{name: "the global critical VLAN on a port",
			lines:   append(slices.Clone(authVLANs), "authentication timeout-action critical-vlan 3004"),
			running: []string{" authentication timeout-action critical-vlan"}},
		{name: "the global critical VLAN over another",
			lines: append(slices.Clone(authVLANs), "authentication timeout-action critical-vlan 3002",
				"authentication timeout-action critical-vlan 3004"),
			running: []string{" authentication timeout-action critical-vlan"}},
		{name: "another VLAN of the SNMP agent over the one held",
			lines:   []string{"snmp-server contact c", "snmp-server location l", "snmp-server enable vlan 1", "snmp-server enable vlan 3001"},
			running: []string{"snmp-server contact c", "snmp-server enable vlan 3001", "snmp-server location l"},
			absent:  []string{"snmp-server enable vlan 1"}},
		{name: "two VLANs of the SNMP agent over the one held",
			lines:   []string{"snmp-server enable vlan 1", "snmp-server enable vlan 3004", "snmp-server enable vlan 3001"},
			running: []string{"snmp-server enable vlan 3001"}, absent: []string{"snmp-server enable vlan 1", "snmp-server enable vlan 3004"}},
		{name: "the VLAN of the SNMP agent away and the first one again",
			lines:   []string{"snmp-server enable vlan 1", "snmp-server enable vlan 3001", "no snmp-server enable vlan 3001", "snmp-server enable vlan 1"},
			running: []string{"snmp-server enable vlan 1"}, absent: []string{"snmp-server enable vlan 3001"}},
		{name: "IGMP snooping passive over active", lines: []string{"ip multicast active", "ip multicast passive"},
			running: []string{"ip multicast passive"}, absent: []string{"ip multicast active"}},
		{name: "a VLAN's snooping passive over active", lines: []string{"vlan 3001 by port", "multicast active", "multicast passive", "exit"},
			running: []string{" multicast passive"}, absent: []string{" multicast active"}},
		{name: "a VLAN's snooping off", lines: []string{"vlan 3001 by port", "multicast disable-multicast-snoop", "exit"},
			running: []string{" multicast disable-multicast-snoop"}},
		{name: "a new leave wait time over the old", lines: []string{"ip multicast leave-wait-time 4", "ip multicast leave-wait-time 3"},
			running: []string{"ip multicast leave-wait-time 3"}, absent: []string{"ip multicast leave-wait-time 4"}},
		{name: "the VLAN kept for single STP", lines: []string{"vlan 4094 by port"},
			output: "Error - L2 VLAN 4094 is currently reserved for single stp vlan Please use a different VLAN ID\n", absent: []string{"vlan 4094 by port"}},
		{name: "an internal VLAN", lines: []string{"vlan 4087 by port"},
			output: "Error - L2 VLAN 4087 is currently reserved for single stp vlan Please use a different VLAN ID\n", absent: []string{"vlan 4087 by port"}},
		{name: "a VLAN below the reserved ones", lines: []string{"vlan 4089 by port", "exit"}, running: []string{"vlan 4089 by port"}},
		{name: "a broadcast limit the switch rounds up", lines: []string{"interface ethernet 1/1/1", "broadcast limit 10000"},
			output: "Note - Broadcast Limit value is being rounded up to 16384 on port 1/1/1.\n"},
		{name: "a broadcast limit the switch keeps", lines: []string{"interface ethernet 1/1/1", "broadcast limit 16384", "exit"},
			running: []string{" broadcast limit 16384"}},
		{name: "jumbo", lines: []string{"jumbo"},
			output: "Jumbo mode setting requires a reload to take effect!\n", running: []string{"jumbo"}},
		{name: "jumbo again", lines: []string{"jumbo", "jumbo"},
			output: "System already in Jumbo Mode!\n", running: []string{"jumbo"}},
		{name: "jumbo away", lines: []string{"jumbo", "no jumbo"},
			output: "Jumbo mode setting changes requires a reload to take effect!\n", absent: []string{"jumbo"}},
		{name: "HTTPS on", lines: []string{"web-management https"}, running: []string{"web-management https"}},
		{name: "HTTPS off", lines: []string{"web-management https", "no web-management https"},
			output: "Note: ip ssl client continues to be in enabled mode if enabled\n", absent: []string{"web-management https"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			sw := &sim.Switch{Hostname: "sw", RunningConfig: "end\n", Grammar: fastiron.Grammar(), Notes: true}
			s, err := session.New(t.Context(), sw.Conn(sim.PrefixSSH), session.Options{Dialect: fastiron.Dialect()})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if err := s.EnterConfig(t.Context()); err != nil {
				t.Fatal(err)
			}
			var last session.Result
			for _, l := range c.lines {
				results, _ := s.Configure(t.Context(), []session.Line{{Text: l}})
				if len(results) != 1 {
					t.Fatalf("%q: no result", l)
				}
				last = results[0]
			}
			if last.Output != c.output {
				t.Errorf("%q: %q; want %q", last.Line, last.Output, c.output)
			}
			if err := s.ExitConfig(t.Context()); err != nil {
				t.Fatal(err)
			}
			running, err := s.RunningConfig(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			want := strings.Join(c.running, "\n")
			if !strings.Contains(running, want+"\n") {
				t.Errorf("the configuration lacks %q:\n%s", want, running)
			}
			for _, l := range c.absent {
				if strings.Contains(running, l+"\n") {
					t.Errorf("the configuration holds %q:\n%s", l, running)
				}
			}
		})
	}
}
