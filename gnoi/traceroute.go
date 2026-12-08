package gnoi

import (
	"net/netip"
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

// Traceroute as an ICX6430 on 08.0.30u takes it: "traceroute address
// [numeric] [minttl n] [maxttl n] [timeout s]", in this order and no other,
// unlike the order of the admin guide; a router image also "traceroute [vrf
// name] address ... [source-ip address]" (L3 guide), taken to keep that
// order. It sends tracerouteProbes to each TTL, waits up to its timeout for
// each, and stops at the destination.
const (
	tracerouteMinTTL  = 1
	tracerouteMaxTTL  = 30
	tracerouteTTLs    = 255
	tracerouteWait    = 2 * time.Second
	tracerouteMaxWait = 120 * time.Second
	tracerouteProbes  = 3
	// tracerouteLookup is the time given to look up the name of a hop.
	tracerouteLookup = 5 * time.Second
)

// Traceroute traces the route to a destination from the switch, over its
// session for state. The switch prints the hops when it is done; they are
// sent then, after a response that names the destination: one response
// for each probe of a hop.
func (y *system) Traceroute(req *spb.TracerouteRequest, stream spb.System_TracerouteServer) error {
	ctx := stream.Context()
	t := y.s.target
	p, err := tracerouteProbe(req, t.Switch.Image())
	if err != nil {
		return err
	}
	text, err := run(ctx, t, p)
	if err != nil {
		return err
	}
	resps, err := parseTraceroute(text)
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

// tracerouteProbe is the command of req to a switch that runs img.
func tracerouteProbe(req *spb.TracerouteRequest, img conf.Image) (probe, error) {
	first, last, wait := int64(req.GetInitialTtl()), int64(req.GetMaxTtl()), time.Duration(req.GetWait())
	if first == 0 {
		first = tracerouteMinTTL
	}
	if last == 0 {
		last = tracerouteMaxTTL
	}
	switch {
	case last < 0:
		return probe{}, status.Error(codes.InvalidArgument, "the switch traces up to a TTL: a max_ttl of -1 is not supported")
	case first > tracerouteTTLs || last > tracerouteTTLs || first > last:
		return probe{}, status.Errorf(codes.InvalidArgument, "TTLs from %d to %d; the switch sends 1 to %d", first, last, tracerouteTTLs)
	case wait < 0 || wait > tracerouteMaxWait:
		return probe{}, status.Errorf(codes.InvalidArgument, "a wait of %v; the switch waits up to %v", wait, tracerouteMaxWait)
	case req.GetDoNotFragment():
		return probe{}, status.Error(codes.InvalidArgument, "the switch does not set the do not fragment bit of a traceroute")
	case req.GetL4Protocol() == spb.TracerouteRequest_TCP:
		// The switch sends probes of its own kind; ICMP, the default of
		// the request, is taken for it, and so is UDP.
		return probe{}, status.Error(codes.InvalidArgument, "the switch does not trace with TCP")
	}
	if wait == 0 {
		wait = tracerouteWait
	}
	wait, timeout, err := bounded((last-first+1)*tracerouteProbes, wait, time.Second)
	if err != nil {
		return probe{}, err
	}
	words, src, err := located(img, req.GetNetworkInstance(), req.GetDestination(), req.GetSource(), "source-ip", req.GetL3Protocol())
	if err != nil {
		return probe{}, err
	}
	if req.GetDoNotResolve() {
		words = append(words, "numeric")
	} else {
		// The switch looks up the name of each hop: that takes what is
		// left up to probeLimit.
		timeout = min(timeout+time.Duration(last-first+1)*tracerouteLookup, probeLimit)
	}
	words = append(words, "minttl", strconv.FormatInt(first, 10), "maxttl", strconv.FormatInt(last, 10),
		"timeout", strconv.FormatInt(int64(wait/time.Second), 10))
	words = append(words, src...)
	return probe{command: session.CmdTraceroute + " " + strings.Join(words, " "), timeout: timeout}, nil
}

var (
	// tracingRE is the line traceroute starts with: "Tracing the route to
	// IP node 8.8.8.8(8.8.8.8) from 1 to 30 hops", a name before the
	// address in parentheses.
	tracingRE = regexp.MustCompile(`^Tracing the route to IP node (\S*?)\((\S+)\) from \d+ to (\d+) hops`)
	// hopRE is a hop: its TTL, the time of each probe, "*" for none, and
	// who answered, "?" for none: "1  <1 ms  <1 ms  <1 ms er-6p
	// [192.168.29.254]", "2  *  *  *  ?".
	hopRE = regexp.MustCompile(`^(\d+)\s+((?:(?:\*|<?\d+\s*ms)\s*)+)(.*)$`)
	// timeRE is the time of a probe in a hop.
	timeRE = regexp.MustCompile(`\*|(<?)(\d+)\s*ms`)
	// namedRE is who answered, by name and address.
	namedRE = regexp.MustCompile(`^(\S+)\s+\[(\S+)\]$`)
)

// parseTraceroute reads what traceroute prints as its responses: the
// destination, then one per probe of each hop. A probe quicker than a
// millisecond, "<1 ms", takes no time; one unanswered is in state NONE
// without an address.
func parseTraceroute(text string) ([]*spb.TracerouteResponse, error) {
	var resps []*spb.TracerouteResponse
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		if m := tracingRE.FindStringSubmatch(line); m != nil && resps == nil {
			resps = append(resps, &spb.TracerouteResponse{DestinationName: m[1], DestinationAddress: m[2], Hops: int32(atoi(m[3]))})
			continue
		}
		m := hopRE.FindStringSubmatch(line)
		if m == nil || resps == nil {
			continue
		}
		// A hop whose answer is not understood is UNKNOWN, and the rest of
		// the trace stands.
		name, addr, ok := answered(m[3])
		for _, tm := range timeRE.FindAllStringSubmatch(m[2], -1) {
			r := &spb.TracerouteResponse{Hop: int32(atoi(m[1])), State: spb.TracerouteResponse_NONE}
			if tm[0] != "*" {
				r.Address, r.Name, r.State = addr, name, spb.TracerouteResponse_DEFAULT
				if !ok {
					r.State = spb.TracerouteResponse_UNKNOWN
				}
				if tm[1] == "" {
					r.Rtt = ms(tm[2])
				}
			}
			resps = append(resps, r)
		}
	}
	if resps == nil {
		return nil, unknownTraceroute(text)
	}
	return resps, nil
}

// answered reads who answered a hop: "?" for none, an address, a name and
// its address in brackets, or a name alone.
func answered(text string) (name, addr string, ok bool) {
	if m := namedRE.FindStringSubmatch(text); m != nil {
		return m[1], m[2], true
	}
	switch {
	case text == "?":
		return "", "", true
	case text == "" || strings.ContainsAny(text, " \t"):
		return "", "", false
	}
	if _, err := netip.ParseAddr(text); err == nil {
		return "", text, true
	}
	return text, "", true
}

func unknownTraceroute(text string) error { return unparsed(session.CmdTraceroute, text) }
