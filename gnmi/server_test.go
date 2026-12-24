package gnmi_test

import (
	"context"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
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

const capture = "../fastiron/testdata/icx6610-stack-vrf-bgp.conf"

var quiet = slog.New(slog.DiscardHandler)

// memSource is a gnmi.Source whose configuration a test sets.
type memSource struct {
	mu      sync.Mutex
	snap    *gnmi.Snapshot
	changed chan struct{}
}

func newMemSource(tree conf.Tree) *memSource {
	m := &memSource{changed: make(chan struct{})}
	if tree != nil {
		m.set(tree)
	}
	return m
}

func (m *memSource) Current() (*gnmi.Snapshot, <-chan struct{}) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.snap, m.changed
}

func (m *memSource) set(tree conf.Tree) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.snap = &gnmi.Snapshot{Tree: tree, Time: time.Now()}
	close(m.changed)
	m.changed = make(chan struct{})
}

func captureTree(t *testing.T) conf.Tree {
	t.Helper()
	text, err := os.ReadFile(capture)
	if err != nil {
		t.Fatal(err)
	}
	tree, unparsed := conf.Parse(fastiron.Grammar(), string(text))
	if len(unparsed) > 0 {
		t.Fatalf("capture has unparsed lines: %v", unparsed)
	}
	return tree
}

// dial serves src over gRPC.
func dial(t *testing.T, src gnmi.Source) gpb.GNMIClient {
	t.Helper()
	return gnmitest.Serve(t, gnmi.NewServer(gnmi.Model{Root: fastiron.Grammar(), Module: fastiron.YANGModule(), Source: src}, quiet))
}

var (
	path     = gnmitest.Path
	pathText = gnmitest.Text
)

func TestCapabilities(t *testing.T) {
	c := dial(t, newMemSource(nil))
	resp, err := c.Capabilities(context.Background(), &gpb.CapabilityRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if m := resp.GetSupportedModels(); len(m) != 1 || m[0].GetName() != fastiron.YANGModule().Name {
		t.Errorf("models = %v", m)
	}
	encs := resp.GetSupportedEncodings()
	if !slices.Equal(encs, []gpb.Encoding{gpb.Encoding_JSON, gpb.Encoding_JSON_IETF, gpb.Encoding_PROTO}) {
		t.Errorf("encodings = %v", encs)
	}
	if resp.GetGNMIVersion() == "" {
		t.Error("no gNMI version")
	}
}

func TestGet(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	src := gnmi.NewFileSource(fastiron.Grammar(), capture, time.Hour, quiet)
	go src.Run(ctx)
	waitLoaded(t, src)
	c := dial(t, src)

	cases := []struct {
		name   string
		prefix string
		path   string
		enc    gpb.Encoding
		// want is the whole value, or a part of it when partial.
		want    string
		partial bool
	}{
		{"the root", "", "/", gpb.Encoding_JSON_IETF, `{"icx-fastiron:fastiron":{"aaa":`, true},
		{"the root container", "", "/fastiron", gpb.Encoding_JSON_IETF, `"icx-fastiron:hostname":"sw-exampleCo-cx"`, true},
		{"a container", "", "/fastiron/router/bgp", gpb.Encoding_JSON_IETF, `"icx-fastiron:local-as":64514`, true},
		{"a list entry", "", "/fastiron/vlan[id=1243]", gpb.Encoding_JSON_IETF, `"icx-fastiron:router-interface":1243`, true},
		{"a leaf", "", "/fastiron/hostname", gpb.Encoding_JSON_IETF, `"sw-exampleCo-cx"`, false},
		{"a module prefix", "", "/icx-fastiron:fastiron/icx-fastiron:hostname", gpb.Encoding_JSON_IETF, `"sw-exampleCo-cx"`, false},
		{"a prefix", "/fastiron/interface", "/ve[id=1242]/vrf/forwarding", gpb.Encoding_JSON_IETF, `"blue"`, false},
		{"a flag", "", "/fastiron/lag[name=core]/deploy", gpb.Encoding_JSON_IETF, `[null]`, false},
		{"JSON", "", "/fastiron/telnet", gpb.Encoding_JSON, `{"server":false}`, false},
	}
	for _, tc := range cases {
		resp, err := c.Get(ctx, &gpb.GetRequest{Prefix: path(tc.prefix), Path: []*gpb.Path{path(tc.path)}, Encoding: tc.enc})
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if len(resp.GetNotification()) != 1 || len(resp.GetNotification()[0].GetUpdate()) != 1 {
			t.Errorf("%s: response %v", tc.name, resp)
			continue
		}
		val := resp.GetNotification()[0].GetUpdate()[0].GetVal()
		got := string(val.GetJsonIetfVal())
		if tc.enc == gpb.Encoding_JSON {
			got = string(val.GetJsonVal())
		}
		if (tc.partial && !strings.Contains(got, tc.want)) || (!tc.partial && got != tc.want) {
			t.Errorf("%s: value %.200s; want %s", tc.name, got, tc.want)
		}
	}
}

func TestGetSeveralPaths(t *testing.T) {
	c := dial(t, newMemSource(captureTree(t)))
	resp, err := c.Get(context.Background(), &gpb.GetRequest{
		Path:     []*gpb.Path{path("/fastiron/hostname"), path("/fastiron/vlan[id=1]/name")},
		Encoding: gpb.Encoding_JSON_IETF,
	})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, n := range resp.GetNotification() {
		for _, u := range n.GetUpdate() {
			got = append(got, pathText(u.GetPath())+" "+string(u.GetVal().GetJsonIetfVal()))
		}
	}
	want := []string{`/fastiron/hostname "sw-exampleCo-cx"`, `/fastiron/vlan[id=1]/name "DEFAULT-VLAN"`}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("updates %q; want %q", got, want)
	}
}

