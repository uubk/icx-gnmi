package sim

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
)

// Where SCP puts boot code and PoE firmware ("flash:bootrom", upgrade guide
// p.29; "firmware:stackid:1", admin guide p.321), and what tells of the
// firmware. What the switch answers a file it refuses there is in no
// manual.
const (
	scpBootrom       = "flash:bootrom"
	scpFirmware      = "firmware"
	scpStackID       = "stackid"
	scpNoPoE         = "Error: No PoE controller in the unit"
	cmdShowPoEDetail = "show inline power detail"
	// bootMagic and poeMagic start the boot code and the PoE firmware the
	// fake switch takes: a line with the name and the version, then
	// anything.
	bootMagic = "FASTIRON-SIM-BOOT"
	poeMagic  = "FASTIRON-SIM-POE"
	// defaultBoot is the boot code of an ICX6610 on 08.0.30u.
	defaultBoot = "10.1.00T7f5"
)

// bootNames is what the boot code of a platform is named after (admin
// guide p.89).
var bootNames = map[string]string{"ICX64": "kxz", "FCX": "grz"}

// BootCode returns boot code of size bytes that the fake switch takes for
// the file name, like kxz10105, and shows as version, like 10.1.05T310.
func BootCode(name, version string, size int) []byte { return file(bootMagic, name, version, size) }

// PoEFirmware returns PoE firmware of size bytes that the fake switch takes
// for a file of product, like icx64xx, and shows as version, like 02.1.0.
func PoEFirmware(product, version string, size int) []byte {
	return file(poeMagic, product, version, size)
}

func file(magic, name, version string, size int) []byte {
	head := fmt.Sprintf("%s %s %s\n", magic, name, version)
	out := make([]byte, max(size, len(head)))
	copy(out, head)
	for i := len(head); i < len(out); i++ {
		out[i] = byte(i)
	}
	return out
}

func (f *Flash) boot() string {
	if f.Boot == "" {
		return defaultBoot
	}
	return f.Boot
}

// BootState returns the boot code and the PoE firmware of the units.
func (s *Switch) BootState() (boot string, poe map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Flash.boot(), maps.Clone(s.Flash.PoE)
}

// storeBoot makes the boot code with the header h the one of the switch,
// which takes it whole before it writes it; one of another platform is
// refused.
func (s *Switch) storeBoot(h []string) string {
	want := bootNames[platform(s.runningLabel())]
	if len(h) != 3 || h[0] != bootMagic || want == "" || !strings.HasPrefix(h[1], want) {
		return scpWrongFile
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Flash.Boot = h[2]
	return ""
}

// poeUnit refuses a unit without a PoE controller.
func (s *Switch) poeUnit(unit string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.Flash.PoE[unit]; !ok {
		return scpNoPoE
	}
	return ""
}

// storePoE makes the firmware with the header h the one of unit, which
// programs it for a while.
func (s *Switch) storePoE(unit string, h []string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.Flash
	if len(h) != 3 || h[0] != poeMagic || h[1] != f.PoEProduct {
		return scpWrongFile
	}
	f.PoE[unit] = h[2]
	f.programming, f.programmed = f.Programs, unit
	return ""
}

// showPoEDetail is "show inline power detail", as the command reference
// prints it (p.1224): the firmware of each unit with a PoE controller.
func (s *Switch) showPoEDetail() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.Flash
	var lines []string
	for _, unit := range slices.Sorted(maps.Keys(f.PoE)) {
		lines = append(lines, "Power Supply Data On stack "+unit+":", "++++++++++++++++++", "Power Supply #1:",
			"\tMax Curr:    7.5 Amps", "\tVoltage:    54.0 Volts", "\tCapacity:    410 Watts")
		if f.programming > 0 && f.programmed == unit {
			f.programming--
			continue
		}
		lines = append(lines, "POE Details Info. On Stack "+unit+" :", "General PoE Data:", "+++++++++++++++++", "Firmware", "Version", "--------", f.PoE[unit],
			"Cumulative Port State Data:", "+++++++++++++++++++++++++++")
	}
	return strings.Join(lines, "\n")
}

// kindOf is the kind of image the label names: AnyImage where it tells
// none.
func kindOf(label string) conf.Image {
	switch m := platformRE.FindStringSubmatch(label); {
	case m == nil:
		return conf.AnyImage
	case m[2] == "R":
		return conf.RouterImage
	}
	return conf.SwitchImage
}

// older tells whether the version a is older than b, as 10.1.00 than
// 10.1.05.
func older(a, b string) bool {
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(x) && i < len(y); i++ {
		m, _ := strconv.Atoi(x[i])
		n, _ := strconv.Atoi(y[i])
		if m != n {
			return m < n
		}
	}
	return len(x) < len(y)
}
