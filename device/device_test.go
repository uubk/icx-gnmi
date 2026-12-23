package device_test

import (
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	gpb "github.com/openconfig/gnmi/proto/gnmi"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/cli/gnmi"
	"github.com/uubk/gnxi-kit/v2/cli/plan"
	"github.com/uubk/gnxi-kit/v2/gnmitest"
	"github.com/uubk/icx-gnmi/v2/device"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

var slogDiscard = slog.New(slog.DiscardHandler)

// Lines of the capture that the tests change.
const (
	vlan1242     = "vlan 1242 by port\n"
	vlan100      = "vlan 100 name lab by port\n untagged ethe 1/3/6 to 1/3/7\n router-interface ve 100\n!\n"
	sysmax       = "system-max ip-route-default-vrf 2000"
	sysmax3000   = "system-max ip-route-default-vrf 3000"
	untagged     = "ethe 1/1/3 to 1/1/47 ethe 2/1/1"
	untagged40   = "ethe 1/1/3 to 1/1/40 ethe 2/1/1"
	neighbor     = "neighbor 192.0.2.2 remote-as 64510"
	neighbor2    = "neighbor 192.0.2.2 remote-as 64511"
	hostnameLine = "hostname sw-exampleCo-cx\n"
	secretValue  = "s3cr3t-value"
	snmpHostV1   = "snmp-server host 192.0.2.162 version v1\n"
)

// factory is what a stack without configuration prints.
const factory = `ver 08.0.30uT7f3
!
stack unit 1
  module 1 icx6610-48-port-management-module
  module 2 icx6610-qsfp-10-port-160g-module
  module 3 icx6610-8-port-10g-dual-mode-module
stack unit 2
  module 1 icx6610-48-port-management-module
  module 2 icx6610-qsfp-10-port-160g-module
  module 3 icx6610-8-port-10g-dual-mode-module
!
end
`

func ietf(data []byte) *gpb.TypedValue {
	return &gpb.TypedValue{Value: &gpb.TypedValue_JsonIetfVal{JsonIetfVal: data}}
}

func update(p, value string) *gpb.Update {
	return &gpb.Update{Path: gnmitest.Path(p), Val: ietf([]byte(value))}
}

// whole is a replace of the data tree with the configuration text prints.
func whole(t *testing.T, text string) *gpb.SetRequest {
	t.Helper()
	data, err := conf.MarshalJSON(fastiron.YANGModule(), fastiron.Grammar(), parse(t, text))
	if err != nil {
		t.Fatal(err)
	}
	return &gpb.SetRequest{Replace: []*gpb.Update{{Path: &gpb.Path{}, Val: ietf(data)}}}
}

func TestSet(t *testing.T) {
	cases := []struct {
		name  string
		start string
		req   func(t *testing.T) *gpb.SetRequest
		// want is the configuration text the switch holds afterwards.
		want func(t *testing.T) string
		// notified is a line a subscriber to the whole tree receives.
		notified string
	}{
		{
			name: "update a leaf",
			req: func(*testing.T) *gpb.SetRequest {
				return &gpb.SetRequest{Update: []*gpb.Update{update("/fastiron/vlan[id=1242]/name", `"servers"`)}}
			},
			want:     func(t *testing.T) string { return edited(t, capture(t), vlan1242, "vlan 1242 name servers by port\n") },
			notified: `/fastiron/vlan[id=1242]/name "servers"`,
		},
		{
			name: "update a list entry",
			req: func(*testing.T) *gpb.SetRequest {
				return &gpb.SetRequest{Update: []*gpb.Update{update("/fastiron/vlan[id=100]",
					`{"icx-fastiron:name":"lab","icx-fastiron:untagged":["1/3/6","1/3/7"],"icx-fastiron:router-interface":100}`)}}
			},
			want:     func(t *testing.T) string { return edited(t, capture(t), vlan1242, vlan100+vlan1242) },
			notified: `/fastiron/vlan[id=100]/router-interface 100`,
		},
		{
			name: "delete an entry",
			req: func(*testing.T) *gpb.SetRequest {
				route := &gpb.Path{Elem: []*gpb.PathElem{{Name: "fastiron"}, {Name: "ip"},
					{Name: "route", Key: map[string]string{"prefix": "0.0.0.0/0", "next-hop": "198.51.100.1"}}}}
				return &gpb.SetRequest{Delete: []*gpb.Path{route}}
			},
			want:     func(t *testing.T) string { return edited(t, capture(t), "ip route 0.0.0.0/0 198.51.100.1\n", "") },
			notified: "delete /fastiron/ip/route[next-hop=198.51.100.1][prefix=0.0.0.0/0]",
		},
		{
			// The ICX6430 keys a trap receiver by address and version.
			name:  "add an SNMP host of v2c beside one of v1",
			start: edited(t, capture(t), hostnameLine, hostnameLine+snmpHostV1),
			req: func(*testing.T) *gpb.SetRequest {
				return &gpb.SetRequest{Update: []*gpb.Update{update("/fastiron/snmp-server/host[address=192.0.2.162][version=v2c]", `{}`)}}
			},
			want: func(t *testing.T) string {
				return edited(t, capture(t), hostnameLine, hostnameLine+snmpHostV1+"snmp-server host 192.0.2.162 version v2c\n")
			},
			notified: `/fastiron/snmp-server/host[address=192.0.2.162][version=v2c]/address "192.0.2.162"`,
		},
		{
			name: "replace a subtree",
			req: func(*testing.T) *gpb.SetRequest {
				return &gpb.SetRequest{Replace: []*gpb.Update{update("/fastiron/ntp", `{"server":[{"address":"198.51.100.123"},{"address":"198.51.100.200"}]}`)}}
			},
			want: func(t *testing.T) string {
				return edited(t, capture(t), " server 198.51.100.124\n server 198.51.100.125\n", " server 198.51.100.200\n")
			},
			notified: "delete /fastiron/ntp/server[address=198.51.100.124]",
		},
		{
			name: "replace the root",
			req: func(t *testing.T) *gpb.SetRequest {
				return whole(t, edited(t, capture(t), sysmax, sysmax3000, neighbor, neighbor2, untagged, untagged40,
					vlan1242, vlan100+vlan1242, "198.51.100.53 198.51.100.54", "198.51.100.54 198.51.100.53", "no telnet server\n", "",
					" lacp-timeout short\n deploy\n!\nlag srv1", " lacp-timeout long\n deploy\n!\nlag srv1"))
			},
			want: func(t *testing.T) string {
				return edited(t, capture(t), sysmax, sysmax3000, neighbor, neighbor2, untagged, untagged40,
					vlan1242, vlan100+vlan1242, "198.51.100.53 198.51.100.54", "198.51.100.54 198.51.100.53", "no telnet server\n", "",
					" lacp-timeout short\n deploy\n!\nlag srv1", " lacp-timeout long\n deploy\n!\nlag srv1")
			},
			notified: "delete /fastiron/telnet/server",
		},
		{
			// Every command with a note of the manuals is typed, and the
			// hostname changes the prompt.
			name:  "replace the root of a switch without configuration",
			start: factory,
			req: func(t *testing.T) *gpb.SetRequest {
				return whole(t, edited(t, capture(t), "password .....", "password hunter2"))
			},
			want:     capture,
			notified: `/fastiron/stack/enable [null]`,
		},
	}
	root := fastiron.Grammar()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			start := c.start
			if start == "" {
				start = capture(t)
			}
			b := newBench(t, start, device.Options{Save: true}, nil)
			b.wait(loaded)
			stream := b.subscribe()
			req := c.req(t)
			resp, err := b.c.Set(t.Context(), req)
			if err != nil {
				t.Fatal(err)
			}
			if n := len(req.GetDelete()) + len(req.GetReplace()) + len(req.GetUpdate()); len(resp.GetResponse()) != n {
				t.Errorf("%d results; want %d", len(resp.GetResponse()), n)
			}
			for _, d := range plan.Verify(root, parse(t, c.want(t)), b.fake()) {
				t.Errorf("the switch differs: %s", d)
			}
			b.cached()
			if b.sw.Saves() != 1 {
				t.Errorf("%d saves; want 1", b.sw.Saves())
			}
			n, err := stream.Recv()
			if err != nil {
				t.Fatal(err)
			}
			if got := gnmitest.Lines(n.GetUpdate()); !slices.Contains(got, c.notified) {
				t.Errorf("the subscriber received\n%s\nwant %s", strings.Join(got, "\n"), c.notified)
			}
		})
	}
}

