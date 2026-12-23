package conformance

import (
	"regexp"
	"strings"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/icx-gnmi/v2/fastiron"
)

// target is what the run learns of the switch from "show version", "show
// interfaces brief" and the starting configuration.
type target struct {
	Address string `json:"address"`
	// Model is the hardware "show version" names, as "ICX6610-48".
	Model string `json:"model,omitempty"`
	// Image is the name the software is labeled as; Router tells the kind
	// of image, "router" or "switch", empty when unknown.
	Image   string   `json:"image,omitempty"`
	Router  string   `json:"router,omitempty"`
	Version string   `json:"version,omitempty"`
	Units   int      `json:"units,omitempty"`
	Ports   []string `json:"ports,omitempty"`
	// Up are the ports whose link is up.
	Up []string `json:"up,omitempty"`
}

var (
	// Command reference p.1527: "HW: Stackable ICX7450-24-HPOE", "labeled as
	// SPR08030b1", "SW: Version 08.0.30b1T213".
	hardwareRE = regexp.MustCompile(`(?m)^\s*HW:.*?\b(ICX ?[0-9]{4}[-A-Z0-9]*|FCX[-A-Z0-9]*)`)
	softwareRE = regexp.MustCompile(`(?m)^\s*SW: Version (\S+)`)
	unitRE     = regexp.MustCompile(`(?m)^\s*UNIT ([0-9]+):`)
	// Admin guide p.52: a port line of "show interfaces brief" starts with
	// the port and its link state.
	portLineRE = regexp.MustCompile(`^\s*([0-9]+/[0-9]+/[0-9]+)\s+(\S+)`)
)

// learnVersion reads "show version".
func (t *target) learnVersion(text string) {
	if m := hardwareRE.FindStringSubmatch(text); m != nil {
		t.Model = strings.ReplaceAll(m[1], " ", "")
	}
	if label, img := fastiron.ImageOf(text); label != "" {
		t.Image = label
		if img != conf.AnyImage {
			t.Router = img.String()
		}
	}
	if m := softwareRE.FindStringSubmatch(text); m != nil {
		t.Version = m[1]
	}
	units := map[string]bool{}
	for _, m := range unitRE.FindAllStringSubmatch(text, -1) {
		units[m[1]] = true
	}
	t.Units = len(units)
}

// learnPorts reads "show interfaces brief".
func (t *target) learnPorts(text string) {
	for _, line := range strings.Split(text, "\n") {
		m := portLineRE.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		t.Ports = append(t.Ports, m[1])
		if strings.EqualFold(m[2], "up") {
			t.Up = append(t.Up, m[1])
		}
	}
}

// notOnImage leads the reason of a check the switch's image has no node for.
const notOnImage = "not on this image"

// image is the kind of image the switch runs, AnyImage when unknown.
func (t *target) image() conf.Image {
	for _, img := range conf.Images() {
		if t.Router == img.String() {
			return img
		}
	}
	return conf.AnyImage
}

// cannot says why the switch cannot have node n, empty if it may have it:
// the grammar marks the node as one of the other kind of image.
func (t *target) cannot(n *conf.Node) string {
	if n.Has(t.image()) {
		return ""
	}
	return notOnImage + ": the switch runs the " + t.Router + " image " + t.Image + ", and the node is one of the " + n.Image.String() + " image"
}
