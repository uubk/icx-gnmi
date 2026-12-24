package gnmi_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/gnmi"

	gpb "github.com/openconfig/gnmi/proto/gnmi"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/icx-gnmi/v2/fastiron"
)

// memWriter is a gnmi.Writer whose Change applies the edit to its tree.
type memWriter struct {
	*memSource
}

func (m memWriter) Change(ctx context.Context, edit func(conf.Tree) (conf.Tree, error), then func(context.Context) error) (*gnmi.Snapshot, error) {
	snap, _ := m.Current()
	next, err := edit(snap.Tree)
	if err != nil {
		return nil, err
	}
	m.set(next)
	if err := then(ctx); err != nil {
		return nil, err
	}
	snap, _ = m.Current()
	return snap, nil
}

// failWriter is a gnmi.Writer whose Change fails.
type failWriter struct {
	*memSource
	err error
}

func (f failWriter) Change(context.Context, func(conf.Tree) (conf.Tree, error), func(context.Context) error) (*gnmi.Snapshot, error) {
	return nil, f.err
}

func ietf(s string) *gpb.TypedValue {
	return &gpb.TypedValue{Value: &gpb.TypedValue_JsonIetfVal{JsonIetfVal: []byte(s)}}
}

func update(p string, v *gpb.TypedValue) *gpb.Update { return &gpb.Update{Path: path(p), Val: v} }

