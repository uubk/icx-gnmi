package device_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	gpb "github.com/openconfig/gnmi/proto/gnmi"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/gnmitest"
	"github.com/uubk/icx-gnmi/v2/device"
)

// sysmaxPath is the setting of sysmax, which takes effect after a reload.
const sysmaxPath = "/fastiron/system-max[name=ip-route-default-vrf]/value"

var setSysmax = &gpb.SetRequest{Update: []*gpb.Update{update(sysmaxPath, `3000`)}}

// booted makes the fake switch tell its uptime, an hour.
func booted(b *bench) {
	b.sw.Version = "SW: Version 08.0.30uT7f3"
	b.sw.Booted = time.Now().Add(-time.Hour)
}

// at is the value at the names below tree, nil if none.
func at(tree conf.Tree, names ...string) any {
	var v any = tree
	for _, n := range names {
		t, _ := v.(conf.Tree)
		v = t[n]
	}
	return v
}

// pending is the list of settings that wait for a reload.
func pending(st conf.Tree) []string {
	p, _ := at(st, "reload", "pending").([]string)
	return p
}

// waitState waits until the device serves a state that ok accepts.
func (b *bench) waitState(what string, ok func(conf.Tree) bool) conf.Tree {
	b.t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		snap, changed := b.dev.State().Current()
		if ok(snap.Tree) {
			return snap.Tree
		}
		select {
		case <-changed:
		case <-deadline:
			b.t.Fatalf("the state is not %s: %v", what, snap.Tree)
		}
	}
}

// learned is a state in which the device knows the saved configuration and
// when the switch started.
func learned(st conf.Tree) bool {
	return at(st, "saved", "differs") != nil && at(st, "reload", "boot-time") != nil
}

