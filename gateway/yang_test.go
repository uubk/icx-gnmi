package gateway

import (
	"testing"

	"github.com/uubk/gnxi-kit/v2/cli/gateway/gatewaytest"
)

// The committed YANG modules are what the gateway generates.
func TestYANGCurrent(t *testing.T) {
	gatewaytest.YANGCurrent(t, Kind(), "../yang")
}
