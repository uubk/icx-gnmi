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
	"github.com/uubk/gnxi-kit/v2/gnmitest"
	"github.com/uubk/icx-gnmi/v2/fastiron"
)

// routed serves a target per name, each with a hostname of its name; the
// first has the state model too.
func routed(t *testing.T, names ...string) (gpb.GNMIClient, map[string]*memSource) {
	t.Helper()
	r := gnmi.NewRouter(nil)
	sources := map[string]*memSource{}
	for i, name := range names {
		src := newMemSource(conf.Tree{"hostname": name})
		sources[name] = src
		var state []gnmi.Model
		if i == 0 {
			state = append(state, gnmi.Model{Root: statusRoot, Module: statusModule, Source: newMemSource(conf.Tree{"note": name})})
		}
		if err := r.Add(name, gnmi.NewServer(gnmi.Model{Root: fastiron.Grammar(), Module: fastiron.YANGModule(), Source: memWriter{src}}, quiet, state...)); err != nil {
			t.Fatal(err)
		}
	}
	return gnmitest.Serve(t, r), sources
}

// to is a prefix that names a target; none for the empty name.
func to(target string) *gpb.Path {
	if target == "" {
		return nil
	}
	return &gpb.Path{Target: target}
}

func hostnameOf(t *testing.T, c gpb.GNMIClient, prefix *gpb.Path) (string, error) {
	t.Helper()
	resp, err := c.Get(t.Context(), &gpb.GetRequest{Prefix: prefix, Path: []*gpb.Path{path("/fastiron/hostname")}, Encoding: gpb.Encoding_JSON_IETF})
	if err != nil {
		return "", err
	}
	n := resp.GetNotification()[0]
	if got, want := n.GetPrefix().GetTarget(), prefix.GetTarget(); got != want {
		t.Errorf("the response carries the target %q; want %q", got, want)
	}
	return string(n.GetUpdate()[0].GetVal().GetJsonIetfVal()), nil
}

func TestRouterAdd(t *testing.T) {
	r := gnmi.NewRouter(nil)
	s := gnmi.NewServer(gnmi.Model{Root: fastiron.Grammar(), Module: fastiron.YANGModule(), Source: newMemSource(nil)}, quiet)
	if err := r.Add("", s); err == nil {
		t.Error("a target without a name is taken")
	}
	if err := r.Add("a", s); err != nil {
		t.Fatal(err)
	}
	if err := r.Add("a", s); err == nil || !strings.Contains(err.Error(), "twice") {
		t.Errorf("a second target a: %v", err)
	}
	if _, err := gnmi.NewRouter(nil).Resolve(t.Context(), ""); status.Code(err) != codes.NotFound {
		t.Errorf("a router without targets: %v", err)
	}
}

func TestRouterPicksTheTarget(t *testing.T) {
	several, _ := routed(t, "a", "b")
	one, _ := routed(t, "a")
	cases := []struct {
		name   string
		c      gpb.GNMIClient
		target string
		// want is the hostname read; code and message tell the error.
		want    string
		code    codes.Code
		message string
	}{
		{"the first of several", several, "a", `"a"`, codes.OK, ""},
		{"the second of several", several, "b", `"b"`, codes.OK, ""},
		{"none of several", several, "", "", codes.NotFound, "the gateway itself, which serves no model: name a switch in the target of the path prefix; the targets are a, b"},
		{"one that is not served", several, "c", "", codes.NotFound, `no target "c"; the targets are a, b`},
		{"a wildcard", several, "*", "", codes.NotFound, `no target "*"`},
		{"none, of one", one, "", "", codes.NotFound, "the gateway itself, which serves no model: name a switch in the target of the path prefix; the targets are a"},
		{"the one", one, "a", `"a"`, codes.OK, ""},
		{"another than the one", one, "b", "", codes.NotFound, `no target "b"; the targets are a`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := hostnameOf(t, c.c, to(c.target))
			if status.Code(err) != c.code || got != c.want || err != nil && !strings.Contains(err.Error(), c.message) {
				t.Errorf("Get: %s, %v; want %s, %v %q", got, err, c.want, c.code, c.message)
			}
			set := &gpb.SetRequest{Prefix: to(c.target), Delete: []*gpb.Path{path("/fastiron/lldp")}}
			resp, err := c.c.Set(t.Context(), set)
			if status.Code(err) != c.code || err == nil && resp.GetPrefix().GetTarget() != c.target {
				t.Errorf("Set: %v, %v; want %v and the target", resp, err, c.code)
			}
			list := &gpb.SubscriptionList{Prefix: to(c.target), Mode: gpb.SubscriptionList_ONCE, Encoding: gpb.Encoding_JSON_IETF, Subscription: subs("/fastiron/hostname")}
			resps, err := subscribeOnce(t, c.c, list)
			if status.Code(err) != c.code {
				t.Fatalf("Subscribe: %v; want %v", err, c.code)
			}
			if err == nil {
				n := resps[0].GetUpdate()
				if got := lines(n); len(got) != 1 || got[0] != "/fastiron/hostname "+c.want || n.GetPrefix().GetTarget() != c.target {
					t.Errorf("Subscribe: %q with the prefix %v", got, n.GetPrefix())
				}
			}
		})
	}
}

