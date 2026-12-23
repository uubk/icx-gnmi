package gnmi_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/gnmi"

	gpb "github.com/openconfig/gnmi/proto/gnmi"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/gnmitest"
	"github.com/uubk/icx-gnmi/v2/fastiron"
)

// A read-only model with a leaf of every kind of scalar.
var (
	unitsModule = conf.Module{Name: "test-units", Namespace: "urn:test-units", Prefix: "tu"}
	unitsRoot   = conf.Container("units", "",
		conf.List("unit", "", "id",
			conf.Leaf("id", "", conf.Uint(1, 12)),
			conf.Leaf("role", "", conf.String),
			conf.Container("counters", "",
				conf.Leaf("rx-bytes", "", conf.Counter64),
				conf.Leaf("free", "", conf.Uint64)),
			conf.Leaf("temperature", "", conf.Decimal(1)),
			conf.Bool("ok", "", false),
			conf.Flag("standby", ""),
			conf.LeafList("fans", "", conf.Uint32),
			conf.LeafList("ports", "", conf.String),
			conf.Container("empty", "")))
)

func unitsTree() conf.Tree {
	return conf.Tree{"unit": []conf.Tree{
		{"id": "1", "role": "active", "counters": conf.Tree{"rx-bytes": "18446744073709551615", "free": "7"},
			"temperature": "57.5", "ok": true, "standby": false, "fans": []string{"1", "2"}, "ports": []string{"1/1/1"}, "empty": conf.Tree{}},
		{"id": "2", "role": "standby", "counters": conf.Tree{"rx-bytes": "0"}, "ok": false, "standby": true},
	}}
}

// unitsServer serves the capture as configuration and st as the units
// model.
func unitsServer(t *testing.T, st *memSource) gpb.GNMIClient {
	t.Helper()
	cfg := gnmi.Model{Root: fastiron.Grammar(), Module: fastiron.YANGModule(), Source: memWriter{newMemSource(quotedTree(t))}}
	return gnmitest.Serve(t, gnmi.NewServer(cfg, quiet, gnmi.Model{Root: unitsRoot, Module: unitsModule, Source: st}))
}

// scalarLines is the updates and deletes of a notification, one per line:
// "path kind value" of a scalar, or "delete path".
func scalarLines(n *gpb.Notification) []string {
	var text func(v *gpb.TypedValue) string
	text = func(v *gpb.TypedValue) string {
		switch x := v.GetValue().(type) {
		case *gpb.TypedValue_UintVal:
			return fmt.Sprint("uint ", x.UintVal)
		case *gpb.TypedValue_DoubleVal:
			return fmt.Sprint("double ", x.DoubleVal)
		case *gpb.TypedValue_BoolVal:
			return fmt.Sprint("bool ", x.BoolVal)
		case *gpb.TypedValue_StringVal:
			return "string " + x.StringVal
		case *gpb.TypedValue_LeaflistVal:
			out := "list"
			for _, e := range x.LeaflistVal.GetElement() {
				out += " (" + text(e) + ")"
			}
			return out
		}
		return fmt.Sprintf("%T", v.GetValue())
	}
	var out []string
	for _, u := range n.GetUpdate() {
		out = append(out, pathText(u.GetPath())+" "+text(u.GetVal()))
	}
	for _, d := range n.GetDelete() {
		out = append(out, "delete "+pathText(d))
	}
	return out
}

