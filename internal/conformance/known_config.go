package conformance

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/cli/session"
)

// checkReload schedules a reload as the guard does, looks at it from a
// second session, cancels it from there and cancels again with none
// scheduled (admin guide p.104). It runs only with the guard: the reload
// it schedules is the guard's.
func checkReload(ctx context.Context, r *runner, u *unit) []Result {
	at := r.note("%s", u.id)
	after, across, none := r.verdict("reload-after", at), r.verdict("reload-across-sessions", at), r.verdict("reload-cancel-none", at)
	show := r.verdict("reload-show", at)
	if err := r.disarm(ctx); err != nil {
		return u.notRun(err.Error())
	}
	pre, preErr := r.exec(ctx, showReload)
	s, err := r.session(ctx)
	if err != nil {
		return u.notRun(err.Error())
	}
	if _, err := s.ScheduleReload(ctx, r.set.Guard); err != nil {
		after.differ("reload after: %v", err)
	}
	r.guardUntil = time.Now().Add(r.set.Guard)
	shown, _ := r.exec(ctx, showReload)
	var acrossRes Result
	if r.console() {
		acrossRes = notRun(knownID("reload-across-sessions"), kindKnown, "", "", oneSession)
	} else if s2, err := r.second(ctx); err != nil {
		across.differ("a second session: %v", err)
	} else {
		other, _ := s2.Exec(ctx, showReload)
		if digitless(other) != digitless(shown) {
			across.differ("the second session shows %q; the first %q", other, shown)
		}
		if err := s2.CancelReload(ctx); err != nil {
			across.differ("reload cancel from the second session: %v", err)
		} else {
			r.guardUntil = time.Time{}
		}
		s2.Close()
		if now, _ := r.exec(ctx, showReload); digitless(now) != digitless(pre) {
			across.differ("after the cancel the first session shows %q; before the reload %q", now, pre)
		}
	}
	err = errors.New("no session")
	if s, serr := r.session(ctx); serr == nil {
		err = s.CancelReload(ctx)
		if !usable(err) {
			r.drop()
		}
	}
	if err != nil {
		none.differ("reload cancel with no reload scheduled: %v", err)
	}
	if err := r.arm(ctx); err != nil {
		after.differ("scheduling the guard again: %v", err)
	}
	observedShow := fmt.Sprintf("show reload before %q (%v), with one %q", strings.TrimSpace(pre), preErr, strings.TrimSpace(shown))
	if rr, ok := session.ParseReload(pre); !ok || rr.Scheduled {
		show.differ("with none scheduled, show reload reads as %+v (understood: %t)", rr, ok)
	}
	if rr, ok := session.ParseReload(shown); !ok || !rr.Scheduled || !nearGuard(rr.In, r.set.Guard) {
		show.differ("with one scheduled after %v, show reload reads as %+v (understood: %t)", r.set.Guard, rr, ok)
	}
	if acrossRes.ID == "" {
		acrossRes = across.done("a second session shows the reload and cancels it", observedShow)
	}
	return []Result{
		show.done("show reload reads as no reload, and then as one after the time scheduled", observedShow),
		after.done("reload after dd:hh:mm prints no error line and asks nothing", observedShow),
		acrossRes,
		none.done("reload cancel with none scheduled prints no error line", fmt.Sprintf("%v", err)),
	}
}

// pick is a fresh value of c that ok takes.
func (b *builder) pick(c *conf.Node, st *state, ok func(string) bool) (string, error) {
	for _, v := range b.candidates(c) {
		if ok(v) && b.usable(c, v, st) && b.fresh(c, v, st) {
			b.take(c, v, st)
			return v, nil
		}
	}
	return "", errNoValue{c.Name, "no fresh value of the kind needed"}
}

func is6(v string) bool {
	a, err := netip.ParseAddr(v)
	return err == nil && a.Is6()
}

func is4(v string) bool {
	a, err := netip.ParseAddr(v)
	return err == nil && a.Is4()
}

