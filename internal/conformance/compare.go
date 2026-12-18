package conformance

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/uubk/icx-gnmi/v2/conf"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/internal/transcript"
	"github.com/uubk/icx-gnmi/v2/sim"
)

// compareQuiet is how long a switch may stay silent before its answer
// counts as whole, where the stream cannot tell that it waits for input;
// the fake switch tells.
const compareQuiet = 300 * time.Millisecond

// compareSim plays the transcripts of a run to a fake switch that starts
// from the run's starting configuration, and prints where it answers
// otherwise than the recorded switch. An answer is taken as whole once the
// fake switch waits for input.
func compareSim(dir string, out io.Writer) error {
	c, err := compareRun(dir)
	for _, d := range c.diffs {
		fmt.Fprintf(out, "%s after %q:\n  switch: %q\n  sim:    %q\n", d.At, strings.TrimSpace(d.Sent), d.Want, d.Got)
	}
	fmt.Fprintf(out, "%d transcripts, %d answers differ, %d more only in an uptime or the time left of a reload, %d only in blank and \"!\" lines\n", c.files, len(c.diffs), c.uptime, c.framing)
	return err
}

// comparison is what compareRun finds.
type comparison struct {
	files int
	diffs []transcript.Difference
	// uptime counts the answers that differ only in the numbers of an
	// uptime or of the time left of a reload: the fake switch boots when
	// the comparison starts, and plays the recording at another pace than
	// it was made.
	uptime int
	// framing counts the answers that differ only in blank and "!" lines:
	// the fake switch prints a separator after each section, a switch
	// where it will.
	framing int
}

// timeless is an answer with the numbers of its lines that tell an uptime
// or the time left of a reload blanked.
func timeless(answer string) string {
	lines := strings.Split(answer, "\n")
	for i, l := range lines {
		if strings.Contains(l, sim.UptimeIs) || strings.Contains(l, sim.ReloadStarts) {
			lines[i] = digitless(l)
		}
	}
	return strings.Join(lines, "\n")
}

// compareRun plays the transcripts of a run as compareSim does.
func compareRun(dir string) (comparison, error) {
	var c comparison
	running, err := os.ReadFile(filepath.Join(dir, runningFile))
	if err != nil {
		return c, err
	}
	version, _ := os.ReadFile(filepath.Join(dir, versionFile))
	ports, _ := os.ReadFile(filepath.Join(dir, portsFile))
	root := fastiron.Grammar()
	tree, _ := conf.Parse(root, string(running))
	host, _ := tree["hostname"].(string)
	t := target{}
	t.learnPorts(string(ports))
	t.learnVersion(string(version))
	sw := &sim.Switch{
		Hostname: host, RunningConfig: string(running), Grammar: root, Image: t.image(), Notes: true,
		Version: string(version), Ports: t.Ports,
	}
	files, err := transcript.Files(filepath.Join(dir, transcriptsDir))
	if err != nil {
		return c, err
	}
	c.files = len(files)
	// A run over the console is played to the console of the fake switch.
	console := false
	if rep, err := loadReport(dir); err == nil {
		console = rep.Settings.Serial != ""
	}
	recs := make([]transcript.Recording, len(files))
	for i, file := range files {
		if recs[i], err = transcript.Load(file); err != nil {
			return c, err
		}
		learn(sw, recs[i].Events, console)
	}
	open := func() io.ReadWriteCloser { return sw.Conn(sim.PrefixSSH) }
	if console {
		defer sw.Console().Close()
		open = sw.Console().Attach
	}
	diffs, err := transcript.Compare(recs, open, compareQuiet)
	for _, d := range diffs {
		switch {
		case timeless(d.Want) == timeless(d.Got):
			c.uptime++
		case slices.Equal(significant(d.Want, nil), significant(d.Got, nil)):
			c.framing++
		default:
			c.diffs = append(c.diffs, d)
		}
	}
	return c, err
}

// learn sets what the fake switch cannot know from the starting
// configuration: that the switch asked for an enable password, whose mask
// the fake one then asks for, the login a console asked for, and the name
// the switch took after "no hostname".
func learn(sw *sim.Switch, events []transcript.Event, console bool) {
	typed := ""
	for i, e := range events {
		data := strings.TrimSpace(strings.ReplaceAll(e.Data, "\r", ""))
		switch {
		case e.Dir == transcript.ToSwitch && strings.HasSuffix(typed, "Login Name:"):
			sw.ConsoleUser = data
		case e.Dir == transcript.FromSwitch && strings.HasSuffix(data, "Password:") && console && typed != "enable":
			sw.ConsolePassword = transcript.MaskedSecret
		case e.Dir == transcript.FromSwitch && strings.HasSuffix(data, "Password:"):
			sw.EnablePassword = transcript.MaskedSecret
		case e.Dir == transcript.ToSwitch && strings.HasPrefix(data, "no hostname"):
			for _, f := range events[i+1:] {
				if f.Dir == transcript.ToSwitch {
					break
				}
				if m := promptRE.FindStringSubmatch(strings.ReplaceAll(f.Data, "\r", "")); m != nil {
					host, _, _ := strings.Cut(strings.TrimPrefix(m[1], "SSH@"), "(")
					sw.Hostname = strings.TrimRight(host, ">#")
				}
			}
		}
		// typed is the line typed last, or the question that follows it.
		if e.Dir == transcript.ToSwitch || strings.HasSuffix(data, ":") {
			typed = data
		}
	}
}
