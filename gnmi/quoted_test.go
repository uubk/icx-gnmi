package gnmi_test

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"

	gpb "github.com/openconfig/gnmi/proto/gnmi"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/icx-gnmi/v2/fastiron"
)

// quotedText is a configuration with free text typed in quotes and without.
const quotedText = `hostname sw-exampleCo-edge
snmp-server community ..... ro "default"
snmp-server contact "exampleCo NOC"
snmp-server location Building 1
interface ethernet 1/1/4
 port-name "Voice-2"
!
interface ethernet 1/1/5
 port-name Desk
!
`

const (
	contactPath  = "/fastiron/snmp-server/contact"
	locationPath = "/fastiron/snmp-server/location"
)

func quotedTree(t *testing.T) conf.Tree {
	t.Helper()
	tree, unparsed := conf.Parse(fastiron.Grammar(), quotedText)
	if len(unparsed) > 0 {
		t.Fatalf("unparsed lines: %v", unparsed)
	}
	return tree
}

// portNamePath is the path of the name of a port, whose key holds slashes.
func portNamePath(port string) *gpb.Path {
	return &gpb.Path{Elem: []*gpb.PathElem{{Name: "fastiron"}, {Name: "interface"},
		{Name: "ethernet", Key: map[string]string{"port": port}}, {Name: "port-name"}}}
}

func TestQuotedGet(t *testing.T) {
	c := dial(t, newMemSource(quotedTree(t)))
	cases := []struct {
		name    string
		path    *gpb.Path
		enc     gpb.Encoding
		want    string
		partial bool
	}{
		{"typed in quotes", portNamePath("1/1/4"), gpb.Encoding_JSON_IETF, `"Voice-2"`, false},
		{"typed without", portNamePath("1/1/5"), gpb.Encoding_JSON_IETF, `"Desk"`, false},
		{"JSON", path(contactPath), gpb.Encoding_JSON, `"exampleCo NOC"`, false},
		{"below a container", path("/fastiron/snmp-server"), gpb.Encoding_JSON_IETF, `"icx-fastiron:contact":"exampleCo NOC"`, true},
		{"the data tree", path("/"), gpb.Encoding_JSON, `"port-name":"Voice-2"`, true},
		// The quoted word of a community is no free text.
		{"a community", path("/fastiron/snmp-server"), gpb.Encoding_JSON, `"acl":"\"default\""`, true},
	}
	for _, tc := range cases {
		resp, err := c.Get(t.Context(), &gpb.GetRequest{Path: []*gpb.Path{tc.path}, Encoding: tc.enc})
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		val := resp.GetNotification()[0].GetUpdate()[0].GetVal()
		got := string(val.GetJsonIetfVal()) + string(val.GetJsonVal())
		if got != tc.want && (!tc.partial || !strings.Contains(got, tc.want)) {
			t.Errorf("%s: %s; want %s", tc.name, got, tc.want)
		}
	}
}

func TestQuotedSet(t *testing.T) {
	str := func(s string) *gpb.TypedValue { return &gpb.TypedValue{Value: &gpb.TypedValue_StringVal{StringVal: s}} }
	jsonVal := func(s string) *gpb.TypedValue {
		return &gpb.TypedValue{Value: &gpb.TypedValue_JsonVal{JsonVal: []byte(s)}}
	}
	name := func(tree conf.Tree, i int) any {
		return tree["interface"].(conf.Tree)["ethernet"].([]conf.Tree)[i]["port-name"]
	}
	contact := func(tree conf.Tree) any { return tree["snmp-server"].(conf.Tree)["contact"] }
	unchanged := func(t *testing.T, tree conf.Tree) {
		if want := quotedTree(t); !reflect.DeepEqual(tree, want) {
			t.Errorf("the configuration is %v; want it as it was, %v", tree, want)
		}
	}
	cases := []struct {
		name string
		req  *gpb.SetRequest
		// check looks at the configuration the source holds after the Set.
		check func(t *testing.T, tree conf.Tree)
		code  codes.Code
	}{
		{"the value read, in JSON_IETF", &gpb.SetRequest{Replace: []*gpb.Update{{Path: portNamePath("1/1/4"), Val: ietf(`"Voice-2"`)}}}, unchanged, codes.OK},
		{"the value read, in JSON", &gpb.SetRequest{Update: []*gpb.Update{update(contactPath, jsonVal(`"exampleCo NOC"`))}}, unchanged, codes.OK},
		{"the value read, as a scalar", &gpb.SetRequest{Update: []*gpb.Update{{Path: portNamePath("1/1/4"), Val: str("Voice-2")}}}, unchanged, codes.OK},
		{"the value read, in an entry", &gpb.SetRequest{Replace: []*gpb.Update{{
			Path: &gpb.Path{Elem: portNamePath("1/1/4").Elem[:3]}, Val: ietf(`{"port-name":"Voice-2"}`)}}}, unchanged, codes.OK},
		{"another value", &gpb.SetRequest{Update: []*gpb.Update{{Path: portNamePath("1/1/4"), Val: str("Voice-3")}, update(contactPath, ietf(`"noc"`))}},
			func(t *testing.T, tree conf.Tree) {
				if name(tree, 0) != "Voice-3" || contact(tree) != "noc" || name(tree, 1) != "Desk" {
					t.Errorf("port-name %v, contact %v", name(tree, 0), contact(tree))
				}
			}, codes.OK},
		{"a value in quotes", &gpb.SetRequest{Update: []*gpb.Update{{Path: portNamePath("1/1/5"), Val: str(`"Desk"`)}}}, unchanged, codes.InvalidArgument},
		{"the value held, with its quotes", &gpb.SetRequest{Update: []*gpb.Update{update(contactPath, ietf(`"\"exampleCo NOC\""`))}}, unchanged, codes.InvalidArgument},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := newMemSource(quotedTree(t))
			c := dial(t, memWriter{src})
			if _, err := c.Set(t.Context(), tc.req); status.Code(err) != tc.code {
				t.Fatalf("Set: %v; want %v", err, tc.code)
			}
			snap, _ := src.Current()
			tc.check(t, snap.Tree)
		})
	}
}

