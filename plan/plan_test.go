package plan_test

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/cli/plan"
	"github.com/uubk/icx-gnmi/v2/fastiron"
)

const base = `ver 08.0.30uT7f3
vlan 10 name users by port
 tagged ethe 1/1/1 to 1/1/2
 untagged ethe 1/1/5
 router-interface ve 10
!
vlan 20 by port
 untagged ethe 1/1/6
!
system-max ip-route-default-vrf 2000
vrf red
 rd 64500:1
exit-vrf
vrf blue
exit-vrf
hostname sw
ip dns server-address 192.0.2.53
ip route 198.51.100.0/24 192.0.2.254 10
username admin password .....
interface ethernet 1/1/5
 disable
!
interface ve 10
 vrf forwarding red
 ip address 192.0.2.1 255.255.255.0
 ipv6 address 2001:db8::1/64
!
router bgp
 local-as 64500
 address-family ipv4 unicast vrf red
 neighbor 192.0.2.2 remote-as 64501
 exit-address-family
 address-family ipv6 unicast vrf red
 neighbor 2001:db8::2 remote-as 64501
 exit-address-family
!
`

// parse reads configuration text that the grammar covers in full.
func parse(t *testing.T, text string) conf.Tree {
	t.Helper()
	tree, unparsed := conf.Parse(fastiron.Grammar(), text)
	if len(unparsed) > 0 {
		t.Fatalf("lines without a command: %+v", unparsed)
	}
	return tree
}

// edited is base with each old text replaced by the new one.
func edited(t *testing.T, pairs ...string) string {
	t.Helper()
	return replaced(t, base, pairs...)
}

// replaced is text with each old text of pairs replaced by the new one.
func replaced(t *testing.T, text string, pairs ...string) string {
	t.Helper()
	for i := 0; i < len(pairs); i += 2 {
		if !strings.Contains(text, pairs[i]) {
			t.Fatalf("the text lacks %q", pairs[i])
		}
		text = strings.Replace(text, pairs[i], pairs[i+1], 1)
	}
	return text
}

func lines(p plan.Plan) []string {
	var out []string
	for _, s := range p.Steps {
		out = append(out, s.Line)
	}
	return out
}

