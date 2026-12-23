package conformance

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/icx-gnmi/v2/fastiron"
)

// Files of a run's directory.
const (
	reportJSON     = "report.json"
	reportText     = "report.txt"
	transcriptsDir = "transcripts"
	runningFile    = "baseline-running.txt"
	startupFile    = "baseline-startup.txt"
	versionFile    = "show-version.txt"
	portsFile      = "show-interfaces-brief.txt"
)

// Report is what a run found.
type Report struct {
	Tool     string      `json:"tool"`
	Started  time.Time   `json:"started"`
	Finished time.Time   `json:"finished"`
	Outcome  string      `json:"outcome"`
	Settings settings    `json:"settings"`
	Target   target      `json:"target"`
	Excluded []exclusion `json:"excluded"`
	// Touches is what each unit changes, played first on a fake switch
	// that holds the starting configuration, by unit ID.
	Touches map[string]touches `json:"touches,omitempty"`
	Notes   []string           `json:"notes,omitempty"`
	// SideEffects are the objects of the starting configuration, the test
	// ports aside, that a unit changed, by unit.
	SideEffects []sideEffect `json:"side_effects,omitempty"`
	// Residue is where the switch differs from the starting configuration
	// at the end, empty when it is back.
	Residue []string `json:"residue,omitempty"`
	Guard   string   `json:"guard,omitempty"`
	Results []Result `json:"results"`
	Summary summary  `json:"summary"`
	Changes []Change `json:"changes"`
	Review  []string `json:"review"`

	// index is where each result stands in Results, by ID; claims are the
	// items of issues that claim a check, by ID.
	index  map[string]int
	claims map[string][]int
}

type summary struct {
	ByStatus   map[Status]int            `json:"by_status"`
	ByEvidence map[string]map[Status]int `json:"by_evidence"`
	ByIssue    []issueSummary            `json:"by_issue"`
}

type issueSummary struct {
	Name    string   `json:"name"`
	Held    int      `json:"held"`
	Differs int      `json:"differs"`
	NotRun  int      `json:"not_run"`
	Reason  string   `json:"reason,omitempty"`
	Differ  []string `json:"differing,omitempty"`
}

// review is what a person checks before committing recordings.
var review = []string{
	"The transcripts and the baseline files hold the addresses, host name, VLAN and port names, users and routes of the lab switch.",
	"The session masks only what it typed as a secret: the enable password and the secret values of the lines it types. Keys and passwords the switch prints encrypted, after a digit, stand as printed, and so do SNMP lines the grammar does not know.",
	"show version (show-version.txt and the first transcript) holds serial numbers and licence IDs.",
	"The SSH passwords are not in the transcripts: SSH authentication is outside the byte stream.",
}

// put adds results, replacing those with the same IDs.
func (rep *Report) put(results ...Result) {
	for _, res := range results {
		if i, ok := rep.indexOf(res.ID); ok {
			rep.Results[i] = res
		} else {
			rep.index[res.ID] = len(rep.Results)
			rep.Results = append(rep.Results, res)
		}
	}
}

func (rep *Report) has(id string) bool {
	_, ok := rep.indexOf(id)
	return ok
}

// indexOf finds the result with an ID in Results.
func (rep *Report) indexOf(id string) (int, bool) {
	if rep.index == nil || len(rep.index) != len(rep.Results) {
		rep.index = make(map[string]int, len(rep.Results))
		for i, res := range rep.Results {
			rep.index[res.ID] = i
		}
	}
	i, ok := rep.index[id]
	return i, ok
}

// claiming are the indexes in issues of the items that claim the check id.
func (rep *Report) claiming(id string) []int {
	if c, ok := rep.claims[id]; ok {
		return c
	}
	var c []int
	for i, is := range issues {
		if is.claims(id) {
			c = append(c, i)
		}
	}
	if rep.claims == nil {
		rep.claims = map[string][]int{}
	}
	rep.claims[id] = c
	return c
}

