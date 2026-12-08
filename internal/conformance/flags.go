package conformance

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/uubk/icx-gnmi/conf"
	"github.com/uubk/icx-gnmi/fastiron"
	"github.com/uubk/icx-gnmi/reach"
	"github.com/uubk/icx-gnmi/session"
)

// settings are what a run does; the report keeps them, so that a resumed
// or replayed run does the same.
type settings struct {
	Switch string `json:"switch"`
	// Serial is the device of the switch's console, where the session runs
	// over it: then it depends on no address, and is the only one.
	Serial string `json:"serial,omitempty"`
	// Addresses are those of the switch the session reaches; Peers those
	// the switch sees it come from.
	Addresses []string `json:"mgmt_addresses"`
	Peers     []string `json:"mgmt_peers"`
	TestPorts []string `json:"test_ports,omitempty"`
	// SessionVLANPorts lets a test port be a member of a VLAN that carries
	// the session.
	SessionVLANPorts bool          `json:"session_vlan_ports,omitempty"`
	Guard            time.Duration `json:"reload_guard"`
	Allow            []string      `json:"allow,omitempty"`
	// Exclude are grammar paths the operator excludes on top of the
	// derived exclusions.
	Exclude []string  `json:"exclude,omitempty"`
	Select  selection `json:"select"`
	// Algorithms are the SSH algorithms offered, empty for the defaults.
	Algorithms string `json:"ssh_algorithms,omitempty"`
}

type options struct {
	reach   reach.Flags
	set     settings
	lab     bool
	out     string
	resume  bool
	restore bool
	dryRun  bool
	compare string
	// preview plays the selected checks on a fake switch that holds the
	// starting configuration before the run, to tell what they change.
	preview bool
	// pause is how long the uptime check waits between its two reads.
	pause time.Duration
	// unitDone, when set, is called after each unit, once the switch is
	// back at the starting configuration.
	unitDone func(id string)
	// root is the grammar, fastiron's where nil.
	root *conf.Node
	// planOnly stops the run where the plan from what the switch prints
	// does not take it back after a unit, before the replay, the removal
	// forms and retyping: on a fake switch that follows the model, a unit
	// that needs them has a way back the model cannot plan.
	planOnly bool
	// skip gives units, by ID, a reason not to run.
	skip map[string]string
	// scratch tells that out is thrown away after the run: the report is
	// saved at the end only, not after each unit.
	scratch bool
	// stopBefore ends the run before the first unit whose ID matches one
	// of these patterns.
	stopBefore []string
	// skipHeld are run directories whose held checks a unit with the same
	// expectations takes instead of running.
	skipHeld []string
	// merge are run directories to merge into one report in out.
	merge []string
}

const defaultGuard = 30 * time.Minute

// stagesHelp ends the usage text.
const stagesHelp = `
Over the console (-serial) the session depends on no address: -mgmt-peer
is not given, and the exclusions that protect a session over the network
are lifted; one session is all there is, so the checks that need a second
are not run.

A first run on a switch in use goes in stages, the least invasive first,
each with an -out directory of its own and the same connection flags,
-mgmt-peer and -test-ports:
  1. -dry-run: reads the switch and changes nothing; lists the checks, and
     what of the starting configuration they change, played first on a fake
     switch that holds it.
  2. -lab-switch -select known/reload-after: schedules the guard reload,
     reads it back with "show reload", cancels it and reads that back, with
     no line of configuration typed.
  3. -lab-switch -kind known -new-only: the named checks of how the CLI
     answers: errors, prompts, echo, secrets, the uptime.
  4. -lab-switch -kind node -path /interface/ethernet -new-only: the lines
     of the test ports.
  5. -lab-switch -kind node -path /vlan -new-only: new VLANs, the test
     ports their members.
  6. -lab-switch -kind node -new-only; then without -new-only, once the
     list of step 1 is acceptable, a few paths at a time (-path), with
     -exclude naming what is not to be touched; -risky last of all.
Every check ends with the switch back at its starting configuration; the
run stops, with the guard reload left pending, where it cannot get back or
where a unit changed an excluded object, which the report names.
A rerun after a change of the grammar takes -skip-held with the earlier
run directories, and runs only the units whose expectations changed or
that did not hold; -merge makes one report of all of them.
`

// uptimePause lets the uptime a switch prints, in whole seconds, grow.
const uptimePause = time.Second + 100*time.Millisecond