// checkCrossListing configures a VRF in BGP with a neighbor in each
// family, and with one in the IPv4 family only, and compares what the
// switch lists in the other family with the model (L3 guide p.437).
func checkCrossListing(ctx context.Context, r *runner, u *unit) []Result {
	if reason := r.target.cannot(r.root.Child("router").Child("bgp")); reason != "" {
		return u.notRun(reason)
	}
	vaf := r.root.Child("router").Child("bgp").Child("vrf-address-family")
	nb := vaf.Child("neighbor")
	st := newState()
	vrf, err := r.b.value(vaf.Child("vrf"), st, false)
	if err != nil {
		return u.notRun(err.Error())
	}
	v4, err4 := r.b.pick(nb.Child("address"), st, is4)
	v6, err6 := r.b.pick(nb.Child("address"), st, is6)
	as, errAS := r.b.value(nb.Child("remote-as"), st, true)
	if err := errors.Join(err4, err6, errAS); err != nil {
		return u.notRun(err.Error())
	}
	around := conf.Clone(r.b.base)
	if err := errors.Join(r.b.needVRF(around, vrf, []string{"ipv4", "ipv6"}, st), r.b.needLocalAS(around, st)); err != nil {
		return u.notRun(err.Error())
	}
	family := func(afi, address string) conf.Tree {
		return conf.Tree{"afi": afi, "vrf": vrf, "neighbor": []conf.Tree{{"address": address, "remote-as": as}}}
	}
	with := func(families ...conf.Tree) conf.Tree {
		t := conf.Clone(around)
		bgp := holderAt(t, []conf.PathElem{{Name: "router"}, {Name: "bgp"}})
		bgp[vaf.Name] = append(entries(bgp, vaf.Name), families...)
		return t
	}
	both := r.probeTree(ctx, "bgp-cross-listing", vaf, around, with(family("ipv4", v4), family("ipv6", v6)))
	if err := r.restore(ctx, knownID("bgp-cross-listing")); err != nil {
		return []Result{both, notRun(knownID("bgp-cross-listing-one-family"), kindKnown, "", "", err.Error())}
	}
	one := r.probeTree(ctx, "bgp-cross-listing-one-family", vaf, around, with(family("ipv4", v4)))
	return []Result{both, one}
}

// checkVRFForwarding puts an interface with IPv4 and IPv6 addresses into a
// VRF and takes it out again, and compares what the switch drops and
// prints with the model (L3 guide p.562, p.564).
func checkVRFForwarding(ctx context.Context, r *runner, _ *unit) []Result {
	var out []Result
	for i, kind := range []string{"ve", "loopback", "tunnel"} {
		name := "vrf-forwarding-" + kind
		if i > 0 {
			if err := r.restore(ctx, knownID(name)); err != nil {
				out = append(out, notRun(knownID(name), kindKnown, "", "", err.Error()))
				continue
			}
		}
		out = append(out, r.vrfForwarding(ctx, name, kind))
	}
	return out
}

func (r *runner) vrfForwarding(ctx context.Context, name, kind string) Result {
	fail := func(err error) Result { return notRun(knownID(name), kindKnown, "", "", err.Error()) }
	inst, err := r.instanceAt("/interface/"+kind+"/ip/address", 1, nil)
	if err != nil {
		return fail(err)
	}
	node := r.root.Child("interface").Child(kind)
	forwarding := node.Child("vrf").Child("forwarding")
	st := newState()
	with := conf.Clone(inst.with)
	entry := holderAt(with, inst.holder[:2])
	v6, err := r.b.value(node.Child("ipv6").Child("address"), st, false)
	if err != nil {
		return fail(err)
	}
	holderAt(entry, []conf.PathElem{{Name: "ipv6"}})["address"] = []string{v6}
	vrf, err := r.b.value(forwarding, st, false)
	if err != nil {
		return fail(err)
	}
	if err := r.b.needVRF(with, vrf, []string{"ipv4", "ipv6"}, st); err != nil {
		return fail(err)
	}
	if x := touched(r.root, r.excl, r.base.tree, with); x != nil {
		return fail(fmt.Errorf("it would change %s, which is excluded: %s", x.Path, x.Reason))
	}
	setup := r.apply(ctx, r.base, with, knownID(name)+": an interface with addresses")
	if f := setupFailed(r, setup); f != "" {
		return fail(fmt.Errorf("its context could not be made (%s): %s", setup.at, f))
	}
	enter, _ := node.Line(entry, nil, false)
	set, _ := forwarding.Line(conf.Tree{}, vrf, false)
	unset, _ := forwarding.Line(conf.Tree{}, vrf, true)
	in, m := r.rawTrial(ctx, name, setup.after, with, []string{enter, set, exitLine}, fmt.Sprintf("%q on an interface with addresses", set))
	warned := func(m move) bool {
		return len(m.results) > 1 && strings.Contains(m.results[1].Output, "Warning")
	}
	if m.err == nil && !warned(m) {
		in.Status = Differs
		in.Observed += fmt.Sprintf("\n%q prints no warning", set)
	}
	_, inVRF := r.expect(with, texts([]string{enter, set, exitLine}))
	back, m2 := r.rawTrial(ctx, name, m.after, inVRF, []string{enter, unset, exitLine}, fmt.Sprintf("%q", unset))
	if back.Status == Differs || (m2.err == nil && !warned(m2)) {
		in.Status = Differs
		in.Observed += fmt.Sprintf("\nthen %q: %s", unset, back.Observed)
		if !warned(m2) {
			in.Observed += " (no warning)"
		}
	}
	return in
}

const exitLine = "exit"

func texts(lines []string) []session.Line {
	out := make([]session.Line, len(lines))
	for i, l := range lines {
		out[i] = session.Line{Text: l}
	}
	return out
}