// What Get gives for the data tree, replaced into it, changes nothing.
func TestQuotedGetThenReplace(t *testing.T) {
	for _, enc := range []gpb.Encoding{gpb.Encoding_JSON, gpb.Encoding_JSON_IETF} {
		src := newMemSource(quotedTree(t))
		c := dial(t, memWriter{src})
		resp, err := c.Get(t.Context(), &gpb.GetRequest{Path: []*gpb.Path{path("/")}, Encoding: enc})
		if err != nil {
			t.Fatal(err)
		}
		val := resp.GetNotification()[0].GetUpdate()[0].GetVal()
		if _, err := c.Set(t.Context(), &gpb.SetRequest{Replace: []*gpb.Update{{Path: path("/"), Val: val}}}); err != nil {
			t.Fatalf("%v: Set: %v", enc, err)
		}
		snap, _ := src.Current()
		if want := quotedTree(t); !reflect.DeepEqual(snap.Tree, want) {
			t.Errorf("%v: the configuration is %v; want it as it was, %v", enc, snap.Tree, want)
		}
	}
}

func TestQuotedSubscribe(t *testing.T) {
	tree := quotedTree(t)
	src := newMemSource(tree)
	c := dial(t, src)

	resps, err := subscribeOnce(t, c, &gpb.SubscriptionList{
		Mode: gpb.SubscriptionList_ONCE, Encoding: gpb.Encoding_JSON_IETF, Subscription: subs(contactPath, locationPath)})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := lines(resps[0].GetUpdate()), []string{contactPath + ` "exampleCo NOC"`, locationPath + ` "Building 1"`}; !slices.Equal(got, want) {
		t.Errorf("ONCE: %q; want %q", got, want)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stream, err := c.Subscribe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	list := &gpb.SubscriptionList{Mode: gpb.SubscriptionList_STREAM, Encoding: gpb.Encoding_JSON_IETF,
		Subscription: []*gpb.Subscription{{Path: path("/fastiron/snmp-server"), Mode: gpb.SubscriptionMode_ON_CHANGE}}}
	if err := stream.Send(&gpb.SubscribeRequest{Request: &gpb.SubscribeRequest_Subscribe{Subscribe: list}}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		recv(t, stream)
	}
	snmp := func(change func(conf.Tree)) conf.Tree {
		return edit(tree, func(next conf.Tree) {
			s := conf.Clone(next["snmp-server"].(conf.Tree))
			change(s)
			next["snmp-server"] = s
		})
	}
	// The switch loses the quotes of one text and gains them around another:
	// nothing is sent. Then a text changes.
	tree = snmp(func(s conf.Tree) { s["contact"], s["location"] = "exampleCo NOC", `"Building 1"` })
	src.set(tree)
	tree = snmp(func(s conf.Tree) { s["location"] = `"Building 2"` })
	src.set(tree)
	if got, want := lines(recv(t, stream).GetUpdate()), []string{locationPath + ` "Building 2"`}; !slices.Equal(got, want) {
		t.Errorf("change: %q; want %q", got, want)
	}
}
