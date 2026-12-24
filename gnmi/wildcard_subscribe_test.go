package gnmi_test

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	gpb "github.com/openconfig/gnmi/proto/gnmi"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/gnmitest"
)

// subscribe opens a subscription and returns its stream and the lines of
// the initial data.
func subscribe(t *testing.T, c gpb.GNMIClient, list *gpb.SubscriptionList) (gpb.GNMI_SubscribeClient, []string) {
	t.Helper()
	list.Encoding = gpb.Encoding_JSON_IETF
	stream, err := c.Subscribe(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := stream.Send(&gpb.SubscribeRequest{Request: &gpb.SubscribeRequest_Subscribe{Subscribe: list}}); err != nil {
		t.Fatal(err)
	}
	return stream, untilSync(t, stream)
}

// untilSync is the lines of the notifications up to the sync response.
func untilSync(t *testing.T, stream gpb.GNMI_SubscribeClient) []string {
	t.Helper()
	var out []string
	for {
		resp := recv(t, stream)
		if resp == nil || resp.GetSyncResponse() {
			return out
		}
		out = append(out, lines(resp.GetUpdate())...)
	}
}

func equalLines(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s:\n got %s\nwant %s", what, strings.Join(got, "\n     "), strings.Join(want, "\n     "))
	}
}