// checkFreeText types free text with a run of blanks and quotes, and
// compares how the switch prints it with the model.
func checkFreeText(ctx context.Context, r *runner, _ *unit) []Result {
	const line = `snmp-server location conftest  free   "text in quotes"`
	without := conf.Clone(r.b.base)
	delete(tree(without, "snmp-server"), "location")
	if x := touched(r.root, r.excl, r.base.tree, without); x != nil {
		return []Result{notRun(knownID("free-text"), kindKnown, "", "", "it would change "+x.Path+": "+x.Reason)}
	}
	setup := r.apply(ctx, r.base, without, knownID("free-text")+": no location")
	if f := setupFailed(r, setup); f != "" {
		return []Result{notRun(knownID("free-text"), kindKnown, "", "", f)}
	}
	res, _ := r.rawTrial(ctx, "free-text", setup.after, without, []string{line}, "free text with blanks and quotes")
	return []Result{res}
}

// checkLAGPrimary takes the primary port out of a deployed LAG, which the
// manual says the switch refuses (L2 guide p.146) and the model takes.
func checkLAGPrimary(ctx context.Context, r *runner, _ *unit) []Result {
	const name = "lag-primary-removal"
	if len(r.set.TestPorts) < 2 {
		return []Result{notRun(knownID(name), kindKnown, "", "", "needs two test ports (-test-ports)")}
	}
	inst, err := r.instanceAt("/lag/deploy", 1, nil)
	if err != nil {
		return []Result{notRun(knownID(name), kindKnown, "", "", err.Error())}
	}
	setup := r.apply(ctx, r.base, inst.with, knownID(name)+": a deployed LAG")
	if f := setupFailed(r, setup); f != "" {
		return []Result{notRun(knownID(name), kindKnown, "", "", f)}
	}
	lag := r.root.Child("lag")
	entry := holderAt(conf.Clone(inst.with), inst.holder)
	primary, _ := entry["primary-port"].(string)
	enter, _ := lag.Line(entry, nil, false)
	remove, _ := lag.Child("ports").Line(entry, []string{primary}, true)
	res, _ := r.rawTrial(ctx, name, setup.after, inst.with, []string{enter, remove, exitLine}, fmt.Sprintf("%q, the primary port", remove))
	return []Result{res}
}

// checkRouterInterface takes the virtual interface away from a VLAN while
// the interface has an address.
func checkRouterInterface(ctx context.Context, r *runner, _ *unit) []Result {
	const name = "router-interface-removal"
	inst, err := r.instanceAt("/interface/ve/ip/address", 1, nil)
	if err != nil {
		return []Result{notRun(knownID(name), kindKnown, "", "", err.Error())}
	}
	setup := r.apply(ctx, r.base, inst.with, knownID(name)+": a VLAN with a routed interface")
	if f := setupFailed(r, setup); f != "" {
		return []Result{notRun(knownID(name), kindKnown, "", "", f)}
	}
	ve := inst.holder[1].Keys["id"]
	vlan := r.root.Child("vlan")
	for _, e := range entries(inst.with, "vlan") {
		if e["router-interface"] != ve {
			continue
		}
		enter, _ := vlan.Line(e, nil, false)
		remove, _ := vlan.Child("router-interface").Line(e, ve, true)
		res, _ := r.rawTrial(ctx, name, setup.after, inst.with, []string{enter, remove, exitLine}, fmt.Sprintf("%q while the interface has an address", remove))
		return []Result{res}
	}
	return []Result{notRun(knownID(name), kindKnown, "", "", "no VLAN routes through the interface")}
}

// checkNoVRF removes a VRF while an interface with an address is in it.
func checkNoVRF(ctx context.Context, r *runner, _ *unit) []Result {
	const name = "no-vrf-side-effect"
	inst, err := r.instanceAt("/interface/ve/vrf/forwarding", 1, nil)
	if err != nil {
		return []Result{notRun(knownID(name), kindKnown, "", "", err.Error())}
	}
	with := conf.Clone(inst.with)
	iface := holderAt(with, inst.holder[:2])
	addr, err := r.b.value(r.root.Child("interface").Child("ve").Child("ip").Child("address"), newState(), false)
	if err != nil {
		return []Result{notRun(knownID(name), kindKnown, "", "", err.Error())}
	}
	holderAt(iface, []conf.PathElem{{Name: "ip"}})["address"] = []string{addr}
	setup := r.apply(ctx, r.base, with, knownID(name)+": an interface with an address in a VRF")
	if f := setupFailed(r, setup); f != "" {
		return []Result{notRun(knownID(name), kindKnown, "", "", f)}
	}
	vrfName, _ := tree(iface, "vrf")["forwarding"].(string)
	remove, _ := r.root.Child("vrf").Line(conf.Tree{"name": vrfName}, nil, true)
	res, _ := r.rawTrial(ctx, name, setup.after, with, []string{remove}, fmt.Sprintf("%q while an interface with an address is in it", remove))
	return []Result{res}
}
