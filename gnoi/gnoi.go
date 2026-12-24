// Package gnoi is what gNOI does on a FastIron switch beside restarting
// it: OS replaces its software with what device.Switch does on its CLI, and
// Ping and Traceroute of System probe from it.
package gnoi

import (
	"context"
	"slices"
	"strings"
	"sync/atomic"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/uubk/icx-gnmi/v2/device"
)

// Metadata keys of a call.
const (
	// AcknowledgeKey holds what a call of OS acknowledges, each a
	// device.Ack, several in one value with commas or in several values:
	// "boot-code" to have boot code written, "poe-firmware" for PoE
	// firmware, "image-kind" for a router image in place of a switch image
	// or the reverse, "release" for an image of another release.
	AcknowledgeKey = "x-gnoi-acknowledge"
	// UnitKey names the stack unit PoE firmware is installed in.
	UnitKey = "x-gnoi-stack-unit"
)

// Software is gNOI OS on the switch.
type Software struct {
	Switch *device.Switch
	// installing tells that an Install runs, from before it takes the file
	// until it ends, so that a second one is refused before its file is
	// held in memory.
	installing atomic.Bool
}

// Probes are the ping and the traceroute of the switch.
type Probes struct {
	Switch *device.Switch
}

// acknowledged are the acknowledgements the call of ctx states. One the
// gateway does not know is refused: it may be a misspelt one.
func acknowledged(ctx context.Context) ([]device.Ack, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	var out []device.Ack
	for _, value := range md.Get(AcknowledgeKey) {
		for word := range strings.SplitSeq(value, ",") {
			ack := device.Ack(strings.TrimSpace(word))
			if !slices.Contains(device.Acks(), ack) {
				return nil, status.Errorf(codes.InvalidArgument, "the metadata %s acknowledges %q; what can be acknowledged is %v", AcknowledgeKey, word, device.Acks())
			}
			out = append(out, ack)
		}
	}
	return out, nil
}
