package device

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// PackageKind is what a file holds that a switch is given.
type PackageKind int

const (
	// PackageImage is an application image, the flash code a code flash
	// holds: ICX64S08030u.bin, FCXR08030u.bin (admin guide p.89).
	PackageImage PackageKind = iota + 1
	// PackageBootCode is the boot code, of which a unit holds one:
	// kxz10105.bin, grz10100.bin (admin guide p.89).
	PackageBootCode
	// PackagePoE is the firmware of the PoE controller of a unit:
	// icx64xx_poeplus_02.1.0.b004.fw (admin guide p.318).
	PackagePoE
)

var kindNames = map[PackageKind]string{PackageImage: "an application image", PackageBootCode: "boot code", PackagePoE: "PoE firmware"}

func (k PackageKind) String() string { return kindNames[k] }

// Suffixes of the files, and where SCP puts them: "scp file
// user@switch:flash:secondary" (upgrade guide p.30), "flash:bootrom"
// (p.29), "firmware:stackid:1" (admin guide p.321).
const (
	imageSuffix    = ".bin"
	firmwareSuffix = ".fw"
	scpFlash       = "flash:"
	scpBootCode    = "flash:bootrom"
	scpFirmware    = "firmware:stackid:"
	// oldestRelease is the first release whose configuration a switch on
	// 08.0.xx reads as it is: an older one is reached with "downgrade_to"
	// and the legacy configuration (upgrade guide p.37), by hand.
	oldestRelease = "08000"
	// maxBootCode bounds boot code: 370695 bytes (grz10100, an ICX6610),
	// 774980 (kxz07400, admin guide p.86). An application image is 5 MB
	// and more, and must never reach the boot flash under a wrong name.
	maxBootCode = 2 << 20
)

// Ack is what a request acknowledges to have something done that is not
// done on the name of a file alone.
type Ack string

const (
	// AckBootCode lets boot code be written: a unit holds one, and with a
	// bad one it does not start.
	AckBootCode Ack = "boot-code"
	// AckPoE lets PoE firmware be written: the unit cuts the power of its
	// ports meanwhile (admin guide p.318).
	AckPoE Ack = "poe-firmware"
	// AckKind lets a router image replace a switch image, or the reverse:
	// each has commands the other lacks.
	AckKind Ack = "image-kind"
	// AckRelease lets an image of another release be installed.
	AckRelease Ack = "release"
)

// Acks are the acknowledgements a request may state.
func Acks() []Ack { return []Ack{AckBootCode, AckPoE, AckKind, AckRelease} }

// ErrNotAcknowledged reports a request that lacks an Ack for what it asks.
var ErrNotAcknowledged = errors.New("not acknowledged")

// Package is what the name of a file tells of it. The file is not read: a
// file under the name of another is told apart only by the switch.
type Package struct {
	Kind PackageKind
	// Name is the name of the file without its directory and suffix: the
	// label of an image, as ICX64S08030u.
	Name string
	// Platform is the platform of an image, as ICX64 and FCX, the three
	// letters of boot code, as kxz, and the product of PoE firmware, as
	// icx64xx.
	Platform string
	// Router tells a router image from a switch image, and Release is the
	// release of an image in five digits, as 08030.
	Router  bool
	Release string
	// Version is the version of boot code as "show flash" prints it before
	// its T, as 10.1.05, and that of PoE firmware, as 02.1.0.b004.
	Version string
}

var (
	// labelRE parts the label of an image: the platform, R for a router
	// image or S for a switch image, and the release with what follows it,
	// as ICX64, S, 08030 and u of ICX64S08030u (admin guide p.89).
	labelRE = regexp.MustCompile(`(?i)^([A-Z][A-Z0-9]*?)([RS])([0-9]{5})([A-Z0-9]*)$`)
	// bootRE parts the name of boot code: kxz and 10.1.05 of kxz10105.
	bootRE = regexp.MustCompile(`^([a-z]{3})([0-9]{2})([0-9])([0-9]{2})$`)
	// poeRE parts the name of PoE firmware: icx64xx and 02.1.0.b004 of
	// icx64xx_poeplus_02.1.0.b004.
	poeRE = regexp.MustCompile(`^([a-z0-9]+)_(?:poe|poeplus|poh)_([0-9][0-9a-z.]*)$`)
)

// Label is the name of the software of an image file: its base name
// without ".bin", as "FCXR08030u" of "ICX6610-FCX/FCXR08030u.bin".
func Label(file string) string {
	base := path.Base(strings.TrimSpace(file))
	if n := len(base) - len(imageSuffix); n > 0 && strings.EqualFold(base[n:], imageSuffix) {
		return base[:n]
	}
	return base
}