func TestSet(t *testing.T) {
	str := func(s string) *gpb.TypedValue { return &gpb.TypedValue{Value: &gpb.TypedValue_StringVal{StringVal: s}} }
	cases := []struct {
		name string
		req  *gpb.SetRequest
		// get maps paths to their value after the Set; "" for none.
		get map[string]string
	}{
		{"update a leaf", &gpb.SetRequest{Update: []*gpb.Update{update("/fastiron/hostname", ietf(`"other"`))}},
			map[string]string{"/fastiron/hostname": `"other"`}},
		{"a string scalar", &gpb.SetRequest{Update: []*gpb.Update{update("/fastiron/hostname", str("other"))}},
			map[string]string{"/fastiron/hostname": `"other"`}},
		{"an integer scalar", &gpb.SetRequest{Update: []*gpb.Update{
			update("/fastiron/router/bgp/local-as", &gpb.TypedValue{Value: &gpb.TypedValue_UintVal{UintVal: 65000}})}},
			map[string]string{"/fastiron/router/bgp/local-as": `65000`}},
		{"a scalar array", &gpb.SetRequest{Replace: []*gpb.Update{update("/fastiron/ip/dns/server-address",
			&gpb.TypedValue{Value: &gpb.TypedValue_LeaflistVal{LeaflistVal: &gpb.ScalarArray{Element: []*gpb.TypedValue{str("198.51.100.9")}}}})}},
			map[string]string{"/fastiron/ip/dns/server-address": `["198.51.100.9"]`}},
		{"a flag set with true after its delete", &gpb.SetRequest{
			Update: []*gpb.Update{update("/fastiron/lldp/run", &gpb.TypedValue{Value: &gpb.TypedValue_BoolVal{BoolVal: true}})},
			Delete: []*gpb.Path{path("/fastiron/lldp/run")}},
			map[string]string{"/fastiron/lldp/run": `[null]`}},
		{"deletes before replaces before updates", &gpb.SetRequest{
			Update:  []*gpb.Update{update("/fastiron/ip/dns/server-address", ietf(`["198.51.100.2"]`))},
			Replace: []*gpb.Update{update("/fastiron/hostname", ietf(`"r"`)), update("/fastiron/ip/dns", ietf(`{"server-address":["198.51.100.1"]}`))},
			Delete:  []*gpb.Path{path("/fastiron/hostname"), path("/fastiron/ip/dns")}},
			map[string]string{"/fastiron/hostname": `"r"`, "/fastiron/ip/dns/server-address": `["198.51.100.2"]`}},
		{"delete the data tree", &gpb.SetRequest{Delete: []*gpb.Path{path("/")}},
			map[string]string{"/fastiron/hostname": "", "/fastiron/vlan": ""}},
		{"an origin and module prefixes", &gpb.SetRequest{Update: []*gpb.Update{{
			Path: &gpb.Path{Origin: "icx-fastiron", Elem: path("/icx-fastiron:fastiron/icx-fastiron:hostname").Elem}, Val: ietf(`"o"`)}}},
			map[string]string{"/fastiron/hostname": `"o"`}},
		{"update an entry", &gpb.SetRequest{Update: []*gpb.Update{update("/fastiron/vlan[id=1242]", ietf(`{"icx-fastiron:name":"servers"}`))}},
			map[string]string{"/fastiron/vlan[id=1242]/name": `"servers"`, "/fastiron/vlan[id=1242]/router-interface": `1242`}},
		{"replace an entry", &gpb.SetRequest{Replace: []*gpb.Update{update("/fastiron/vlan[id=1242]", ietf(`{"name":"servers"}`))}},
			map[string]string{"/fastiron/vlan[id=1242]/name": `"servers"`, "/fastiron/vlan[id=1242]/router-interface": ""}},
		{"a new entry", &gpb.SetRequest{Update: []*gpb.Update{update("/fastiron/vlan[id=7]/name", ietf(`"seven"`))}},
			map[string]string{"/fastiron/vlan[id=7]": `{"icx-fastiron:id":7,"icx-fastiron:name":"seven"}`}},
		{"update a whole list", &gpb.SetRequest{Update: []*gpb.Update{update("/fastiron/system-max", ietf(`[{"name":"vlan","value":64}]`))}},
			map[string]string{"/fastiron/system-max[name=vlan]/value": `64`, "/fastiron/system-max[name=ip-route-default-vrf]/value": `2000`}},
		{"delete an entry", &gpb.SetRequest{Delete: []*gpb.Path{path("/fastiron/vlan[id=1242]"), path("/fastiron/vlan[id=99]")}},
			map[string]string{"/fastiron/vlan[id=1242]": "", "/fastiron/vlan[id=1243]/router-interface": `1243`}},
		{"replace the data tree", &gpb.SetRequest{Replace: []*gpb.Update{update("/", ietf(`{"icx-fastiron:fastiron":{"hostname":"only"}}`))}},
			map[string]string{"/fastiron/hostname": `"only"`, "/fastiron/vlan": ""}},
		{"replace the root container in JSON", &gpb.SetRequest{Replace: []*gpb.Update{
			update("/fastiron", &gpb.TypedValue{Value: &gpb.TypedValue_JsonVal{JsonVal: []byte(`{"hostname":"only"}`)}})}},
			map[string]string{"/fastiron/hostname": `"only"`, "/fastiron/lag": ""}},
		// gnmic 0.50.0 sends json_val:"true" for "--update-value true".
		{"a flag set with the JSON true", &gpb.SetRequest{
			Update: []*gpb.Update{update("/fastiron/lldp/run", &gpb.TypedValue{Value: &gpb.TypedValue_JsonVal{JsonVal: []byte("true")}})},
			Delete: []*gpb.Path{path("/fastiron/lldp/run")}},
			map[string]string{"/fastiron/lldp/run": `[null]`}},
		{"a prefix", &gpb.SetRequest{Prefix: path("/fastiron/vlan[id=1242]"), Update: []*gpb.Update{update("/name", ietf(`"p"`))}},
			map[string]string{"/fastiron/vlan[id=1242]/name": `"p"`}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := dial(t, memWriter{newMemSource(captureTree(t))})
			resp, err := c.Set(t.Context(), tc.req)
			if err != nil {
				t.Fatal(err)
			}
			if n := len(tc.req.GetDelete()) + len(tc.req.GetReplace()) + len(tc.req.GetUpdate()); len(resp.GetResponse()) != n {
				t.Errorf("%d results; want %d", len(resp.GetResponse()), n)
			}
			for p, want := range tc.get {
				r, err := c.Get(t.Context(), &gpb.GetRequest{Path: []*gpb.Path{path(p)}, Encoding: gpb.Encoding_JSON_IETF})
				switch {
				case want == "" && status.Code(err) != codes.NotFound:
					t.Errorf("Get %s: %v, %v; want NotFound", p, r, err)
				case want == "":
				case err != nil:
					t.Errorf("Get %s: %v", p, err)
				default:
					if got := string(r.GetNotification()[0].GetUpdate()[0].GetVal().GetJsonIetfVal()); got != want {
						t.Errorf("Get %s = %s; want %s", p, got, want)
					}
				}
			}
		})
	}
}