func TestSubscribeOnceWildcards(t *testing.T) {
	c := gnmitest.Serve(t, portsServer(newMemSource(quotedTree(t)), newMemSource(twoPorts())))
	resps, err := subscribeOnce(t, c, &gpb.SubscriptionList{
		Mode:         gpb.SubscriptionList_ONCE,
		Encoding:     gpb.Encoding_JSON_IETF,
		Prefix:       path("/ports"),
		Subscription: subs("/port[name=*]/counters/rx", "/uptime", "/port/counters/tx", "/port[name=9/9/9]/oper"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(resps) != 2 || !resps[1].GetSyncResponse() {
		t.Fatalf("responses %v; want an update and a sync response", resps)
	}
	equalLines(t, "updates", lines(resps[0].GetUpdate()), []string{
		"/port[name=1/1/1]/counters/rx 10", "/port[name=1/1/2]/counters/rx 0", "/uptime 5", "/port[name=1/1/1]/counters/tx 20"})
	if p := pathText(resps[0].GetUpdate().GetPrefix()); p != "/ports" {
		t.Errorf("prefix %s", p)
	}

	resps, err = subscribeOnce(t, c, &gpb.SubscriptionList{
		Mode:         gpb.SubscriptionList_ONCE,
		Encoding:     gpb.Encoding_JSON_IETF,
		Prefix:       path("/fastiron/interface/ethernet"),
		Subscription: subs("/port-name"),
	})
	if err != nil {
		t.Fatal(err)
	}
	equalLines(t, "configuration below a prefix of a list without keys", lines(resps[0].GetUpdate()), []string{
		`/fastiron/interface/ethernet[port=1/1/4]/port-name "Voice-2"`, `/fastiron/interface/ethernet[port=1/1/5]/port-name "Desk"`})
	if p := pathText(resps[0].GetUpdate().GetPrefix()); p != "/" {
		t.Errorf("prefix %s", p)
	}

	resps, err = subscribeOnce(t, c, &gpb.SubscriptionList{Mode: gpb.SubscriptionList_ONCE, Subscription: subs("/ports/port[name=9/9/9]/*")})
	if err != nil || len(resps) != 1 || !resps[0].GetSyncResponse() {
		t.Errorf("no entry: %v, %v; want a sync response alone", resps, err)
	}
	for _, p := range []string{"/ports/*/nonsense", "/.../nonsense"} {
		if _, err := subscribeOnce(t, c, &gpb.SubscriptionList{Mode: gpb.SubscriptionList_ONCE, Subscription: subs(p)}); status.Code(err) != codes.NotFound {
			t.Errorf("%s: %v; want NotFound", p, err)
		}
	}
}

func TestSubscribePollWildcards(t *testing.T) {
	st := newMemSource(twoPorts())
	c := gnmitest.Serve(t, portsServer(newMemSource(quotedTree(t)), st))
	stream, got := subscribe(t, c, &gpb.SubscriptionList{Mode: gpb.SubscriptionList_POLL, Subscription: subs("/ports/port[name=*]/oper")})
	equalLines(t, "initial data", got, []string{`/ports/port[name=1/1/1]/oper "up"`, `/ports/port[name=1/1/2]/oper "down"`})

	st.set(portsTree(port("1/1/2", "up", "0"), port("1/1/3", "up", "0")))
	if err := stream.Send(&gpb.SubscribeRequest{Request: &gpb.SubscribeRequest_Poll{Poll: &gpb.Poll{}}}); err != nil {
		t.Fatal(err)
	}
	equalLines(t, "a poll", untilSync(t, stream), []string{`/ports/port[name=1/1/2]/oper "up"`, `/ports/port[name=1/1/3]/oper "up"`})
}

// An entry that appears under a wildcard is sent, one that disappears is
// deleted at the paths the wildcard named in it.
func TestSubscribeOnChangeWildcards(t *testing.T) {
	const (
		p1 = "/ports/port[name=1/1/1]"
		p2 = "/ports/port[name=1/1/2]"
		p3 = "/ports/port[name=1/1/3]"
	)
	cases := []struct {
		name    string
		paths   []string
		initial []string
		// want are the notifications after rx of 1/1/2 changes, after
		// 1/1/3 appears, and after 1/1/1 disappears.
		want [3][]string
	}{
		{"leaves of every entry", []string{"/ports/port[name=*]/counters/rx"},
			[]string{p1 + "/counters/rx 10", p2 + "/counters/rx 0"},
			[3][]string{{p2 + "/counters/rx 7"}, {p3 + "/counters/rx 3"}, {"delete " + p1 + "/counters/rx"}}},
		{"a list without keys inside the path", []string{"/ports/port/counters"},
			[]string{p1 + `/counters {"test-ports:rx":10,"test-ports:tx":20}`, p2 + `/counters {"test-ports:rx":0}`},
			[3][]string{{p2 + "/counters/rx 7"}, {p3 + "/counters/rx 3"}, {"delete " + p1 + "/counters"}}},
		{"the entries", []string{"/ports/port[name=*]"},
			[]string{
				p1 + ` {"test-ports:counters":{"rx":10,"tx":20},"test-ports:name":"1/1/1","test-ports:oper":"up"}`,
				p2 + ` {"test-ports:counters":{"rx":0},"test-ports:name":"1/1/2","test-ports:oper":"down"}`},
			[3][]string{{p2 + "/counters/rx 7"}, {p3 + `/name "1/1/3"`, p3 + `/oper "up"`, p3 + "/counters/rx 3"}, {"delete " + p1}}},
		{"any level", []string{"/.../rx", "/ports/*/oper"},
			[]string{p1 + "/counters/rx 10", p2 + "/counters/rx 0", p1 + `/oper "up"`, p2 + `/oper "down"`},
			[3][]string{{p2 + "/counters/rx 7"}, {p3 + `/oper "up"`, p3 + "/counters/rx 3"},
				{"delete " + p1 + "/counters/rx", "delete " + p1 + "/oper"}}},
		{"one entry and all", []string{"/ports/port[name=1/1/3]/oper", "/ports/port/counters/tx"},
			[]string{p1 + "/counters/tx 20"},
			[3][]string{nil, {p3 + `/oper "up"`}, {"delete " + p1 + "/counters/tx"}}},
	}
	for _, mode := range []gpb.SubscriptionMode{gpb.SubscriptionMode_ON_CHANGE, gpb.SubscriptionMode_TARGET_DEFINED} {
		for _, tc := range cases {
			t.Run(mode.String()+"/"+tc.name, func(t *testing.T) {
				t.Parallel()
				st := newMemSource(twoPorts())
				c := gnmitest.Serve(t, portsServer(newMemSource(quotedTree(t)), st))
				list := &gpb.SubscriptionList{Mode: gpb.SubscriptionList_STREAM}
				for _, p := range tc.paths {
					list.Subscription = append(list.Subscription, &gpb.Subscription{Path: path(p), Mode: mode})
				}
				stream, got := subscribe(t, c, list)
				equalLines(t, "initial data", got, tc.initial)

				first := twoPorts()["port"].([]conf.Tree)[0]
				steps := []conf.Tree{
					portsTree(first, port("1/1/2", "down", "7")),
					portsTree(first, port("1/1/2", "down", "7"), port("1/1/3", "up", "3")),
					portsTree(port("1/1/2", "down", "7"), port("1/1/3", "up", "3")),
				}
				for i, next := range steps {
					st.set(next)
					if tc.want[i] == nil {
						continue
					}
					equalLines(t, "change", lines(recv(t, stream).GetUpdate()), tc.want[i])
				}
			})
		}
	}
}

// The configuration under a wildcard, as clients read a quoted text.
func TestSubscribeOnChangeWildcardsConfig(t *testing.T) {
	tree := quotedTree(t)
	cfg := newMemSource(tree)
	c := gnmitest.Serve(t, portsServer(cfg, newMemSource(twoPorts())))
	const e = "/ethernet[port=1/1/"
	stream, got := subscribe(t, c, &gpb.SubscriptionList{
		Mode:   gpb.SubscriptionList_STREAM,
		Prefix: path("/fastiron/interface"),
		Subscription: []*gpb.Subscription{
			{Path: path("/ethernet[port=*]/port-name"), Mode: gpb.SubscriptionMode_ON_CHANGE}},
	})
	equalLines(t, "initial data", got, []string{e + `4]/port-name "Voice-2"`, e + `5]/port-name "Desk"`})

	ethernet := func(change func([]conf.Tree) []conf.Tree) conf.Tree {
		return edit(tree, func(next conf.Tree) {
			iface := maps.Clone(next["interface"].(conf.Tree))
			iface["ethernet"] = change(slices.Clone(iface["ethernet"].([]conf.Tree)))
			next["interface"] = iface
			next["hostname"] = "outside"
		})
	}
	cfg.set(ethernet(func(entries []conf.Tree) []conf.Tree {
		return append(entries[:1], conf.Tree{"port": "1/1/5", "port-name": `"Desk 2"`}, conf.Tree{"port": "1/1/6", "port-name": "New"})
	}))
	equalLines(t, "a name changes and an entry appears", lines(recv(t, stream).GetUpdate()),
		[]string{e + `5]/port-name "Desk 2"`, e + `6]/port-name "New"`})
	cfg.set(ethernet(func(entries []conf.Tree) []conf.Tree { return entries[1:] }))
	equalLines(t, "a name changes back and entries disappear", lines(recv(t, stream).GetUpdate()),
		[]string{e + `5]/port-name "Desk"`, "delete " + e + "4]/port-name", "delete " + e + "6]/port-name"})
}

func TestSubscribeSampleWildcards(t *testing.T) {
	const (
		p1 = "/ports/port[name=1/1/1]/counters/rx"
		p2 = "/ports/port[name=1/1/2]/counters/rx"
		p3 = "/ports/port[name=1/1/3]/counters/rx"
	)
	cases := []struct {
		name     string
		suppress bool
		want     []string
	}{
		{"every match at the interval", false, []string{p2 + " 0", p3 + " 3", "delete " + p1}},
		{"redundant ones suppressed", true, []string{p3 + " 3", "delete " + p1}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				st := newMemSource(twoPorts())
				stream := subscribeLocal(t, portsServer(newMemSource(quotedTree(t)), st), &gpb.SubscriptionList{
					Mode: gpb.SubscriptionList_STREAM, Subscription: []*gpb.Subscription{{
						Path: path("/ports/port[name=*]/counters/rx"), Mode: gpb.SubscriptionMode_SAMPLE,
						SampleInterval: uint64(time.Second), SuppressRedundant: tc.suppress}}}, nil)
				equalLines(t, "initial data", stream.initial(t), []string{p1 + " 10", p2 + " 0"})
				st.set(portsTree(port("1/1/2", "down", "0"), port("1/1/3", "up", "3")))
				equalLines(t, "the sample", stream.next(t, time.Minute), tc.want)
				if !tc.suppress {
					equalLines(t, "the next sample", stream.next(t, time.Minute), []string{p2 + " 0", p3 + " 3"})
				}
			})
		})
	}
}

// The heartbeat of a subscription on change sends what the wildcard names
// then.
func TestSubscribeHeartbeatWildcards(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		stream := subscribeLocal(t, portsServer(newMemSource(quotedTree(t)), newMemSource(twoPorts())), &gpb.SubscriptionList{
			Mode: gpb.SubscriptionList_STREAM, Subscription: []*gpb.Subscription{{
				Path: path("/ports/port/oper"), Mode: gpb.SubscriptionMode_ON_CHANGE, HeartbeatInterval: uint64(time.Second)}}}, nil)
		stream.initial(t)
		equalLines(t, "the heartbeat", stream.next(t, time.Minute),
			[]string{`/ports/port[name=1/1/1]/oper "up"`, `/ports/port[name=1/1/2]/oper "down"`})
	})
}