func TestPlan(t *testing.T) {
	const (
		vlan10    = "vlan 10 name users by port"
		vlan20    = "vlan 20 by port"
		ve10      = "interface ve 10"
		eth       = "interface ethernet 1/1/5"
		bgp       = "router bgp"
		family    = "address-family ipv4 unicast vrf red"
		exitFam   = "exit-address-family"
		address   = "ip address 192.0.2.1 255.255.255.0"
		address6  = "ipv6 address 2001:db8::1/64"
		neighbor2 = " neighbor 192.0.2.2 remote-as 64501\n"
	)
	cases := []struct {
		name string
		// edit is pairs of old and new text in base.
		edit []string
		// want is the plan from base to the edited text, back the plan the
		// other way.
		want, back       []string
		wantErr, backErr error
		reload           bool
	}{
		{name: "nothing"},
		{
			name: "sFlow collector and forwarding",
			edit: []string{eth, "sflow destination 192.0.2.10 6355\nsflow enable\n" + eth + "\n sflow forwarding"},
			want: []string{"sflow destination 192.0.2.10 6355", "sflow enable", eth, "sflow forwarding", "exit"},
			back: []string{eth, "no sflow forwarding", "exit", "no sflow enable", "no sflow destination 192.0.2.10 6355"},
		},
		{
			name: "mirror before monitor",
			edit: []string{eth, "mirror-port ethernet 1/1/4 input\n" + eth + "\n monitor ethernet 1/1/4 in"},
			want: []string{"mirror-port ethernet 1/1/4 input", eth, "monitor ethernet 1/1/4 in", "exit"},
			back: []string{eth, "no monitor ethernet 1/1/4 in", "exit", "no mirror-port ethernet 1/1/4 input"},
		},
		{
			name: "add a VLAN with ports",
			edit: []string{"system-max", "vlan 30 name guests by port\n tagged ethe 1/1/1\n untagged ethe 1/1/7 to 1/1/8\n!\nsystem-max"},
			want: []string{"vlan 30 name guests by port", "tagged ethe 1/1/1", "untagged ethe 1/1/7 to 1/1/8", "exit"},
			back: []string{"no vlan 30"},
		},
		{
			name: "remove a VLAN",
			edit: []string{"vlan 20 by port\n untagged ethe 1/1/6\n!\n", ""},
			want: []string{"no vlan 20"},
			back: []string{vlan20, "untagged ethe 1/1/6", "exit"},
		},
		{
			name: "move a port between VLANs",
			edit: []string{" untagged ethe 1/1/5\n", " untagged ethe 1/1/5 to 1/1/6\n", " untagged ethe 1/1/6\n", ""},
			// The removal of its last port leaves VLAN 20's mode.
			want: []string{vlan20, "no untagged ethe 1/1/6", vlan10, "untagged ethe 1/1/6", "exit"},
			back: []string{vlan10, "no untagged ethe 1/1/6", "exit", vlan20, "untagged ethe 1/1/6", "exit"},
		},
		{
			name: "rename a VLAN",
			edit: []string{"name users", "name staff"},
			want: []string{"vlan 10 name staff by port", "exit"},
			back: []string{vlan10, "exit"},
		},
		{
			// No command is known that takes the name off a VLAN.
			name:    "take the name off a VLAN",
			edit:    []string{" name users", ""},
			wantErr: plan.ErrUnreachable,
			back:    []string{vlan10, "exit"},
		},
		{
			name: "add a BGP neighbor in a VRF",
			edit: []string{neighbor2, neighbor2 + " neighbor 192.0.2.3 remote-as 64502\n"},
			want: []string{bgp, family, "neighbor 192.0.2.3 remote-as 64502", exitFam, "exit"},
			back: []string{bgp, family, "no neighbor 192.0.2.3 remote-as", exitFam, "exit"},
		},
		{
			name: "remove a BGP neighbor in a VRF",
			edit: []string{neighbor2, ""},
			want: []string{bgp, family, "no neighbor 192.0.2.2 remote-as", exitFam, "exit"},
			back: []string{bgp, family, "neighbor 192.0.2.2 remote-as 64501", exitFam, "exit"},
		},
		{
			name: "change the AS of a neighbor",
			edit: []string{"192.0.2.2 remote-as 64501", "192.0.2.2 remote-as 64502"},
			want: []string{bgp, family, "neighbor 192.0.2.2 remote-as 64502", exitFam, "exit"},
			back: []string{bgp, family, "neighbor 192.0.2.2 remote-as 64501", exitFam, "exit"},
		},
		{
			// What the switch lists by itself is no change, written or not.
			name: "write the cross-listed neighbors",
			edit: []string{neighbor2, neighbor2 + " no neighbor 2001:db8::2 activate\n"},
		},
		{
			name: "deactivate a neighbor",
			edit: []string{neighbor2, neighbor2 + " no neighbor 192.0.2.2 activate\n"},
			want: []string{bgp, family, "no neighbor 192.0.2.2 activate", exitFam, "exit"},
			back: []string{bgp, family, "neighbor 192.0.2.2 activate", exitFam, "exit"},
		},
		{
			name: "change an interface address",
			edit: []string{"192.0.2.1 255.255.255.0", "192.0.2.9 255.255.255.0"},
			want: []string{ve10, "no " + address, "ip address 192.0.2.9 255.255.255.0", "exit"},
			back: []string{ve10, "no ip address 192.0.2.9 255.255.255.0", address, "exit"},
		},
		{
			// The switch drops the addresses with the VRF; they are set again.
			name: "move an interface to another VRF",
			edit: []string{"forwarding red", "forwarding blue"},
			want: []string{ve10, "no vrf forwarding red", "vrf forwarding blue", address, address6, "exit"},
			back: []string{ve10, "no vrf forwarding blue", "vrf forwarding red", address, address6, "exit"},
		},
		{
			name: "take an interface out of its VRF",
			edit: []string{" vrf forwarding red\n", ""},
			want: []string{ve10, "no vrf forwarding red", address, address6, "exit"},
			back: []string{ve10, "vrf forwarding red", address, address6, "exit"},
		},
		{
			name: "remove an interface that always exists",
			edit: []string{"interface ve 10\n vrf forwarding red\n ip address 192.0.2.1 255.255.255.0\n ipv6 address 2001:db8::1/64\n!\n", ""},
			want: []string{ve10, "no " + address6, "no " + address, "no vrf forwarding red", "exit"},
			back: []string{ve10, "vrf forwarding red", address, address6, "exit"},
		},
		{
			name: "enable a port",
			edit: []string{"interface ethernet 1/1/5\n disable\n!\n", ""},
			want: []string{eth, "enable", "exit"},
			back: []string{eth, "disable", "exit"},
		},
		{
			name: "toggle a bool",
			edit: []string{"hostname sw\n", "hostname sw\nno telnet server\n"},
			want: []string{"no telnet server"},
			back: []string{"telnet server"},
		},
		{
			name: "overwrite a leaf",
			edit: []string{"hostname sw", "hostname other"},
			want: []string{"hostname other"},
			back: []string{"hostname sw"},
		},
		{
			name: "remove a leaf",
			edit: []string{"hostname sw\n", ""},
			want: []string{"no hostname sw"},
			back: []string{"hostname sw"},
		},
		{
			// A value in the line of an entry that is not overwritten: the
			// entry goes and comes back.
			name: "change the distance of a route",
			edit: []string{"192.0.2.254 10", "192.0.2.254 20"},
			want: []string{"no ip route 198.51.100.0/24 192.0.2.254 10", "ip route 198.51.100.0/24 192.0.2.254 20"},
			back: []string{"no ip route 198.51.100.0/24 192.0.2.254 20", "ip route 198.51.100.0/24 192.0.2.254 10"},
		},
		{
			name: "add a name server",
			edit: []string{"192.0.2.53", "192.0.2.53 192.0.2.54"},
			want: []string{"ip dns server-address 192.0.2.54"},
			back: []string{"no ip dns server-address 192.0.2.54"},
		},
		{
			name: "put a name server first",
			edit: []string{"server-address 192.0.2.53", "server-address 192.0.2.54 192.0.2.53"},
			want: []string{"no ip dns server-address 192.0.2.53", "ip dns server-address 192.0.2.54 192.0.2.53"},
			back: []string{"no ip dns server-address 192.0.2.54 192.0.2.53", "ip dns server-address 192.0.2.53"},
		},
		{
			name:   "change a reload-only setting",
			edit:   []string{"ip-route-default-vrf 2000", "ip-route-default-vrf 3000"},
			want:   []string{"system-max ip-route-default-vrf 3000"},
			back:   []string{"system-max ip-route-default-vrf 2000"},
			reload: true,
		},
		{
			name:    "change a read-only leaf",
			edit:    []string{"08.0.30uT7f3", "08.0.30uT7f4"},
			wantErr: plan.ErrReadOnly, backErr: plan.ErrReadOnly,
		},
		{
			name:    "change a route distinguisher",
			edit:    []string{"64500:1", "64500:2"},
			wantErr: plan.ErrPermanent, backErr: plan.ErrPermanent,
		},
		{
			// The mask stands for the secret the switch has; there is none
			// to keep when the switch holds another value.
			name:    "change a secret",
			edit:    []string{"password .....", "password hunter2"},
			want:    []string{"username admin password hunter2"},
			backErr: plan.ErrMasked,
		},
		{
			name:    "a user with a mask for a password",
			edit:    []string{"username admin", "username other password .....\nusername admin"},
			wantErr: plan.ErrMasked,
			back:    []string{"no username other"},
		},
	}
	root := fastiron.Grammar()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			from, to := parse(t, base), parse(t, edited(t, c.edit...))
			for _, dir := range []struct {
				name    string
				a, b    conf.Tree
				want    []string
				wantErr error
			}{{"there", from, to, c.want, c.wantErr}, {"back", to, from, c.back, c.backErr}} {
				p, err := plan.New(root, dir.a, dir.b)
				if !errors.Is(err, dir.wantErr) || (dir.wantErr == nil && err != nil) {
					t.Fatalf("%s: New: %v; want %v", dir.name, err, dir.wantErr)
				}
				if got := lines(p); !reflect.DeepEqual(got, dir.want) {
					t.Errorf("%s:\n got %q\nwant %q", dir.name, got, dir.want)
				}
				if err == nil && p.Reload != c.reload {
					t.Errorf("%s: Reload = %t; want %t", dir.name, p.Reload, c.reload)
				}
			}
		})
	}
}