// ParsePackage tells what a file is by its name, as the manuals name the
// files of a release. A name that is none of them is ErrIncompatible:
// nothing is copied to a switch as a guess.
func ParsePackage(file string) (Package, error) {
	base := path.Base(strings.TrimSpace(file))
	name, suffix := base, ""
	for _, s := range []string{imageSuffix, firmwareSuffix} {
		if n := len(base) - len(s); n > 0 && strings.EqualFold(base[n:], s) {
			name, suffix = base[:n], s
		}
	}
	var p Package
	lower := strings.ToLower(name)
	if m := labelRE.FindStringSubmatch(name); m != nil {
		p = Package{Kind: PackageImage, Name: name, Platform: strings.ToUpper(m[1]), Router: strings.EqualFold(m[2], "R"), Release: m[3]}
	} else if m := bootRE.FindStringSubmatch(lower); m != nil {
		p = Package{Kind: PackageBootCode, Name: lower, Platform: m[1], Version: m[2] + "." + m[3] + "." + m[4]}
	} else if m := poeRE.FindStringSubmatch(lower); m != nil {
		p = Package{Kind: PackagePoE, Name: lower, Platform: m[1], Version: m[2]}
	} else {
		return Package{}, fmt.Errorf("%w: %q does not tell what it is: an application image is named as ICX64S08030u.bin or FCXR08030u.bin, "+
			"boot code as kxz10105.bin or grz10100.bin, PoE firmware as icx64xx_poeplus_02.1.0.b004.fw", ErrIncompatible, file)
	}
	if want := p.suffix(); suffix != "" && suffix != want {
		return Package{}, fmt.Errorf("%w: %q is named as %s, whose file ends in %s", ErrIncompatible, file, p.Kind, want)
	}
	return p, nil
}

// suffix ends the name of the file.
func (p Package) suffix() string {
	if p.Kind == PackagePoE {
		return firmwareSuffix
	}
	return imageSuffix
}

// File is the name of the file, as the switch is told it.
func (p Package) File() string { return p.Name + p.suffix() }

// family is a line of switches that share their images.
type family struct {
	// platform starts the label of its application images, and models the
	// names of its hardware in "show version" ("HW: Stackable
	// ICX6430-C12").
	platform string
	models   []string
	// switchOnly are the models without a router image: "ICX64Rxxxxx.bin
	// (Layer 3 - ICX 6450 only)" (admin guide p.89), "ICX 6430 devices can
	// hold only two Layer 2 images" (upgrade guide p.15).
	switchOnly []string
	// boot starts the name of its boot code (admin guide p.89), and
	// bootType ends the version "show flash" prints of it: 10.1.05T310 on
	// an ICX6430, 10.1.00T7f5 on an ICX6610, both on 08.0.30u.
	boot, bootType string
	// bootCode is the boot code a release runs with, by the five digits of
	// the release. The manuals leave it to the release notes ("Software
	// image files for Release 08.0.xx", upgrade guide p.23): each entry is
	// what a switch on that release was seen to hold.
	bootCode map[string]string
	// poe is the product its PoE firmware is named after, by the start of
	// the model, the longest first; empty for a model the manual names no
	// firmware for (admin guide p.318, table 48).
	poe []modelFirmware
}

type modelFirmware struct{ model, product string }

var families = []family{
	{
		platform: "ICX64", models: []string{"ICX6430", "ICX6450"}, switchOnly: []string{"ICX6430"},
		boot: "kxz", bootType: "310",
		// An ICX6430-C12 on 08.0.30u holds 10.1.05T310.
		bootCode: map[string]string{"08030": "10.1.05"},
		// The table has a line for the ICX 6450-C12 and one for "ICX
		// 64xx": which of them an ICX6430-C12 is, it does not say.
		poe: []modelFirmware{{"ICX6450-C12", "icx64xxc12"}, {"ICX6430-C12", ""}, {"ICX64", "icx64xx"}},
	},
	{
		platform: "FCX", models: []string{"ICX6610", "FCX"},
		boot: "grz", bootType: "7f5",
		// An ICX6610 stack on 08.0.30u holds 10.1.00T7f5 (grz10100).
		bootCode: map[string]string{"08030": "10.1.00"},
		poe:      []modelFirmware{{"", "fcx"}},
	},
}

