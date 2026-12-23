package gnmi_test

import (
	"context"
	"errors"
	"io"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	gpb "github.com/openconfig/gnmi/proto/gnmi"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/gnmitest"
)

func subs(paths ...string) []*gpb.Subscription {
	var out []*gpb.Subscription
	for _, p := range paths {
		out = append(out, &gpb.Subscription{Path: path(p)})
	}
	return out
}

var lines = gnmitest.Lines

// subscribeOnce runs a subscription to its end and returns its responses.
func subscribeOnce(t *testing.T, c gpb.GNMIClient, list *gpb.SubscriptionList) ([]*gpb.SubscribeResponse, error) {
	t.Helper()
	stream, err := c.Subscribe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := stream.Send(&gpb.SubscribeRequest{Request: &gpb.SubscribeRequest_Subscribe{Subscribe: list}}); err != nil {
		t.Fatal(err)
	}
	var out []*gpb.SubscribeResponse
	for {
		resp, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return out, err
		}
		out = append(out, resp)
	}
}

func TestSubscribeOnce(t *testing.T) {
	c := dial(t, newMemSource(captureTree(t)))
	resps, err := subscribeOnce(t, c, &gpb.SubscriptionList{
		Mode:         gpb.SubscriptionList_ONCE,
		Encoding:     gpb.Encoding_JSON_IETF,
		Prefix:       path("/fastiron"),
		Subscription: subs("/hostname", "/vlan[id=1]/name", "/vlan[id=99]"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(resps) != 2 || !resps[1].GetSyncResponse() {
		t.Fatalf("responses %v; want an update and a sync response", resps)
	}
	got := lines(resps[0].GetUpdate())
	want := []string{`/hostname "sw-exampleCo-cx"`, `/vlan[id=1]/name "DEFAULT-VLAN"`}
	if !slices.Equal(got, want) {
		t.Errorf("updates %q; want %q", got, want)
	}
	if p := pathText(resps[0].GetUpdate().GetPrefix()); p != "/fastiron" {
		t.Errorf("prefix %s", p)
	}
}

func TestSubscribeRejects(t *testing.T) {
	c := dial(t, newMemSource(captureTree(t)))
	cases := []struct {
		name string
		list *gpb.SubscriptionList
		code codes.Code
	}{
		{"a sample interval below the shortest", &gpb.SubscriptionList{Subscription: []*gpb.Subscription{
			{Path: path("/fastiron"), Mode: gpb.SubscriptionMode_SAMPLE, SampleInterval: uint64(time.Millisecond)}}}, codes.InvalidArgument},
		{"a heartbeat below the shortest", &gpb.SubscriptionList{Subscription: []*gpb.Subscription{
			{Path: path("/fastiron"), Mode: gpb.SubscriptionMode_ON_CHANGE, HeartbeatInterval: 1}}}, codes.InvalidArgument},
		{"an unknown node", &gpb.SubscriptionList{Subscription: subs("/fastiron/nonsense")}, codes.NotFound},
		{"a bad key", &gpb.SubscriptionList{Subscription: subs("/fastiron/vlan[id=x]")}, codes.InvalidArgument},
		{"an encoding", &gpb.SubscriptionList{Encoding: gpb.Encoding_ASCII}, codes.Unimplemented},
	}
	for _, tc := range cases {
		if _, err := subscribeOnce(t, c, tc.list); status.Code(err) != tc.code {
			t.Errorf("%s: %v; want %v", tc.name, err, tc.code)
		}
	}
}

func TestSubscribeStream(t *testing.T) {
	tree := captureTree(t)
	src := newMemSource(tree)
	c := dial(t, src)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stream, err := c.Subscribe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	list := &gpb.SubscriptionList{
		Mode:     gpb.SubscriptionList_STREAM,
		Encoding: gpb.Encoding_JSON_IETF,
		Subscription: append(subs("/fastiron/hostname", "/fastiron/vlan", "/fastiron/interface/ve[id=1242]/vrf/forwarding"),
			&gpb.Subscription{Path: path("/fastiron/lldp"), Mode: gpb.SubscriptionMode_ON_CHANGE}),
	}
	if err := stream.Send(&gpb.SubscribeRequest{Request: &gpb.SubscribeRequest_Subscribe{Subscribe: list}}); err != nil {
		t.Fatal(err)
	}
	if n := len(recv(t, stream).GetUpdate().GetUpdate()); n != 4 {
		t.Errorf("initial sync has %d updates; want 4", n)
	}
	if sync := recv(t, stream); !sync.GetSyncResponse() {
		t.Fatalf("want a sync response, got %v", sync)
	}

	src.set(edit(tree, func(next conf.Tree) {
		next["hostname"] = "renamed"
		next["vlan"] = slices.DeleteFunc(slices.Clone(next["vlan"].([]conf.Tree)), func(e conf.Tree) bool { return e["id"] == "1242" })
		iface := maps.Clone(next["interface"].(conf.Tree))
		iface["ve"] = slices.DeleteFunc(slices.Clone(iface["ve"].([]conf.Tree)), func(e conf.Tree) bool { return e["id"] == "1242" })
		next["interface"] = iface
		// Outside every subscribed path.
		next["global-stp"] = false
	}))
	got := lines(recv(t, stream).GetUpdate())
	want := []string{
		`/fastiron/hostname "renamed"`,
		"delete /fastiron/vlan[id=1242]",
		"delete /fastiron/interface/ve[id=1242]/vrf/forwarding",
	}
	if !slices.Equal(got, want) {
		t.Errorf("change:\n got %s\nwant %s", strings.Join(got, "\n     "), strings.Join(want, "\n     "))
	}
}

func TestSubscribePoll(t *testing.T) {
	tree := captureTree(t)
	src := newMemSource(tree)
	c := dial(t, src)
	stream, err := c.Subscribe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	list := &gpb.SubscriptionList{Mode: gpb.SubscriptionList_POLL, Encoding: gpb.Encoding_JSON_IETF, Subscription: subs("/fastiron/hostname")}
	if err := stream.Send(&gpb.SubscribeRequest{Request: &gpb.SubscribeRequest_Subscribe{Subscribe: list}}); err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{`"sw-exampleCo-cx"`, `"polled"`} {
		if i > 0 {
			src.set(edit(tree, func(next conf.Tree) { next["hostname"] = "polled" }))
			if err := stream.Send(&gpb.SubscribeRequest{Request: &gpb.SubscribeRequest_Poll{Poll: &gpb.Poll{}}}); err != nil {
				t.Fatal(err)
			}
		}
		resp, err := stream.Recv()
		if err != nil {
			t.Fatal(err)
		}
		if got := lines(resp.GetUpdate()); len(got) != 1 || !strings.HasSuffix(got[0], want) {
			t.Errorf("updates %q; want %s", got, want)
		}
		if sync, err := stream.Recv(); err != nil || !sync.GetSyncResponse() {
			t.Fatalf("want a sync response, got %v, %v", sync, err)
		}
	}
	if err := stream.CloseSend(); err != nil {
		t.Fatal(err)
	}
	if _, err := stream.Recv(); !errors.Is(err, io.EOF) {
		t.Errorf("after the client closes: %v; want EOF", err)
	}
}

// edit returns a copy of tree changed by change, which must copy what it
// changes below the top.
func edit(tree conf.Tree, change func(conf.Tree)) conf.Tree {
	next := maps.Clone(tree)
	change(next)
	return next
}
