package gnmi_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/uubk/gnxi-kit/v2/cli/gnmi"

	gpb "github.com/openconfig/gnmi/proto/gnmi"
	data "github.com/uubk/gnxi-kit/v2/tree"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/gnmitest"
	"github.com/uubk/icx-gnmi/v2/fastiron"
)

// A read-only model with lists, of one key and of two.
var (
	portsModule = conf.Module{Name: "test-ports", Namespace: "urn:test-ports", Prefix: "tp"}
	portsRoot   = conf.Container("ports", "",
		conf.List("port", "", "name",
			conf.Leaf("name", "", conf.String),
			conf.Leaf("oper", "", conf.String),
			conf.Container("counters", "",
				conf.Leaf("rx", "", conf.Uint(0, 1<<31)),
				conf.Leaf("tx", "", conf.Uint(0, 1<<31)))),
		conf.List("neighbor", "", "port id",
			conf.Leaf("port", "", conf.String),
			conf.Leaf("id", "", conf.Uint(0, 100)),
			conf.Leaf("system", "", conf.String)),
		conf.Leaf("uptime", "", conf.Uint(0, 1<<31)))
)

func port(name, oper, rx string) conf.Tree {
	return conf.Tree{"name": name, "oper": oper, "counters": conf.Tree{"rx": rx}}
}

func portsTree(ports ...conf.Tree) conf.Tree {
	return conf.Tree{
		"port": ports,
		"neighbor": []conf.Tree{
			{"port": "1/1/1", "id": "7", "system": "a"},
			{"port": "1/1/1", "id": "8", "system": "b"},
			{"port": "1/1/2", "id": "7", "system": "c"},
		},
		"uptime": "5",
	}
}

func twoPorts() conf.Tree {
	first := port("1/1/1", "up", "10")
	first["counters"].(conf.Tree)["tx"] = "20"
	return portsTree(first, port("1/1/2", "down", "0"))
}

// portsServer serves cfg as configuration and st as the ports model.
func portsServer(cfg, st *memSource) *gnmi.Server {
	return gnmi.NewServer(gnmi.Model{Root: fastiron.Grammar(), Module: fastiron.YANGModule(), Source: memWriter{cfg}}, quiet,
		gnmi.Model{Root: portsRoot, Module: portsModule, Source: st})
}

func TestWildcardMatches(t *testing.T) {
	s := portsServer(newMemSource(quotedTree(t)), newMemSource(twoPorts()))
	const (
		p1  = "/ports/port[name=1/1/1]"
		p2  = "/ports/port[name=1/1/2]"
		n17 = "/ports/neighbor[id=7][port=1/1/1]"
		n18 = "/ports/neighbor[id=8][port=1/1/1]"
		n27 = "/ports/neighbor[id=7][port=1/1/2]"
	)
	cases := []struct {
		path string
		want []string
	}{
		{"/ports/port[name=*]/counters/rx", []string{p1 + "/counters/rx", p2 + "/counters/rx"}},
		{"/ports/port/counters/tx", []string{p1 + "/counters/tx"}},
		{"/ports/port[name=*]", []string{p1, p2}},
		{"/ports/port[name=1/1/2]/*", []string{p2 + "/name", p2 + "/oper", p2 + "/counters"}},
		{"/ports/*", []string{p1, p2, n17, n18, n27, "/ports/uptime"}},
		{"/ports/*/counters", []string{p1 + "/counters", p2 + "/counters"}},
		{"/ports/.../rx", []string{p1 + "/counters/rx", p2 + "/counters/rx"}},
		{"/.../rx", []string{p1 + "/counters/rx", p2 + "/counters/rx"}},
		{"/.../counters/.../tx", []string{p1 + "/counters/tx"}},
		{"/ports/.../uptime", []string{"/ports/uptime"}},
		{"/ports/...", []string{"/ports"}},
		{"/ports/port[name=1/1/1]/...", []string{p1}},
		{"/ports/port[name=9/9/9]/...", nil},
		{"/ports/port[name=9/9/9]/*", nil},
		{"/*", []string{"/fastiron", "/ports"}},
		{"/*/uptime", []string{"/ports/uptime"}},
		{"/test-ports:*/test-ports:uptime", []string{"/ports/uptime"}},
		{"/icx-fastiron:*", []string{"/fastiron"}},
		{"/test-ports:ports/test-ports:port/test-ports:oper", []string{p1 + "/oper", p2 + "/oper"}},
		{"/ports/neighbor[port=1/1/1]", []string{n17, n18}},
		{"/ports/neighbor[id=007]/system", []string{n17 + "/system", n27 + "/system"}},
		{"/ports/neighbor[id=*][port=1/1/2]/system", []string{n27 + "/system"}},
		{"/ports/neighbor[id=8][port=*]", []string{n18}},
		{"/fastiron/interface/ethernet[port=*]/port-name", []string{
			"/fastiron/interface/ethernet[port=1/1/4]/port-name", "/fastiron/interface/ethernet[port=1/1/5]/port-name"}},
		{"/fastiron/interface/ethernet/port-name", []string{
			"/fastiron/interface/ethernet[port=1/1/4]/port-name", "/fastiron/interface/ethernet[port=1/1/5]/port-name"}},
		{"/.../ethernet[port=1/1/5]/...", []string{"/fastiron/interface/ethernet[port=1/1/5]"}},
		{"/.../port-name", []string{
			"/fastiron/interface/ethernet[port=1/1/4]/port-name", "/fastiron/interface/ethernet[port=1/1/5]/port-name"}},
		{"/fastiron/snmp-server/*", []string{
			"/fastiron/snmp-server/community[name=.....]", "/fastiron/snmp-server/contact", "/fastiron/snmp-server/location"}},
	}
	for _, tc := range cases {
		resp, err := s.Get(t.Context(), &gpb.GetRequest{Path: []*gpb.Path{path(tc.path)}})
		if err != nil {
			t.Errorf("%s: %v", tc.path, err)
			continue
		}
		var got []string
		for _, u := range resp.Notification[0].Update {
			got = append(got, pathText(u.GetPath()))
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s:\n got %q\nwant %q", tc.path, got, tc.want)
		}
	}
}

