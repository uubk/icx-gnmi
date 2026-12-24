package gnoi

import (
	"testing"
	"time"

	spb "github.com/openconfig/gnoi/system"
	"github.com/openconfig/gnoi/types"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
)

func TestTracerouteProbe(t *testing.T) {
	for _, c := range []struct {
		name    string
		img     conf.Image
		req     *spb.TracerouteRequest
		command string
		timeout time.Duration
	}{
		{"defaults", conf.SwitchImage, &spb.TracerouteRequest{Destination: "10.1.2.3"},
			"traceroute 10.1.2.3 minttl 1 maxttl 30 timeout 2", 5 * time.Minute},
		{"names looked up", conf.SwitchImage, &spb.TracerouteRequest{Destination: "10.1.2.3", MaxTtl: 2},
			"traceroute 10.1.2.3 minttl 1 maxttl 2 timeout 2", 52 * time.Second},
		{"everything", conf.SwitchImage, &spb.TracerouteRequest{Destination: "host.example.net", InitialTtl: 3, MaxTtl: 5,
			Wait: int64(1500 * time.Millisecond), DoNotResolve: true, DoNotLookupAsn: true, L4Protocol: spb.TracerouteRequest_UDP, NetworkInstance: "default"},
			"traceroute host.example.net numeric minttl 3 maxttl 5 timeout 2", 48 * time.Second},
		{"at the limit", conf.SwitchImage, &spb.TracerouteRequest{Destination: "10.1.2.3", MaxTtl: 45},
			"traceroute 10.1.2.3 minttl 1 maxttl 45 timeout 2", 5 * time.Minute},
		{"a router image", conf.RouterImage, &spb.TracerouteRequest{Destination: "10.1.2.3", Source: "10.0.0.1", MaxTtl: 2, DoNotResolve: true, NetworkInstance: "mgmt"},
			"traceroute vrf mgmt 10.1.2.3 numeric minttl 1 maxttl 2 timeout 2 source-ip 10.0.0.1", 42 * time.Second},
	} {
		p, err := tracerouteProbe(c.req, c.img)
		if err != nil || p.Command != c.command || p.Timeout != c.timeout {
			t.Errorf("%s: %q within %v, %v; want %q within %v", c.name, p.Command, p.Timeout, err, c.command, c.timeout)
		}
	}
}

func TestTracerouteProbeRefused(t *testing.T) {
	for name, req := range map[string]*spb.TracerouteRequest{
		"no destination":       {},
		"IPv6 asked":           {Destination: "10.1.2.3", L3Protocol: types.L3Protocol_IPV6},
		"a word after":         {Destination: "10.1.2.3 maxttl 1"},
		"forever":              {Destination: "10.1.2.3", MaxTtl: -1},
		"a TTL beyond":         {Destination: "10.1.2.3", MaxTtl: 256},
		"an initial TTL after": {Destination: "10.1.2.3", InitialTtl: 6, MaxTtl: 5},
		"a wait too long":      {Destination: "10.1.2.3", MaxTtl: 1, Wait: int64(121 * time.Second)},
		"a negative wait":      {Destination: "10.1.2.3", Wait: -1},
		"do not fragment":      {Destination: "10.1.2.3", DoNotFragment: true},
		"TCP":                  {Destination: "10.1.2.3", L4Protocol: spb.TracerouteRequest_TCP},
		"too long":             {Destination: "10.1.2.3", MaxTtl: 46},
		"a VRF with a blank":   {Destination: "10.1.2.3", NetworkInstance: "a b"},
		"an IPv6 source":       {Destination: "10.1.2.3", Source: "2001:db8::1"},
	} {
		for _, img := range []conf.Image{conf.AnyImage, conf.SwitchImage, conf.RouterImage} {
			if p, err := tracerouteProbe(req, img); status.Code(err) != codes.InvalidArgument {
				t.Errorf("%s on a %s image: %q, %v; want InvalidArgument", name, img, p.Command, err)
			}
		}
	}
	// What a router image takes and a switch image does not.
	for name, req := range map[string]*spb.TracerouteRequest{
		"a source": {Destination: "10.1.2.3", Source: "10.0.0.1"},
		"a VRF":    {Destination: "10.1.2.3", NetworkInstance: "mgmt"},
	} {
		for _, img := range []conf.Image{conf.AnyImage, conf.SwitchImage} {
			if p, err := tracerouteProbe(req, img); status.Code(err) != codes.InvalidArgument {
				t.Errorf("%s on a %s image: %q, %v; want InvalidArgument", name, img, p.Command, err)
			}
		}
	}
}

