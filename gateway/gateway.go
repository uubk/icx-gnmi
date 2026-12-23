// Package gateway is the icx-gnmi command: the gateway of gnxi-kit for
// FastIron switches.
package gateway

import (
	"flag"
	"fmt"
	"io"
	"sync"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	core "github.com/uubk/gnxi-kit/v2/cli/device"
	kit "github.com/uubk/gnxi-kit/v2/cli/gateway"
	kitgnsi "github.com/uubk/gnxi-kit/v2/cli/gnsi"
	"github.com/uubk/gnxi-kit/v2/cli/oper"
	"github.com/uubk/gnxi-kit/v2/metrics"

	"github.com/uubk/icx-gnmi/v2/device"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/gnoi"
	"github.com/uubk/icx-gnmi/v2/gnsi"
	"github.com/uubk/icx-gnmi/v2/state"
)

// Flags of one target that its areas of state take.
const (
	flagStateDetail  = "state-detail-every"
	flagStateMaxMACs = "state-max-macs"
	flagStateRoutes  = "state-max-routes"
)

// stampedVersion and stampedRevision are what a stamped Bazel build sets
// through x_defs, from bazel/workspace_status.sh.
var stampedVersion, stampedRevision string

// Kind is FastIron as the gateway serves it.
var Kind = sync.OnceValue(func() *kit.Kind {
	return &kit.Kind{
		Name:           "icx-gnmi",
		Prefix:         "icx",
		Organization:   fastiron.Organization,
		Build:          metrics.Build{Version: stampedVersion, Revision: stampedRevision},
		Grammar:        fastiron.Grammar,
		Module:         fastiron.YANGModule,
		Dialect:        fastiron.Dialect,
		Image:          fastiron.ImageOf,
		State:          stateFlags,
		Replies:        state.Replies,
		Accounts:       kitgnsi.Accounts{List: "username", Name: "name", Password: "password"},
		LoginPassword:  fastiron.LoginPassword,
		EnablePassword: fastiron.EnablePassword,
		ClearPassword:  fastiron.ClearPassword,
		Device:         newDevice,
	}
})

// stateFlags registers the flags of state.Options.
func stateFlags(fs *flag.FlagSet) func() ([]oper.Area, error) {
	var o state.Options
	fs.IntVar(&o.DetailEvery, flagStateDetail, state.DefaultDetailEvery, "read the counters of every port (\"show interfaces\") with every n-th read of the interfaces; 0 for never")
	fs.IntVar(&o.MaxMACs, flagStateMaxMACs, state.DefaultMaxMACs, "the most entries of the MAC address table that are served")
	fs.IntVar(&o.MaxRoutes, flagStateRoutes, state.DefaultMaxRoutes, "the most routes of one address family of one routing instance whose table is read; "+
		"above it only the count is served; 0 reads no table")
	return func() ([]oper.Area, error) {
		switch {
		case o.DetailEvery < 0:
			return nil, fmt.Errorf("-%s takes a number of reads, or 0 for never", flagStateDetail)
		case o.MaxMACs < 0:
			return nil, fmt.Errorf("-%s takes a number of entries", flagStateMaxMACs)
		case o.MaxRoutes < 0:
			return nil, fmt.Errorf("-%s takes a number of routes, or 0 to read no table", flagStateRoutes)
		}
		return state.Areas(o), nil
	}
}

func newDevice(root *conf.Node, o core.Options, upload kit.Upload) kit.Device {
	sw := device.New(root, device.Options{Options: o, Upload: upload})
	return kit.Device{
		Switch:   sw.Switch,
		Software: &gnoi.Software{Switch: sw},
		Probes:   gnoi.Probes{Switch: sw},
		Keys:     gnsi.Keys{Switch: sw},
		Copying:  sw.Installing,
	}
}

// Main runs the command until SIGINT or SIGTERM. Logs go to stderr.
func Main(args []string, stderr io.Writer) error { return kit.Main(Kind(), args, stderr) }