func TestSetRejects(t *testing.T) {
	aborted := status.Error(codes.Aborted, "line 1 failed")
	cases := []struct {
		name string
		src  gnmi.Source
		req  *gpb.SetRequest
		code codes.Code
		// msg is part of the message.
		msg string
	}{
		{"a file", gnmi.NewFileSource(fastiron.Grammar(), capture, time.Hour, quiet), &gpb.SetRequest{}, codes.Unimplemented, "configuration file"},
		{"union_replace", nil, &gpb.SetRequest{UnionReplace: []*gpb.Update{update("/", ietf(`{}`))}}, codes.Unimplemented, "union_replace"},
		{"an unknown node", nil, &gpb.SetRequest{Delete: []*gpb.Path{path("/fastiron/nonsense")}}, codes.NotFound, "nonsense"},
		{"a bad key", nil, &gpb.SetRequest{Update: []*gpb.Update{update("/fastiron/vlan[id=5000]/name", ietf(`"x"`))}}, codes.InvalidArgument, "5000"},
		{"a value of the wrong type", nil, &gpb.SetRequest{Update: []*gpb.Update{update("/fastiron/vlan[id=1242]/router-interface", ietf(`"abc"`))}},
			codes.InvalidArgument, "router-interface"},
		{"an unknown member", nil, &gpb.SetRequest{Update: []*gpb.Update{update("/fastiron/vlan[id=1242]", ietf(`{"colour":"red"}`))}},
			codes.InvalidArgument, "colour"},
		{"keys that differ", nil, &gpb.SetRequest{Replace: []*gpb.Update{update("/fastiron/vlan[id=1242]", ietf(`{"id":7}`))}},
			codes.InvalidArgument, "key id"},
		{"a key leaf", nil, &gpb.SetRequest{Delete: []*gpb.Path{path("/fastiron/vlan[id=1242]/id")}}, codes.InvalidArgument, "key leaf"},
		{"a false flag", nil, &gpb.SetRequest{Update: []*gpb.Update{
			update("/fastiron/lldp/run", &gpb.TypedValue{Value: &gpb.TypedValue_BoolVal{BoolVal: false}})}}, codes.InvalidArgument, "flag"},
		// gnmic 0.50.0 sends json_val:"null" for "--update-value '[null]'".
		{"a flag set with the JSON null", nil, &gpb.SetRequest{Update: []*gpb.Update{
			update("/fastiron/lldp/run", &gpb.TypedValue{Value: &gpb.TypedValue_JsonVal{JsonVal: []byte("null")}})}}, codes.InvalidArgument, "set with true"},
		{"a flag set with the JSON false", nil, &gpb.SetRequest{Update: []*gpb.Update{update("/fastiron/lldp/run", ietf("false"))}}, codes.InvalidArgument, "set with true"},
		{"a flag in an object set with true", nil, &gpb.SetRequest{Update: []*gpb.Update{update("/fastiron/lldp", ietf(`{"run":true}`))}},
			codes.InvalidArgument, "[null], which sets it"},
		{"a string for a leaf-list", nil, &gpb.SetRequest{Update: []*gpb.Update{update("/fastiron/ip/dns/server-address", ietf(`"198.51.100.9"`))}},
			codes.InvalidArgument, "an array of strings or numbers, not a string"},
		{"a scalar for a container", nil, &gpb.SetRequest{Update: []*gpb.Update{
			update("/fastiron/ntp", &gpb.TypedValue{Value: &gpb.TypedValue_StringVal{StringVal: "x"}})}}, codes.InvalidArgument, "not a leaf"},
		{"a proto value", nil, &gpb.SetRequest{Update: []*gpb.Update{
			update("/fastiron/hostname", &gpb.TypedValue{Value: &gpb.TypedValue_ProtoBytes{ProtoBytes: []byte{1}}})}}, codes.Unimplemented, "not supported"},
		{"no value", nil, &gpb.SetRequest{Update: []*gpb.Update{update("/fastiron/hostname", nil)}}, codes.InvalidArgument, "no value"},
		{"the data tree without its root", nil, &gpb.SetRequest{Replace: []*gpb.Update{update("/", ietf(`{"hostname":"x"}`))}},
			codes.InvalidArgument, "no member"},
		{"a wildcard", nil, &gpb.SetRequest{Delete: []*gpb.Path{path("/fastiron/vlan[id=*]")}}, codes.InvalidArgument, "wildcards"},
		{"a failed change", failWriter{newMemSource(nil), aborted}, &gpb.SetRequest{Delete: []*gpb.Path{path("/fastiron/hostname")}},
			codes.Aborted, "line 1 failed"},
	}
	for _, tc := range cases {
		src := tc.src
		if src == nil {
			src = memWriter{newMemSource(captureTree(t))}
		}
		c := dial(t, src)
		_, err := c.Set(t.Context(), tc.req)
		if status.Code(err) != tc.code || !strings.Contains(status.Convert(err).Message(), tc.msg) {
			t.Errorf("%s: %v; want %v with %q", tc.name, err, tc.code, tc.msg)
		}
	}
}
