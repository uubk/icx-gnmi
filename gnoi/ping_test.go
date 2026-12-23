package gnoi

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	spb "github.com/openconfig/gnoi/system"
	"github.com/openconfig/gnoi/types"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
)

func TestPingProbe(t *testing.T) {
	for _, c := range []struct {
		name    string
		img     conf.Image
		req     *spb.PingRequest
		command string
		timeout time.Duration
	}{
		{"defaults", conf.SwitchImage, &spb.PingRequest{Destination: "10.1.2.3"},
			"ping 10.1.2.3 count 5 timeout 5000", 55 * time.Second},
		{"everything", conf.SwitchImage, &spb.PingRequest{Destination: "host.example.net", Count: 3, Wait: int64(1500 * time.Microsecond),
			Size: 1400, DoNotFragment: true, DoNotResolve: true},
			"ping host.example.net count 3 timeout 2 size 1400 no-fragment numeric", 30*time.Second + 6*time.Millisecond},
		{"the default instance", conf.SwitchImage, &spb.PingRequest{Destination: "10.1.2.3", Count: 1, Wait: int64(time.Second), NetworkInstance: "DEFAULT"},
			"ping 10.1.2.3 count 1 timeout 1000", 31 * time.Second},
		{"at the limit", conf.SwitchImage, &spb.PingRequest{Destination: "10.1.2.3", Count: 270, Wait: int64(time.Second)},
			"ping 10.1.2.3 count 270 timeout 1000", 5 * time.Minute},
		{"a router image", conf.RouterImage, &spb.PingRequest{Destination: "10.1.2.3", Source: "10.0.0.1", Count: 1, NetworkInstance: "mgmt"},
			"ping vrf mgmt 10.1.2.3 source 10.0.0.1 count 1 timeout 5000", 35 * time.Second},
	} {
		p, _, err := pingProbe(c.req, c.img)
		if err != nil || p.command != c.command || p.timeout != c.timeout {
			t.Errorf("%s: %q within %v, %v; want %q within %v", c.name, p.command, p.timeout, err, c.command, c.timeout)
		}
	}
}

func TestPingProbeRefused(t *testing.T) {
	for name, req := range map[string]*spb.PingRequest{
		"no destination":     {},
		"IPv6":               {Destination: "2001:db8::1"},
		"IPv6 asked":         {Destination: "10.1.2.3", L3Protocol: types.L3Protocol_IPV6},
		"a bare host name":   {Destination: "vrf"},
		"a word after":       {Destination: "10.1.2.3 count 1"},
		"a typed control":    {Destination: "host.example.net\x15"},
		"a VRF with a blank": {Destination: "10.1.2.3", NetworkInstance: "a b"},
		"a long host name":   {Destination: strings.Repeat("a", 250) + ".example"},
		"a long VRF":         {Destination: "10.1.2.3", NetworkInstance: strings.Repeat("v", 65)},
		"an IPv6 source":     {Destination: "10.1.2.3", Source: "2001:db8::1"},
		"forever":            {Destination: "10.1.2.3", Count: -1},
		"an interval":        {Destination: "10.1.2.3", Interval: int64(time.Second)},
		"a flood":            {Destination: "10.1.2.3", Interval: -1},
		"a negative wait":    {Destination: "10.1.2.3", Wait: -1},
		"too large":          {Destination: "10.1.2.3", Size: 10001},
		"too long":           {Destination: "10.1.2.3", Count: 271, Wait: int64(time.Second)},
		"a wait too long":    {Destination: "10.1.2.3", Count: 1, Wait: 1 << 62},
	} {
		for _, img := range []conf.Image{conf.AnyImage, conf.SwitchImage, conf.RouterImage} {
			if p, _, err := pingProbe(req, img); status.Code(err) != codes.InvalidArgument {
				t.Errorf("%s on a %s image: %q, %v; want InvalidArgument", name, img, p.command, err)
			}
		}
	}
	// What a router image takes and a switch image does not.
	for name, req := range map[string]*spb.PingRequest{
		"a source": {Destination: "10.1.2.3", Source: "10.0.0.1"},
		"a VRF":    {Destination: "10.1.2.3", NetworkInstance: "mgmt"},
	} {
		for _, img := range []conf.Image{conf.AnyImage, conf.SwitchImage} {
			if p, _, err := pingProbe(req, img); status.Code(err) != codes.InvalidArgument {
				t.Errorf("%s on a %s image: %q, %v; want InvalidArgument", name, img, p.command, err)
			}
		}
	}
}

