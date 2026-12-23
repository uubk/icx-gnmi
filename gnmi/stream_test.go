package gnmi_test

import (
	"testing"
	"testing/synctest"
	"time"

	gpb "github.com/openconfig/gnmi/proto/gnmi"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
)

// A snapshot published while the first answer of a STREAM subscription is
// on its way, before the stream waits for changes, is sent as a change.
func TestStreamPublishDuringFirstAnswer(t *testing.T) {
	onChange := func(paths ...string) []*gpb.Subscription {
		var out []*gpb.Subscription
		for _, p := range paths {
			out = append(out, &gpb.Subscription{Path: path(p), Mode: gpb.SubscriptionMode_ON_CHANGE})
		}
		return out
	}
	const rx2 = "/ports/port[name=1/1/2]/counters/rx"
	cases := []struct {
		name string
		list *gpb.SubscriptionList
		// first is the state at the start, nil for none.
		first conf.Tree
		// atSync tells to publish when the sync response is sent, not when
		// the initial data is.
		atSync bool
		want   []string
	}{
		{"a path, at the sync response", &gpb.SubscriptionList{Subscription: onChange(rx2)}, twoPorts(), true, []string{rx2 + " 7"}},
		{"a path, at the initial data", &gpb.SubscriptionList{Subscription: onChange(rx2)}, twoPorts(), false, []string{rx2 + " 7"}},
		{"a wildcard", &gpb.SubscriptionList{Subscription: onChange("/ports/port[name=*]/counters/rx")}, twoPorts(), true, []string{rx2 + " 7"}},
		{"any level", &gpb.SubscriptionList{Subscription: onChange("/.../rx")}, twoPorts(), true, []string{rx2 + " 7"}},
		{"target defined", &gpb.SubscriptionList{Subscription: subs(rx2)}, twoPorts(), true, []string{rx2 + " 7"}},
		{"updates only", &gpb.SubscriptionList{Subscription: onChange(rx2), UpdatesOnly: true}, twoPorts(), true, []string{rx2 + " 7"}},
		{"a model without data, at the root", &gpb.SubscriptionList{UseModels: []*gpb.ModelData{{Name: portsModule.Name}}}, nil, true,
			[]string{
				`/ports/port[name=1/1/1]/name "1/1/1"`, `/ports/port[name=1/1/1]/oper "up"`,
				"/ports/port[name=1/1/1]/counters/rx 10", "/ports/port[name=1/1/1]/counters/tx 20",
				`/ports/port[name=1/1/2]/name "1/1/2"`, `/ports/port[name=1/1/2]/oper "down"`, rx2 + " 7",
				`/ports/neighbor[id=7][port=1/1/1]/port "1/1/1"`, "/ports/neighbor[id=7][port=1/1/1]/id 7", `/ports/neighbor[id=7][port=1/1/1]/system "a"`,
				`/ports/neighbor[id=8][port=1/1/1]/port "1/1/1"`, "/ports/neighbor[id=8][port=1/1/1]/id 8", `/ports/neighbor[id=8][port=1/1/1]/system "b"`,
				`/ports/neighbor[id=7][port=1/1/2]/port "1/1/2"`, "/ports/neighbor[id=7][port=1/1/2]/id 7", `/ports/neighbor[id=7][port=1/1/2]/system "c"`,
				"/ports/uptime 5",
			}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				st := newMemSource(tc.first)
				first := twoPorts()["port"].([]conf.Tree)[0]
				published := false
				tc.list.Mode = gpb.SubscriptionList_STREAM
				stream := subscribeLocal(t, portsServer(newMemSource(quotedTree(t)), st), tc.list, func(resp *gpb.SubscribeResponse) {
					if !published && resp.GetSyncResponse() == tc.atSync {
						published = true
						st.set(portsTree(first, port("1/1/2", "down", "7")))
					}
				})
				stream.initial(t)
				synctest.Wait()
				select {
				case resp := <-stream.resps:
					equalLines(t, "the change", lines(resp.GetUpdate()), tc.want)
				default:
					t.Fatal("the stream waits for the next publish and sent nothing of this one")
				}
			})
		})
	}
}

// A sample and a heartbeat tell what the source holds at their time,
// whenever it was published.
func TestStreamSampleAfterPublish(t *testing.T) {
	const rx2 = "/ports/port[name=1/1/2]/counters/rx"
	synctest.Test(t, func(t *testing.T) {
		st := newMemSource(twoPorts())
		first := twoPorts()["port"].([]conf.Tree)[0]
		list := &gpb.SubscriptionList{Mode: gpb.SubscriptionList_STREAM, Subscription: []*gpb.Subscription{
			{Path: path(rx2), Mode: gpb.SubscriptionMode_SAMPLE, SampleInterval: uint64(time.Second), SuppressRedundant: true}}}
		stream := subscribeLocal(t, portsServer(newMemSource(quotedTree(t)), st), list, func(resp *gpb.SubscribeResponse) {
			if resp.GetSyncResponse() {
				st.set(portsTree(first, port("1/1/2", "down", "7")))
			}
		})
		equalLines(t, "initial data", stream.initial(t), []string{rx2 + " 0"})
		start := time.Now()
		equalLines(t, "the sample", stream.next(t, time.Minute), []string{rx2 + " 7"})
		if d := time.Since(start); d != time.Second {
			t.Errorf("the sample came after %v; want the interval", d)
		}
		time.Sleep(10 * time.Second)
		synctest.Wait()
		if n := len(stream.resps); n != 0 {
			t.Errorf("%d samples of a value that did not change", n)
		}
	})
}
