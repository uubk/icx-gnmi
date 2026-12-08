package conformance

import (
	"fmt"
	"strings"
)

// Status is the outcome of a check.
type Status string

const (
	// Held: the switch behaves as the model predicts.
	Held Status = "held"
	// Differs: it does not.
	Differs Status = "differs"
	// NotRun: the check was not run; Reason says why.
	NotRun Status = "not run"
)

// Kinds of checks.
const (
	kindRead  = "read"
	kindNode  = "node"
	kindKnown = "known"
)

// Aspects of a node check.
const (
	aspectAccept    = "accept"
	aspectMode      = "mode"
	aspectOutput    = "output"
	aspectReadback  = "readback"
	aspectChange    = "change"
	aspectDuplicate = "duplicate"
	aspectOrder     = "order"
)

// Result is the outcome of one check.
type Result struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Path     string `json:"path,omitempty"`
	Evidence string `json:"evidence,omitempty"`
	Status   Status `json:"status"`
	Reason   string `json:"reason,omitempty"`
	Expected string `json:"expected,omitempty"`
	Observed string `json:"observed,omitempty"`
	// At is where the check starts in the transcripts, as "file:line".
	At string `json:"at,omitempty"`
	// Changes are the changes to the grammar the result implies.
	Changes []Change `json:"changes,omitempty"`
	// Hash is that of what the unit of the check expects (unitHash).
	Hash string `json:"hash,omitempty"`
	// Run names the run directory of the result in a merged report, or of
	// a result an earlier run gave (-skip-held).
	Run string `json:"run,omitempty"`
}

// Change is a change to the grammar or to the assumptions that a result
// implies.
type Change struct {
	// What is one of the change kinds below.
	What string `json:"what"`
	// Path is the grammar path of the node it concerns, if one.
	Path   string `json:"path,omitempty"`
	Detail string `json:"detail"`
}

// Kinds of change.
const (
	changePromote    = "promote to captured"
	changePrintForm  = "print form"
	changeOrder      = "print order"
	changeAnnotation = "annotation"
	changePrompt     = "prompt"
	changeNote       = "note"
	changeAssumption = "assumption"
	changeRemoval    = "removal form"
	changeWayBack    = "way back"
)

func checkID(kind, name string) string { return kind + "/" + strings.TrimPrefix(name, "/") }

func nodeCheckID(path, aspect string) string { return checkID(kindNode, path+"/"+aspect) }

// verdict is a Result of a check about a node, built step by step.
type verdict struct {
	Result
	wrong []string
}

func newVerdict(id, kind, path, evidence, at string) *verdict {
	return &verdict{Result: Result{ID: id, Kind: kind, Path: path, Evidence: evidence, At: at}}
}

// differ notes a difference; the result differs once one is noted.
func (v *verdict) differ(format string, args ...any) {
	v.wrong = append(v.wrong, fmt.Sprintf(format, args...))
}

func (v *verdict) change(what, detail string) {
	v.Changes = append(v.Changes, Change{What: what, Path: v.Path, Detail: detail})
}

// done sets the status and returns the result.
func (v *verdict) done(expected, observed string) Result {
	v.Expected, v.Observed = expected, observed
	v.Status = Held
	if len(v.wrong) > 0 {
		v.Status = Differs
		v.Observed = strings.Join(v.wrong, "\n")
		if observed != "" {
			v.Observed += "\n" + observed
		}
	}
	return v.Result
}

func notRun(id, kind, path, evidence, reason string) Result {
	return Result{ID: id, Kind: kind, Path: path, Evidence: evidence, Status: NotRun, Reason: reason}
}
