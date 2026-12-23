package sim_test

import (
	"cmp"
	"strings"
	"testing"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

func TestDeviations(t *testing.T) {
	const start = "vlan 10 by port\n router-interface ve 10\n!\nntp\n server 192.0.2.123\n!\ninterface ve 10\n ipv6 address 2001:db8::1/64\n!\nend\n"
	cases := []struct {
		name  string
		start string
		dev   sim.Deviations
		lines []string
		// output is what the last line prints; want and lacks are in the
		// running configuration after the lines, or not.
		output, want, lacks string
		mode                session.Mode
	}{
		{name: "none", lines: []string{"vlan 10 by port"}, want: "vlan 10 by port\n router-interface ve 10\n!\nntp", mode: "config-vlan-10"},
		{name: "a section last", dev: sim.Deviations{Last: []string{"/ntp"}}, want: "ipv6 address 2001:db8::1/64\n!\nntp"},
		{name: "a value overwrites", dev: sim.Deviations{Overwrite: []string{"/vlan/router-interface"}},
			lines: []string{"vlan 10 by port", "router-interface ve 20"}, want: "router-interface ve 20", lacks: "router-interface ve 10"},
		{name: "a block kept", start: "ntp\n master stratum 5\n!\nend\n",
			dev:   sim.Deviations{Keeps: map[string]func(held, line conf.Tree) bool{"/ntp/master": func(conf.Tree, conf.Tree) bool { return true }}},
			lines: []string{"ntp", "master stratum 6"}, want: "master stratum 5", mode: "config-ntp"},
		{name: "a note", dev: sim.Deviations{Notes: map[string]string{"/ntp/server": "NTP server added"}},
			lines: []string{"ntp", "server 192.0.2.124"}, output: "NTP server added"},
		{name: "a prompt", dev: sim.Deviations{Prompts: map[string]string{"/vlan": "config-vl-{id}"}}, lines: []string{"vlan 10 by port"}, mode: "config-vl-10"},
		{name: "full IPv6", dev: sim.Deviations{FullIPv6: true}, want: "ipv6 address 2001:0db8:0000:0000:0000:0000:0000:0001/64"},
		{name: "a line printed otherwise", dev: sim.Deviations{Reprint: map[string]string{"ntp": "ntp\n disable serve"}},
			want: "ntp\n disable serve\n server 192.0.2.123"},
		{name: "a removal form the model does not know", dev: sim.Deviations{Alias: map[string]string{"no ntp server": "no ntp"}},
			lines: []string{"no ntp server"}, want: "router-interface ve 10", lacks: "server 192.0.2.123"},
		{name: "a port refused", start: "vlan 20 by port\n untagged ethe 1/1/1\n!\nend\n", lines: []string{"vlan 30 by port", "tagged ethe 1/1/1 to 1/1/2"},
			output: "error - port ethe 1/1/1 are not member of default vlan", lacks: "vlan 30 by port\n tagged", mode: "config-vlan-30"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sw := &sim.Switch{Hostname: "sw", RunningConfig: cmp.Or(c.start, start), Grammar: fastiron.Grammar(), Notes: true, Deviate: c.dev}
			ctx := t.Context()
			s, err := session.New(ctx, sw.Conn(sim.PrefixSSH), session.Options{Dialect: fastiron.Dialect()})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			var results []session.Result
			if len(c.lines) > 0 {
				if err := s.EnterConfig(ctx); err != nil {
					t.Fatal(err)
				}
				// A note the session does not expect reads as an error.
				results, _ = s.Configure(ctx, lines(c.lines))
				last := results[len(results)-1]
				if strings.TrimSpace(last.Output) != c.output || (c.mode != "" && last.Mode != c.mode) {
					t.Errorf("last line: %q in %s; want %q in %s", last.Output, last.Mode, c.output, c.mode)
				}
				if err := s.ExitConfig(ctx); err != nil {
					t.Fatal(err)
				}
			}
			text, err := s.RunningConfig(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(text, c.want) || (c.lacks != "" && strings.Contains(text, c.lacks)) {
				t.Errorf("running configuration:\n%s\nwant %q, not %q", text, c.want, c.lacks)
			}
		})
	}
}

func lines(texts []string) []session.Line {
	out := make([]session.Line, len(texts))
	for i, t := range texts {
		out[i] = session.Line{Text: t}
	}
	return out
}