func TestParsePing(t *testing.T) {
	const ms = int64(time.Millisecond)
	for _, c := range []struct {
		name string
		text string
		want []*spb.PingResponse
	}{
		{"one reply", // command reference, ping
			"Sending 1, 16-byte ICMP Echo to 10.31.248.12, timeout 5000 msec, TTL 64\nType Control-c to abort\n" +
				"Reply from 10.31.248.12    : bytes=16 time=33ms TTL=63\n" +
				"Success rate is 100 percent (1/1), round-trip min/avg/max=33/33/33 ms.\n",
			[]*spb.PingResponse{
				{Source: "10.31.248.12", Time: 33 * ms, Bytes: 16, Ttl: 63},
				{Sent: 1, Received: 1, MinTime: 33 * ms, AvgTime: 33 * ms, MaxTime: 33 * ms},
			}},
		{"some lost",
			"Sending 3, 16-byte ICMP Echo to 10.1.2.3, timeout 5000 msec, TTL 64\nType Control-c to abort\n" +
				"Reply from 10.1.2.3        : bytes=16 time<1ms TTL=64\nRequest timed out.\n" +
				"Reply from 10.1.2.3        : bytes=16 time=2ms TTL=64\n" +
				"Success rate is 66 percent (2/3), round-trip min/avg/max=0/1/2 ms.\n",
			[]*spb.PingResponse{
				{Source: "10.1.2.3", Bytes: 16, Ttl: 64},
				{Source: "10.1.2.3", Time: 2 * ms, Bytes: 16, Ttl: 64},
				{Sent: 3, Received: 2, AvgTime: ms, MaxTime: 2 * ms},
			}},
		{"no fragment", // an ICX6430 on 08.0.30u
			"Sending 2, 100-byte ICMP Echo to 10.1.2.3, timeout 1000 msec, TTL 64\n, no fragmentReply from 10.1.2.3     : bytes=100 time=2ms TTL=64\n" +
				"Reply from 10.1.2.3     : bytes=100 time=1ms TTL=64\nSuccess rate is 100 percent (2/2), round-trip min/avg/max=1/1/2 ms.\n",
			[]*spb.PingResponse{
				{Source: "10.1.2.3", Time: 2 * ms, Bytes: 100, Ttl: 64},
				{Source: "10.1.2.3", Time: ms, Bytes: 100, Ttl: 64},
				{Sent: 2, Received: 2, MinTime: ms, AvgTime: ms, MaxTime: 2 * ms},
			}},
		{"no reply", // an ICX6430 on 08.0.30u
			"Sending 1, 16-byte ICMP Echo to 8.8.8.8, timeout 5000 msec, TTL 64\nType Control-c to abort\nRequest timed out.\nNo reply from remote host.\n",
			[]*spb.PingResponse{{Sent: 4}}},
		{"own address", // an ICX6430 on 08.0.30u
			"Ping self done.\n",
			[]*spb.PingResponse{{Sent: 4, Received: 4}}},
	} {
		got, err := parsePing(c.text, 4)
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
		"Invalid input -> 10.1.2.3x\nType ? for a list\n": codes.Unknown,
		// an ICX6430 on 08.0.30u
		"Sending DNS Query to 10.0.0.53\nPing Failed DNS: DNS query timed out...failed to resolve\n": codes.NotFound,
	} {
		if _, err := parsePing(text, 1); status.Code(err) != want {
			t.Errorf("%q: %v; want %v", text, err, want)
		}
	}
}

// A probe the switch does not finish in its time is DeadlineExceeded; one
// whose client goes away is Canceled.
func TestRunTimeout(t *testing.T) {
	timedOut := &Target{Probe: func(context.Context, string, time.Duration) (string, error) {
		return "", fmt.Errorf("%q: %w", "ping 10.1.2.3", context.DeadlineExceeded)
	}}
	if _, err := run(t.Context(), timedOut, probe{command: "ping 10.1.2.3", timeout: time.Second}); status.Code(err) != codes.DeadlineExceeded {
		t.Errorf("a probe that timed out: %v; want DeadlineExceeded", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := run(ctx, timedOut, probe{command: "ping 10.1.2.3", timeout: time.Second}); status.Code(err) != codes.Canceled {
		t.Errorf("a probe whose client went away: %v; want Canceled", err)
	}
}