func TestSetReadsFirst(t *testing.T) {
	const route = "ip route 192.0.2.0/24 198.51.100.9"
	b := newBench(t, capture(t), device.Options{}, nil)
	b.wait(loaded)
	get := func() string {
		resp, err := b.c.Get(t.Context(), &gpb.GetRequest{Path: []*gpb.Path{gnmitest.Path("/fastiron/ip/route")}, Encoding: gpb.Encoding_JSON_IETF})
		if err != nil {
			t.Fatal(err)
		}
		return string(resp.GetNotification()[0].GetUpdate()[0].GetVal().GetJsonIetfVal())
	}
	before := get()
	b.behind(route)
	if get() != before {
		t.Error("Get reads the switch")
	}
	if _, err := b.c.Set(t.Context(), &gpb.SetRequest{Update: []*gpb.Update{update("/fastiron/vlan[id=1242]/name", `"servers"`)}}); err != nil {
		t.Fatal(err)
	}
	want := edited(t, capture(t), vlan1242, "vlan 1242 name servers by port\n", "ip route 0.0.0.0/0 198.51.100.1\n", "ip route 0.0.0.0/0 198.51.100.1\n"+route+"\n")
	for _, d := range plan.Verify(fastiron.Grammar(), parse(t, want), b.fake()) {
		t.Errorf("the switch differs: %s", d)
	}
	if !strings.Contains(get(), "198.51.100.9") {
		t.Errorf("Get after the Set serves %s", get())
	}
	b.cached()
}