func TestSteps(t *testing.T) {
	to := edited(t,
		"192.0.2.2 remote-as 64501\n", "192.0.2.2 remote-as 64501\n neighbor 192.0.2.3 remote-as 64502\n",
		"password .....", "password hunter2",
		"ip-route-default-vrf 2000", "ip-route-default-vrf 3000",
		"hostname sw\n", "hostname sw\nntp\n server 192.0.2.123\n!\n",
	)
	root := fastiron.Grammar()
	p, err := plan.New(root, parse(t, base), parse(t, to))
	if err != nil {
		t.Fatal(err)
	}
	// The notes are those the grammar gives the command, whether it makes
	// the block or enters it.
	sysmaxNotes := root.Child("system-max").Notes.Lines
	bgpNotes := root.Child("router").Child("bgp").Notes.Lines
	ntpNotes := root.Child("ntp").Child("server").Notes.Lines
	want := []plan.Step{
		{Line: "system-max ip-route-default-vrf 3000", Mode: plan.TopMode, Reload: true, Notes: sysmaxNotes},
		{Line: "username admin password hunter2", Mode: plan.TopMode, Secrets: []string{"hunter2"}},
		{Line: "ntp", Kind: plan.Enter, Depth: 1, Mode: "config-ntp", Moves: true},
		{Line: "server 192.0.2.123", Depth: 1, Mode: "config-ntp", Notes: ntpNotes},
		{Line: "exit", Kind: plan.Exit, Mode: plan.TopMode, Moves: true},
		// The prompts of "router bgp" and its address families are not known.
		{Line: "router bgp", Kind: plan.Enter, Depth: 1, Moves: true, Notes: bgpNotes},
		{Line: "address-family ipv4 unicast vrf red", Kind: plan.Enter, Depth: 2, Moves: true},
		{Line: "neighbor 192.0.2.3 remote-as 64502", Depth: 2},
		{Line: "exit-address-family", Kind: plan.Exit, Depth: 1, Moves: true},
		{Line: "exit", Kind: plan.Exit, Mode: plan.TopMode, Moves: true},
	}
	if !reflect.DeepEqual(p.Steps, want) {
		t.Errorf("steps:\n got %+v\nwant %+v", p.Steps, want)
	}
	if !p.Reload {
		t.Error("Reload is unset")
	}
}

