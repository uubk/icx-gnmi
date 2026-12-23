package fastiron

import (
	"regexp"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
)

var (
	// labelRE finds the name the software is labeled as in "show version":
	// "labeled as SPR08030b1" (command reference p1527), "labeled as
	// ICX64S08030u" (an ICX6430 switch image).
	labelRE = regexp.MustCompile(`labeled as (\S+)`)
	// kindRE reads the kind of image from its label: an R after the
	// platform (FCXR, ICX64R, SPR) for a router image, an S for a switch
	// image.
	kindRE = regexp.MustCompile(`^(FCX|ICX64|ICX6650|SP|SW|ICX6430)([RS])`)
)

// ImageOf reads the label of the software and the kind of image it is from
// the output of "show version"; AnyImage when the label does not tell.
func ImageOf(showVersion string) (label string, img conf.Image) {
	m := labelRE.FindStringSubmatch(showVersion)
	if m == nil {
		return "", conf.AnyImage
	}
	k := kindRE.FindStringSubmatch(m[1])
	switch {
	case k == nil:
		return m[1], conf.AnyImage
	case k[2] == "R":
		return m[1], conf.RouterImage
	}
	return m[1], conf.SwitchImage
}