func TestSetFails(t *testing.T) {
	const (
		refusal = "Error: resources are exhausted"
		noVlan  = "no vlan 100"
	)
	desired := func(t *testing.T) string {
		return edited(t, capture(t), vlan1242, vlan100+vlan1242, sysmax, sysmax3000, neighbor, neighbor2)
	}
	cases := []struct {
		name string
		// desired is the configuration set, when not that of desired above.
		desired   func(t *testing.T) string
		responses map[string]sim.Response
		// absent are texts the message must not hold.
		absent []string
		// timeout is that of a command, when not the default.
		timeout time.Duration
		code    codes.Code
		// msg holds parts of the message.
		msg []string
		// want is the configuration the switch holds afterwards.
		want func(t *testing.T) string
	}{
		{
			name:      "a line rejected and taken back",
			responses: map[string]sim.Response{sysmax3000: {Output: refusal, Reject: true}},
			code:      codes.Aborted,
			msg:       []string{`"` + sysmax3000 + `"`, refusal, "taken back with", "holds the configuration from before"},
			want:      capture,
		},
		{
			name:      "a line rejected and the way back too",
			responses: map[string]sim.Response{sysmax3000: {Output: refusal, Reject: true}, noVlan: {Output: refusal, Reject: true}},
			code:      codes.Internal,
			msg:       []string{`"` + sysmax3000 + `"`, `"` + noVlan + `"`, "differs from before the change at /vlan[id=100]"},
			want:      func(t *testing.T) string { return edited(t, capture(t), vlan1242, vlan100+vlan1242) },
		},
		{
			name:      "a line without an answer",
			responses: map[string]sim.Response{sysmax3000: {Hang: true}},
			timeout:   300 * time.Millisecond,
			code:      codes.Aborted,
			msg:       []string{`"` + sysmax3000 + `"`, "whether the switch ran it is unknown", "holds the configuration from before"},
			want:      capture,
		},
		{
			name:      "a line taken without effect",
			responses: map[string]sim.Response{sysmax3000: {Reject: true}},
			code:      codes.Aborted,
			msg:       []string{"took all", "/system-max[name=ip-route-default-vrf]/value: want 3000, got 2000", "holds the configuration from before"},
			want:      capture,
		},
		{
			name: "a secret taken without effect",
			desired: func(t *testing.T) string {
				return edited(t, capture(t), hostnameLine, hostnameLine+"enable super-user-password "+secretValue+"\n")
			},
			responses: map[string]sim.Response{"enable super-user-password " + secretValue: {Reject: true}},
			code:      codes.Aborted,
			msg:       []string{"/enable/super-user-password: wanted, absent", "holds the configuration from before"},
			absent:    []string{secretValue},
			want:      capture,
		},
	}
	root := fastiron.Grammar()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.desired == nil {
				c.desired = desired
			}
			opts := device.Options{Save: true}
			if c.timeout != 0 {
				opts.Session = fast
				opts.Session.Timeout = c.timeout
			}
			b := newBench(t, capture(t), opts, func(b *bench) { b.sw.Responses = c.responses })
			b.wait(loaded)
			_, err := b.c.Set(t.Context(), whole(t, c.desired(t)))
			if status.Code(err) != c.code {
				t.Errorf("Set: %v; want %v", err, c.code)
			}
			for _, m := range c.msg {
				if !strings.Contains(status.Convert(err).Message(), m) {
					t.Errorf("the message lacks %q: %s", m, status.Convert(err).Message())
				}
			}
			for _, m := range c.absent {
				if strings.Contains(status.Convert(err).Message(), m) {
					t.Errorf("the message holds %q: %s", m, status.Convert(err).Message())
				}
			}
			for _, d := range plan.Verify(root, parse(t, c.want(t)), b.fake()) {
				t.Errorf("the switch differs: %s", d)
			}
			b.cached()
			if b.sw.Saves() != 0 {
				t.Errorf("%d saves; want none", b.sw.Saves())
			}
		})
	}
}

