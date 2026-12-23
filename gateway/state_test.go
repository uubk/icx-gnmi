package gateway

import (
	"bytes"
	"encoding/json"
	"flag"
	"log/slog"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	gpb "github.com/openconfig/gnmi/proto/gnmi"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	kitaccess "github.com/uubk/gnxi-kit/v2/access"
	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/cli/reach"
	"github.com/uubk/gnxi-kit/v2/gnmitest"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

func TestParseStateFlags(t *testing.T) {
	const sw = "-switch 192.0.2.1 -user admin -password-secret pw -host-key k -save=false "
	const all = "interfaces,lldp,mac,poe,hardware,bgp,ospf,vlans,stp,neighbors,routes,system,multicast,loop-detection"
	cases := []struct {
		args string
		// areas is the value of -state as parsed, err part of the error.
		areas, err string
	}{
		{sw, all, ""},
		{sw + "-state all", all, ""},
		{sw + "-state none", "none", ""},
		{sw + "-state interfaces=30s,lldp -state-timeout 20s -state-detail-every 0 -state-max-macs 100", "interfaces=30s,lldp", ""},
		{sw + "-state routes=5m,loop-detection -state-max-routes 0", "routes=5m0s,loop-detection", ""},
		{sw + "-state interfaces,qos", "", "no area of state"},
		{sw + "-state lldp,lldp", "", "named twice"},
		{sw + "-state lldp=10ms", "", "at least 1s"},
		{sw + "-state lldp=soon", "", "not a duration"},
		{sw + "-state-timeout 0s", "", "-state-timeout must be positive"},
		{sw + "-state-detail-every -1", "", "-state-detail-every"},
		{sw + "-state-max-macs -1", "", "-state-max-macs"},
		{sw + "-state-max-routes -1", "", "-state-max-routes"},
		{"-config c", "none", ""},
		{"-config c -state lldp", "", "-state is for a switch"},
	}
	for _, c := range cases {
		var o options
		fs := targetFlags(&o)
		err := fs.Parse(strings.Fields(c.args))
		if err == nil {
			set := map[string]bool{}
			fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
			err = checkTarget(&o, set)
		}
		if c.err == "" && err != nil || c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)) {
			t.Errorf("parseFlags(t.Context(), %q) = %v; want %q", c.args, err, c.err)
		}
		if c.err == "" && o.state.String() != c.areas {
			t.Errorf("parseFlags(t.Context(), %q): areas %s; want %s", c.args, o.state.String(), c.areas)
		}
	}
}

// statePoll is the time between two reads of an area in the tests.
const statePoll = 30 * time.Millisecond

// stateGateway serves sw with every area of state read every statePoll,
// the gateway logging to log.
func stateGateway(t *testing.T, sw *sim.Switch, log *slog.Logger) gpb.GNMIClient {
	t.Helper()
	target := listen(t, sw, sim.SSHOptions{User: "admin", Password: "pw"})
	secrets := switchSecrets(t, "pw\n")
	areas := allAreas()
	for i := range areas {
		areas[i].interval = statePoll
	}
	return startLogged(t, options{
		places: kitaccess.Flags{Secrets: secrets},
		reach: reach.Flags{
			Target:         reach.Hop{Addr: target.Addr(), User: "admin", Password: switchPasswordKey, HostKey: authorizedKey(target.HostKey())},
			CommandTimeout: 5 * time.Second,
		},
		reread:       time.Hour,
		state:        areas,
		stateTimeout: 5 * time.Second,
		stateDetail:  1,
		stateMaxMACs: 100,
	}, nil, log)
}

func routerSwitch(t *testing.T) *sim.Switch {
	t.Helper()
	text, err := os.ReadFile(captureFile)
	if err != nil {
		t.Fatal(err)
	}
	return &sim.Switch{
		Hostname: "sw", RunningConfig: string(text), Grammar: fastiron.Grammar(), Image: conf.RouterImage, Notes: true,
		Ports: []string{"1/1/1", "1/1/2", "1/3/4", "1/3/5", "2/1/1", "2/1/2"},
		Oper: &sim.Oper{Model: "ICX6610-48", Stacks: true, Up: []string{"1/1/2"},
			MACs: []sim.MACEntry{{MAC: "0200.0000.0001", Port: "1/1/2", VLAN: 1242}},
			LLDP: []sim.LLDPNeighbor{{Port: "1/1/2", Name: "sw-exampleCo-a1", ChassisID: "0200.0000.0009", PortID: "1/1/7"}}},
	}
}