func parseFlags(args []string, stderr io.Writer) (options, error) {
	o := options{pause: uptimePause}
	var addrs, peers, ports, allow, exclude, patterns, paths, evidence, kinds, stopBefore, skipHeld, mergeDirs reach.List
	var newOnly, risky bool
	fs := flag.NewFlagSet("icx-conformance", flag.ContinueOnError)
	fs.SetOutput(stderr)
	o.reach.Register(fs, "the lab switch at this host[:port], over SSH")
	o.reach.RegisterSerial(fs)
	o.reach.RegisterSecrets(fs)
	fs.BoolVar(&o.lab, "lab-switch", false, "confirm that -switch is a lab switch that the run may change; required for a run that changes anything")
	fs.StringVar(&o.out, "out", "", "directory for the report, the starting configuration and the transcripts of every byte exchanged (required)")
	fs.Var(&addrs, "mgmt-address", "addresses of the switch the session reaches, comma-separated; default the address of -switch")
	fs.Var(&peers, "mgmt-peer", "addresses the switch sees the session come from (this host or the jump host), comma-separated (required with -switch)")
	fs.Var(&ports, "test-ports", "ports without a link that checks may configure, comma-separated; \"1/1/20-23\" names a range. A port may carry configuration: a check starts from its lines, and each check ends with the port back at them. "+
		"Refused: a port with a link, one the switch does not list, a disabled one, one in a LAG, one in a VLAN that carries the session, one with a line the grammar does not know")
	fs.BoolVar(&o.set.SessionVLANPorts, "allow-session-vlan-ports", false, "let -test-ports name ports that are members of a VLAN that carries the session; the VLAN itself stays excluded")
	fs.DurationVar(&o.set.Guard, "reload-guard", defaultGuard, "keep a reload this far ahead, renewed before each check, so that a switch the run loses reboots into its saved configuration; 0 for none")
	fs.Var(&allow, "allow", "grammar paths the run excludes by policy that it may change after all, comma-separated (\"/global-stp\", \"/interface/ethernet/inline-power\", \"/lag\")")
	fs.Var(&exclude, "exclude", "grammar paths no check may change, comma-separated, on top of those the run derives (\"/telnet\", \"/jumbo\"): their checks are not run, and a unit that changes one stops the run as for any exclusion")
	fs.Var(&patterns, "select", "run only checks whose ID matches one of these patterns, comma-separated; * stands for any text")
	fs.Var(&paths, "path", "run only node checks at or below these grammar paths, comma-separated")
	fs.Var(&evidence, "evidence", "run only node checks of nodes at these evidence levels: captured, printed, typed")
	fs.Var(&kinds, "kind", "run only checks of these kinds: read, node, known")
	fs.BoolVar(&newOnly, "new-only", false, "run only checks that, played first on a fake switch that holds the starting configuration, change nothing it holds but the test ports")
	fs.BoolVar(&risky, "risky", false, "run, last, the units that change a list whose entries hold secrets and of which the starting configuration holds entries (users, SNMP users and hosts); without it they are not run")
	fs.Var(&stopBefore, "stop-before", "end the run, complete, before the first unit whose ID matches one of these patterns, comma-separated; -resume goes on from there")
	fs.Var(&skipHeld, "skip-held", "run directories, comma-separated, merged ones too: a unit whose checks held there with the same expectations (the same starting configuration, grammar and instances) takes those results instead of running")
	fs.Var(&mergeDirs, "merge", "merge the reports of these run directories, comma-separated, into one in -out: each check with its latest verdict and the run that gave it; needs nothing else")
	fs.BoolVar(&o.preview, "preview", true, "before the run, play the selected checks on a fake switch that holds the starting configuration and print what of it they change")
	fs.BoolVar(&o.resume, "resume", false, "continue the run in -out, with its settings, skipping the checks it has results for")
	fs.BoolVar(&o.restore, "resume-restore", false, "with -resume: bring the switch back to the starting configuration of the run first, when it holds another")
	fs.BoolVar(&o.dryRun, "dry-run", false, "read the switch, print what the run would do, and change nothing")
	fs.StringVar(&o.compare, "compare-sim", "", "play the transcripts of a run's directory to the fake switch and print where it answers otherwise; needs nothing else")
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "Usage of %s:\n", fs.Name())
		fs.PrintDefaults()
		fmt.Fprint(fs.Output(), stagesHelp)
	}
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if fs.NArg() > 0 {
		return o, fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	if o.compare != "" {
		if fs.NFlag() > 1 {
			return o, errors.New("-compare-sim takes no other flag")
		}
		return o, nil
	}
	if len(mergeDirs) > 0 {
		o.merge = mergeDirs
		if fs.NFlag() != 2 || o.out == "" {
			return o, errors.New("-merge takes -out and no other flag")
		}
		return o, nil
	}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if err := o.reach.Check(set); err != nil {
		return o, err
	}
	var err error
	o.set = settings{
		Switch: o.reach.Name(), Serial: o.reach.Serial, Addresses: addrs, Peers: peers, Guard: o.set.Guard, Allow: allow, Exclude: exclude, SessionVLANPorts: o.set.SessionVLANPorts,
		Select: selection{Patterns: patterns, Paths: paths, Evidence: evidence, Kinds: kinds, NewOnly: newOnly, Risky: risky},
	}
	o.stopBefore, o.skipHeld = stopBefore, skipHeld
	if o.set.TestPorts, err = expandPorts(ports); err != nil {
		return o, err
	}
	if len(o.reach.KeyExchanges)+len(o.reach.Ciphers)+len(o.reach.MACs)+len(o.reach.HostKeyAlgorithms) > 0 {
		o.set.Algorithms = fmt.Sprintf("kex %v, ciphers %v, MACs %v, host keys %v", o.reach.KeyExchanges, o.reach.Ciphers, o.reach.MACs, o.reach.HostKeyAlgorithms)
	}
	if len(o.set.Addresses) == 0 && o.set.Serial == "" {
		if a, err := netip.ParseAddr(o.reach.Host()); err == nil {
			o.set.Addresses = []string{a.String()}
		}
	}
	return o, check(o)
}

