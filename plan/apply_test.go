package plan_test

import (
	"cmp"
	"errors"
	"flag"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/cli/plan"
	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/apply"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/internal/sample"
	"github.com/uubk/icx-gnmi/v2/sim"
)

const (
	captureFile = "../fastiron/testdata/icx6610-stack-vrf-bgp.conf"
	// composedGlob finds the configurations composed from the manuals.
	composedGlob = "../fastiron/testdata/manual/*.conf"
	password     = "hunter2"
)

func readFile(t *testing.T, file string) string {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func capture(t *testing.T) string { return readFile(t, captureFile) }

// configurations is the capture and the configurations composed from the
// manuals.
func configurations(t *testing.T) []string {
	t.Helper()
	composed, err := filepath.Glob(composedGlob)
	if err != nil || len(composed) == 0 {
		t.Fatalf("no composed configurations: %v", err)
	}
	return append([]string{captureFile}, composed...)
}

// factory is what a switch without configuration prints: the read-only
// values of a configuration.
func factory(t *testing.T, text string) string {
	t.Helper()
	root := fastiron.Grammar()
	return conf.Render(root, readOnly(root, parse(t, text), false))
}

// readOnly copies the read-only values of tree and the blocks around them.
func readOnly(n *conf.Node, tree conf.Tree, within bool) conf.Tree {
	out := conf.Tree{}
	for _, c := range n.Children {
		within := within || c.ReadOnly
		switch v := tree[c.Name].(type) {
		case conf.Tree:
			if sub := readOnly(c, v, within); len(sub) > 0 {
				out[c.Name] = sub
			}
		case []conf.Tree:
			var kept []conf.Tree
			for _, e := range v {
				if sub := readOnly(c, e, within); len(sub) > len(c.Keys) || within {
					kept = append(kept, sub)
				}
			}
			if kept != nil {
				out[c.Name] = kept
			}
		case nil:
		default:
			if within || slices.Contains(n.Keys, c.Name) {
				out[c.Name] = v
			}
		}
	}
	return out
}

// printedBack is desired as a client reads it back from a switch that
// holds it: with its secrets as the switch prints them.
func printedBack(t *testing.T, desired conf.Tree) conf.Tree {
	t.Helper()
	return parse(t, conf.NewConfig(fastiron.Grammar(), desired).Text())
}

// secrets sets every secret of tree: to value, or to its mask when value
// is empty. A secret that keys an entry stays: the switch masks it, so
// that a plan from what it prints could not name the entry.
func secrets(n *conf.Node, tree conf.Tree, value string) {
	for _, c := range n.Children {
		switch v := tree[c.Name].(type) {
		case conf.Tree:
			secrets(c, v, value)
		case []conf.Tree:
			for _, e := range v {
				secrets(c, e, value)
			}
		case string:
			if c.Secret && !slices.Contains(n.Keys, c.Name) {
				tree[c.Name] = cmp.Or(value, c.Mask)
			}
		}
	}
}

// bench is a fake switch that applies what it is told, and a session on it.
type bench struct {
	t    *testing.T
	root *conf.Node
	s    *session.Session
}

func newBench(t *testing.T, running string) *bench {
	t.Helper()
	sw := &sim.Switch{Hostname: "sw", RunningConfig: running, Grammar: fastiron.Grammar(), Notes: true}
	opts := session.Options{Dialect: fastiron.Dialect()}
	s, err := session.New(t.Context(), sw.Conn(sim.PrefixSSH), opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return &bench{t: t, root: fastiron.Grammar(), s: s}
}

func (b *bench) read() conf.Tree {
	b.t.Helper()
	text, err := b.s.RunningConfig(b.t.Context())
	if err != nil {
		b.t.Fatal(err)
	}
	return parse(b.t, text)
}

// apply plans the way to desired from what the switch prints, types the
// plan, and checks that the switch then holds desired and that nothing is
// left to plan. It returns the error of the plan, and the number of lines.
func (b *bench) apply(desired conf.Tree) (int, error) {
	b.t.Helper()
	p, err := plan.New(b.root, b.read(), desired)
	if err != nil {
		return 0, err
	}
	b.configure(p)
	after := b.read()
	for _, d := range plan.Verify(b.root, desired, after) {
		b.t.Errorf("after plan %q: %s", lines(p), d)
	}
	// A client that reads the configuration back holds the secrets as the
	// switch prints them.
	again, err := plan.New(b.root, after, printedBack(b.t, desired))
	if err != nil || len(again.Steps) > 0 {
		b.t.Errorf("after plan %q: planning again gives %q, %v", lines(p), lines(again), err)
	}
	return len(p.Steps), nil
}

func (b *bench) configure(p plan.Plan) {
	b.t.Helper()
	ctx := b.t.Context()
	if err := b.s.EnterConfig(ctx); err != nil {
		b.t.Fatal(err)
	}
	if _, err := b.s.Configure(ctx, apply.Lines(p)); err != nil {
		b.t.Fatalf("plan %q: %v", lines(p), err)
	}
	if err := b.s.ExitConfig(ctx); err != nil {
		b.t.Fatal(err)
	}
}

func TestApplyMaskedListKey(t *testing.T) {
	t.Parallel()
	b := newBench(t, "")
	want := parse(t, "snmp-server community example rw view sample\n")
	p, err := plan.New(b.root, b.read(), want)
	if err != nil {
		t.Fatal(err)
	}
	b.configure(p)
	got := b.read()
	shown := parse(t, "snmp-server community ..... rw view sample\n")
	if diff := plan.Verify(b.root, shown, got); len(diff) != 0 {
		t.Fatalf("masked readback: %s", diff)
	}
	if diff := plan.Verify(b.root, want, got); len(diff) != 2 {
		t.Fatalf("want missing named entry and unexpected masked entry, got %s", diff)
	}
}

func (b *bench) mustApply(desired conf.Tree) {
	b.t.Helper()
	if _, err := b.apply(desired); err != nil {
		b.t.Fatalf("New: %v", err)
	}
}

// Each configuration is planned onto a switch without configuration, and
// taken away again.
func TestApplyConfigurations(t *testing.T) {
	t.Parallel()
	root := fastiron.Grammar()
	for _, file := range configurations(t) {
		t.Run(filepath.Base(file), func(t *testing.T) {
			t.Parallel()
			text := readFile(t, file)
			full := parse(t, text)
			secrets(root, full, password)

			b := newBench(t, factory(t, text))
			b.mustApply(full)
			// What the switch prints now is the configuration, line by line.
			if got, want := conf.Render(root, b.read()), conf.Render(root, printedBack(t, full)); got != want {
				t.Errorf("running configuration:\n%s\nwant:\n%s", got, want)
			}
			b.mustApply(conf.Tree{})
			if got := conf.Render(root, b.read()); got != factory(t, text) {
				t.Errorf("running configuration after removing all:\n%s\nwant:\n%s", got, factory(t, text))
			}
		})
	}
}

func TestApplyMutations(t *testing.T) {
	t.Parallel()
	const (
		ve1242 = "interface ve 1242\n vrf forwarding blue\n ip address 192.0.2.1 255.255.255.0\n ipv6 address 2001:db8:1:a001:1000:1000:1000:1001/120\n!\n"
		vlan   = "vlan 1242 by port\n"
	)
	cases := []struct {
		name string
		// edit is pairs of old and new text in the capture.
		edit []string
	}{
		{"add a VLAN with a routed interface", []string{
			vlan, "vlan 100 name lab by port\n tagged ethe 1/3/6 to 1/3/7\n router-interface ve 100\n!\n" + vlan,
			ve1242, "interface ve 100\n vrf forwarding mgmt\n ip address 203.0.113.129 255.255.255.192\n!\n" + ve1242,
		}},
		{"remove a VLAN and its interface", []string{
			" router-interface ve 1243\n", "", "interface ve 1243\n ip address 198.51.100.2 255.255.255.0\n!\n", "",
			" untagged ethe 1/1/1 ethe 1/1/3 to 1/1/47 ethe 2/1/1 ethe 2/1/3 to 2/1/47 \n", "",
			"vlan 1243 by port\n tagged ethe 1/1/2 ethe 1/1/48 ethe 1/3/1 to 1/3/5 ethe 1/3/8 ethe 2/1/2 ethe 2/1/48 ethe 2/3/1 to 2/3/5 \n spanning-tree\n spanning-tree rstp\n!\n", "",
		}},
		{"move ports between VLANs", []string{
			"ethe 1/1/3 to 1/1/47 ethe 2/1/1", "ethe 1/1/3 to 1/1/40 ethe 2/1/1",
			vlan, vlan + " untagged ethe 1/1/41 to 1/1/47\n",
		}},
		{"change BGP neighbors", []string{
			" neighbor 192.0.2.4 remote-as 64513\n", " neighbor 192.0.2.5 remote-as 64513\n",
			" no neighbor 192.0.2.4 activate \n", "",
			" neighbor 2001:db8:1:a001:1000:1000:1000:1004 remote-as 64513\n", "",
			" no neighbor 2001:db8:1:a001:1000:1000:1000:1004 activate \n", "",
			"neighbor 192.0.2.2 remote-as 64510", "neighbor 192.0.2.2 remote-as 64511",
		}},
		{"change addresses", []string{
			"203.0.113.10 255.255.255.128", "203.0.113.11 255.255.255.128",
			" ipv6 address 2001:db8:1:a001:1000:1000:1000:1001/120\n", " ipv6 address 2001:db8:1:a001:1000:1000:1000:1001/120\n ipv6 address 2001:db8:2::1/64\n",
		}},
		{"move an interface to another VRF", []string{" vrf forwarding blue\n", " vrf forwarding mgmt\n"}},
		{"take an interface out of its VRF and readdress it", []string{
			ve1242, "interface ve 1242\n ip address 192.0.2.129 255.255.255.128\n!\n",
		}},
		{"remove a VRF and all that names it", []string{
			"vrf blue\n rd 64514:1\n ip router-id 192.0.2.1\n address-family ipv4 max-route 128\n ip route 203.0.113.128/25 null0 16\n exit-address-family\n address-family ipv6\n exit-address-family\nexit-vrf\n", "",
			ve1242, "",
			" address-family ipv4 unicast vrf blue\n", " address-family ipv4 unicast vrf mgmt\n",
			" address-family ipv6 unicast vrf blue\n", " address-family ipv6 unicast vrf mgmt\n",
		}},
		{"change global settings", []string{
			"no telnet server\n", "", "system-max ip-route-default-vrf 2000", "system-max ip-route-default-vrf 3000",
			"hostname sw-exampleCo-cx", "hostname sw-other", "198.51.100.53 198.51.100.54", "198.51.100.54 198.51.100.53",
			" server 198.51.100.124\n", "", "ip route 0.0.0.0/0 198.51.100.1\n", "ip route 0.0.0.0/0 198.51.100.1 5\n",
			"aaa authentication login default local", "aaa authentication login default radius local",
			" address-family ipv4 max-route 128\n", " address-family ipv4 max-route 256\n",
		}},
		{"change a LAG and a stack unit", []string{
			"lag srv2 dynamic id 1\n", "lag srv2 static id 1\n", " ports ethernet 1/1/2 ethernet 2/1/2 \n", " ports ethernet 1/1/2 ethernet 2/1/3 \n",
			"  priority 128\n", "  priority 200\n", "interface ethernet 1/3/5\n disable\n", "interface ethernet 1/3/5\n",
			"interface ethernet 1/3/7\n speed-duplex 10G-full\n!\n", "",
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			text := capture(t)
			for i := 0; i < len(c.edit); i += 2 {
				if !strings.Contains(text, c.edit[i]) {
					t.Fatalf("the capture lacks %q", c.edit[i])
				}
				text = strings.Replace(text, c.edit[i], c.edit[i+1], 1)
			}
			b := newBench(t, capture(t))
			b.mustApply(parse(t, text))
			b.mustApply(parse(t, capture(t)))
		})
	}
}

// full makes TestApplyRandom walk further.
var full = flag.Bool("full", false, "walk 400 random changes from each configuration rather than 100")

// A walk of random changes from each configuration, each planned from
// what the switch prints and applied to it.
func TestApplyRandom(t *testing.T) {
	t.Parallel()
	steps := 100
	if *full {
		steps = 400
	}
	for _, file := range configurations(t) {
		t.Run(filepath.Base(file), func(t *testing.T) {
			t.Parallel()
			walk(t, readFile(t, file), steps)
		})
	}
}

func walk(t *testing.T, start string, steps int) {
	root := fastiron.Grammar()
	m := &mutator{rng: rand.New(rand.NewPCG(1, 2)), pool: sample.NewPool()}
	desired := parse(t, start)
	m.pool.Harvest(root, desired)
	m.pool.Harvest(root, parse(t, capture(t)))
	m.pool.Harvest(root, parse(t, spare))

	b := newBench(t, start)
	applied, typed := 0, 0
	for range steps {
		next := conf.Normalize(root, desired)
		for range 1 + m.rng.IntN(3) {
			m.mutate(root, next)
		}
		n, err := b.apply(next)
		var refused *conf.PrintedError
		switch {
		case errors.Is(err, plan.ErrPermanent), errors.Is(err, plan.ErrMasked), errors.As(err, &refused), errors.As(err, new(*conf.Ignored)):
			// The change asks for what no plan does, or what the switch
			// refuses whatever the order; the walk goes another way.
			continue
		case err != nil:
			t.Fatalf("New: %v", err)
		}
		if t.Failed() {
			t.FailNow()
		}
		applied++
		typed += n
		desired = printedBack(t, next)
	}
	if applied < steps/2 {
		t.Errorf("%d of %d changes were planned", applied, steps)
	}
	t.Logf("%d changes applied with %d lines", applied, typed)
	// The way back sets a secret again if the walk removed it, and keeps
	// what no command takes away.
	back := parse(t, start)
	secrets(root, back, password)
	b.mustApply(irremovable(root, back, desired))
}

// irremovable copies into want the values of current that no command takes
// away: those of the line of a list entry that overwrites, which the walk
// never removes either, and those set once.
func irremovable(n *conf.Node, want, current conf.Tree) conf.Tree {
	for _, c := range n.Children {
		w, cur := want[c.Name], current[c.Name]
		switch {
		case c.Kind == conf.KContainer:
			if wt, ok := w.(conf.Tree); ok {
				ct, _ := cur.(conf.Tree)
				irremovable(c, wt, ct)
			}
		case c.Kind == conf.KList:
			ws, _ := w.([]conf.Tree)
			cs, _ := cur.([]conf.Tree)
			for _, e := range ws {
				if have := c.Entry(cs, e); have != nil {
					irremovable(c, e, have)
				}
			}
		case c.Cmd == "" && n.Overwrite && w == nil && cur != nil, c.Once && cur != nil:
			want[c.Name] = cur
		}
	}
	return want
}
