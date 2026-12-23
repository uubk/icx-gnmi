package gnmi_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/gnmi"

	gpb "github.com/openconfig/gnmi/proto/gnmi"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/gnmitest"
	"github.com/uubk/icx-gnmi/v2/fastiron"
)

// A read-only model beside the configuration.
var (
	statusModule = conf.Module{Name: "test-status", Namespace: "urn:test-status", Prefix: "ts", Revision: "2026-11-28"}
	statusRoot   = conf.Container("status", "", conf.Leaf("note", "", conf.String), conf.Bool("ok", "", false))
)

// stateServer serves the capture as configuration and st as state.
func stateServer(t *testing.T, st *memSource) *gnmi.Server {
	t.Helper()
	cfg := gnmi.Model{Root: fastiron.Grammar(), Module: fastiron.YANGModule(), Source: memWriter{newMemSource(captureTree(t))}}
	return gnmi.NewServer(cfg, quiet, gnmi.Model{Root: statusRoot, Module: statusModule, Source: st})
}

// dialState serves stateServer over gRPC.
func dialState(t *testing.T, st *memSource) gpb.GNMIClient {
	t.Helper()
	return gnmitest.Serve(t, stateServer(t, st))
}

func TestStateModel(t *testing.T) {
	c := dialState(t, newMemSource(conf.Tree{"note": "hello", "ok": true}))
	caps, err := c.Capabilities(t.Context(), &gpb.CapabilityRequest{})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, m := range caps.GetSupportedModels() {
		names = append(names, m.GetName())
	}
	if want := []string{fastiron.YANGModule().Name, statusModule.Name}; !slices.Equal(names, want) {
		t.Errorf("models %q; want %q", names, want)
	}
	if v := caps.GetSupportedModels()[1].GetVersion(); v != statusModule.Revision {
		t.Errorf("the version of %s is %q; want its revision", statusModule.Name, v)
	}

	ietfGet := func(req *gpb.GetRequest) (string, error) {
		req.Encoding = gpb.Encoding_JSON_IETF
		resp, err := c.Get(t.Context(), req)
		if err != nil {
			return "", err
		}
		return string(resp.GetNotification()[0].GetUpdate()[0].GetVal().GetJsonIetfVal()), nil
	}
	cases := []struct {
		name string
		req  *gpb.GetRequest
		// want is part of the value, or what it must not hold with a "!".
		want []string
	}{
		{"the root holds both", &gpb.GetRequest{}, []string{`"icx-fastiron:fastiron":{`, `"test-status:status":{"note":"hello","ok":true}`}},
		{"the root as CONFIG", &gpb.GetRequest{Type: gpb.GetRequest_CONFIG}, []string{`"icx-fastiron:fastiron":{`, `!test-status`}},
		{"the root as STATE", &gpb.GetRequest{Type: gpb.GetRequest_STATE}, []string{`{"test-status:status":{"note":"hello","ok":true}}`, `!icx-fastiron`}},
		{"the root as OPERATIONAL", &gpb.GetRequest{Type: gpb.GetRequest_OPERATIONAL}, []string{`"test-status:status"`, `!icx-fastiron`}},
		{"the root of an origin", &gpb.GetRequest{Path: []*gpb.Path{{Origin: statusModule.Name}}}, []string{`"test-status:status"`, `!icx-fastiron`}},
		{"the root of a model", &gpb.GetRequest{UseModels: []*gpb.ModelData{{Name: statusModule.Name}}}, []string{`"test-status:status"`, `!icx-fastiron`}},
		{"a state leaf", &gpb.GetRequest{Path: []*gpb.Path{path("/status/note")}}, []string{`"hello"`}},
		{"a state leaf as STATE", &gpb.GetRequest{Type: gpb.GetRequest_STATE, Path: []*gpb.Path{path("/test-status:status/ok")}}, []string{`true`}},
		{"the state container", &gpb.GetRequest{Path: []*gpb.Path{path("/status")}}, []string{`{"test-status:note":"hello","test-status:ok":true}`}},
	}
	for _, tc := range cases {
		got, err := ietfGet(tc.req)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		for _, w := range tc.want {
			if absent, ok := strings.CutPrefix(w, "!"); ok && strings.Contains(got, absent) || !ok && !strings.Contains(got, w) {
				t.Errorf("%s: %.300s; want %s", tc.name, got, w)
			}
		}
	}

	refused := []struct {
		name string
		call func() error
		code codes.Code
	}{
		{"state as CONFIG", func() error {
			_, err := c.Get(t.Context(), &gpb.GetRequest{Type: gpb.GetRequest_CONFIG, Path: []*gpb.Path{path("/status")}})
			return err
		}, codes.NotFound},
		{"a model the path is not in", func() error {
			_, err := c.Get(t.Context(), &gpb.GetRequest{Path: []*gpb.Path{{Origin: statusModule.Name, Elem: path("/fastiron").Elem}}})
			return err
		}, codes.NotFound},
		{"Set of a state leaf", func() error {
			_, err := c.Set(t.Context(), &gpb.SetRequest{Update: []*gpb.Update{update("/status/note", ietf(`"x"`))}})
			return err
		}, codes.InvalidArgument},
		{"delete of state", func() error {
			_, err := c.Set(t.Context(), &gpb.SetRequest{Delete: []*gpb.Path{path("/status")}})
			return err
		}, codes.InvalidArgument},
		{"replace of the data tree with state", func() error {
			_, err := c.Set(t.Context(), &gpb.SetRequest{Replace: []*gpb.Update{update("/",
				ietf(`{"icx-fastiron:fastiron":{"hostname":"x"},"test-status:status":{"note":"x"}}`))}})
			return err
		}, codes.InvalidArgument},
		{"delete of the root of the state origin", func() error {
			_, err := c.Set(t.Context(), &gpb.SetRequest{Delete: []*gpb.Path{{Origin: statusModule.Name}}})
			return err
		}, codes.InvalidArgument},
	}
	for _, r := range refused {
		if err := r.call(); status.Code(err) != r.code {
			t.Errorf("%s: %v; want %v", r.name, err, r.code)
		}
	}
}

