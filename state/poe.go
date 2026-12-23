package state

import (
	"context"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/oper"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
)

const (
	showInlinePower       = "show inline power"
	showInlinePowerDetail = "show inline power detail"
)

var poeModule, poeRoot = module("poe", "Power over Ethernet of a FastIron switch, as it reports it.",
	oper.Leaf("capacity", oper.Uint32, "The power the switch can supply, in milliwatts; the sum over the units of a stack"),
	oper.Leaf("free", oper.Uint32, "The power not allocated, in milliwatts"),
	oper.List("port", leafName, "Ports that can supply power",
		oper.Leaf(leafName, oper.Str),
		oper.Leaf("admin-state", oper.Str, "on or off"),
		oper.Leaf("oper-state", oper.Str, "on, off, or another state as printed in lower case"),
		oper.Leaf("consumed", oper.Uint32, "Milliwatts"),
		oper.Leaf("allocated", oper.Uint32, "Milliwatts"),
		oper.Leaf("pd-type", oper.Str),
		oper.Leaf("pd-class", oper.Str),
		oper.Leaf("priority", oper.Uint32),
		oper.Leaf("fault", oper.Str),
	),
	oper.List(nodeUnit, leafID, "Units with a PoE controller",
		oper.Leaf(leafID, oper.Str),
		oper.Leaf(leafFirmware, oper.Str, "The version of the firmware of the PoE controller, as printed; with its build as the file of the firmware names it, 02.3.9.b036 for 02.3.9 Build 036"),
	))

const leafFirmware = "firmware-version"

func poe() oper.Area {
	return oper.Area{Name: "poe", Schema: poeModule, Every: time.Minute, Read: readPoE}
}

var poeCapacity = regexp.MustCompile(`Total is ([0-9]+) mWatts\. Current Free is ([0-9]+) mWatts`)

// poeClass is the word before the class of a powered device.
const poeClass = "Class"

// readPoE reads "show inline power" of an ICX6430-C12 on 08.0.30u; an
// ICX6610 without PoE prints nothing.
//
//	Power Capacity:    	Total is 68000 mWatts. Current Free is 31000 mWatts.
//	 Port	Admin 	Oper    ---Power(mWatts)---  PD Type  PD Class  Pri  Fault/
//	  1/1/1	On 	On          2300       7000  802.3af  Class 2     3  n/a
func readPoE(ctx context.Context, q oper.Shower, _ conf.Tree) (conf.Tree, []string, error) {
	text, err := ask(ctx, q, showInlinePower)
	if err != nil {
		return nil, nil, err
	}
	var b builder
	s := poeRoot.Child("port")
	tree := conf.Tree{}
	var ports []conf.Tree
	capacity, free, found := 0, 0, false
	for _, l := range oper.Lines(text) {
		if m := poeCapacity.FindStringSubmatch(l); m != nil {
			c, _ := strconv.Atoi(m[1])
			f, _ := strconv.Atoi(m[2])
			capacity, free, found = capacity+c, free+f, true
			continue
		}
		f := strings.Fields(l)
		if len(f) == 0 || !portRE.MatchString(f[0]) {
			// Headings, rules and totals.
			continue
		}
		if len(f) < 8 {
			b.Skip(showInlinePower + ": " + l)
			continue
		}
		e := conf.Tree{leafName: f[0], "admin-state": strings.ToLower(f[1]), "oper-state": strings.ToLower(f[2])}
		b.Put(e, s, "consumed", f[3])
		b.Put(e, s, "allocated", f[4])
		rest := f[5:]
		if !oper.None(rest[0]) {
			e["pd-type"] = rest[0]
		}
		switch {
		case rest[1] == poeClass && len(rest) > 3:
			e["pd-class"] = rest[2]
			rest = rest[3:]
		default:
			if !oper.None(rest[1]) {
				e["pd-class"] = rest[1]
			}
			rest = rest[2:]
		}
		if len(rest) > 0 {
			b.Put(e, s, "priority", rest[0])
			if fault := strings.Join(rest[1:], " "); !oper.None(fault) {
				e["fault"] = fault
			}
		}
		ports = append(ports, e)
	}
	if found {
		tree["capacity"], tree["free"] = strconv.Itoa(capacity), strconv.Itoa(free)
	}
	if len(ports) > 0 {
		tree["port"] = ports
	}
	if !found && len(ports) == 0 {
		return tree, b.Skipped, nil
	}
	detail, ok, err := b.answer(ctx, q, showInlinePowerDetail)
	if err != nil {
		return nil, nil, err
	}
	if ok {
		var units []conf.Tree
		firmware := ParsePoEFirmware(detail)
		for _, id := range slices.Sorted(maps.Keys(firmware)) {
			units = append(units, conf.Tree{leafID: id, leafFirmware: firmware[id]})
		}
		if len(units) > 0 {
			tree[nodeUnit] = units
		}
	}
	return tree, b.Skipped, nil
}

var (
	// poeStack heads what "show inline power detail" tells of a unit: "POE
	// Details Info. On Stack 1 :".
	poeStack = regexp.MustCompile(`(?i)\bOn Stack ([0-9]+)\s*:`)
	poeRule  = regexp.MustCompile(`^-+$`)
)

// ParsePoEFirmware reads the version of the PoE firmware of each unit from
// "show inline power detail", as the command reference prints it (p.1224)
// and an ICX6430-C12 on 08.0.30u does, which adds the build
// ("02.3.9 Build 036"): a version with a build reads as the file names it,
// 02.3.9.b036.
//
//	POE Details Info. On Stack 1 :
//	General PoE Data:
//	+++++++++++++++++
//	Firmware
//	Version
//	--------
//	02.1.0
func ParsePoEFirmware(text string) map[string]string {
	out := map[string]string{}
	unit, heads := "1", 0
	for _, l := range oper.Lines(text) {
		l = strings.TrimSpace(l)
		if m := poeStack.FindStringSubmatch(l); m != nil {
			unit, heads = m[1], 0
			continue
		}
		switch {
		case l == "":
		case heads == 0 && l == "Firmware", heads == 1 && l == "Version", heads == 2 && poeRule.MatchString(l):
			heads++
		case heads == 3:
			f := strings.Fields(l)
			out[unit] = f[0]
			if len(f) == 3 && strings.EqualFold(f[1], "Build") {
				out[unit] += ".b" + f[2]
			}
			heads = 0
		default:
			heads = 0
		}
	}
	return out
}