// The step that changes the hostname says to what.
func TestRenames(t *testing.T) {
	cases := []struct {
		name string
		// edit is a pair of old and new text in base.
		edit []string
		want plan.Step
	}{
		{"change", []string{"hostname sw", "hostname other"}, plan.Step{Line: "hostname other", Mode: plan.TopMode, Renames: true, Host: "other"}},
		{"remove", []string{"hostname sw\n", ""}, plan.Step{Line: "no hostname sw", Mode: plan.TopMode, Renames: true}},
	}
	for _, c := range cases {
		p, err := plan.New(fastiron.Grammar(), parse(t, base), parse(t, edited(t, c.edit...)))
		if err != nil {
			t.Fatal(err)
		}
		if want := []plan.Step{c.want}; !reflect.DeepEqual(p.Steps, want) {
			t.Errorf("%s: steps %+v; want %+v", c.name, p.Steps, want)
		}
	}
}

func TestVerify(t *testing.T) {
	cases := []struct {
		name string
		// desired and actual are pairs of old and new text in base.
		desired, actual []string
		want            []string
	}{
		{name: "the same"},
		{name: "a secret read back as a mask", desired: []string{"password .....", "password hunter2"}},
		{
			name:   "cross-listed neighbors and empty address families",
			actual: []string{" neighbor 192.0.2.2 remote-as 64501\n", " neighbor 192.0.2.2 remote-as 64501\n no neighbor 2001:db8::2 activate\n", " local-as 64500\n", " local-as 64500\n address-family ipv4 unicast\n exit-address-family\n address-family ipv6 unicast\n exit-address-family\n"},
		},
		{name: "a read-only value left out", desired: []string{"ver 08.0.30uT7f3\n", ""}},
		{name: "a fixed block without content", actual: []string{"interface ve 10\n vrf", "interface ethernet 1/1/9\n!\ninterface ve 10\n vrf"}},
		{
			name:    "entries and set values in another order",
			desired: []string{"vlan 20 by port\n untagged ethe 1/1/6\n!\n", "", "vlan 10", "vlan 20 by port\n untagged ethe 1/1/6\n!\nvlan 10"},
		},
		{
			name:    "a read-only value that differs",
			desired: []string{"08.0.30uT7f3", "08.0.30uT7f4"},
			want:    []string{"/version: want 08.0.30uT7f4, got 08.0.30uT7f3"},
		},
		{
			name:   "a leaf, an entry and a set value",
			actual: []string{"hostname sw", "hostname other", " tagged ethe 1/1/1 to 1/1/2\n", " tagged ethe 1/1/1\n", "vrf blue\nexit-vrf\n", ""},
			want: []string{
				"/vlan[id=10]/tagged: want [1/1/1 1/1/2], got [1/1/1]",
				"/vrf[name=blue]: wanted, absent",
				"/hostname: want sw, got other",
			},
		},
		{
			name:   "something the switch holds and nobody asked for",
			actual: []string{"hostname sw\n", "hostname sw\nlldp run\nusername other password .....\n"},
			want: []string{
				"/username[name=other]: not wanted, present",
				"/lldp/run: not wanted, present",
			},
		},
		{
			// Neither the secret nor a block that holds one is shown.
			name:    "secrets",
			desired: []string{"username admin password .....\n", "username admin password hunter2\nusername ops password hunter3\nenable super-user-password hunter4\n"},
			want: []string{
				"/enable/super-user-password: wanted, absent",
				"/username[name=ops]: wanted, absent",
			},
		},
	}
	for _, c := range cases {
		desired, actual := parse(t, edited(t, c.desired...)), parse(t, edited(t, c.actual...))
		var got []string
		for _, d := range plan.Verify(fastiron.Grammar(), desired, actual) {
			got = append(got, d.String())
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: Verify = %q; want %q", c.name, got, c.want)
		}
	}
}