func TestGetProto(t *testing.T) {
	c := unitsServer(t, newMemSource(unitsTree()))
	const u1, u2 = "/units/unit[id=1]", "/units/unit[id=2]"
	first := []string{u1 + "/id uint 1", u1 + "/role string active", u1 + "/counters/rx-bytes uint 18446744073709551615", u1 + "/counters/free uint 7",
		u1 + "/temperature double 57.5", u1 + "/ok bool true", u1 + "/fans list (uint 1) (uint 2)", u1 + "/ports list (string 1/1/1)"}
	second := []string{u2 + "/id uint 2", u2 + "/role string standby", u2 + "/counters/rx-bytes uint 0", u2 + "/ok bool false", u2 + "/standby bool true"}
	cases := []struct {
		name string
		req  *gpb.GetRequest
		want []string
	}{
		{"a leaf", &gpb.GetRequest{Path: []*gpb.Path{path(u1 + "/counters/rx-bytes")}}, []string{u1 + "/counters/rx-bytes uint 18446744073709551615"}},
		{"a container", &gpb.GetRequest{Path: []*gpb.Path{path(u1 + "/counters")}}, first[2:4]},
		{"an entry", &gpb.GetRequest{Path: []*gpb.Path{path(u1)}}, first},
		{"a list without keys", &gpb.GetRequest{Path: []*gpb.Path{path("/units/unit")}}, append(append([]string{}, first...), second...)},
		{"the top container", &gpb.GetRequest{Path: []*gpb.Path{path("/units")}}, append(append([]string{}, first...), second...)},
		{"a wildcard", &gpb.GetRequest{Path: []*gpb.Path{path("/units/unit[id=*]/counters")}}, append(append([]string{}, first[2:4]...), second[2])},
		{"a prefix", &gpb.GetRequest{Prefix: path(u1), Path: []*gpb.Path{path("/counters")}}, []string{"/counters/rx-bytes uint 18446744073709551615", "/counters/free uint 7"}},
		{"a prefix alone", &gpb.GetRequest{Prefix: path(u2 + "/counters")}, []string{"/rx-bytes uint 0"}},
		{"the configuration", &gpb.GetRequest{Path: []*gpb.Path{path("/fastiron/interface/ethernet[port=1/1/4]")}},
			[]string{"/fastiron/interface/ethernet[port=1/1/4]/port string 1/1/4", "/fastiron/interface/ethernet[port=1/1/4]/port-name string Voice-2"}},
		{"the root, of one model", &gpb.GetRequest{Type: gpb.GetRequest_STATE}, append(append([]string{}, first...), second...)},
	}
	for _, tc := range cases {
		tc.req.Encoding = gpb.Encoding_PROTO
		resp, err := c.Get(t.Context(), tc.req)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		equalLines(t, tc.name, scalarLines(resp.GetNotification()[0]), tc.want)
	}
	// A container without a leaf has no update to hold it.
	_, err := c.Get(t.Context(), &gpb.GetRequest{Encoding: gpb.Encoding_PROTO, Path: []*gpb.Path{path(u1 + "/empty")}})
	if status.Code(err) != codes.NotFound {
		t.Errorf("a container without leaves: %v; want NotFound", err)
	}
}

// Telegraf 1.40.4 subscribes with PROTO unless its configuration names
// another encoding, without a prefix, and takes a counter for a number only
// when it is one on the wire. Its request for
//
//	path = "/units/unit[id=*]/counters", subscription_mode = "sample"
//	path = "/units/unit/ok", subscription_mode = "on_change"
func TestSubscribeProto(t *testing.T) {
	st := newMemSource(unitsTree())
	c := unitsServer(t, st)
	stream, err := c.Subscribe(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	list := &gpb.SubscriptionList{Encoding: gpb.Encoding_PROTO, Subscription: []*gpb.Subscription{
		{Path: path("/units/unit[id=*]/counters"), Mode: gpb.SubscriptionMode_SAMPLE, SampleInterval: uint64(time.Second)},
		{Path: path("/units/unit/ok"), Mode: gpb.SubscriptionMode_ON_CHANGE},
	}}
	if err := stream.Send(&gpb.SubscribeRequest{Request: &gpb.SubscribeRequest_Subscribe{Subscribe: list}}); err != nil {
		t.Fatal(err)
	}
	const u1, u2, u3 = "/units/unit[id=1]", "/units/unit[id=2]", "/units/unit[id=3]"
	equalLines(t, "initial data", scalarLines(recv(t, stream).GetUpdate()), []string{
		u1 + "/counters/rx-bytes uint 18446744073709551615", u1 + "/counters/free uint 7", u2 + "/counters/rx-bytes uint 0",
		u1 + "/ok bool true", u2 + "/ok bool false"})
	if !recv(t, stream).GetSyncResponse() {
		t.Fatal("no sync response")
	}
	next := unitsTree()
	units := next["unit"].([]conf.Tree)
	units[1]["ok"] = true
	units[1]["counters"] = conf.Tree{"rx-bytes": "5"}
	next["unit"] = append(units[1:], conf.Tree{"id": "3", "ok": true, "counters": conf.Tree{"free": "1"}})
	st.set(next)
	equalLines(t, "the change", scalarLines(recv(t, stream).GetUpdate()), []string{u2 + "/ok bool true", u3 + "/ok bool true", "delete " + u1 + "/ok"})
	equalLines(t, "the sample", scalarLines(recv(t, stream).GetUpdate()), []string{
		u2 + "/counters/rx-bytes uint 5", u3 + "/counters/free uint 1", "delete " + u1 + "/counters/free", "delete " + u1 + "/counters/rx-bytes"})
}