// familyOf is the family of the hardware model.
func familyOf(model string) (family, bool) {
	for _, f := range families {
		if slices.ContainsFunc(f.models, func(m string) bool { return strings.HasPrefix(model, m) }) {
			return f, true
		}
	}
	return family{}, false
}

// firmwareFor is the product the PoE firmware of model is named after.
func (f family) firmwareFor(model string) string {
	for _, m := range f.poe {
		if strings.HasPrefix(model, m.model) {
			return m.product
		}
	}
	return ""
}

// versionBefore tells whether the version a of boot code is older than b:
// 10.1.00 than 10.1.05.
func versionBefore(a, b string) bool {
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(x) && i < len(y); i++ {
		m, errM := strconv.Atoi(x[i])
		n, errN := strconv.Atoi(y[i])
		switch {
		case errM != nil || errN != nil:
			if x[i] != y[i] {
				return x[i] < y[i]
			}
		case m != n:
			return m < n
		}
	}
	return len(x) < len(y)
}

// bootVersion parts the version "show flash" prints of the boot code into
// the version and what follows its T: 10.1.05 and 310 of 10.1.05T310.
func bootVersion(shown string) (version, kind string) {
	version, kind, _ = strings.Cut(shown, "T")
	return version, kind
}

// bootCodes is the version of the boot code of each unit, without its T,
// once every unit shows one of the family f. A stack of several platforms
// shows several kinds: its boot code is loaded by hand (upgrade guide
// p.35).
func (f Firmware) bootCodes(fam family) ([]string, error) {
	var out []string
	for _, u := range f.Units {
		if u.Boot() == "" {
			return nil, fmt.Errorf("%w: \"show flash\" tells no boot code of unit %s", ErrIncompatible, u.ID)
		}
		version, kind := bootVersion(u.Boot())
		if kind != fam.bootType {
			return nil, fmt.Errorf("%w: unit %s shows the boot code %s, and that of a %s ends in T%s: the units are not of one platform, or not what the gateway takes them for",
				ErrIncompatible, u.ID, u.Boot(), fam.platform, fam.bootType)
		}
		out = append(out, version)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: \"show flash\" tells of no unit", ErrIncompatible)
	}
	return out, nil
}

// family is the family of the switch, which its model and the label of the
// software it runs must both tell.
func (f Firmware) family() (family, []string, error) {
	fam, ok := familyOf(f.Model)
	if !ok {
		return family{}, nil, fmt.Errorf("%w: the gateway knows no boot code and no firmware of the model %q", ErrIncompatible, f.Model)
	}
	run := labelRE.FindStringSubmatch(f.Label)
	if run == nil || !strings.EqualFold(run[1], fam.platform) {
		return family{}, nil, fmt.Errorf("%w: the switch (%s) runs %q, which is no image of %s", ErrIncompatible, f.Model, f.Label, fam.platform)
	}
	return fam, run, nil
}

// acknowledged checks that acks holds ack, which why asks for.
func acknowledged(acks []Ack, ack Ack, why string) error {
	if slices.Contains(acks, ack) {
		return nil
	}
	return fmt.Errorf("%w: %s; a request that means it acknowledges %q", ErrNotAcknowledged, why, ack)
}