// sum fills in the summary and the changes.
func (rep *Report) sum() {
	s := summary{ByStatus: map[Status]int{}, ByEvidence: map[string]map[Status]int{}}
	rep.Changes = nil
	seen := map[string]bool{}
	for _, res := range rep.Results {
		s.ByStatus[res.Status]++
		ev := res.Evidence
		if ev == "" {
			ev = "none"
		}
		if s.ByEvidence[ev] == nil {
			s.ByEvidence[ev] = map[Status]int{}
		}
		s.ByEvidence[ev][res.Status]++
		for _, c := range res.Changes {
			key := c.What + "\x00" + c.Path + "\x00" + c.Detail
			if c.What == changePromote && captured(c.Path) {
				// A result of an earlier grammar, merged.
				continue
			}
			if !seen[key] {
				seen[key] = true
				rep.Changes = append(rep.Changes, c)
			}
		}
	}
	s.ByIssue = make([]issueSummary, len(issues))
	for i, is := range issues {
		s.ByIssue[i] = issueSummary{Name: is.name, Reason: is.reason}
	}
	for _, res := range rep.Results {
		for _, i := range rep.claiming(res.ID) {
			sum := &s.ByIssue[i]
			switch res.Status {
			case Held:
				sum.Held++
			case Differs:
				sum.Differs++
				sum.Differ = append(sum.Differ, res.ID)
			default:
				sum.NotRun++
			}
		}
	}
	sort.SliceStable(rep.Changes, func(i, j int) bool {
		return rep.Changes[i].What < rep.Changes[j].What
	})
	rep.Summary = s
	rep.Review = review
}

// captured reports whether the grammar has the node at path as captured.
func captured(path string) bool {
	chain, err := grammarChain(fastiron.Grammar(), path)
	return err == nil && chain[len(chain)-1].Evidence == conf.Captured
}

// save writes the report, as JSON and as text, into dir; each file is
// replaced whole.
func (rep *Report) save(dir string) error {
	rep.sum()
	data, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	if err := writeFile(filepath.Join(dir, reportJSON), data); err != nil {
		return err
	}
	var b strings.Builder
	rep.text(&b)
	return writeFile(filepath.Join(dir, reportText), []byte(b.String()))
}