func TestWildcardRejects(t *testing.T) {
	s := portsServer(newMemSource(quotedTree(t)), newMemSource(twoPorts()))
	long := "/ports" + strings.Repeat("/*", data.MaxPatternElems)
	cases := []struct {
		path string
		code codes.Code
	}{
		{"/nonsense/*", codes.NotFound},
		{"/ports/*/nonsense", codes.NotFound},
		{"/.../nonsense", codes.NotFound},
		{"/other:*", codes.NotFound},
		{"/ports/port/nonsense", codes.NotFound},
		{"/ports/port[colour=*]", codes.InvalidArgument},
		{"/ports/port[name=*]/oper[x=*]", codes.InvalidArgument},
		{"/ports/*[name=x]", codes.InvalidArgument},
		{"/ports/...[name=x]/oper", codes.InvalidArgument},
		{"/ports/neighbor[id=x]/...", codes.InvalidArgument},
		{"/ports/neighbor[id=500]/system", codes.InvalidArgument},
		{"/ports[name=*]/uptime", codes.InvalidArgument},
		{long, codes.InvalidArgument},
	}
	for _, tc := range cases {
		if _, err := s.Get(t.Context(), &gpb.GetRequest{Path: []*gpb.Path{path(tc.path)}}); status.Code(err) != tc.code {
			t.Errorf("%s: %v; want %v", tc.path, err, tc.code)
		}
	}
}