func TestGetRejects(t *testing.T) {
	c := dial(t, newMemSource(captureTree(t)))
	cases := []struct {
		name string
		req  *gpb.GetRequest
		code codes.Code
	}{
		{"an unknown node", &gpb.GetRequest{Path: []*gpb.Path{path("/fastiron/nonsense")}}, codes.NotFound},
		{"another top node", &gpb.GetRequest{Path: []*gpb.Path{path("/interfaces")}}, codes.NotFound},
		{"a missing entry", &gpb.GetRequest{Path: []*gpb.Path{path("/fastiron/vlan[id=99]")}}, codes.NotFound},
		{"a key of the wrong type", &gpb.GetRequest{Path: []*gpb.Path{path("/fastiron/vlan[id=5000]")}}, codes.InvalidArgument},
		{"an unknown key", &gpb.GetRequest{Path: []*gpb.Path{path("/fastiron/vlan[name=x]")}}, codes.InvalidArgument},
		{"another origin", &gpb.GetRequest{Path: []*gpb.Path{{Origin: "openconfig", Elem: path("/fastiron").Elem}}}, codes.InvalidArgument},
		{"an encoding", &gpb.GetRequest{Encoding: gpb.Encoding_ASCII}, codes.Unimplemented},
		{"state data of the configuration", &gpb.GetRequest{Type: gpb.GetRequest_STATE, Path: []*gpb.Path{path("/fastiron")}}, codes.NotFound},
		{"an unknown data type", &gpb.GetRequest{Type: gpb.GetRequest_DataType(9)}, codes.InvalidArgument},
		{"another model", &gpb.GetRequest{UseModels: []*gpb.ModelData{{Name: "openconfig-interfaces"}}}, codes.InvalidArgument},
	}
	for _, tc := range cases {
		_, err := c.Get(context.Background(), tc.req)
		if status.Code(err) != tc.code {
			t.Errorf("%s: %v; want %v", tc.name, err, tc.code)
		}
	}
}

func TestNoConfigIsUnavailable(t *testing.T) {
	c := dial(t, newMemSource(nil))
	if _, err := c.Get(context.Background(), &gpb.GetRequest{}); status.Code(err) != codes.Unavailable {
		t.Errorf("Get: %v; want Unavailable", err)
	}
	if _, err := subscribeOnce(t, c, &gpb.SubscriptionList{Mode: gpb.SubscriptionList_ONCE}); status.Code(err) != codes.Unavailable {
		t.Errorf("Subscribe: %v; want Unavailable", err)
	}
}