// getState returns the JSON of a path of state, once the area is loaded.
func getState(t *testing.T, c gpb.GNMIClient, path string) string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		resp, err := c.Get(t.Context(), &gpb.GetRequest{Path: []*gpb.Path{gnmitest.Path(path)}, Type: gpb.GetRequest_STATE, Encoding: gpb.Encoding_JSON_IETF})
		if err == nil {
			return string(resp.GetNotification()[0].GetUpdate()[0].GetVal().GetJsonIetfVal())
		}
		if c := status.Code(err); c != codes.Unavailable && c != codes.NotFound || time.Now().After(deadline) {
			t.Fatalf("Get %s: %v", path, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// recv returns the next notification of a subscription, nil for the end of
// the initial data.
func recv(t *testing.T, sub gpb.GNMI_SubscribeClient) *gpb.Notification {
	t.Helper()
	resp, err := sub.Recv()
	if err != nil {
		t.Fatalf("Recv: %v", err)
	}
	return resp.GetUpdate()
}

func subscribe(t *testing.T, c gpb.GNMIClient, list *gpb.SubscriptionList) gpb.GNMI_SubscribeClient {
	t.Helper()
	list.Encoding = gpb.Encoding_JSON_IETF
	sub, err := c.Subscribe(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := sub.Send(&gpb.SubscribeRequest{Request: &gpb.SubscribeRequest_Subscribe{Subscribe: list}}); err != nil {
		t.Fatal(err)
	}
	return sub
}

func subscription(path string, mode gpb.SubscriptionMode, sample time.Duration) *gpb.Subscription {
	return &gpb.Subscription{Path: gnmitest.Path(path), Mode: mode, SampleInterval: uint64(sample)}
}

// The gateway serves the operational state of a switch: Get of STATE data,
// and every mode of Subscribe.
func TestStateServed(t *testing.T) {
	sw := routerSwitch(t)
	c := stateGateway(t, sw, slog.New(slog.DiscardHandler))

	for path, want := range map[string]string{
		"/interfaces-oper/interface[name=1/1/2]/oper-state":                       `"up"`,
		"/interfaces-oper/interface[name=1/1/1]/oper-state":                       `"down"`,
		"/interfaces-oper/interface[name=1/3/5]/admin-state":                      `"down"`,
		"/interfaces-oper/interface[name=1/1/2]/lag-id":                           `2`,
		"/interfaces-oper/interface[name=1/3/5]/if-index":                         `133`,
		"/interfaces-oper/interface[name=ve1242]/type":                            `"ve"`,
		"/lldp-oper/interface[name=1/1/2]/neighbor[name=sw-exampleCo-a1]/port-id": `"1/1/7"`,
		"/mac-oper/entry[vlan=1242][mac=0200.0000.0001]/port":                     `["1/1/2"]`,
		"/hardware-oper/unit[id=2]/role":                                          `"standby"`,
		"/hardware-oper/cpu/busy-5-sec":                                           `1`,
		"/poe-oper":                                                               `{}`,
		"/ospf-oper":                                                              `{}`,
		"/stp-oper/vlan[id=1242]/protocol":                                        `"802.1W/D3"`,
		"/routes-oper/family[name=inet]/routes-total":                             `3`,
		"/system-oper/session[line=ssh-1]/own":                                    `true`,
		"/multicast-oper":                                                         `{}`,
	} {
		if got := getState(t, c, path); got != want {
			t.Errorf("%s = %s; want %s", path, got, want)
		}
	}

	// The AS of BGP is the one configured.
	if got, want := getState(t, c, "/bgp-oper/family[name=ipv4_unicast]/as"), get(t, c, "/fastiron/router/bgp/local-as"); got != want {
		t.Errorf("the AS of BGP is %s; configured is %s", got, want)
	}

	// The root: state without the configuration, and the reverse.
	members := func(typ gpb.GetRequest_DataType) []string {
		resp, err := c.Get(t.Context(), &gpb.GetRequest{Type: typ, Encoding: gpb.Encoding_JSON_IETF})
		if err != nil {
			t.Fatal(err)
		}
		var top map[string]json.RawMessage
		if err := json.Unmarshal(resp.GetNotification()[0].GetUpdate()[0].GetVal().GetJsonIetfVal(), &top); err != nil {
			t.Fatal(err)
		}
		var names []string
		for name := range top {
			names = append(names, name)
		}
		slices.Sort(names)
		return names
	}
	// PoE, OSPF, IGMP snooping and loop detection have nothing to tell on
	// this switch, and it has no neighbours.
	wantState := []string{"icx-bgp-oper:bgp-oper", "icx-gnmi-state:gateway", "icx-hardware-oper:hardware-oper",
		"icx-interfaces-oper:interfaces-oper", "icx-lldp-oper:lldp-oper", "icx-mac-oper:mac-oper",
		"icx-routes-oper:routes-oper", "icx-stp-oper:stp-oper", "icx-system-oper:system-oper", "icx-vlans-oper:vlans-oper"}
	if got := members(gpb.GetRequest_STATE); !slices.Equal(got, wantState) {
		t.Errorf("state at the root: %q", got)
	}
	if got := members(gpb.GetRequest_CONFIG); !slices.Equal(got, []string{"icx-fastiron:fastiron"}) {
		t.Errorf("configuration at the root: %q", got)
	}
	caps, err := c.Capabilities(t.Context(), &gpb.CapabilityRequest{})
	if err != nil {
		t.Fatal(err)
	}
	var models []string
	for _, m := range caps.GetSupportedModels() {
		models = append(models, m.GetName())
	}
	if !slices.Contains(models, "icx-interfaces-oper") || !slices.Contains(models, "icx-ospf-oper") || !slices.Contains(models, OwnModule().Name) || !slices.Contains(models, StatusModule().Name) || len(models) != 18 {
		t.Errorf("models %q", models)
	}

	t.Run("ONCE", func(t *testing.T) {
		sub := subscribe(t, c, &gpb.SubscriptionList{Mode: gpb.SubscriptionList_ONCE,
			Subscription: []*gpb.Subscription{{Path: gnmitest.Path("/hardware-oper/unit[id=1]/role")}}})
		if n := recv(t, sub); len(n.GetUpdate()) != 1 || string(n.GetUpdate()[0].GetVal().GetJsonIetfVal()) != `"active"` {
			t.Errorf("update %v", n)
		}
		if n := recv(t, sub); n != nil {
			t.Errorf("after the data: %v; want sync", n)
		}
	})

	t.Run("POLL", func(t *testing.T) {
		const packets = "/interfaces-oper/interface[name=1/1/2]/counters/rx-packets"
		sub := subscribe(t, c, &gpb.SubscriptionList{Mode: gpb.SubscriptionList_POLL,
			Subscription: []*gpb.Subscription{{Path: gnmitest.Path(packets)}}})
		value := func() int {
			n := recv(t, sub)
			if len(n.GetUpdate()) != 1 {
				t.Fatalf("update %v", n)
			}
			if n := recv(t, sub); n != nil {
				t.Fatalf("after the data: %v; want sync", n)
			}
			v, err := strconv.Atoi(strings.Trim(string(n.GetUpdate()[0].GetVal().GetJsonIetfVal()), `"`))
			if err != nil {
				t.Fatal(err)
			}
			return v
		}
		first := value()
		// The counters grow with every read of the switch.
		deadline := time.Now().Add(10 * time.Second)
		for {
			if err := sub.Send(&gpb.SubscribeRequest{Request: &gpb.SubscribeRequest_Poll{Poll: &gpb.Poll{}}}); err != nil {
				t.Fatal(err)
			}
			if value() > first {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("the counter does not grow")
			}
			time.Sleep(statePoll)
		}
	})

	t.Run("SAMPLE", func(t *testing.T) {
		sub := subscribe(t, c, &gpb.SubscriptionList{Mode: gpb.SubscriptionList_STREAM, Subscription: []*gpb.Subscription{
			subscription("/interfaces-oper/interface[name=1/1/2]/counters", gpb.SubscriptionMode_SAMPLE, time.Second)}})
		// A sample tells what was read last, which is what the sample
		// before told when no read ended between the two.
		var seen []string
		var stamps []int64
		for deadline := time.Now().Add(10 * time.Second); len(seen) < 2 || seen[len(seen)-1] == seen[0]; {
			if time.Now().After(deadline) {
				t.Fatalf("samples %q at %v: none tells of another read", seen, stamps)
			}
			n := recv(t, sub)
			if n == nil {
				continue
			}
			var counters map[string]string
			if err := json.Unmarshal(n.GetUpdate()[0].GetVal().GetJsonIetfVal(), &counters); err != nil {
				t.Fatal(err)
			}
			seen, stamps = append(seen, counters["icx-interfaces-oper:rx-bytes"]), append(stamps, n.GetTimestamp())
		}
		if last := len(seen) - 1; seen[0] == "" || stamps[last] <= stamps[0] {
			t.Errorf("samples %q at %v", seen, stamps)
		}
	})

	t.Run("ON_CHANGE", func(t *testing.T) {
		const port = "/interfaces-oper/interface[name=1/1/1]"
		sub := subscribe(t, c, &gpb.SubscriptionList{Mode: gpb.SubscriptionList_STREAM, Subscription: []*gpb.Subscription{
			subscription(port+"/oper-state", gpb.SubscriptionMode_ON_CHANGE, 0),
			subscription(port+"/duplex", gpb.SubscriptionMode_ON_CHANGE, 0)}})
		if got := gnmitest.Lines(recv(t, sub)); !slices.Equal(got, []string{port + `/oper-state "down"`}) {
			t.Errorf("initial data %q", got)
		}
		if n := recv(t, sub); n != nil {
			t.Errorf("after the data: %v; want sync", n)
		}
		// The link comes up and goes; the counters that change with every
		// read are not sent.
		sw.SetLink("1/1/1", true)
		if got := gnmitest.Lines(recv(t, sub)); !slices.Equal(got, []string{port + `/oper-state "up"`, port + `/duplex "full"`}) {
			t.Errorf("after the link came up: %q", got)
		}
		sw.SetLink("1/1/1", false)
		if got := gnmitest.Lines(recv(t, sub)); !slices.Equal(got, []string{port + `/oper-state "down"`, "delete " + port + "/duplex"}) {
			t.Errorf("after the link went down: %q", got)
		}
	})
}

// syncLog collects what the gateway logs.
type syncLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *syncLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *syncLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// A switch image knows no BGP and no OSPF: the areas are said once to be
// absent, asked once, and left out; the others are served.
func TestStateAreaRejected(t *testing.T) {
	text, err := os.ReadFile("../fastiron/testdata/icx6430-switch-image.conf")
	if err != nil {
		t.Fatal(err)
	}
	sw := &sim.Switch{
		Hostname: "sw", RunningConfig: string(text), Grammar: fastiron.Grammar(), Image: conf.SwitchImage,
		Ports: []string{"1/1/1", "1/1/2", "1/1/3"}, Oper: &sim.Oper{Model: "ICX6430-C12", Up: []string{"1/1/1"}},
	}
	var log syncLog
	c := stateGateway(t, sw, slog.New(slog.NewTextHandler(&log, nil)))
	for path, want := range map[string]string{
		"/interfaces-oper/interface[name=1/1/1]/oper-state": `"up"`,
		"/poe-oper/port[name=1/1/1]/oper-state":             `"on"`,
		"/bgp-oper":                                         `{}`,
		"/ospf-oper":                                        `{}`,
	} {
		if got := getState(t, c, path); got != want {
			t.Errorf("%s = %s; want %s", path, got, want)
		}
	}
	// Some reads of the other areas later, the two were asked once.
	first := getState(t, c, "/interfaces-oper/interface[name=1/1/1]/counters/rx-packets")
	for deadline := time.Now().Add(10 * time.Second); getState(t, c, "/interfaces-oper/interface[name=1/1/1]/counters/rx-packets") == first; {
		if time.Now().After(deadline) {
			t.Fatal("the interfaces are not read again")
		}
		time.Sleep(statePoll)
	}
	asked := map[string]int{}
	for _, cmd := range sw.Commands() {
		asked[cmd]++
	}
	if asked["show ip bgp summary"] != 1 || asked["show ip ospf neighbor"] != 1 || asked["show interfaces brief"] < 2 {
		t.Errorf("commands %v", asked)
	}
	if n := strings.Count(log.String(), "not on this switch"); n != 3 {
		t.Errorf("%d areas said to be absent; want 3:\n%s", n, log.String())
	}
	resp, err := c.Get(t.Context(), &gpb.GetRequest{Type: gpb.GetRequest_STATE, Encoding: gpb.Encoding_JSON_IETF})
	if err != nil {
		t.Fatal(err)
	}
	if root := string(resp.GetNotification()[0].GetUpdate()[0].GetVal().GetJsonIetfVal()); strings.Contains(root, "bgp-oper") || !strings.Contains(root, "poe-oper") {
		t.Errorf("state at the root: %s", root)
	}
}

// Sets go through while the state is read all the time, over a session of
// its own, and the state tells of what they changed.
func TestStateWhileSet(t *testing.T) {
	sw := routerSwitch(t)
	c := stateGateway(t, sw, slog.New(slog.DiscardHandler))
	const port = "/interfaces-oper/interface[name=1/1/1]"
	getState(t, c, port+"/oper-state")
	for i := range 5 {
		name := "uplink-" + strconv.Itoa(i)
		_, err := c.Set(t.Context(), &gpb.SetRequest{Update: []*gpb.Update{{
			Path: gnmitest.Path("/fastiron/interface/ethernet[port=1/1/1]/port-name"),
			Val:  &gpb.TypedValue{Value: &gpb.TypedValue_JsonIetfVal{JsonIetfVal: []byte(strconv.Quote(name))}},
		}}})
		if err != nil {
			t.Fatalf("Set %d: %v", i, err)
		}
		for deadline := time.Now().Add(10 * time.Second); getState(t, c, port+"/description") != strconv.Quote(name); {
			if time.Now().After(deadline) {
				t.Fatalf("the state does not tell of the name %s: %s", name, getState(t, c, port+"/description"))
			}
			time.Sleep(statePoll)
		}
	}
	// Every Set typed its line once, between the reads of the state.
	names := 0
	for _, l := range sw.Lines() {
		if strings.HasPrefix(l.Text, "port-name ") {
			names++
		}
	}
	if names != 5 {
		t.Errorf("%d port-name lines; want 5", names)
	}
}