func TestWildcardCovers(t *testing.T) {
	ports := gnmi.Model{Root: portsRoot, Module: portsModule}.Schema()
	entry := conf.PathElem{Name: "port", Keys: map[string]string{"name": "1/1/1"}}
	rx := []conf.PathElem{entry, {Name: "counters"}, {Name: "rx"}}
	cases := []struct {
		pattern string
		path    []conf.PathElem
		covers  bool
		// below is what the pattern names below the path.
		below []string
	}{
		{"/ports/port[name=*]/counters", rx, true, nil},
		{"/ports/port/counters/rx", rx, true, nil},
		{"/ports/.../rx", rx, true, nil},
		{"/ports/port[name=1/1/2]/counters", rx, false, nil},
		{"/ports/port/counters/tx", rx, false, nil},
		{"/ports/*/oper", rx, false, nil},
		{"/ports/port/counters/rx", rx[:1], false, []string{"/port[name=1/1/1]/counters/rx"}},
		{"/ports/port[name=1/1/1]/*", rx[:1], false, []string{"/port[name=1/1/1]/name", "/port[name=1/1/1]/oper", "/port[name=1/1/1]/counters"}},
		{"/.../counters/*", rx[:1], false, []string{"/port[name=1/1/1]/counters/rx", "/port[name=1/1/1]/counters/tx"}},
		{"/ports/port[name=1/1/2]/oper", rx[:1], false, nil},
		{"/ports/uptime", rx[:1], false, nil},
	}
	for _, tc := range cases {
		var pattern []data.Elem
		for _, e := range path(tc.pattern).Elem {
			pattern = append(pattern, data.Elem{Name: e.Name, Keys: e.Key})
		}
		cur, err := data.CompilePattern(ports, pattern)
		if err != nil {
			t.Errorf("%s: %v", tc.pattern, err)
			continue
		}
		elems := []data.Elem{{Name: portsRoot.Name}}
		for _, e := range tc.path {
			elems = append(elems, data.Elem(e))
		}
		p, err := data.Resolve(ports, elems)
		if err != nil {
			t.Fatal(err)
		}
		cur = cur.Along(p)
		if got := cur.Matched(); got != tc.covers {
			t.Errorf("%s covers %s: %v", tc.pattern, conf.FormatPath(tc.path), got)
		}
		var below []string
		if !cur.Matched() {
			root, err := data.FromNative[conf.Tree](ports, twoPorts())
			if err != nil {
				t.Fatal(err)
			}
			n, _ := data.Lookup(root, p)
			cur.Walk(n, p, func(q data.Path, _ *data.Node) {
				var rest []conf.PathElem
				for _, e := range q.Elems()[1:] {
					rest = append(rest, conf.PathElem(e))
				}
				below = append(below, conf.FormatPath(rest))
			})
		}
		if !slices.Equal(below, tc.below) {
			t.Errorf("%s below %s: %q; want %q", tc.pattern, conf.FormatPath(tc.path), below, tc.below)
		}
	}
}