func TestParseTraceroute(t *testing.T) {
	const ms = int64(time.Millisecond)
	none := spb.TracerouteResponse_NONE
	for _, c := range []struct {
		name string
		text string
		want []*spb.TracerouteResponse
	}{
		{"stops at the destination", // an ICX6430 on 08.0.30u
			"\nType Control-c to abort\nTracing the route to IP node 10.0.0.53(10.0.0.53) from 1 to 30 hops\n\n" +
				"  1    *        1 ms   <1 ms gw.example.net [10.1.2.1] \n  2    <1 ms   <1 ms    2 ms dns.example.net [10.0.0.53] \n",
			[]*spb.TracerouteResponse{
				{DestinationName: "10.0.0.53", DestinationAddress: "10.0.0.53", Hops: 30},
				{Hop: 1, State: none},
				{Hop: 1, Address: "10.1.2.1", Name: "gw.example.net", Rtt: ms},
				{Hop: 1, Address: "10.1.2.1", Name: "gw.example.net"},
				{Hop: 2, Address: "10.0.0.53", Name: "dns.example.net"},
				{Hop: 2, Address: "10.0.0.53", Name: "dns.example.net"},
				{Hop: 2, Address: "10.0.0.53", Name: "dns.example.net", Rtt: 2 * ms},
			}},
		{"numeric", // an ICX6430 on 08.0.30u
			"Tracing the route to IP node 10.0.0.53(10.0.0.53) from 2 to 2 hops\n\n  2     1 ms   <1 ms   <1 ms 10.0.0.53 \n",
			[]*spb.TracerouteResponse{
				{DestinationName: "10.0.0.53", DestinationAddress: "10.0.0.53", Hops: 2},
				{Hop: 2, Address: "10.0.0.53", Rtt: ms}, {Hop: 2, Address: "10.0.0.53"}, {Hop: 2, Address: "10.0.0.53"},
			}},
		{"names", // an ICX6610 on 08.0.30, in a forum post
			"Type Control-c to abort\nTracing the route to IP node 8.8.8.8(8.8.8.8) from 1 to 30 hops\n\n" +
				"1    <1 ms   <1 ms   <1 ms er-6p [192.168.29.254]\n2     *       *       *     ?\n",
			[]*spb.TracerouteResponse{
				{DestinationName: "8.8.8.8", DestinationAddress: "8.8.8.8", Hops: 30},
				{Hop: 1, Address: "192.168.29.254", Name: "er-6p"},
				{Hop: 1, Address: "192.168.29.254", Name: "er-6p"},
				{Hop: 1, Address: "192.168.29.254", Name: "er-6p"},
				{Hop: 2, State: none}, {Hop: 2, State: none}, {Hop: 2, State: none},
			}},
		{"addresses", // the MLX diagnostic reference, its spacing as printed
			"Type Control-c to abort\nTracing the route to IP node (10.157.22.199) from 1 to 3 hops\n" +
				"1 * 20 ms<1 ms 10.20.96.1\n3 4 ms 12 ms 1 ms 10.157.22.199\n",
			[]*spb.TracerouteResponse{
				{DestinationAddress: "10.157.22.199", Hops: 3},
				{Hop: 1, State: none},
				{Hop: 1, Address: "10.20.96.1", Rtt: 20 * ms},
				{Hop: 1, Address: "10.20.96.1"},
				{Hop: 3, Address: "10.157.22.199", Rtt: 4 * ms},
				{Hop: 3, Address: "10.157.22.199", Rtt: 12 * ms},
				{Hop: 3, Address: "10.157.22.199", Rtt: ms},
			}},
		{"a hop not understood",
			"Tracing the route to IP node (10.1.2.3) from 1 to 2 hops\n1 1 ms * 10.0.0.1 2 ms 10.0.0.2\n2 3 ms 10.1.2.3\n",
			[]*spb.TracerouteResponse{
				{DestinationAddress: "10.1.2.3", Hops: 2},
				{Hop: 1, State: spb.TracerouteResponse_UNKNOWN, Rtt: ms},
				{Hop: 1, State: none},
				{Hop: 2, Address: "10.1.2.3", Rtt: 3 * ms},
			}},
	} {
		got, err := parseTraceroute(c.text)
		if err != nil || len(got) != len(c.want) {
			t.Errorf("%s: %v, %v; want %v", c.name, got, err, c.want)
			continue
		}
		for i := range got {
			if !proto.Equal(got[i], c.want[i]) {
				t.Errorf("%s: response %d is %v; want %v", c.name, i, got[i], c.want[i])
			}
		}
	}
	for text, want := range map[string]codes.Code{
		"Invalid input -> minttl 1\nType ? for a list\n": codes.Unknown,
		// an ICX6430 on 08.0.30u
		"Sending DNS Query to 10.0.0.53\nTrace Route Failed DNS: DNS query timed out...failed to resolve\n": codes.NotFound,
	} {
		if got, err := parseTraceroute(text); status.Code(err) != want {
			t.Errorf("%q: %v, %v; want %v", text, got, err, want)
		}
	}
}
