package sim

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The code flashes, as the commands name them.
const (
	FlashPrimary   = "primary"
	FlashSecondary = "secondary"
)

// Commands and texts of the code flash. What the SCP server of a switch
// answers a file it refuses is in no manual: scpNoSpace and scpWrongFile
// borrow from the errors of a TFTP copy (admin guide p.105), and an empty
// flash is shown as flashEmpty because the upgrade guide (p.30) says "show
// flash" shows it "as EMPTY".
const (
	cmdBootSystem   = "boot system flash "
	cmdNoBootSystem = "no boot system flash "
	cmdShowClock    = "show clock"
	// bootLine is how the running configuration prints a boot preference
	// (admin guide p.94: "boot sys fl pri").
	bootLine     = "boot sys fl "
	flashEmpty   = "EMPTY"
	scpSinkCmd   = "scp -t "
	scpNoSpace   = "Error: The file is larger than the free space of the flash"
	scpWrongFile = "Error: File type check failed"
	scpBadPath   = "Error: Invalid file name"
	// imageMagic starts an image the fake switch takes: a line with the
	// label and the version of the software, then anything.
	imageMagic = "FASTIRON-SIM-IMAGE"
	// clockLayout is the time as "show ntp status" prints one (admin guide
	// p.45); that "show clock" prints it so is a guess.
	clockLayout = "15:04:05.000 GMT+00 Mon Jan 02 2006"
)

// FlashImage is the software in a code flash. The zero value is an empty
// flash.
type FlashImage struct {
	// Label is the name the software is labeled as, like ICX64S08030u, and
	// Version its version, like 08.0.30uT311.
	Label, Version string
	Size           int64
}

// Flash is the code flash of a switch: two images, of which it runs one.
// With it, "show flash", "show boot-preference" and "show version" tell of
// them, the SSH server takes an image by SCP ("scp -t flash:secondary"),
// config mode takes "boot system flash", and a reload boots the flash the
// reload names, else the first of the saved boot preference, else the
// primary, and the other one where that is empty or in Unbootable.
type Flash struct {
	Primary, Secondary FlashImage
	// Free is the free space beside the two images.
	Free int64
	// Booted is the flash the switch runs, FlashPrimary unless set.
	Booted string
	// DropAfter makes the SSH server end the connection after that many
	// bytes of an image.
	DropAfter int64
	// Syncs is how many times "show flash" shows a flash empty after an
	// image was copied to it, as while the switch writes it.
	Syncs int
	// Unbootable are the flashes whose image does not start.
	Unbootable []string
	// Boot is the boot code as "show flash" and "show version" print its
	// version, like 10.1.05T310; empty for defaultBoot. The SSH server
	// takes one by SCP ("scp -t flash:bootrom").
	Boot string
	// BootNeeds is the boot code the images of a release need, by the five
	// digits of the release, as 10.1.05: with an older one they do not
	// start.
	BootNeeds map[string]string
	// PoE is the firmware of the PoE controller of each unit, by the unit,
	// which "show inline power detail" tells, and PoEProduct what its
	// files are named after, as icx64xx. The SSH server takes one by SCP
	// ("scp -t firmware:stackid:1").
	PoE        map[string]string
	PoEProduct string
	// Programs is how many times "show inline power detail" tells of no
	// firmware in a unit after one was copied to it, as while the unit
	// programs it.
	Programs int

	// preference is the boot preference of the running configuration,
	// saved the one "write memory" saved; syncing counts down Syncs.
	preference, saved []string
	syncing           int
	syncingTo         string
	// programming counts down Programs for the unit programmed.
	programming int
	programmed  string
}

// Image returns an image of size bytes that the fake switch takes for the
// software label of version.
func Image(label, version string, size int) []byte { return file(imageMagic, label, version, size) }

func (f *Flash) image(name string) *FlashImage {
	if name == FlashSecondary {
		return &f.Secondary
	}
	return &f.Primary
}

func (f *Flash) booted() string {
	if f.Booted == "" {
		return FlashPrimary
	}
	return f.Booted
}

// FlashState returns the two images and the flash the switch runs.
func (s *Switch) FlashState() (primary, secondary FlashImage, booted string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Flash.Primary, s.Flash.Secondary, s.Flash.booted()
}

// showFlash is "show flash" for the units.
func (s *Switch) showFlash(units []string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.Flash
	if f.syncing > 0 {
		f.syncing--
	}
	row := func(title, name string) string {
		img := f.image(name)
		if img.Size == 0 || f.syncing > 0 && f.syncingTo == name {
			return fmt.Sprintf("  Compressed %s Code size = 0, Version:%s", title, flashEmpty)
		}
		return fmt.Sprintf("  Compressed %s Code size = %d, Version:%s (%s.bin)", title, img.Size, img.Version, img.Label)
	}
	var lines []string
	for _, u := range units {
		lines = append(lines, "Stack unit "+u+":", row("Pri", FlashPrimary), row("Sec", FlashSecondary),
			"  Compressed Boot-Monitor Image size = 370695, Version:"+f.boot(),
			fmt.Sprintf("  Code Flash Free Space = %d", f.Free))
	}
	return strings.Join(lines, "\n")
}

