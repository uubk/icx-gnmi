package state

import (
	"regexp"
	"strings"

	"github.com/uubk/gnxi-kit/v2/cli/oper"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/icx-gnmi/v2/fastiron"
)

// unitHead starts the part of a unit in "show flash", "show memory" and
// "show license".
var unitHead = regexp.MustCompile(`^Stack unit ([0-9]+):`)

var (
	// stackPortsRow is a unit in "show stack stack-ports" of an ICX6610
	// stack on 08.0.30u, below a drawing of the stack that is not read:
	//
	//	U#  Stack-port1                                  Stack-port2
	//	1   up (1/2/1-1/2/2)                             dn (1/2/6)
	//	    up ports: 1/2/1, 1/2/2, 1/2/3, 1/2/4, 1/2/5
	stackPortsRow = regexp.MustCompile(`^([0-9]+)\s+(up|dn|none)\s*(?:\(([^)]*)\))?\s+(up|dn|none)\s*(?:\(([^)]*)\))?\s*$`)
	stackPortsUp  = regexp.MustCompile(`^\s+up ports:\s*(.*)$`)
)

// stackPortStates are the states of a stack port as the switch abbreviates
// them; one without a port is left out.
var stackPortStates = map[string]string{"up": stateUp, "dn": stateDown}

func (r *hardwareReader) stackPorts(text string) {
	var cur conf.Tree
	for _, l := range oper.Lines(text) {
		if m := stackPortsRow.FindStringSubmatch(l); m != nil {
			cur = r.unit(m[1])
			var ports []conf.Tree
			for i, id := range []string{"1", "2"} {
				state, ok := stackPortStates[m[2+2*i]]
				if !ok {
					continue
				}
				e := conf.Tree{leafID: id, "state": state}
				if m[3+2*i] != "" {
					e["ports"] = m[3+2*i]
				}
				ports = append(ports, e)
			}
			if len(ports) > 0 {
				cur[nodeStackPort] = ports
			}
		} else if m := stackPortsUp.FindStringSubmatch(l); m != nil && cur != nil {
			if up := strings.FieldsFunc(m[1], func(c rune) bool { return c == ',' || c == ' ' }); len(up) > 0 {
				cur[leafUpPorts] = up
			}
		}
	}
}

var (
	// flashImage is an image in "show flash": "Compressed Pri Code size =
	// 8563580, Version:08.0.30uT311 (ICX64S08030u.bin)"; the boot monitor
	// has no file.
	flashImage = regexp.MustCompile(`^\s*Compressed (Pri Code|Sec Code|Boot-Monitor Image) size = ([0-9]+), Version:(\S+)(?:\s+\((.*)\))?`)
	flashFree  = regexp.MustCompile(`^\s*Code Flash Free Space = ([0-9]+)`)
)

// FlashBoot is the boot code, of which a unit holds one; the code flashes
// are named as the commands name them (fastiron.FlashPrimary,
// fastiron.FlashSecondary).
const FlashBoot = "boot-monitor"

var flashNames = map[string]string{"Pri Code": fastiron.FlashPrimary, "Sec Code": fastiron.FlashSecondary, "Boot-Monitor Image": FlashBoot}

// FlashUnit is the flash of a unit as "show flash" tells of it.
type FlashUnit struct {
	ID     string
	Images []FlashImage
	// Free is the free space of the code flash in bytes, as printed; empty
	// where the switch tells none.
	Free string
}

// Boot is the version of the boot code of the unit as printed, like
// 10.1.05T310; empty where the switch tells none.
func (u FlashUnit) Boot() string {
	for _, img := range u.Images {
		if img.Name == FlashBoot {
			return img.Version
		}
	}
	return ""
}

// FlashImage is an image in the flash of a unit.
type FlashImage struct {
	// Name is fastiron.FlashPrimary, fastiron.FlashSecondary or FlashBoot.
	Name string
	// Size is its size in bytes as printed, Version its version, and File
	// the file the image was built as, empty for the boot monitor.
	Size, Version, File string
}

// ParseFlash reads "show flash" of an ICX6430 and an ICX6610 stack on
// 08.0.30u, and returns the lines it does not know with it.
func ParseFlash(text string) (units []FlashUnit, unknown []string) {
	unit := func() *FlashUnit {
		if len(units) == 0 {
			units = append(units, FlashUnit{ID: "1"})
		}
		return &units[len(units)-1]
	}
	for _, l := range oper.Lines(text) {
		if m := unitHead.FindStringSubmatch(l); m != nil {
			units = append(units, FlashUnit{ID: m[1]})
		} else if m := flashImage.FindStringSubmatch(l); m != nil {
			u := unit()
			u.Images = append(u.Images, FlashImage{Name: flashNames[m[1]], Size: m[2], Version: m[3], File: m[4]})
		} else if m := flashFree.FindStringSubmatch(l); m != nil {
			unit().Free = m[1]
		} else if strings.TrimSpace(l) != "" {
			unknown = append(unknown, l)
		}
	}
	return units, unknown
}

