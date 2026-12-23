package gateway

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	kit "github.com/uubk/gnxi-kit/v2/cli/gateway"

	gpb "github.com/openconfig/gnmi/proto/gnmi"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	kitaccess "github.com/uubk/gnxi-kit/v2/access"
	"github.com/uubk/gnxi-kit/v2/cli/reach"
	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/gnxi-kit/v2/gnmitest"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

// A name the switch holds in double quotes reads without them; set to what
// it reads as, no line is typed and the switch keeps its quotes; another
// name is typed without quotes; and quotes the switch gains are no change
// to a subscriber.
func TestQuotedText(t *testing.T) {
	const (
		user     = "admin"
		password = "switchpw"
		port     = "1/3/1"
		contact  = "/fastiron/snmp-server/contact"
	)
	text, err := os.ReadFile(captureFile)
	if err != nil {
		t.Fatal(err)
	}
	sw := &sim.Switch{Hostname: "sw", RunningConfig: string(text), Grammar: fastiron.Grammar(), Notes: true}
	target := listen(t, sw, sim.SSHOptions{User: user, Password: password})
	secrets := switchSecrets(t, password)

	// Someone at the switch types the names, one in quotes.
	s, err := session.New(t.Context(), sw.Conn(sim.PrefixSSH), session.Options{Dialect: fastiron.Dialect()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.EnterConfig(t.Context()); err != nil {
		t.Fatal(err)
	}
	typeLines := func(lines ...string) {
		t.Helper()
		typed := make([]session.Line, len(lines))
		for i, l := range lines {
			typed[i] = session.Line{Text: l}
		}
		if _, err := s.Configure(t.Context(), typed); err != nil {
			t.Fatal(err)
		}
	}
	running := func() string {
		t.Helper()
		if err := s.ExitConfig(t.Context()); err != nil {
			t.Fatal(err)
		}
		out, err := s.RunningConfig(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if err := s.EnterConfig(t.Context()); err != nil {
			t.Fatal(err)
		}
		return out
	}
	typeLines("snmp-server contact exampleCo NOC", "interface ethernet "+port, `port-name "Voice-2"`, "exit")
	if out := running(); !strings.Contains(out, "\n port-name \"Voice-2\"\n") || !strings.Contains(out, "\nsnmp-server contact exampleCo NOC\n") {
		t.Fatalf("the switch does not hold the names as typed:\n%s", out)
	}
	byOthers := len(sw.Lines())
	typedSince := func() []string {
		var out []string
		for _, l := range sw.Lines()[byOthers:] {
			out = append(out, l.Text)
		}
		return out
	}

	c := start(t, kit.Options{
		Places: kitaccess.Flags{Secrets: secrets},
		Reach: reach.Flags{
			Target:         reach.Hop{Addr: target.Addr(), User: user, Password: switchPasswordKey, HostKey: authorizedKey(target.HostKey())},
			CommandTimeout: 5 * time.Second,
		},
		Reread: 50 * time.Millisecond,
	}, nil)
	getHostname(t, c)
	name := &gpb.Path{Elem: []*gpb.PathElem{{Name: "fastiron"}, {Name: "interface"},
		{Name: "ethernet", Key: map[string]string{"port": port}}, {Name: "port-name"}}}
	getName := func(enc gpb.Encoding) string {
		t.Helper()
		resp, err := c.Get(t.Context(), &gpb.GetRequest{Path: []*gpb.Path{name}, Encoding: enc})
		if err != nil {
			t.Fatal(err)
		}
		val := resp.GetNotification()[0].GetUpdate()[0].GetVal()
		return string(val.GetJsonIetfVal()) + string(val.GetJsonVal())
	}
	for _, enc := range []gpb.Encoding{gpb.Encoding_JSON, gpb.Encoding_JSON_IETF} {
		if got := getName(enc); got != `"Voice-2"` {
			t.Errorf("%v: port-name %s; want it without the quotes of the switch", enc, got)
		}
	}

	stream, err := c.Subscribe(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	list := &gpb.SubscriptionList{Mode: gpb.SubscriptionList_STREAM, Encoding: gpb.Encoding_JSON_IETF,
		Subscription: []*gpb.Subscription{
			{Path: name, Mode: gpb.SubscriptionMode_ON_CHANGE},
			{Path: gnmitest.Path("/fastiron/snmp-server"), Mode: gpb.SubscriptionMode_ON_CHANGE},
		}}
	if err := stream.Send(&gpb.SubscribeRequest{Request: &gpb.SubscribeRequest_Subscribe{Subscribe: list}}); err != nil {
		t.Fatal(err)
	}
	initial, err := stream.Recv()
	if err != nil {
		t.Fatal(err)
	}
	if got := gnmitest.Lines(initial.GetUpdate()); len(got) != 2 || !strings.HasSuffix(got[0], `/port-name "Voice-2"`) ||
		!strings.Contains(got[1], `"icx-fastiron:contact":"exampleCo NOC"`) {
		t.Errorf("initial updates %q", got)
	}
	if sync, err := stream.Recv(); err != nil || !sync.GetSyncResponse() {
		t.Fatalf("want a sync response, got %v, %v", sync, err)
	}

	// The value read, as JSON and as a scalar, and the entry that holds it.
	entry := &gpb.Path{Elem: name.Elem[:3]}
	for _, req := range []*gpb.SetRequest{
		{Replace: []*gpb.Update{{Path: name, Val: &gpb.TypedValue{Value: &gpb.TypedValue_JsonIetfVal{JsonIetfVal: []byte(`"Voice-2"`)}}}}},
		{Update: []*gpb.Update{{Path: name, Val: &gpb.TypedValue{Value: &gpb.TypedValue_StringVal{StringVal: "Voice-2"}}}}},
		{Update: []*gpb.Update{{Path: entry, Val: &gpb.TypedValue{Value: &gpb.TypedValue_JsonVal{JsonVal: []byte(`{"port-name":"Voice-2"}`)}}}}},
	} {
		if _, err := c.Set(t.Context(), req); err != nil {
			t.Fatal(err)
		}
	}
	if typed := typedSince(); len(typed) != 0 {
		t.Errorf("a Set of the name read typed %q; want no line", typed)
	}
	if out := running(); !strings.Contains(out, "\n port-name \"Voice-2\"\n") {
		t.Errorf("the switch lost its quotes:\n%s", out)
	}
	byOthers = len(sw.Lines())

	// A name in quotes would read otherwise than stated.
	_, err = c.Set(t.Context(), &gpb.SetRequest{Update: []*gpb.Update{{Path: name,
		Val: &gpb.TypedValue{Value: &gpb.TypedValue_StringVal{StringVal: `"Voice-3"`}}}}})
	if status.Code(err) != codes.InvalidArgument || len(typedSince()) != 0 {
		t.Errorf("Set of a name in quotes: %v, typed %q; want InvalidArgument and no line", err, typedSince())
	}

	// Someone at the switch puts the contact in quotes: no change to the
	// subscriber, who next hears of the new name.
	typeLines(`snmp-server contact "exampleCo NOC"`)
	byOthers = len(sw.Lines())
	// The second read from now on began after the line.
	reads, deadline := sw.Reads(), time.Now().Add(5*time.Second)
	for sw.Reads() < reads+2 {
		if time.Now().After(deadline) {
			t.Fatal("the gateway does not read the switch again")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := get(t, c, contact); got != `"exampleCo NOC"` {
		t.Errorf("contact %s", got)
	}

	if _, err := c.Set(t.Context(), &gpb.SetRequest{Update: []*gpb.Update{{Path: name,
		Val: &gpb.TypedValue{Value: &gpb.TypedValue_StringVal{StringVal: "Voice 3"}}}}}); err != nil {
		t.Fatal(err)
	}
	if typed := typedSince(); !slices.Contains(typed, "port-name Voice 3") || slices.ContainsFunc(typed, func(l string) bool { return strings.Contains(l, `"`) }) {
		t.Errorf("a Set of a new name typed %q; want the name without quotes", typed)
	}
	if got := getName(gpb.Encoding_JSON_IETF); got != `"Voice 3"` {
		t.Errorf("port-name %s after the Set", got)
	}
	change, err := stream.Recv()
	if err != nil {
		t.Fatal(err)
	}
	if got := gnmitest.Lines(change.GetUpdate()); len(got) != 1 || !strings.HasSuffix(got[0], `/port-name "Voice 3"`) {
		t.Errorf("the subscriber hears %q; want the new name alone", got)
	}
}
