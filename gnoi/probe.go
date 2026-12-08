package gnoi

import (
	"context"
	"errors"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/openconfig/gnoi/types"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/uubk/icx-gnmi/conf"
	"github.com/uubk/icx-gnmi/session"
)

const (
	// probeLimit bounds the time a probe may take: it holds the session
	// for state, and the pollers wait for it.
	probeLimit = 5 * time.Minute
	// probeSlack is time a probe takes besides waiting for replies: to
	// resolve a name, and to print.
	probeSlack = 30 * time.Second
	// defaultInstance names the network instance without a VRF.
	defaultInstance = "default"
)

// probe is a command that waits on the network, and the time it may take.
type probe struct {
	command string
	timeout time.Duration
}

// run runs p on the target.
func run(ctx context.Context, t *Target, p probe) (string, error) {
	if t.Probe == nil {
		return "", status.Error(codes.FailedPrecondition, "probes run on the session for state, and the target reads no state")
	}
	text, err := t.Probe(ctx, p.command, p.timeout)
	switch {
	case ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded):
		return "", status.Errorf(codes.DeadlineExceeded, "the switch did not finish the probe within %v", p.timeout)
	case ctx.Err() != nil:
		return "", status.FromContextError(ctx.Err()).Err()
	case err != nil:
		if _, ok := status.FromError(err); ok {
			return "", err
		}
		return "", status.Errorf(codes.Unavailable, "%v", err)
	}
	return text, nil
}

// bounded is wait rounded up to a whole unit, as the switch counts it, and
// the time a probe that waits n times for it may take; an error when that
// is more than probeLimit. wait is positive.
func bounded(n int64, wait, unit time.Duration) (time.Duration, time.Duration, error) {
	if wait <= probeLimit {
		if r := wait % unit; r != 0 {
			wait += unit - r
		}
		if n <= int64((probeLimit-probeSlack)/wait) {
			return wait, probeSlack + time.Duration(n)*wait, nil
		}
	}
	return 0, 0, status.Errorf(codes.InvalidArgument, "%d waits of %v take longer than the %v a probe may", n, wait, probeLimit-probeSlack)
}

// hostRE is a host name with a domain: one without could read as a
// keyword of the command.
var hostRE = regexp.MustCompile(`^[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)*\.[A-Za-z][A-Za-z0-9-]*\.?$`)

// vrfRE is the name of a VRF, of at most 64 characters: a bound on what is
// typed, not a limit seen on a switch.
var vrfRE = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,64}$`)

// maxHostName is the length of the longest host name in DNS.
const maxHostName = 253

// located are the first words of a probe, the VRF of instance and the
// destination dest, an IPv4 address or a host name the switch resolves,
// and the words that name source after keyword. ping and traceroute of a
// switch image (an ICX6430 on 08.0.30u) take neither a VRF nor a source:
// ping prints its usage for either and waits with the line typed again,
// traceroute refuses them. A router image takes them as the command
// reference and the L3 guide name them, before and after the destination.
func located(img conf.Image, instance, dest, source, keyword string, l3 types.L3Protocol) (lead, src []string, err error) {
	if l3 == types.L3Protocol_IPV6 {
		return nil, nil, status.Error(codes.InvalidArgument, "IPv6 is not supported")
	}
	if instance != "" && !strings.EqualFold(instance, defaultInstance) {
		switch {
		case img != conf.RouterImage:
			return nil, nil, status.Errorf(codes.InvalidArgument, "the switch runs a %s image, which probes in its default network instance only, not in %q", img, instance)
		case !vrfRE.MatchString(instance):
			return nil, nil, status.Errorf(codes.InvalidArgument, "the network instance %q is no name of a VRF", instance)
		}
		lead = []string{"vrf", instance}
	}
	if v, err := conf.IPv4.Canonical(dest); err == nil {
		lead = append(lead, v)
	} else if len(dest) <= maxHostName && hostRE.MatchString(dest) {
		lead = append(lead, dest)
	} else {
		return nil, nil, status.Errorf(codes.InvalidArgument, "the destination %q is neither an IPv4 address nor a host name with a domain", dest)
	}
	if source == "" {
		return lead, nil, nil
	}
	if img != conf.RouterImage {
		return nil, nil, status.Errorf(codes.InvalidArgument, "the switch runs a %s image, which chooses the source address of a probe itself", img)
	}
	v, err := conf.IPv4.Canonical(source)
	if err != nil {
		return nil, nil, status.Errorf(codes.InvalidArgument, "the source %q is no IPv4 address", source)
	}
	return lead, []string{keyword, v}, nil
}

// unresolvedRE is what a probe prints for a destination the switch cannot
// resolve: "Ping Failed DNS: DNS query timed out...failed to resolve" (an
// ICX6430 on 08.0.30u), "Trace Route Failed DNS: ..." for traceroute.
var unresolvedRE = regexp.MustCompile(`(?m)Failed DNS: (.*)$`)

// unparsed is the error of a probe whose output text is not understood:
// NotFound for a destination the switch cannot resolve.
func unparsed(command, text string) error {
	if m := unresolvedRE.FindStringSubmatch(text); m != nil {
		return status.Errorf(codes.NotFound, "the switch cannot resolve the destination: %s", strings.TrimSpace(m[1]))
	}
	return status.Errorf(codes.Unknown, "%q: %v: %q", command, session.ErrUnknownOutput, strings.TrimSpace(text))
}

// atoi is the number of digits its regular expression matched; one too
// large for an int32 is the largest.
func atoi(digits string) int64 {
	n, err := strconv.ParseInt(digits, 10, 32)
	if err != nil {
		return math.MaxInt32
	}
	return n
}

// ms is a count of milliseconds in nanoseconds.
func ms(digits string) int64 { return atoi(digits) * int64(time.Millisecond) }