// A target stands in the prefix only: one in a path would name a switch
// the request does not go to.
func TestRouterRefusesATargetInAPath(t *testing.T) {
	c, _ := routed(t, "a", "b")
	other := path("/fastiron/hostname")
	other.Target = "b"
	if _, err := c.Get(t.Context(), &gpb.GetRequest{Prefix: to("a"), Path: []*gpb.Path{other}}); status.Code(err) != codes.InvalidArgument {
		t.Errorf("Get: %v", err)
	}
	if _, err := c.Set(t.Context(), &gpb.SetRequest{Prefix: to("a"), Delete: []*gpb.Path{other}}); status.Code(err) != codes.InvalidArgument {
		t.Errorf("Set: %v", err)
	}
	list := &gpb.SubscriptionList{Prefix: to("a"), Mode: gpb.SubscriptionList_ONCE, Subscription: []*gpb.Subscription{{Path: other}}}
	if _, err := subscribeOnce(t, c, list); status.Code(err) != codes.InvalidArgument {
		t.Errorf("Subscribe: %v", err)
	}
}

// A Set changes the target it names and no other, and a subscription tells
// of its target only: a path with wildcards reads one target.
func TestRouterKeepsTargetsApart(t *testing.T) {
	c, sources := routed(t, "a", "b")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stream, err := c.Subscribe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	list := &gpb.SubscriptionList{Prefix: to("b"), Mode: gpb.SubscriptionList_STREAM, Encoding: gpb.Encoding_JSON_IETF,
		Subscription: []*gpb.Subscription{{Path: path("/fastiron/..."), Mode: gpb.SubscriptionMode_ON_CHANGE}}}
	if err := stream.Send(&gpb.SubscribeRequest{Request: &gpb.SubscribeRequest_Subscribe{Subscribe: list}}); err != nil {
		t.Fatal(err)
	}
	if got := lines(recv(t, stream).GetUpdate()); len(got) != 1 || !strings.Contains(got[0], `hostname":"b"`) {
		t.Fatalf("the initial data of b: %q", got)
	}
	recv(t, stream)

	rename := func(target, name string) {
		t.Helper()
		_, err := c.Set(t.Context(), &gpb.SetRequest{Prefix: to(target), Update: []*gpb.Update{update("/fastiron/hostname", ietf(`"`+name+`"`))}})
		if err != nil {
			t.Fatal(err)
		}
	}
	rename("a", "a2")
	rename("b", "b2")
	// The change of a came first; the stream of b tells that of b alone.
	n := recv(t, stream).GetUpdate()
	if got := lines(n); len(got) != 1 || got[0] != `/fastiron/hostname "b2"` || n.GetPrefix().GetTarget() != "b" {
		t.Errorf("the stream of b: %q with the prefix %v", got, n.GetPrefix())
	}
	for name, want := range map[string]string{"a": "a2", "b": "b2"} {
		snap, _ := sources[name].Current()
		if snap.Tree["hostname"] != want {
			t.Errorf("target %s holds the hostname %v; want %s", name, snap.Tree["hostname"], want)
		}
	}
}

// A subscription without a target, for the gateway itself, ends at once.
func TestRouterSubscribeEndsWithoutTarget(t *testing.T) {
	c, _ := routed(t, "a", "b")
	done := make(chan error, 1)
	go func() {
		_, err := subscribeOnce(t, c, &gpb.SubscriptionList{Mode: gpb.SubscriptionList_STREAM, Subscription: subs("/fastiron")})
		done <- err
	}()
	select {
	case err := <-done:
		if status.Code(err) != codes.NotFound {
			t.Errorf("Subscribe: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the subscription stays open")
	}
}

// Capabilities are those of the gateway: the models of every target, once.
func TestRouterCapabilities(t *testing.T) {
	c, _ := routed(t, "a", "b")
	resp, err := c.Capabilities(t.Context(), &gpb.CapabilityRequest{})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, m := range resp.GetSupportedModels() {
		names = append(names, m.GetName())
	}
	if got := strings.Join(names, " "); got != fastiron.YANGModule().Name+" "+statusModule.Name {
		t.Errorf("models %q", got)
	}
	// The state model is that of a alone.
	if _, err := c.Get(t.Context(), &gpb.GetRequest{Prefix: to("b"), Path: []*gpb.Path{path("/status")}}); status.Code(err) != codes.NotFound {
		t.Errorf("Get of the state of b: %v", err)
	}
	if _, err := c.Get(t.Context(), &gpb.GetRequest{Prefix: to("a"), Path: []*gpb.Path{path("/status")}}); err != nil {
		t.Errorf("Get of the state of a: %v", err)
	}
}
