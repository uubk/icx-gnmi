package device_test

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	core "github.com/uubk/gnxi-kit/v2/cli/device"

	gpb "github.com/openconfig/gnmi/proto/gnmi"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/cli/gnmi"
	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/gnxi-kit/v2/gnmitest"
	"github.com/uubk/icx-gnmi/v2/device"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

const captureFile = "../fastiron/testdata/icx6610-stack-vrf-bgp.conf"

var fast = session.Options{Dialect: fastiron.Dialect(), Timeout: 5 * time.Second, Settle: 20 * time.Millisecond}

func capture(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(captureFile)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// edited is text with each pair of old and new text replaced once.
func edited(t *testing.T, text string, pairs ...string) string {
	t.Helper()
	for i := 0; i < len(pairs); i += 2 {
		if !strings.Contains(text, pairs[i]) {
			t.Fatalf("the text lacks %q", pairs[i])
		}
		text = strings.Replace(text, pairs[i], pairs[i+1], 1)
	}
	return text
}

func parse(t *testing.T, text string) conf.Tree {
	t.Helper()
	tree, unparsed := conf.Parse(fastiron.Grammar(), text)
	if len(unparsed) > 0 {
		t.Fatalf("unparsed lines: %v", unparsed)
	}
	return tree
}

var errDown = errors.New("switch unreachable")

// bench is a fake switch with a grammar, a device.Switch on it, and a gNMI
// client of a server over the device.
type bench struct {
	t   *testing.T
	sw  *sim.Switch
	dev *device.Switch
	c   gpb.GNMIClient

	dials atomic.Int32
	// down makes dialling fail, and so does a limit once that many dials
	// were made.
	down  atomic.Bool
	limit atomic.Int32
	mu    sync.Mutex
	conn  io.ReadWriteCloser
}

// newBench starts a bench on a switch that prints running, with the device
// options opts, after setup.
func newBench(t *testing.T, running string, opts device.Options, setup func(*bench)) *bench {
	t.Helper()
	b := &bench{t: t, sw: &sim.Switch{Hostname: "sw", RunningConfig: running, Grammar: fastiron.Grammar(), Notes: true}}
	if setup != nil {
		setup(b)
	}
	opts.Dial = b.dial
	if opts.Session.Timeout == 0 {
		opts.Session = fast
	}
	if opts.MinBackoff == 0 {
		opts.MinBackoff, opts.MaxBackoff = 5*time.Millisecond, 20*time.Millisecond
	}
	b.dev = device.New(fastiron.Grammar(), opts)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		b.dev.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	b.c = gnmitest.Serve(t, gnmi.NewServer(gnmi.Model{Root: fastiron.Grammar(), Module: fastiron.YANGModule(), Source: b.dev}, slogDiscard,
		gnmi.Model{Root: core.StateGrammar(), Module: core.StateModule("icx-gnmi", "icxs", fastiron.Organization), Source: b.dev.State()}))
	return b
}

func (b *bench) dial(context.Context) (io.ReadWriteCloser, error) {
	n := b.dials.Add(1)
	if limit := b.limit.Load(); b.down.Load() || limit > 0 && n > limit {
		return nil, errDown
	}
	c := b.sw.Conn(sim.PrefixSSH)
	b.mu.Lock()
	b.conn = c
	b.mu.Unlock()
	return c, nil
}

// cut closes the connection of the device's session.
func (b *bench) cut() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.conn.Close()
}

// wait waits until the device serves a configuration that ok accepts.
func (b *bench) wait(ok func(*gnmi.Snapshot) bool) *gnmi.Snapshot {
	b.t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		snap, changed := b.dev.Current()
		if ok(snap) {
			return snap
		}
		select {
		case <-changed:
		case <-deadline:
			b.t.Fatalf("the device serves %v", snap)
		}
	}
}

func loaded(s *gnmi.Snapshot) bool { return s != nil }

// session opens a session of its own on the fake switch.
func (b *bench) session() *session.Session {
	b.t.Helper()
	s, err := session.New(b.t.Context(), b.sw.Conn(sim.PrefixSSH), fast)
	if err != nil {
		b.t.Fatal(err)
	}
	b.t.Cleanup(func() { s.Close() })
	return s
}

// fake is the configuration the fake switch holds.
func (b *bench) fake() conf.Tree {
	b.t.Helper()
	text, err := b.session().RunningConfig(b.t.Context())
	if err != nil {
		b.t.Fatal(err)
	}
	return parse(b.t, text)
}

// behind types lines on the fake switch through a session of its own.
func (b *bench) behind(lines ...string) {
	b.t.Helper()
	s := b.session()
	if err := s.EnterConfig(b.t.Context()); err != nil {
		b.t.Fatal(err)
	}
	var ls []session.Line
	for _, l := range lines {
		ls = append(ls, session.Line{Text: l})
	}
	if _, err := s.Configure(b.t.Context(), ls); err != nil {
		b.t.Fatal(err)
	}
}

// cached checks that the device serves what the fake switch holds.
func (b *bench) cached() {
	b.t.Helper()
	root := fastiron.Grammar()
	snap, _ := b.dev.Current()
	if snap == nil {
		b.t.Fatal("the device serves nothing")
	}
	if got, want := conf.Render(root, snap.Tree), conf.Render(root, b.fake()); got != want {
		b.t.Errorf("the device serves\n%s\nwhile the switch holds\n%s", got, want)
	}
}

// subscribe opens a STREAM subscription to the whole tree and reads its
// initial data.
func (b *bench) subscribe() gpb.GNMI_SubscribeClient {
	b.t.Helper()
	stream, err := b.c.Subscribe(b.t.Context())
	if err != nil {
		b.t.Fatal(err)
	}
	list := &gpb.SubscriptionList{Mode: gpb.SubscriptionList_STREAM, Encoding: gpb.Encoding_JSON_IETF,
		Subscription: []*gpb.Subscription{{Path: gnmitest.Path("/fastiron")}}}
	if err := stream.Send(&gpb.SubscribeRequest{Request: &gpb.SubscribeRequest_Subscribe{Subscribe: list}}); err != nil {
		b.t.Fatal(err)
	}
	for range 2 {
		if _, err := stream.Recv(); err != nil {
			b.t.Fatal(err)
		}
	}
	return stream
}