// showBoot is "show boot-preference".
func (s *Switch) showBoot() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	configured := "\tUse Default\n"
	if len(s.Flash.preference) > 0 {
		configured = ""
		for _, p := range s.Flash.preference {
			configured += "\tBoot system flash " + p + "\n"
		}
	}
	return "Boot system preference(Configured):\n" + configured + "\nBoot system preference(Default):\n\tBoot system flash primary\n\tBoot system flash secondary"
}

var (
	versionLabelRE = regexp.MustCompile(`labeled as \S+`)
	versionFromRE  = regexp.MustCompile(`\([0-9]+ bytes\) from (Primary|Secondary) \S+`)
	versionSWRE    = regexp.MustCompile(`SW: Version \S+`)
	versionBootRE  = regexp.MustCompile(`(Boot-Monitor Image size = [0-9]+, Version:)\S+`)
)

// version is Version with the image the switch runs.
func (s *Switch) version() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Flash == nil {
		return s.Version
	}
	img := s.Flash.image(s.Flash.booted())
	from := "Primary"
	if s.Flash.booted() == FlashSecondary {
		from = "Secondary"
	}
	text := versionLabelRE.ReplaceAllString(s.Version, "labeled as "+img.Label)
	text = versionFromRE.ReplaceAllString(text, fmt.Sprintf("(%d bytes) from %s %s.bin", img.Size, from, img.Label))
	text = versionSWRE.ReplaceAllString(text, "SW: Version "+img.Version)
	if s.Flash.Boot != "" {
		text = versionBootRE.ReplaceAllString(text, "${1}"+s.Flash.Boot)
	}
	return text
}

// bootCommand runs a line of the boot preference in config mode; known is
// false for any other line.
func (c *conn) bootCommand(cmd string) (known bool, err error) {
	sw := c.sw
	if sw.Flash == nil || c.mode != modeConfig {
		return false, nil
	}
	name, add := strings.CutPrefix(cmd, cmdBootSystem)
	if !add {
		var remove bool
		if name, remove = strings.CutPrefix(cmd, cmdNoBootSystem); !remove {
			return false, nil
		}
	}
	if !flashes[name] {
		return true, c.print(invalidInput + name)
	}
	sw.mu.Lock()
	defer sw.mu.Unlock()
	f := sw.Flash
	f.preference = slices.DeleteFunc(slices.Clone(f.preference), func(p string) bool { return p == name })
	if add {
		f.preference = append(f.preference, name)
	}
	sw.printed = false
	return true, nil
}

// withBoot is the running configuration text with the boot preference,
// before its "end" line. Called with mu held.
func (s *Switch) withBoot(text string) string {
	if s.Flash == nil || len(s.Flash.preference) == 0 {
		return text
	}
	var lines string
	for _, p := range s.Flash.preference {
		lines += bootLine + p[:3] + "\n"
	}
	if body, ok := strings.CutSuffix(text, "end\n"); ok {
		return body + lines + "end\n"
	}
	return text + lines
}

// bootFlash is the flash a reload boots, which names override, or none.
// Called with mu held.
func (f *Flash) bootFlash(override string) string {
	want := FlashPrimary
	switch {
	case override != "":
		want = override
	case len(f.saved) > 0:
		want = f.saved[0]
	}
	other := FlashSecondary
	if want == FlashSecondary {
		other = FlashPrimary
	}
	if !f.starts(want) {
		return other
	}
	return want
}

// starts tells whether the image of the flash name starts: one is there, is
// not in Unbootable, and the boot code is not older than its release needs.
func (f *Flash) starts(name string) bool {
	img := f.image(name)
	if img.Size == 0 || slices.Contains(f.Unbootable, name) {
		return false
	}
	m := platformRE.FindStringSubmatch(img.Label)
	if m == nil {
		return true
	}
	need, ok := f.BootNeeds[m[3]]
	have, _, _ := strings.Cut(f.boot(), "T")
	return !ok || !older(have, need)
}