func writeFile(file string, data []byte) error {
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

func loadReport(dir string) (*Report, error) {
	data, err := os.ReadFile(filepath.Join(dir, reportJSON))
	if err != nil {
		return nil, err
	}
	var rep Report
	if err := json.Unmarshal(data, &rep); err != nil {
		return nil, fmt.Errorf("%s: %w", reportJSON, err)
	}
	return &rep, nil
}

// summaryText is the short summary of a report.
func (rep *Report) summaryText(w io.Writer) {
	fmt.Fprintf(w, "outcome: %s\n", rep.Outcome)
	fmt.Fprintf(w, "checks: %d held, %d differ, %d not run\n", rep.Summary.ByStatus[Held], rep.Summary.ByStatus[Differs], rep.Summary.ByStatus[NotRun])
	evs := make([]string, 0, len(rep.Summary.ByEvidence))
	for ev := range rep.Summary.ByEvidence {
		evs = append(evs, ev)
	}
	slices.SortFunc(evs, func(a, b string) int { return evidenceRank(a) - evidenceRank(b) })
	for _, ev := range evs {
		c := rep.Summary.ByEvidence[ev]
		fmt.Fprintf(w, "  evidence %-8s %4d held %4d differ %4d not run\n", ev, c[Held], c[Differs], c[NotRun])
	}
	if len(rep.Residue) > 0 {
		fmt.Fprintf(w, "THE SWITCH IS NOT BACK AT THE STARTING CONFIGURATION:\n  %s\n", strings.Join(rep.Residue, "\n  "))
	}
	if len(rep.SideEffects) > 0 {
		fmt.Fprintf(w, "objects of the starting configuration that units changed:\n")
		for _, e := range rep.SideEffects {
			fmt.Fprintf(w, "  %s changed %s", e.Unit, e.Object)
			if e.Excluded != "" {
				fmt.Fprintf(w, ", WHICH IS EXCLUDED: %s", e.Excluded)
			}
			fmt.Fprintln(w)
		}
	}
	if rep.Guard != "" {
		fmt.Fprintf(w, "guard reload: %s\n", rep.Guard)
	}
	fmt.Fprintf(w, "grammar changes implied: %d\n", len(rep.Changes))
}

func evidenceRank(ev string) int {
	for i, e := range conf.Evidences() {
		if e.String() == ev {
			return i
		}
	}
	return len(conf.Evidences())
}

// text writes the readable report.
func (rep *Report) text(w io.Writer) {
	fmt.Fprintf(w, "icx-conformance report\n\nstarted %s, finished %s\n", rep.Started.Format(time.RFC3339), rep.Finished.Format(time.RFC3339))
	t := rep.Target
	fmt.Fprintf(w, "target %s: model %s, image %s (%s), version %s, %d units\n", t.Address, or(t.Model), or(t.Image), or(t.Router), or(t.Version), t.Units)
	management := fmt.Sprintf("switch %s, peers %s", strings.Join(rep.Settings.Addresses, ","), strings.Join(rep.Settings.Peers, ","))
	if rep.Settings.Serial != "" {
		management = "the serial console at " + rep.Settings.Serial
	}
	fmt.Fprintf(w, "management: %s; test ports %s; reload guard %v\n\n", management, strings.Join(rep.Settings.TestPorts, ","), rep.Settings.Guard)
	rep.summaryText(w)

	fmt.Fprintf(w, "\nexcluded from every check:\n")
	for _, x := range rep.Excluded {
		fmt.Fprintf(w, "  %s: %s\n", x.Path, x.Reason)
	}
	for _, n := range rep.Notes {
		fmt.Fprintf(w, "  note: %s\n", n)
	}

	fmt.Fprintf(w, "\nKNOWN_ISSUES.md items:\n")
	for _, is := range rep.Summary.ByIssue {
		fmt.Fprintf(w, "  %-26s %3d held %3d differ %3d not run", is.Name, is.Held, is.Differs, is.NotRun)
		if is.Reason != "" {
			fmt.Fprintf(w, "  (%s)", is.Reason)
		}
		fmt.Fprintln(w)
		for _, id := range is.Differ {
			fmt.Fprintf(w, "      differs: %s\n", id)
		}
	}

	fmt.Fprintf(w, "\nchecks that differ:\n")
	for _, res := range rep.Results {
		if res.Status != Differs {
			continue
		}
		fmt.Fprintf(w, "\n%s (%s%s)\n", res.ID, runPrefix(res.Run), or(res.At))
		fmt.Fprintf(w, "  expected:\n%s\n  observed:\n%s\n", indent(res.Expected), indent(res.Observed))
	}

	fmt.Fprintf(w, "\nchecks not run, by reason:\n")
	reasons := map[string][]string{}
	var order []string
	for _, res := range rep.Results {
		if res.Status != NotRun {
			continue
		}
		if _, ok := reasons[res.Reason]; !ok {
			order = append(order, res.Reason)
		}
		reasons[res.Reason] = append(reasons[res.Reason], res.ID)
	}
	for _, reason := range order {
		ids := reasons[reason]
		fmt.Fprintf(w, "  %s (%d): %s\n", reason, len(ids), strings.Join(ids[:min(len(ids), 6)], ", "))
		if len(ids) > 6 {
			fmt.Fprintf(w, "    and %d more\n", len(ids)-6)
		}
	}

	fmt.Fprintf(w, "\ngrammar changes the results imply:\n")
	for _, c := range rep.Changes {
		path := c.Path
		if path == "" {
			path = "-"
		}
		fmt.Fprintf(w, "  [%s] %s: %s\n", c.What, path, strings.ReplaceAll(c.Detail, "\n", "\n      "))
	}

	fmt.Fprintf(w, "\nbefore committing the recordings, check:\n")
	for _, r := range rep.Review {
		fmt.Fprintf(w, "  - %s\n", r)
	}
}

// runPrefix names the run of a result before its place in the transcripts.
func runPrefix(run string) string {
	if run == "" {
		return ""
	}
	return run + "/"
}

func indent(s string) string {
	if s == "" {
		return "    (nothing)"
	}
	return "    " + strings.ReplaceAll(s, "\n", "\n    ")
}