// recv reads the next response of stream. A stream that sends nothing
// fails the test after a few seconds: no test waits on one without a bound.
func recv(t *testing.T, stream gpb.GNMI_SubscribeClient) *gpb.SubscribeResponse {
	t.Helper()
	type result struct {
		resp *gpb.SubscribeResponse
		err  error
	}
	// The reader ends with the stream, which ends with the test at the
	// latest; it reports to the test only through got.
	got := make(chan result, 1)
	go func() {
		resp, err := stream.Recv()
		got <- result{resp, err}
	}()
	select {
	case r := <-got:
		if r.err != nil {
			t.Fatalf("Recv: %v", r.err)
		}
		return r.resp
	case <-time.After(recvTimeout):
		t.Fatal("nothing received")
		return nil
	}
}

// recvTimeout is how long recv waits for a response that is on its way.
const recvTimeout = 5 * time.Second

func TestSubscribeStreamModes(t *testing.T) {
	cases := []struct {
		name string
		sub  *gpb.Subscription
		// change is the state set after the initial data, and after delay
		// on the clock of the test.
		change conf.Tree
		delay  time.Duration
		// want are the lines of the notifications after the sync response.
		want [][]string
	}{
		{
			name:   "on change, with an origin in the path",
			sub:    &gpb.Subscription{Path: &gpb.Path{Origin: statusModule.Name, Elem: path("/status").Elem}, Mode: gpb.SubscriptionMode_ON_CHANGE},
			change: conf.Tree{"note": "changed"},
			want:   [][]string{{statusModule.Name + `:/status/note "changed"`, "delete " + statusModule.Name + ":/status/ok"}},
		},
		{
			name: "on change with a heartbeat",
			sub:  &gpb.Subscription{Path: path("/status/note"), Mode: gpb.SubscriptionMode_ON_CHANGE, HeartbeatInterval: uint64(time.Second)},
			want: [][]string{{`/status/note "hello"`}},
		},
		{
			name:   "sample",
			sub:    &gpb.Subscription{Path: path("/status/note"), Mode: gpb.SubscriptionMode_SAMPLE, SampleInterval: uint64(time.Second)},
			change: conf.Tree{"ok": true},
			want:   [][]string{{"delete /status/note"}},
		},
		{
			name:   "sample, redundant ones suppressed",
			sub:    &gpb.Subscription{Path: path("/status/ok"), Mode: gpb.SubscriptionMode_SAMPLE, SuppressRedundant: true},
			change: conf.Tree{"note": "hello", "ok": false},
			delay:  time.Second + time.Second/2,
			want:   [][]string{{"/status/ok false"}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				st := newMemSource(conf.Tree{"note": "hello", "ok": true})
				list := &gpb.SubscriptionList{Mode: gpb.SubscriptionList_STREAM, Subscription: []*gpb.Subscription{tc.sub}}
				stream := subscribeLocal(t, stateServer(t, st), list, nil)
				if got := stream.initial(t); len(got) != 1 {
					t.Fatalf("initial data %q", got)
				}
				if tc.change != nil {
					time.Sleep(tc.delay)
					st.set(tc.change)
				}
				for _, want := range tc.want {
					resp := <-stream.resps
					n := resp.GetUpdate()
					if got := lines(n); !slices.Equal(got, want) {
						t.Errorf("notification %q; want %q", got, want)
					}
					if tc.sub.GetPath().GetOrigin() != "" {
						for _, u := range n.GetUpdate() {
							if u.GetPath().GetOrigin() != tc.sub.GetPath().GetOrigin() {
								t.Errorf("update path %v without the origin", u.GetPath())
							}
						}
					}
				}
			})
		})
	}
}