func (r *hardwareReader) flash(text string) {
	s := hardwareRoot.Child(nodeUnit)
	units, unknown := ParseFlash(text)
	for _, u := range units {
		unit := r.unit(u.ID)
		for _, img := range u.Images {
			e := conf.Tree{leafName: img.Name, "version": img.Version}
			r.Put(e, s.Child(nodeImage), "size", img.Size)
			if img.File != "" {
				e["file"] = img.File
			}
			images, _ := unit[nodeImage].([]conf.Tree)
			unit[nodeImage] = append(images, e)
		}
		if u.Free != "" {
			r.Put(unit, s, leafFlashFree, u.Free)
		}
	}
	for _, l := range unknown {
		r.Skip(showFlash + ": " + l)
	}
}

const (
	bootConfigured = "Boot system preference(Configured):"
	bootDefault    = "Boot system preference(Default):"
	bootUseDefault = "Use Default"
	bootPrefix     = "Boot system "
)

// ParseBootPreference reads "show boot-preference" of an ICX6430 and an
// ICX6610 on 08.0.30u: the order configured, empty where it says "Use
// Default", the default one, and the lines it does not know. An entry is
// what follows "Boot system": "flash primary".
//
//	Boot system preference(Configured):
//		Use Default
//
//	Boot system preference(Default):
//		Boot system flash primary
//		Boot system flash secondary
func ParseBootPreference(text string) (configured, standard, unknown []string) {
	var into *[]string
	for _, l := range oper.Lines(text) {
		switch l = strings.TrimSpace(l); {
		case l == "":
		case l == bootConfigured:
			into = &configured
		case l == bootDefault:
			into = &standard
		case into == nil:
			unknown = append(unknown, l)
		case l != bootUseDefault:
			*into = append(*into, strings.TrimPrefix(l, bootPrefix))
		}
	}
	return configured, standard, unknown
}

// boot serves the order configured, or the default one.
func (r *hardwareReader) boot(text string) {
	configured, standard, unknown := ParseBootPreference(text)
	for _, l := range unknown {
		r.Skip(showBoot + ": " + l)
	}
	if len(configured) == 0 {
		configured = standard
	}
	if len(configured) > 0 {
		r.tree[leafBoot] = configured
	}
}

// licenseHeader starts the head of the table of "show license".
const licenseHeader = "Index "

// licenseColumns part the columns of a licence: two blanks or more, or a
// tab.
var licenseColumns = regexp.MustCompile(`\s{2,}|\t`)

// licenses reads "show license" of an ICX6610 stack on 08.0.30u; the
// ICX6430 does not know the command.
//
//	Index    Lic Mode        Lic Name               Lid/Serial No  Lic Type    Status     Lic Period    Lic Capacity
//	Stack unit 1:
//	1        Node Lock       ICX6610-10G-LIC-POD    abcDEFghIJK    Normal      Invalid    Unlimited 	8
func (r *hardwareReader) licenses(text string) {
	s := hardwareRoot.Child(nodeUnit).Child(nodeLicense)
	var cur conf.Tree
	for _, l := range oper.Lines(text) {
		if m := unitHead.FindStringSubmatch(l); m != nil {
			cur = r.unit(m[1])
			continue
		}
		if strings.TrimSpace(l) == "" || strings.HasPrefix(l, licenseHeader) {
			continue
		}
		f := licenseColumns.Split(strings.TrimSpace(l), -1)
		e := conf.Tree{}
		if len(f) >= 8 {
			r.Put(e, s, "index", f[0])
		}
		if _, ok := e["index"]; !ok {
			r.Skip(showLicense + ": " + l)
			continue
		}
		e["mode"], e[leafName], e["lid"], e["type"], e["status"], e["period"] = f[1], f[2], f[3], f[4], f[5], f[6]
		r.Put(e, s, "capacity", f[7])
		if cur == nil {
			cur = r.unit("1")
		}
		held, _ := cur[nodeLicense].([]conf.Tree)
		cur[nodeLicense] = append(held, e)
	}
}