// A list of differences names the first ten and counts the rest, and shows
// no secret.
func TestDifferencesString(t *testing.T) {
	desired := parse(t, edited(t, "password .....", "password hunter2"))
	diffs := plan.Verify(fastiron.Grammar(), desired, conf.Tree{})
	got := diffs.String()
	if len(diffs) <= 10 || strings.Count(got, "; ") != 10 || !strings.HasSuffix(got, fmt.Sprintf("; and %d more", len(diffs)-10)) {
		t.Errorf("%d differences: %s", len(diffs), got)
	}
	if strings.Contains(got, "hunter2") {
		t.Errorf("the secret is in %s", got)
	}
}

func TestScript(t *testing.T) {
	desired := parse(t, edited(t, "password .....", "password hunter2",
		"vlan 10 name", "stack unit 1\n  module 1 icx6610-48-port-management-module\n  priority 200\nstack enable\nvlan 10 name"))
	reload, rest, err := plan.Script(fastiron.Grammar(), desired)
	if err != nil {
		t.Fatal(err)
	}
	wantReload := []string{"stack unit 1", "priority 200", "exit", "stack enable", "system-max ip-route-default-vrf 2000"}
	if got := lines(reload); !reflect.DeepEqual(got, wantReload) || !reload.Reload {
		t.Errorf("reload part:\n got %q, Reload %t\nwant %q", got, reload.Reload, wantReload)
	}
	got := lines(rest)
	if rest.Reload || len(got) == 0 || got[0] != "vlan 10 name users by port" || got[len(got)-1] != "exit" {
		t.Errorf("rest: Reload %t, lines %q", rest.Reload, got)
	}
	for _, line := range got {
		if slices.Contains(wantReload[:2], line) || strings.HasPrefix(line, "ver ") || strings.HasPrefix(line, "module ") {
			t.Errorf("rest holds %q", line)
		}
	}
	if _, _, err := plan.Script(fastiron.Grammar(), parse(t, base)); !errors.Is(err, plan.ErrMasked) {
		t.Errorf("Script of a masked secret: %v; want %v", err, plan.ErrMasked)
	}
}

// A key given in clear text that is the one the switch prints encrypted is
// not typed again; another one is. The keys are made up of characters
// whose encryption is known (conf.SameSecret).
func TestKeyHeld(t *testing.T) {
	root := fastiron.Grammar()
	held := parse(t, "radius-server key 2 $b3NHR25uTVNzZ1w=\n")
	cases := []struct {
		key   string
		lines int
	}{
		{"toffee-pony", 0},
		{"1 $osGGnnMSsg\\", 0},
		{"toffee-ponies", 1},
	}
	for _, c := range cases {
		p, err := plan.New(root, held, parse(t, "radius-server key "+c.key+"\n"))
		if err != nil {
			t.Fatal(err)
		}
		if len(p.Steps) != c.lines {
			t.Errorf("%s: %d lines; want %d", c.key, len(p.Steps), c.lines)
		}
	}
}