func check(o options) error {
	switch {
	case o.out == "":
		return errors.New("-out is required")
	case !o.lab && !o.dryRun:
		return errors.New("refusing to change a switch without -lab-switch, which confirms that -switch is a lab switch; -dry-run changes nothing")
	case o.restore && !o.resume:
		return errors.New("-resume-restore needs -resume")
	case o.resume && o.dryRun:
		return errors.New("-resume and -dry-run exclude each other")
	case o.set.Guard < 0 || o.set.Guard%time.Minute != 0 || o.set.Guard > session.MaxReload:
		return fmt.Errorf("-reload-guard must be whole minutes, at most %v", session.MaxReload)
	case o.set.Guard > 0 && o.set.Guard < 5*time.Minute:
		return errors.New("-reload-guard must give a check and its way back time: at least 5m")
	case o.set.Select.NewOnly && !o.preview:
		return errors.New("-new-only needs -preview, which tells what a check changes")
	}
	if o.resume {
		return nil
	}
	switch {
	case o.set.Serial != "" && len(o.set.Peers)+len(o.set.Addresses) > 0 || o.set.Serial != "" && o.set.SessionVLANPorts:
		return errors.New("-mgmt-peer, -mgmt-address and -allow-session-vlan-ports are for -switch: a session over the console depends on no address")
	case o.set.Serial != "":
	case len(o.set.Peers) == 0:
		return errors.New("-mgmt-peer is required: the address the switch sees the session come from, so that no check touches the way to it")
	case len(o.set.Addresses) == 0:
		return errors.New("-switch is a name: -mgmt-address gives the address of the switch the session reaches")
	}
	for _, list := range [][]string{o.set.Peers, o.set.Addresses} {
		for _, a := range list {
			if _, err := netip.ParseAddr(a); err != nil {
				return fmt.Errorf("%q is not an address", a)
			}
		}
	}
	for _, p := range o.set.Exclude {
		if _, err := grammarChain(fastiron.Grammar(), p); err != nil || !strings.HasPrefix(p, "/") {
			return fmt.Errorf("-exclude: %q is not a grammar path", p)
		}
	}
	for _, e := range o.set.Select.Evidence {
		if !slices.ContainsFunc(conf.Evidences(), func(x conf.Evidence) bool { return x.String() == e }) {
			return fmt.Errorf("-evidence: %q is not one of captured, printed, typed", e)
		}
	}
	for _, k := range o.set.Select.Kinds {
		if k != kindRead && k != kindNode && k != kindKnown {
			return fmt.Errorf("-kind: %q is not one of read, node, known", k)
		}
	}
	return nil
}

// expandPorts reads ports, a port "u/s/a-b" standing for a range.
func expandPorts(list []string) ([]string, error) {
	var out []string
	for _, p := range list {
		parts := strings.Split(p, "/")
		if len(parts) != 3 {
			return nil, fmt.Errorf("-test-ports: %q is not a port", p)
		}
		first, last, isRange := strings.Cut(parts[2], "-")
		a, err1 := strconv.Atoi(first)
		b := a
		var err2 error
		if isRange {
			b, err2 = strconv.Atoi(last)
		}
		if err1 != nil || err2 != nil || b < a {
			return nil, fmt.Errorf("-test-ports: %q is not a port or range", p)
		}
		for n := a; n <= b; n++ {
			port := fmt.Sprintf("%s/%s/%d", parts[0], parts[1], n)
			if _, err := conf.Port.Canonical(port); err != nil {
				return nil, fmt.Errorf("-test-ports: %w", err)
			}
			if !slices.Contains(out, port) {
				out = append(out, port)
			}
		}
	}
	return out, nil
}
