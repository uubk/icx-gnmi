package gnoi

import (
	"regexp"
	"strconv"
	"strings"
	"time"

	spb "github.com/openconfig/gnoi/system"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/uubk/icx-gnmi/conf"
	"github.com/uubk/icx-gnmi/session"
)

// Ping as an ICX6430 on 08.0.30u takes it: "ping address [count n] [timeout
// ms] [size bytes] [no-fragment] [numeric]"; a router image also "ping [vrf
// name] address [source address] ..." (command reference, ping). It waits
// up to its timeout for each reply in turn.
const (
	// pingCount is a count of 0: the count gNOI calls typical. The
	// switch's own is 1.
	pingCount   = 5
	pingWait    = 5 * time.Second
	pingMaxSize = 10000
)

// Ping pings a destination from the switch, over its session for state.
// The switch prints its replies when it is done; they are sent then, each
// as a response, and the summary after them.
func (y *system) Ping(req *spb.PingRequest, stream spb.System_PingServer) error {
	ctx := stream.Context()
	t := y.s.target
	p, count, err := pingProbe(req, t.Switch.Image())
	if err != nil {
		return err
	}
	text, err := run(ctx, t, p)
	if err != nil {
		return err
	}
	resps, err := parsePing(text, count)
	if err != nil {
		return err
	}
	for _, r := range resps {
		if err := stream.Send(r); err != nil {
			return err
		}
	}
	return nil
}

// pingProbe is the command of req to a switch that runs img, and the count
// of packets it sends.
func pingProbe(req *spb.PingRequest, img conf.Image) (probe, int32, error) {
	count, wait := req.GetCount(), time.Duration(req.GetWait())
	switch {
	case count < 0:
		return probe{}, 0, status.Error(codes.InvalidArgument, "the switch pings a count of packets: a count of -1 is not supported")
	case req.GetInterval() != 0:
		return probe{}, 0, status.Error(codes.InvalidArgument, "the switch sends each packet once the one before is answered: an interval is not supported")
	case wait < 0:
		return probe{}, 0, status.Errorf(codes.InvalidArgument, "a wait of %v", wait)
	case req.GetSize() < 0 || req.GetSize() > pingMaxSize:
		return probe{}, 0, status.Errorf(codes.InvalidArgument, "a size of %d bytes; the switch sends 0 to %d", req.GetSize(), pingMaxSize)
	}
	if count == 0 {
		count = pingCount
	}
	if wait == 0 {
		wait = pingWait
	}
	wait, timeout, err := bounded(int64(count), wait, time.Millisecond)
	if err != nil {
		return probe{}, 0, err
	}
	words, src, err := located(img, req.GetNetworkInstance(), req.GetDestination(), req.GetSource(), "source", req.GetL3Protocol())
	if err != nil {
		return probe{}, 0, err
	}
	words = append(append(words, src...), "count", strconv.Itoa(int(count)), "timeout", strconv.FormatInt(wait.Milliseconds(), 10))
	if req.GetSize() > 0 {
		words = append(words, "size", strconv.Itoa(int(req.GetSize())))
	}
	if req.GetDoNotFragment() {
		words = append(words, "no-fragment")
	}
	if req.GetDoNotResolve() {
		words = append(words, "numeric")
	}
	return probe{command: session.CmdPing + " " + strings.Join(words, " "), timeout: timeout}, count, nil
}

var (
	// replyRE is a reply ping prints: "Reply from 10.31.248.12    :
	// bytes=16 time=33ms TTL=63", "time<1ms" for a quick one.
	replyRE = regexp.MustCompile(`^Reply from (\S+)\s*: bytes=(\d+) time([=<])(\d+) ?ms TTL=(\d+)`)
	// successRE is the summary of a ping with replies: "Success rate is
	// 100 percent (1/1), round-trip min/avg/max=33/33/33 ms."
	successRE = regexp.MustCompile(`^Success rate is \d+ percent \((\d+)/(\d+)\)(?:, round-trip min/avg/max=(\d+)/(\d+)/(\d+) ms)?`)
	// noReplyRE is the summary of a ping without one.
	noReplyRE = regexp.MustCompile(`^No reply from remote host`)
	// selfRE is all a ping of an address of the switch's own prints: it
	// sends nothing and takes every packet as answered.
	selfRE = regexp.MustCompile(`^Ping self done`)
)

// parsePing reads what ping prints, a ping of count packets, as its
// responses: one per reply, then the summary. A reply quicker than a
// millisecond, which the switch prints as "<1ms", takes no time.
func parsePing(text string, count int32) ([]*spb.PingResponse, error) {
	var resps []*spb.PingResponse
	for line := range strings.Lines(text) {
		// With no-fragment the switch ends the line before the first reply
		// with ", no fragment" on the next.
		line = strings.TrimPrefix(strings.TrimSpace(line), ", no fragment")
		if m := replyRE.FindStringSubmatch(line); m != nil {
			r := &spb.PingResponse{Source: m[1], Bytes: int32(atoi(m[2])), Ttl: int32(atoi(m[5]))}
			if m[3] == "=" {
				r.Time = ms(m[4])
			}
			resps = append(resps, r)
			continue
		}
		if m := successRE.FindStringSubmatch(line); m != nil {
			sum := &spb.PingResponse{Received: int32(atoi(m[1])), Sent: int32(atoi(m[2]))}
			if m[3] != "" {
				sum.MinTime, sum.AvgTime, sum.MaxTime = ms(m[3]), ms(m[4]), ms(m[5])
			}
			return append(resps, sum), nil
		}
		if noReplyRE.MatchString(line) {
			return append(resps, &spb.PingResponse{Sent: count}), nil
		}
		if selfRE.MatchString(line) {
			return []*spb.PingResponse{{Sent: count, Received: count}}, nil
		}
	}
	return nil, unparsed(session.CmdPing, text)
}