func TestSetRefused(t *testing.T) {
	cases := []struct {
		name string
		req  *gpb.SetRequest
		code codes.Code
	}{
		{"a read-only value", &gpb.SetRequest{Update: []*gpb.Update{update("/fastiron/version", `"08.0.30x"`)}}, codes.FailedPrecondition},
		{"a value set once", &gpb.SetRequest{Update: []*gpb.Update{update("/fastiron/vrf[name=blue]/rd", `"64514:2"`)}}, codes.FailedPrecondition},
		{"a bad value", &gpb.SetRequest{Update: []*gpb.Update{update("/fastiron/vlan[id=1242]/router-interface", `"x"`)}}, codes.InvalidArgument},
		// The switch refuses it ("Error - 5 not equal to 0 or between 10 and
		// 570").
		{"a value the switch refuses", &gpb.SetRequest{Update: []*gpb.Update{update("/fastiron/mac-age-time", `5`)}}, codes.FailedPrecondition},
		// The switch takes it and prints nothing.
		{"a line the switch ignores", &gpb.SetRequest{Update: []*gpb.Update{update("/fastiron/snmp-server/enable-traps/mac-notification", `[null]`)}}, codes.FailedPrecondition},
	}
	b := newBench(t, capture(t), device.Options{}, nil)
	b.wait(loaded)
	for _, c := range cases {
		if _, err := b.c.Set(t.Context(), c.req); status.Code(err) != c.code {
			t.Errorf("%s: %v; want %v", c.name, err, c.code)
		}
	}
	if lines := b.sw.Lines(); len(lines) > 0 {
		t.Errorf("the switch received %v", lines)
	}
}