// A state model without data is left out of the root, and one that has
// nothing to tell too; a path inside one without data is Unavailable. A
// stream at the root sends its data once it has some.
func TestStateModelWithoutData(t *testing.T) {
	st := newMemSource(nil)
	c := dialState(t, st)
	root := func() string {
		resp, err := c.Get(t.Context(), &gpb.GetRequest{Encoding: gpb.Encoding_JSON_IETF})
		if err != nil {
			t.Fatal(err)
		}
		return string(resp.GetNotification()[0].GetUpdate()[0].GetVal().GetJsonIetfVal())
	}
	if got := root(); strings.Contains(got, "test-status") || !strings.Contains(got, "icx-fastiron:fastiron") {
		t.Errorf("the root without state: %.200s", got)
	}
	resp, err := c.Get(t.Context(), &gpb.GetRequest{Type: gpb.GetRequest_STATE})
	if err != nil || len(resp.GetNotification()[0].GetUpdate()) != 0 {
		t.Errorf("the root as STATE: %v, %v; want no update", resp, err)
	}
	if _, err := c.Get(t.Context(), &gpb.GetRequest{Path: []*gpb.Path{path("/status/note")}}); status.Code(err) != codes.Unavailable {
		t.Errorf("a path of a model without data: %v; want Unavailable", err)
	}
	if _, err := subscribeOnce(t, c, &gpb.SubscriptionList{Mode: gpb.SubscriptionList_ONCE, Subscription: subs("/status")}); status.Code(err) != codes.Unavailable {
		t.Errorf("a subscription to a model without data: %v; want Unavailable", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stream, err := c.Subscribe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	list := &gpb.SubscriptionList{Mode: gpb.SubscriptionList_STREAM, Encoding: gpb.Encoding_JSON_IETF, UseModels: []*gpb.ModelData{{Name: statusModule.Name}}}
	if err := stream.Send(&gpb.SubscribeRequest{Request: &gpb.SubscribeRequest_Subscribe{Subscribe: list}}); err != nil {
		t.Fatal(err)
	}
	if sync := recv(t, stream); !sync.GetSyncResponse() {
		t.Fatalf("want a sync response alone, got %v", sync)
	}
	st.set(conf.Tree{"note": "here"})
	if got := lines(recv(t, stream).GetUpdate()); !slices.Equal(got, []string{`/status/note "here"`}) {
		t.Errorf("after the data came: %q", got)
	}

	st.set(conf.Tree{})
	if got := root(); strings.Contains(got, "test-status") {
		t.Errorf("the root with an empty state model: %.200s", got)
	}
}