func TestStateAfterSet(t *testing.T) {
	for _, save := range []bool{false, true} {
		t.Run(fmt.Sprintf("save %t", save), func(t *testing.T) {
			b := newBench(t, capture(t), device.Options{Save: save}, booted)
			b.wait(loaded)
			st := b.waitState("learned", learned)
			if at(st, "saved", "differs") != false || pending(st) != nil || at(st, "reload", "guard", "status") != "none" {
				t.Fatalf("state before the change: %v", st)
			}
			stream, err := b.c.Subscribe(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			list := &gpb.SubscriptionList{Mode: gpb.SubscriptionList_STREAM, Encoding: gpb.Encoding_JSON_IETF,
				Subscription: []*gpb.Subscription{{Path: gnmitest.Path("/gateway/reload/pending")}}}
			if err := stream.Send(&gpb.SubscribeRequest{Request: &gpb.SubscribeRequest_Subscribe{Subscribe: list}}); err != nil {
				t.Fatal(err)
			}
			if sync, err := stream.Recv(); err != nil || !sync.GetSyncResponse() {
				t.Fatalf("want only a sync response first, got %v, %v", sync, err)
			}
			if _, err := b.c.Set(t.Context(), setSysmax); err != nil {
				t.Fatal(err)
			}
			n, err := stream.Recv()
			if err != nil {
				t.Fatal(err)
			}
			if got, want := gnmitest.Lines(n.GetUpdate()), []string{`/gateway/reload/pending ["` + sysmaxPath + `"]`}; !slices.Equal(got, want) {
				t.Errorf("notified %q; want %q", got, want)
			}
			resp, err := b.c.Get(t.Context(), &gpb.GetRequest{Type: gpb.GetRequest_STATE, Path: []*gpb.Path{gnmitest.Path("/gateway/saved/differs")},
				Encoding: gpb.Encoding_JSON_IETF})
			if err != nil {
				t.Fatal(err)
			}
			if got := string(resp.GetNotification()[0].GetUpdate()[0].GetVal().GetJsonIetfVal()); got != fmt.Sprint(!save) {
				t.Errorf("differs %s; want %t", got, !save)
			}
		})
	}
}

// A gateway started on a switch learns what the switch tells: a setting
// that differs from the saved configuration waits for a reload, a saved one
// cannot be told from one in effect.
func TestStateAfterRestart(t *testing.T) {
	for _, save := range []bool{false, true} {
		t.Run(fmt.Sprintf("save %t", save), func(t *testing.T) {
			first := newBench(t, capture(t), device.Options{Save: save}, booted)
			first.wait(loaded)
			if _, err := first.c.Set(t.Context(), setSysmax); err != nil {
				t.Fatal(err)
			}
			if _, err := first.session().ScheduleReload(t.Context(), 10*time.Minute); err != nil {
				t.Fatal(err)
			}
			b := newBench(t, capture(t), device.Options{Save: save}, func(b *bench) { b.sw = first.sw })
			st := b.waitState("learned", func(st conf.Tree) bool { return learned(st) && at(st, "reload", "guard", "status") != "none" })
			var want []string
			if !save {
				want = []string{sysmaxPath}
			}
			if !slices.Equal(pending(st), want) || at(st, "saved", "differs") != !save {
				t.Errorf("pending %q, differs %v; want %q, %t", pending(st), at(st, "saved", "differs"), want, !save)
			}
			if got := at(st, "reload", "guard", "status"); got != "scheduled" {
				t.Errorf("guard %v; want scheduled", got)
			}
		})
	}
}

// A reload scheduled on the switch holds changes back until it is cancelled
// or has run; a restart puts every setting in effect.
func TestStateReload(t *testing.T) {
	b := newBench(t, capture(t), device.Options{Save: true}, booted)
	b.wait(loaded)
	before := b.waitState("learned", learned)
	if _, err := b.c.Set(t.Context(), setSysmax); err != nil {
		t.Fatal(err)
	}
	other := b.session()
	if _, err := other.ScheduleReload(t.Context(), 10*time.Minute); err != nil {
		t.Fatal(err)
	}
	b.dev.Stale()
	b.waitState("scheduled", func(st conf.Tree) bool { return at(st, "reload", "guard", "status") == "scheduled" })
	rename := &gpb.SetRequest{Update: []*gpb.Update{update("/fastiron/vlan[id=1242]/name", `"servers"`)}}
	_, err := b.c.Set(t.Context(), rename)
	if status.Code(err) != codes.FailedPrecondition || !strings.Contains(err.Error(), "no change while a reload is scheduled") || !strings.Contains(err.Error(), "CancelReboot") {
		t.Errorf("Set with a reload scheduled: %v; want it refused, naming CancelReboot", err)
	}

	// A Set asks the switch again, which has the reload cancelled.
	if err := other.CancelReload(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := b.c.Set(t.Context(), rename); err != nil {
		t.Fatal(err)
	}
	st := b.waitState("unguarded", func(st conf.Tree) bool { return at(st, "reload", "guard", "status") == "none" })
	if !slices.Equal(pending(st), []string{sysmaxPath}) {
		t.Errorf("pending %q; want %s", pending(st), sysmaxPath)
	}

	// The reload runs: the device sees the switch restart.
	if _, err := b.session().ScheduleReload(t.Context(), 10*time.Minute); err != nil {
		t.Fatal(err)
	}
	if !b.sw.Fire() {
		t.Fatal("no reload fired")
	}
	b.dev.Stale()
	st = b.waitState("restarted", func(st conf.Tree) bool { return at(st, "reload", "boot-time") != at(before, "reload", "boot-time") })
	b.waitState("settled", func(st conf.Tree) bool { return pending(st) == nil && at(st, "reload", "guard", "status") == "none" })
	if at(st, "saved", "differs") != false {
		t.Errorf("state after the restart: %v", st)
	}
}

// The first configuration served comes with what the read learned besides:
// the saved configuration, the scheduled reload and whether a Set saves,
// stamped with the time of the configuration.
func TestStateReady(t *testing.T) {
	for _, save := range []bool{false, true} {
		t.Run(fmt.Sprintf("save %t", save), func(t *testing.T) {
			b := newBench(t, capture(t), device.Options{Save: save}, booted)
			snap := b.wait(loaded)
			st, _ := b.dev.State().Current()
			if at(st.Tree, "saved", "differs") != false || at(st.Tree, "saved", "read-time") == nil ||
				at(st.Tree, "saved", "save") != save || at(st.Tree, "reload", "guard", "status") != "none" {
				t.Errorf("state with the first configuration: %v", st.Tree)
			}
			if !st.Time.Equal(snap.Time) {
				t.Errorf("state of %v, configuration of %v", st.Time, snap.Time)
			}
		})
	}
}

// A Set notifies a subscription on change once, with the configuration and
// the state it changes in one notification of one time.
func TestSetNotifiesOnce(t *testing.T) {
	b := newBench(t, capture(t), device.Options{}, booted)
	b.wait(loaded)
	b.waitState("learned", learned)
	stream, err := b.c.Subscribe(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	list := &gpb.SubscriptionList{Mode: gpb.SubscriptionList_STREAM, Encoding: gpb.Encoding_JSON_IETF, UpdatesOnly: true,
		Subscription: []*gpb.Subscription{{Path: gnmitest.Path(sysmaxPath)}, {Path: gnmitest.Path("/gateway/saved/differs")}}}
	if err := stream.Send(&gpb.SubscribeRequest{Request: &gpb.SubscribeRequest_Subscribe{Subscribe: list}}); err != nil {
		t.Fatal(err)
	}
	if sync, err := stream.Recv(); err != nil || !sync.GetSyncResponse() {
		t.Fatalf("want only a sync response first, got %v, %v", sync, err)
	}
	if _, err := b.c.Set(t.Context(), setSysmax); err != nil {
		t.Fatal(err)
	}
	n, err := stream.Recv()
	if err != nil {
		t.Fatal(err)
	}
	// gNMI orders no updates within a notification: the configuration and
	// the state change in any order.
	want := []string{sysmaxPath + " 3000", "/gateway/saved/differs true"}
	if got := gnmitest.Lines(n.GetUpdate()); !slices.Equal(slices.Sorted(slices.Values(got)), want) {
		t.Errorf("notified %q; want %q", got, want)
	}
}