// getLines is the notifications of a Get of paths in JSON_IETF: the prefix
// of each, then its updates.
func getLines(t *testing.T, c gpb.GNMIClient, req *gpb.GetRequest) []string {
	t.Helper()
	req.Encoding = gpb.Encoding_JSON_IETF
	resp, err := c.Get(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, n := range resp.GetNotification() {
		out = append(out, "prefix "+pathText(n.GetPrefix()))
		out = append(out, lines(n)...)
	}
	return out
}

func TestGetWildcards(t *testing.T) {
	c := gnmitest.Serve(t, portsServer(newMemSource(quotedTree(t)), newMemSource(twoPorts())))
	paths := func(p ...string) []*gpb.Path {
		var out []*gpb.Path
		for _, s := range p {
			out = append(out, path(s))
		}
		return out
	}
	cases := []struct {
		name string
		req  *gpb.GetRequest
		want []string
	}{
		{"state leaves of every entry", &gpb.GetRequest{Path: paths("/ports/port[name=*]/counters/rx")},
			[]string{"prefix /", "/ports/port[name=1/1/1]/counters/rx 10", "/ports/port[name=1/1/2]/counters/rx 0"}},
		{"a list without keys inside a path", &gpb.GetRequest{Path: paths("/ports/port/oper")},
			[]string{"prefix /", `/ports/port[name=1/1/1]/oper "up"`, `/ports/port[name=1/1/2]/oper "down"`}},
		{"a list without keys at the end is the whole list", &gpb.GetRequest{Path: paths("/ports/neighbor")},
			[]string{"prefix /", `/ports/neighbor [` +
				`{"test-ports:id":7,"test-ports:port":"1/1/1","test-ports:system":"a"},` +
				`{"test-ports:id":8,"test-ports:port":"1/1/1","test-ports:system":"b"},` +
				`{"test-ports:id":7,"test-ports:port":"1/1/2","test-ports:system":"c"}]`}},
		{"a prefix alone", &gpb.GetRequest{Prefix: path("/ports/port[name=1/1/1]/counters")},
			[]string{"prefix /ports/port[name=1/1/1]/counters", `/ {"test-ports:rx":10,"test-ports:tx":20}`}},
		{"the entries of a list", &gpb.GetRequest{Path: paths("/ports/port[name=*]")},
			[]string{"prefix /",
				`/ports/port[name=1/1/1] {"test-ports:counters":{"rx":10,"tx":20},"test-ports:name":"1/1/1","test-ports:oper":"up"}`,
				`/ports/port[name=1/1/2] {"test-ports:counters":{"rx":0},"test-ports:name":"1/1/2","test-ports:oper":"down"}`}},
		{"configuration, as clients read a quoted text", &gpb.GetRequest{Path: paths("/fastiron/interface/ethernet[port=*]/port-name")},
			[]string{"prefix /", `/fastiron/interface/ethernet[port=1/1/4]/port-name "Voice-2"`, `/fastiron/interface/ethernet[port=1/1/5]/port-name "Desk"`}},
		{"a prefix that names one node", &gpb.GetRequest{Prefix: path("/ports"), Path: paths("/port[name=*]/oper", "/.../tx")},
			[]string{"prefix /ports", `/port[name=1/1/1]/oper "up"`, `/port[name=1/1/2]/oper "down"`, "prefix /ports", "/port[name=1/1/1]/counters/tx 20"}},
		{"a prefix with a wildcard", &gpb.GetRequest{Prefix: path("/ports/port[name=*]"), Path: paths("/oper")},
			[]string{"prefix /", `/ports/port[name=1/1/1]/oper "up"`, `/ports/port[name=1/1/2]/oper "down"`}},
		{"a prefix of a list without keys", &gpb.GetRequest{Prefix: path("/ports/port"), Path: paths("/counters/tx")},
			[]string{"prefix /", "/ports/port[name=1/1/1]/counters/tx 20"}},
		{"across the models", &gpb.GetRequest{Path: paths("/*/uptime", "/.../location")},
			[]string{"prefix /", "/ports/uptime 5", "prefix /", `/fastiron/snmp-server/location "Building 1"`}},
		{"the models as CONFIG", &gpb.GetRequest{Type: gpb.GetRequest_CONFIG, Path: paths("/*/hostname")},
			[]string{"prefix /", `/fastiron/hostname "sw-exampleCo-edge"`}},
		{"the models as STATE", &gpb.GetRequest{Type: gpb.GetRequest_STATE, Path: paths("/*/*/oper")},
			[]string{"prefix /", `/ports/port[name=1/1/1]/oper "up"`, `/ports/port[name=1/1/2]/oper "down"`}},
		{"no entry", &gpb.GetRequest{Path: paths("/ports/port[name=9/9/9]/*", "/fastiron/vlan[id=*]/name", "/fastiron/vlan[id=*]")},
			[]string{"prefix /", "prefix /", "prefix /"}},
		{"a path without wildcards below a prefix of a list without keys", &gpb.GetRequest{Prefix: path("/ports/neighbor")},
			[]string{"prefix /", `/ports/neighbor [` +
				`{"test-ports:id":7,"test-ports:port":"1/1/1","test-ports:system":"a"},` +
				`{"test-ports:id":8,"test-ports:port":"1/1/1","test-ports:system":"b"},` +
				`{"test-ports:id":7,"test-ports:port":"1/1/2","test-ports:system":"c"}]`}},
		{"a wildcard and a path without", &gpb.GetRequest{Path: paths("/ports/uptime", "/ports/neighbor[port=1/1/2]/system")},
			[]string{"prefix /", "/ports/uptime 5", "prefix /", `/ports/neighbor[id=7][port=1/1/2]/system "c"`}},
	}
	for _, tc := range cases {
		if got := getLines(t, c, tc.req); !slices.Equal(got, tc.want) {
			t.Errorf("%s:\n got %s\nwant %s", tc.name, strings.Join(got, "\n     "), strings.Join(tc.want, "\n     "))
		}
	}

	resp, err := c.Get(t.Context(), &gpb.GetRequest{Path: []*gpb.Path{{Origin: portsModule.Name, Elem: path("/ports/port[name=*]/oper").Elem}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range resp.GetNotification()[0].GetUpdate() {
		if u.GetPath().GetOrigin() != portsModule.Name {
			t.Errorf("update path %v without the origin", u.GetPath())
		}
	}
	if n := len(resp.GetNotification()[0].GetUpdate()); n != 2 {
		t.Errorf("%d updates with an origin; want 2", n)
	}

	rejects := []struct {
		name string
		req  *gpb.GetRequest
		code codes.Code
	}{
		{"a node no model has", &gpb.GetRequest{Path: paths("/ports/port[name=*]/nonsense")}, codes.NotFound},
		{"a node below any, in no model", &gpb.GetRequest{Path: paths("/.../nonsense")}, codes.NotFound},
		{"a key the list has not", &gpb.GetRequest{Path: paths("/ports/port[colour=*]")}, codes.InvalidArgument},
		{"state as CONFIG", &gpb.GetRequest{Type: gpb.GetRequest_CONFIG, Path: paths("/ports/port/oper")}, codes.NotFound},
		{"state at any level as CONFIG", &gpb.GetRequest{Type: gpb.GetRequest_CONFIG, Path: paths("/.../oper")}, codes.NotFound},
		{"a model of another origin", &gpb.GetRequest{Path: []*gpb.Path{{Origin: fastiron.YANGModule().Name, Elem: path("/ports/*").Elem}}}, codes.NotFound},
	}
	for _, tc := range rejects {
		if _, err := c.Get(t.Context(), tc.req); status.Code(err) != tc.code {
			t.Errorf("%s: %v; want %v", tc.name, err, tc.code)
		}
	}
}

// A wildcard as the first element leaves a state model without data out; a
// path that names the model is Unavailable.
func TestGetWildcardsWithoutState(t *testing.T) {
	c := gnmitest.Serve(t, portsServer(newMemSource(quotedTree(t)), newMemSource(nil)))
	got := getLines(t, c, &gpb.GetRequest{Path: []*gpb.Path{path("/*/hostname"), path("/.../oper")}})
	if want := []string{"prefix /", `/fastiron/hostname "sw-exampleCo-edge"`, "prefix /"}; !slices.Equal(got, want) {
		t.Errorf("got %q; want %q", got, want)
	}
	if _, err := c.Get(t.Context(), &gpb.GetRequest{Path: []*gpb.Path{path("/ports/port/oper")}}); status.Code(err) != codes.Unavailable {
		t.Errorf("a path that names the model: %v; want Unavailable", err)
	}
}

// Set takes no wildcards, and changes nothing when it refuses one. A list
// without keys at the end of a path stays the whole list.
func TestSetRefusesWildcards(t *testing.T) {
	cfg := newMemSource(captureTree(t))
	before, _ := cfg.Current()
	c := gnmitest.Serve(t, portsServer(cfg, newMemSource(twoPorts())))
	cases := []struct {
		name string
		req  *gpb.SetRequest
	}{
		{"delete with a wildcard key", &gpb.SetRequest{Delete: []*gpb.Path{path("/fastiron/vlan[id=*]")}}},
		{"delete below a wildcard key", &gpb.SetRequest{Delete: []*gpb.Path{path("/fastiron/vlan[id=*]/name")}}},
		{"delete with a wildcard name", &gpb.SetRequest{Delete: []*gpb.Path{path("/fastiron/*")}}},
		{"delete with a wildcard name and a module", &gpb.SetRequest{Delete: []*gpb.Path{path("/icx-fastiron:*")}}},
		{"delete at any level", &gpb.SetRequest{Delete: []*gpb.Path{path("/fastiron/.../name")}}},
		{"delete of all below", &gpb.SetRequest{Delete: []*gpb.Path{path("/fastiron/...")}}},
		{"delete with a wildcard in the prefix", &gpb.SetRequest{Prefix: path("/fastiron/vlan[id=*]"), Delete: []*gpb.Path{path("/name")}}},
		{"update with a wildcard key", &gpb.SetRequest{Update: []*gpb.Update{update("/fastiron/vlan[id=*]/name", ietf(`"x"`))}}},
		{"update with a wildcard name", &gpb.SetRequest{Update: []*gpb.Update{update("/fastiron/*/name", ietf(`"x"`))}}},
		{"replace with a wildcard key", &gpb.SetRequest{Replace: []*gpb.Update{update("/fastiron/vlan[id=*]", ietf(`{"name":"x"}`))}}},
		{"replace at any level", &gpb.SetRequest{Replace: []*gpb.Update{update("/.../hostname", ietf(`"x"`))}}},
	}
	for _, tc := range cases {
		_, err := c.Set(t.Context(), tc.req)
		if status.Code(err) != codes.InvalidArgument || !strings.Contains(status.Convert(err).Message(), "wildcards") {
			t.Errorf("%s: %v; want InvalidArgument that names wildcards", tc.name, err)
		}
	}
	// A list entry without its keys inside a path names no one entry.
	for _, req := range []*gpb.SetRequest{
		{Delete: []*gpb.Path{path("/fastiron/vlan/name")}},
		{Update: []*gpb.Update{update("/fastiron/vlan/name", ietf(`"x"`))}},
	} {
		if _, err := c.Set(t.Context(), req); status.Code(err) != codes.InvalidArgument {
			t.Errorf("%v: %v; want InvalidArgument", req, err)
		}
	}
	if after, _ := cfg.Current(); after != before {
		t.Error("a refused Set changed the configuration")
	}
}
