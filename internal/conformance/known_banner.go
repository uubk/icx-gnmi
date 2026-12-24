package conformance

import (
	"context"

	"github.com/uubk/gnxi-kit/v2/cli/session"
)

// bannerForms are banners typed line by line as they stand, whose print
// tells how the switch keeps a text: whether it prints a text typed on one
// line like one of several, whether a delimiter alone on the last line
// leaves an empty line, and whether it drops the blanks a line starts
// with. The ICX6430 printed "banner motd $", "conformance banner", "$",
// "of three lines$" for the lines "conformance banner", "", "  of three
// lines$".
var bannerForms = []struct {
	name  string
	lines []string
	what  string
}{
	{"banner-one-line", []string{"banner motd $conformance one line$"}, "a banner typed on one line"},
	{"banner-trailing-delimiter", []string{"banner motd $", "conformance banner", "$"}, "a banner whose delimiter stands alone on its last line"},
	{"banner-leading-blanks", []string{"banner motd $", "conformance banner", "   with leading blanks", "last line$"}, "a banner with a line that starts with blanks"},
}

func bannerFormIDs() []string {
	out := make([]string, len(bannerForms))
	for i, f := range bannerForms {
		out[i] = f.name
	}
	return out
}

func checkBannerForms(ctx context.Context, r *runner, _ *unit) []Result {
	motd := r.root.Child("banner").Child("motd")
	var out []Result
	for i, f := range bannerForms {
		if i > 0 {
			if err := r.restore(ctx, knownID(bannerForms[i-1].name)); err != nil {
				for _, rest := range bannerForms[i:] {
					out = append(out, notRun(knownID(rest.name), kindKnown, "", "", err.Error()))
				}
				return out
			}
		}
		line := session.Line{Text: f.lines[0], Continuation: f.lines[1:]}
		if len(line.Continuation) > 0 {
			line.Notes = motd.OpenNotes.Lines
		}
		res, _ := r.trial(ctx, r.verdict(f.name, ""), knownID(f.name), r.base, r.base.tree, []session.Line{line}, f.what)
		out = append(out, res)
	}
	return out
}
