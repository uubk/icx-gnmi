package gateway

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/netip"
	"time"

	kitaccess "github.com/uubk/gnxi-kit/access"
	"github.com/uubk/gnxi-kit/metrics"
	"github.com/uubk/gnxi-kit/store"
	"github.com/uubk/icx-gnmi/reach"
	"github.com/uubk/icx-gnmi/session"
	"github.com/uubk/icx-gnmi/state"
)

// options holds process settings or the resolved members of one target.
type options struct {
	// places are where the gateway keeps its TLS, its secrets and its
	// settings, and at are those.
	places kitaccess.Flags
	at     kitaccess.Places
	// gatewayAt is gateway.json in the settings store.
	gatewayAt store.Value
	targets   []options
	name      string

	doc  targetsDoc
	read []byte
	// hostKeys are the host keys kept of the switches whose key the
	// targets file names none of.
	hostKeys *hostKeys

	// metricsListen is where the metrics are served over HTTP; empty for
	// nowhere.
	metricsListen string

	// A configuration file.
	config string
	poll   time.Duration

	// A switch.
	reach         reach.Flags
	reread        time.Duration
	save          bool
	guard         time.Duration
	syslogListen  string
	syslogSenders reach.List
	record        string

	// state names the areas of operational state to read; none reads no
	// state.
	state        stateAreas
	statePoll    time.Duration
	stateTimeout time.Duration
	// stateDetail, stateMaxMACs and stateMaxRoutes are state.Options.
	stateDetail    int
	stateMaxMACs   int
	stateMaxRoutes int
}

// Flag names that the checks refer to.
const (
	flagName   = "name"
	flagConfig = "config"
	flagPoll   = "poll"

	flagSyslogListen = "syslog-listen"
	flagSyslogSender = "syslog-sender"
	flagSave         = "save"
	flagReread       = "reread"
	flagGuard        = "reload-guard"
	flagRecord       = "record"

	flagState        = "state"
	flagStatePoll    = "state-poll"
	flagStateTimeout = "state-timeout"
	flagStateDetail  = "state-detail-every"
	flagStateMaxMACs = "state-max-macs"
	flagStateRoutes  = "state-max-routes"
)