// A Set that changes the hostname changes the prompt, which the session
// follows: the next Set runs on the same session.
func TestSetHostname(t *testing.T) {
	cases := []struct {
		name string
		req  *gpb.SetRequest
		// want is the hostname afterwards, empty for none.
		want string
	}{
		{"change", &gpb.SetRequest{Update: []*gpb.Update{update("/fastiron/hostname", `"sw-other"`)}}, "sw-other"},
		{"remove", &gpb.SetRequest{Delete: []*gpb.Path{gnmitest.Path("/fastiron/hostname")}}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := newBench(t, capture(t), device.Options{Save: true}, nil)
			b.wait(loaded)
			if _, err := b.c.Set(t.Context(), c.req); err != nil {
				t.Fatal(err)
			}
			if got, _ := b.fake()["hostname"].(string); got != c.want {
				t.Errorf("hostname %q; want %q", got, c.want)
			}
			if _, err := b.c.Set(t.Context(), &gpb.SetRequest{Update: []*gpb.Update{update("/fastiron/vlan[id=1242]/name", `"servers"`)}}); err != nil {
				t.Fatal(err)
			}
			if n := b.dials.Load(); n != 1 {
				t.Errorf("%d dials; want 1", n)
			}
			if b.sw.Saves() != 2 {
				t.Errorf("%d saves; want 2", b.sw.Saves())
			}
			b.cached()
		})
	}
}

func TestSetConcurrent(t *testing.T) {
	b := newBench(t, capture(t), device.Options{}, nil)
	b.wait(loaded)
	reqs := []*gpb.SetRequest{
		{Update: []*gpb.Update{update("/fastiron/vlan[id=1242]/name", `"servers"`)}},
		{Update: []*gpb.Update{update("/fastiron/vlan[id=1243]/name", `"users"`)}},
	}
	var wg sync.WaitGroup
	errs := make([]error, len(reqs))
	for i, r := range reqs {
		wg.Go(func() { _, errs[i] = b.c.Set(t.Context(), r) })
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Error(err)
		}
	}
	want := edited(t, capture(t), vlan1242, "vlan 1242 name servers by port\n", "vlan 1243 by port", "vlan 1243 name users by port")
	for _, d := range plan.Verify(fastiron.Grammar(), parse(t, want), b.fake()) {
		t.Errorf("the switch differs: %s", d)
	}
	b.cached()
}

func TestSave(t *testing.T) {
	for _, save := range []bool{false, true} {
		b := newBench(t, capture(t), device.Options{Save: save}, nil)
		b.wait(loaded)
		if _, err := b.c.Set(t.Context(), &gpb.SetRequest{Update: []*gpb.Update{update("/fastiron/vlan[id=1242]/name", `"servers"`)}}); err != nil {
			t.Fatal(err)
		}
		// A Set without a change saves nothing.
		if _, err := b.c.Set(t.Context(), &gpb.SetRequest{Update: []*gpb.Update{update("/fastiron/vlan[id=1242]/name", `"servers"`)}}); err != nil {
			t.Fatal(err)
		}
		want := 0
		if save {
			want = 1
		}
		if b.sw.Saves() != want {
			t.Errorf("save %t: %d saves; want %d", save, b.sw.Saves(), want)
		}
	}
}

// A write memory the switch answers without an error but does not save
// fails the Set.
func TestSaveReadBack(t *testing.T) {
	b := newBench(t, capture(t), device.Options{Save: true}, func(b *bench) {
		b.sw.Responses = map[string]sim.Response{"write memory": {Output: "Flash access in progress. Please try later.\n", Reject: true}}
	})
	b.wait(loaded)
	_, err := b.c.Set(t.Context(), &gpb.SetRequest{Update: []*gpb.Update{update("/fastiron/vlan[id=1242]/name", `"servers"`)}})
	if status.Code(err) != codes.Internal || !strings.Contains(err.Error(), "saved configuration differs") {
		t.Errorf("Set: %v; want Internal, the saved configuration differs", err)
	}
}