// admitsImage checks the application image p against the switch: the
// platform of the software it runs, and for another kind of image or
// another release the acknowledgement of the request and the boot code the
// units hold. Its errors are ErrIncompatible and ErrNotAcknowledged.
func (f Firmware) admitsImage(p Package, acks []Ack) error {
	run := labelRE.FindStringSubmatch(f.Label)
	if run == nil {
		return fmt.Errorf("%w: the label %q of the software it runs tells no platform to compare with", ErrIncompatible, f.Label)
	}
	what := fmt.Sprintf("the switch (%s) runs %s", f.Model, f.Label)
	if !strings.EqualFold(p.Platform, run[1]) {
		return fmt.Errorf("%w: %s is an image for %s, and %s", ErrIncompatible, p.Name, p.Platform, what)
	}
	router, release := strings.EqualFold(run[2], "R"), run[3]
	if p.Router == router && p.Release == release {
		return nil
	}
	fam, _, err := f.family()
	if err != nil {
		return fmt.Errorf("%w; only an image of the kind and the release it runs is taken", err)
	}
	if p.Router != router {
		if p.Router && slices.ContainsFunc(fam.switchOnly, func(m string) bool { return strings.HasPrefix(f.Model, m) }) {
			return fmt.Errorf("%w: %s is a router image, which the %s does not run (admin guide p.89), and %s", ErrIncompatible, p.Name, f.Model, what)
		}
		if err := acknowledged(acks, AckKind, fmt.Sprintf("%s is of the other kind of image (router or switch), which speaks another configuration, and %s", p.Name, what)); err != nil {
			return err
		}
	}
	if p.Release == release {
		return nil
	}
	if p.Release < oldestRelease {
		return fmt.Errorf("%w: %s is of release %s, before 08.0.00: its configuration is another, reached with \"downgrade_to\" on the switch (upgrade guide p.37); %s",
			ErrIncompatible, p.Name, p.Release, what)
	}
	if err := acknowledged(acks, AckRelease, fmt.Sprintf("%s is of release %s, and %s", p.Name, p.Release, what)); err != nil {
		return err
	}
	held, err := f.bootCodes(fam)
	if err != nil {
		return err
	}
	need, known := fam.bootCode[p.Release]
	switch {
	case known:
		for i, have := range held {
			if versionBefore(have, need) {
				return fmt.Errorf("%w: release %s runs with the boot code %s, and unit %s holds %s: install %s%s first",
					ErrIncompatible, p.Release, need, f.Units[i].ID, have, fam.boot, strings.ReplaceAll(need, ".", "")+imageSuffix)
			}
		}
	case p.Release > release:
		return fmt.Errorf("%w: the gateway does not know the boot code release %s runs with (its release notes name it), and guesses none; %s with the boot code %s",
			ErrIncompatible, p.Release, what, held[0])
	}
	// An older release keeps the boot code: "it is not mandatory to load an
	// earlier version of the boot code" (upgrade guide p.37).
	return nil
}

// fitsBootCode checks the boot code p against the switch: it is of the
// family of the switch, a version the gateway knows a release of that
// family to run with, and not older than what the software the switch runs
// needs. Its error is ErrIncompatible.
func (f Firmware) fitsBootCode(p Package) error {
	fam, run, err := f.family()
	if err != nil {
		return err
	}
	if p.Platform != fam.boot {
		return fmt.Errorf("%w: %s is no boot code of the %s, whose is named %sxxxxx%s (admin guide p.89)", ErrIncompatible, p.File(), f.Model, fam.boot, imageSuffix)
	}
	known := false
	for _, v := range fam.bootCode {
		known = known || v == p.Version
	}
	if !known {
		return fmt.Errorf("%w: the gateway knows no release of %s that runs with the boot code %s, and loads none it does not know", ErrIncompatible, fam.platform, p.Version)
	}
	held, err := f.bootCodes(fam)
	if err != nil {
		return err
	}
	if need, ok := fam.bootCode[run[3]]; ok {
		if versionBefore(p.Version, need) {
			return fmt.Errorf("%w: the boot code %s is older than %s, which release %s needs, and the switch runs %s", ErrIncompatible, p.Version, need, run[3], f.Label)
		}
	} else if i := slices.IndexFunc(held, func(have string) bool { return versionBefore(p.Version, have) }); i >= 0 {
		return fmt.Errorf("%w: the gateway does not know the boot code release %s needs, which the switch runs, and loads none older than the %s unit %s holds",
			ErrIncompatible, run[3], held[i], f.Units[i].ID)
	}
	return nil
}

// holdsBootCode tells whether every unit holds the boot code version.
func (f Firmware) holdsBootCode(version string) bool {
	ok := len(f.Units) > 0
	for _, u := range f.Units {
		have, _ := bootVersion(u.Boot())
		ok = ok && have == version
	}
	return ok
}

// fitsPoE checks the PoE firmware p against the model of the switch. Its
// error is ErrIncompatible.
func (f Firmware) fitsPoE(p Package) error {
	fam, _, err := f.family()
	if err != nil {
		return err
	}
	if _, err := f.bootCodes(fam); err != nil {
		return err
	}
	product := fam.firmwareFor(f.Model)
	switch {
	case product == "":
		return fmt.Errorf("%w: the manual names no PoE firmware for the %s (admin guide p.318), and the gateway guesses none", ErrIncompatible, f.Model)
	case p.Platform != product:
		return fmt.Errorf("%w: %s is no PoE firmware of the %s, whose is named %s_poeplus_x%s (admin guide p.318)", ErrIncompatible, p.File(), f.Model, product, firmwareSuffix)
	}
	return nil
}

// poeShows tells whether shown, the firmware version "show inline power
// detail" prints, is that of the file version: the command reference
// (p.1224) prints 02.1.0 where the file is named 02.1.0.b004.
func poeShows(shown, version string) bool {
	return shown != "" && (shown == version || strings.HasPrefix(version, shown+"."))
}