func parseFlags(ctx context.Context, args []string, stderr io.Writer) (options, error) {
	o := options{}
	fs := newFlagSet(&o, stderr)
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if fs.NArg() > 0 {
		return o, fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	var err error
	if o.at, err = o.places.Open(); err != nil {
		return o, err
	}
	if err := checkAccess(o); err != nil {
		return o, err
	}
	o.gatewayAt = store.Value{Store: o.at.Settings, Name: gatewayKey}
	o.hostKeys = &hostKeys{keys: map[string]string{}}
	err = o.loadTargets(ctx)
	return o, err
}

// newFlagSet returns the flags of the command, which set o.
func newFlagSet(o *options, stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet("icx-gnmi", flag.ContinueOnError)
	fs.SetOutput(stderr)
	o.places.Register(fs, "device passwords and gNSI credentials. "+credentialsUsage, "the required "+gatewayKey+" file containing gateway defaults and named targets")
	fs.StringVar(&o.metricsListen, metrics.FlagListen, "", metrics.ListenUsage)
	fs.StringVar(&o.syslogListen, flagSyslogListen, "", "take syslog messages over UDP at this host:port")
	return fs
}

func targetFlags(o *options) *flag.FlagSet {
	fs := flag.NewFlagSet("target", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&o.name, flagName, "", "the name of the target")
	fs.StringVar(&o.config, flagConfig, "", "serve this file with the configuration as the switch prints it, read-only")
	fs.DurationVar(&o.poll, flagPoll, 2*time.Second, "with -config: how often to check the file for changes")

	o.reach.Register(fs, "serve the switch at this host[:port] over SSH")
	fs.DurationVar(&o.reread, flagReread, 5*time.Minute, "how often to read the configuration of the switch again")
	fs.BoolVar(&o.save, flagSave, false, "required with -switch: true runs \"write memory\" after each Set the switch holds; "+
		"false leaves saving to the operator, and a reload then boots a configuration without the changes since the last save")
	fs.DurationVar(&o.guard, flagGuard, 0, "schedule a reload this long (whole minutes) before each Set and cancel it once the switch holds the change "+
		"or is back where it was, so that a switch the gateway loses reboots into its saved configuration; 0 for none")
	fs.Var(&o.syslogSenders, flagSyslogSender, "with -syslog-listen: the addresses the switch sends syslog messages from, comma-separated, which no other switch sends from; empty for those of -switch")
	fs.StringVar(&o.record, flagRecord, "", "record every byte exchanged with the switch, with its timing, to numbered transcript files in this directory")

	o.state = allAreas()
	fs.Var(&o.state, flagState, "the areas of operational state to read from the switch over a session of their own, comma-separated, "+
		"each with its interval where it is not to be the default, as in interfaces=30s,lldp: "+stateUsage()+"; all for all of them, none for no state")
	fs.DurationVar(&o.statePoll, flagStatePoll, 0, "how often to read each area of state whose interval -state does not give; 0 for the area's own interval")
	fs.DurationVar(&o.stateTimeout, flagStateTimeout, time.Minute, "how long one show command of the state may take")
	fs.IntVar(&o.stateDetail, flagStateDetail, state.DefaultDetailEvery, "read the counters of every port (\"show interfaces\") with every n-th read of the interfaces; 0 for never")
	fs.IntVar(&o.stateMaxMACs, flagStateMaxMACs, state.DefaultMaxMACs, "the most entries of the MAC address table that are served")
	fs.IntVar(&o.stateMaxRoutes, flagStateRoutes, state.DefaultMaxRoutes, "the most routes of one address family of one routing instance whose table is read; "+
		"above it only the count is served; 0 reads no table")

	return fs
}

// checkTarget checks the flags of one target; set holds the names of those
// given.
func checkTarget(o *options, set map[string]bool) error {
	switch {
	case o.config != "" && o.reach.Target.Addr != "":
		return errors.New("-config and -switch exclude each other: serve a file or a switch")
	case o.config != "":
		o.state = nil
		return checkFile(*o, set)
	case o.reach.Target.Addr != "":
		return checkSwitch(*o, set)
	}
	return errors.New("config or switch is required")
}

// checkFile refuses the flags of a switch with -config.
func checkFile(o options, set map[string]bool) error {
	if o.poll <= 0 {
		return errors.New("-poll must be positive")
	}
	for name := range set {
		if name != flagConfig && name != flagPoll && name != flagName {
			return fmt.Errorf("-%s is for a switch; -config serves a file", name)
		}
	}
	return nil
}

func checkSwitch(o options, set map[string]bool) error {
	switch {
	case set[flagPoll]:
		return errors.New("-poll is for -config; -reread sets how often the switch is read")
	case o.reread <= 0:
		return errors.New("-reread must be positive")
	case o.guard < 0 || o.guard%time.Minute != 0 || o.guard > session.MaxReload:
		return fmt.Errorf("-reload-guard must be whole minutes, at most %v", session.MaxReload)
	case o.statePoll < 0 || o.statePoll > 0 && o.statePoll < minStateInterval:
		return fmt.Errorf("-%s must be at least %v, or 0 for the interval of each area", flagStatePoll, minStateInterval)
	}
	if err := checkSyslog(o); err != nil {
		return err
	}
	switch {
	case o.stateTimeout <= 0:
		return fmt.Errorf("-%s must be positive", flagStateTimeout)
	case o.stateDetail < 0:
		return fmt.Errorf("-%s takes a number of reads, or 0 for never", flagStateDetail)
	case o.stateMaxMACs < 0:
		return fmt.Errorf("-%s takes a number of entries", flagStateMaxMACs)
	case o.stateMaxRoutes < 0:
		return fmt.Errorf("-%s takes a number of routes, or 0 to read no table", flagStateRoutes)
	}
	if o.reach.Target.Password == "" {
		return fmt.Errorf("switch needs %s in -secrets", passwordKey("password", o.name))
	}
	if o.reach.Jump.Addr != "" && o.reach.Jump.Password == "" {
		return fmt.Errorf("jump needs %s in -secrets", passwordKey("jump-password", o.name))
	}
	if err := o.reach.Check(set); err != nil {
		return err
	}
	if !set[flagSave] {
		return fmt.Errorf("-%s is required with -switch: -%[1]s=false leaves write memory to the operator, -%[1]s=true runs it after each Set", flagSave)
	}
	return nil
}

func checkSyslog(o options) error {
	if len(o.syslogSenders) > 0 && o.syslogListen == "" {
		return fmt.Errorf("-%s needs -%s", flagSyslogSender, flagSyslogListen)
	}
	for _, a := range o.syslogSenders {
		if _, err := netip.ParseAddr(a); err != nil {
			return fmt.Errorf("-%s: %w", flagSyslogSender, err)
		}
	}
	return nil
}