// sink takes a file as the sink of "scp" does and returns the exit status
// of the command; drop tells to end the connection instead.
func (s *Switch) sink(rw io.ReadWriter, remote string) (status uint32, drop bool) {
	fail := func(text string) (uint32, bool) {
		_, _ = fmt.Fprintf(rw, "\x02%s\n", text)
		return 1, false
	}
	r := bufio.NewReader(rw)
	if _, err := rw.Write([]byte{0}); err != nil {
		return 1, false
	}
	head, err := r.ReadString('\n')
	if err != nil {
		return 1, false
	}
	f := strings.Fields(head)
	if len(f) != 3 || !strings.HasPrefix(f[0], "C") {
		return fail("Error: unexpected " + strings.TrimSpace(head))
	}
	size, err := strconv.ParseInt(f[1], 10, 64)
	if err != nil || size <= 0 {
		return fail("Error: unexpected " + strings.TrimSpace(head))
	}
	if s.Flash == nil && remote != scpClientKeys {
		return fail(scpBadPath)
	}
	// What is to be done before the file comes, and with it once it has.
	var before func() string
	var store func(header []string) string
	switch parts := strings.Split(remote, ":"); {
	case remote == scpClientKeys:
		before, store = func() string { return "" }, nil
	case remote == scpBootrom:
		before, store = func() string { return "" }, s.storeBoot
	case len(parts) == 3 && parts[0] == scpFirmware && parts[1] == scpStackID:
		before, store = func() string { return s.poeUnit(parts[2]) }, func(h []string) string { return s.storePoE(parts[2], h) }
	case len(parts) >= 2 && parts[0] == "flash":
		// "flash:primary", or "flash:pri:name" (upgrade guide p.30).
		name := ""
		switch parts[1] {
		case FlashPrimary, "pri":
			name = FlashPrimary
		case FlashSecondary, "sec":
			name = FlashSecondary
		default:
			return fail(scpBadPath)
		}
		before, store = func() string { return s.eraseFlash(name, size) }, func(h []string) string { return s.storeImage(name, size, h) }
	default:
		return fail(scpBadPath)
	}
	if text := before(); text != "" {
		return fail(text)
	}
	var limit int64
	if s.Flash != nil {
		s.mu.Lock()
		limit = s.Flash.DropAfter
		s.mu.Unlock()
	}
	if _, err := rw.Write([]byte{0}); err != nil {
		return 1, false
	}
	data := make([]byte, size)
	if limit > 0 && limit < size {
		_, _ = io.ReadFull(r, data[:limit])
		return 1, true
	}
	if _, err := io.ReadFull(r, data); err != nil {
		return 1, false
	}
	if _, err := r.ReadByte(); err != nil {
		return 1, false
	}
	if store == nil {
		s.storeClientKeys(data)
	} else {
		line, _, _ := bytes.Cut(data, []byte("\n"))
		if text := store(strings.Fields(string(line))); text != "" {
			return fail(text)
		}
	}
	if _, err := rw.Write([]byte{0}); err != nil {
		return 1, false
	}
	return 0, false
}

// eraseFlash empties the code flash name for an image of size bytes: the
// flash is erased before it is written.
func (s *Switch) eraseFlash(name string, size int64) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	fl := s.Flash
	img := fl.image(name)
	if size > fl.Free+img.Size {
		return scpNoSpace
	}
	fl.Free += img.Size
	*img = FlashImage{}
	return ""
}

// storeImage puts the image with the header h into the code flash name.
func (s *Switch) storeImage(name string, size int64, h []string) string {
	if len(h) != 3 || h[0] != imageMagic || platform(h[1]) != platform(s.runningLabel()) {
		return scpWrongFile
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	fl := s.Flash
	*fl.image(name) = FlashImage{Label: h[1], Version: h[2], Size: size}
	fl.Free -= size
	fl.syncing, fl.syncingTo = fl.Syncs+1, name
	return ""
}

// platformRE splits a label into the platform and the rest: "ICX64" of
// "ICX64S08030u".
var platformRE = regexp.MustCompile(`^([A-Z0-9]+?)([RS])([0-9]{5})`)

func platform(label string) string {
	if m := platformRE.FindStringSubmatch(label); m != nil {
		return m[1]
	}
	return label
}

func (s *Switch) runningLabel() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Flash.image(s.Flash.booted()).Label
}

// flashShow runs a show command of the code flash and the clock; known is
// false for any other command.
func (c *conn) flashShow(cmd string) (known bool, err error) {
	sw := c.sw
	switch {
	case cmd == cmdShowClock:
		return true, c.print(sw.now().UTC().Format(clockLayout))
	case sw.Flash == nil:
		return false, nil
	case cmd == cmdShowFlash:
		units := []string{"1"}
		if sw.Oper != nil && sw.Grammar != nil && len(sw.Ports) > 0 {
			units = sw.view().units()
		}
		return true, c.print(sw.showFlash(units))
	case cmd == cmdShowBoot:
		return true, c.print(sw.showBoot())
	case cmd == cmdShowPoEDetail:
		return true, c.print(sw.showPoEDetail())
	}
	return false, nil
}