func TestReconnect(t *testing.T) {
	b := newBench(t, capture(t), device.Options{}, nil)
	first := b.wait(loaded)

	// Run reads again on Stale, through a new session.
	b.cut()
	b.dev.Stale()
	b.wait(func(s *gnmi.Snapshot) bool { return s != nil && s.Time.After(first.Time) })
	if n := b.dials.Load(); n != 2 {
		t.Errorf("%d dials; want 2", n)
	}

	// Set reads first, through a new session.
	b.cut()
	if _, err := b.c.Set(t.Context(), &gpb.SetRequest{Update: []*gpb.Update{update("/fastiron/vlan[id=1242]/name", `"servers"`)}}); err != nil {
		t.Fatal(err)
	}
	if n := b.dials.Load(); n != 3 {
		t.Errorf("%d dials; want 3", n)
	}
	b.cached()
}

func TestUnreachable(t *testing.T) {
	b := newBench(t, capture(t), device.Options{Interval: time.Hour}, func(b *bench) { b.down.Store(true) })
	getCode := func() codes.Code {
		_, err := b.c.Get(t.Context(), &gpb.GetRequest{})
		return status.Code(err)
	}
	// Until the switch answers, nothing is served; Run tries again.
	for b.dials.Load() < 2 {
		time.Sleep(time.Millisecond)
	}
	if c := getCode(); c != codes.Unavailable {
		t.Errorf("Get while the switch is down: %v; want Unavailable", c)
	}
	b.down.Store(false)
	b.wait(loaded)
	if c := getCode(); c != codes.OK {
		t.Errorf("Get: %v", c)
	}

	// A switch that changed and cannot be read is no longer served.
	b.down.Store(true)
	b.cut()
	b.dev.Stale()
	b.wait(func(s *gnmi.Snapshot) bool { return s == nil })
	if c := getCode(); c != codes.Unavailable {
		t.Errorf("Get after the switch went down: %v; want Unavailable", c)
	}
	_, err := b.c.Set(t.Context(), &gpb.SetRequest{Delete: []*gpb.Path{gnmitest.Path("/fastiron/lldp")}})
	if status.Code(err) != codes.Unavailable {
		t.Errorf("Set after the switch went down: %v; want Unavailable", err)
	}
	b.down.Store(false)
	b.wait(loaded)
}

func TestUnparsed(t *testing.T) {
	// Without a grammar the fake prints its text as it is.
	b := newBench(t, edited(t, capture(t), "lldp run\n", "lldp run\nno-such-command in the grammar\n"), device.Options{},
		func(b *bench) { b.sw.Grammar = nil })
	b.wait(loaded)
	if n := b.dev.Unparsed(); n != 1 {
		t.Errorf("%d unparsed lines; want 1", n)
	}
}

// A change that makes a named access list whose rule the switch refuses
// leaves the list on the switch empty, which it does not print: the way
// back removes it by its line.
func TestSetRemovesUnseen(t *testing.T) {
	const (
		rule    = "permit any"
		refusal = "Error - the rule is refused"
		list    = "ip access-list standard unseen-test"
	)
	b := newBench(t, capture(t), device.Options{}, func(b *bench) {
		b.sw.Responses = map[string]sim.Response{rule: {Output: refusal, Reject: true}}
	})
	b.wait(loaded)
	desired := edited(t, capture(t), hostnameLine, hostnameLine+list+"\n "+rule+"\n")
	_, err := b.c.Set(t.Context(), whole(t, desired))
	if status.Code(err) != codes.Aborted || !strings.Contains(status.Convert(err).Message(), "may hold unseen") {
		t.Fatalf("Set: %v; want it aborted with the unseen list removed", err)
	}
	if !slices.ContainsFunc(b.sw.Lines(), func(l sim.Line) bool { return l.Text == "no "+list }) {
		t.Errorf("the switch received %v; want the removal of the list", b.sw.Lines())
	}
}
