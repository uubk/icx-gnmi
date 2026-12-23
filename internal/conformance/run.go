package conformance

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/cli/plan"
	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/gnxi-kit/v2/cli/transcript"
	"github.com/uubk/icx-gnmi/v2/apply"
)

// errStop reports that the run cannot go on: the switch is not back at the
// starting configuration, or cannot be reached.
var errStop = errors.New("the run stops")

// unitStop is a stop after a unit.
type unitStop struct {
	unit string
	err  error
}

func (e unitStop) Error() string { return e.err.Error() }
func (e unitStop) Unwrap() error { return e.err }

// runner runs units against one switch.
type runner struct {
	root  *conf.Node
	dial  func(ctx context.Context) (io.ReadWriteCloser, error)
	sopts session.Options
	dir   *transcript.Dir
	rec   *transcript.Recorder
	sess  *session.Session
	// sessions counts the sessions opened, files are their transcripts.
	sessions int
	files    []string
	// login is the transcript of the first login, loginAt where it starts.
	login   []transcript.Event
	loginAt string

	set  settings
	base observed
	// version is what "show version" printed.
	version string
	target  target
	excl    []exclusion
	b       *builder
	// guardUntil is when the guard reload runs, zero when none is
	// scheduled.
	guardUntil time.Time
	// pause is how long the uptime check waits between its two reads.
	pause time.Duration
	// unitDone, when set, is called after each unit.
	unitDone func(id string)
	// grammarYANG is the YANG module of the grammar, which the hash of a
	// named check holds.
	grammarYANG string
	// parsed are the configurations parsed so far, by text: the switch
	// prints the same one again and again, as after each way back.
	parsed map[string]observed
	// scratch tells that the run's directory is thrown away: the report is
	// saved at the end only.
	scratch bool
	// since are the config lines typed since the switch was last back at
	// the starting configuration, one batch per configure; restoring stops
	// their record while the way back types its own.
	since     [][]session.Line
	restoring bool
	// notes are for the report.
	notes []string
	// effects are the objects of the starting configuration the units
	// changed.
	effects []sideEffect
	// opened are the blocks the run entered or made that the switch may
	// hold unseen (conf.Opened).
	opened []conf.Unseen
	// removals are the removal forms the way back found (ladder) that the
	// report has not taken yet.
	removals []Change
	// planOnly and skip are those of the options.
	planOnly bool
	skip     map[string]string
}

// console reports whether the session runs over the serial console of the
// switch.
func (r *runner) console() bool { return r.set.Serial != "" }

// observed is a configuration the switch printed.
type observed struct {
	text     string
	tree     conf.Tree
	unparsed []conf.Unparsed
	at       string
}

func (r *runner) parse(text, at string) observed {
	o := r.parsedText(text)
	o.tree, o.at = conf.Clone(o.tree), at
	return o
}

// parsedText is text parsed, from the cache where it was parsed before;
// its tree is the cache's, not to be changed.
func (r *runner) parsedText(text string) observed {
	o, ok := r.parsed[text]
	if !ok {
		o.text = text
		o.tree, o.unparsed = conf.Parse(r.root, text)
		if r.parsed == nil {
			r.parsed = map[string]observed{}
		}
		r.parsed[text] = o
	}
	return o
}

// note marks the transcript and returns where the mark stands.
func (r *runner) note(format string, args ...any) string {
	if r.rec == nil {
		return ""
	}
	return r.rec.Note(fmt.Sprintf(format, args...))
}

// session returns the session, opening one if there is none.
func (r *runner) session(ctx context.Context) (*session.Session, error) {
	if r.sess != nil {
		return r.sess, nil
	}
	rw, err := r.dial(ctx)
	if err != nil {
		return nil, fmt.Errorf("dial: %w", err)
	}
	rec, err := r.dir.Record(rw)
	if err != nil {
		rw.Close()
		return nil, err
	}
	r.rec = rec
	r.sessions++
	r.files = append(r.files, rec.Path())
	s, err := session.New(ctx, rec, r.sopts)
	if err != nil {
		r.rec = nil
		return nil, err
	}
	r.sess = s
	return s, nil
}

// drop closes the session.
func (r *runner) drop() {
	if r.sess != nil {
		r.sess.Close()
		r.sess, r.rec = nil, nil
	}
}

// usable reports whether the session survives err: the switch refused a
// line or left a mode, but the session followed it.
func usable(err error) bool {
	return err == nil || errors.Is(err, session.ErrRejected) || errors.Is(err, session.ErrMode)
}

// exec runs an EXEC command.
func (r *runner) exec(ctx context.Context, cmd string) (string, error) {
	s, err := r.session(ctx)
	if err != nil {
		return "", err
	}
	out, err := s.Exec(ctx, cmd)
	if !usable(err) || (err != nil && s.Mode() != session.ModePrivileged) {
		r.drop()
	}
	return out, err
}

// startup reads the saved configuration.
func (r *runner) startup(ctx context.Context) (string, error) {
	s, err := r.session(ctx)
	if err != nil {
		return "", err
	}
	text, err := s.StartupConfig(ctx)
	if !usable(err) || (err != nil && s.Mode() != session.ModePrivileged) {
		r.drop()
	}
	return text, err
}

// read reads the running configuration, through a new session if the one
// there fails.
func (r *runner) read(ctx context.Context) (observed, error) {
	var last error
	for range 2 {
		s, err := r.session(ctx)
		if err != nil {
			last = err
			continue
		}
		at := r.rec.Position()
		text, err := s.RunningConfig(ctx)
		if err == nil {
			return r.parse(text, at), nil
		}
		last = err
		r.drop()
		if ctx.Err() != nil {
			break
		}
	}
	return observed{}, fmt.Errorf("reading the running configuration: %w", last)
}

// configure types lines in config mode and returns the switch's answers.
// It leaves the session in privileged EXEC, or drops it.
func (r *runner) configure(ctx context.Context, lines []session.Line) ([]session.Result, error) {
	s, err := r.session(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.EnterConfig(ctx); err != nil {
		r.drop()
		return nil, err
	}
	if !r.restoring {
		r.since = append(r.since, lines)
	}
	results, err := s.Configure(ctx, lines)
	if !usable(err) {
		r.drop()
		return results, err
	}
	if strings.HasPrefix(string(s.Mode()), string(session.ModeConfig)) {
		if xerr := s.ExitConfig(ctx); xerr != nil {
			r.drop()
		}
	} else if s.Mode() != session.ModePrivileged {
		r.drop()
	}
	return results, err
}

// lines are the steps of a plan as the session types them. The mode a step
// names is checked by the run, not the session, so that a prompt the
// grammar names otherwise does not stop the plan.
func lines(p plan.Plan) []session.Line {
	out := apply.Lines(p)
	for i := range out {
		out[i].Mode = ""
	}
	return out
}

// noPlan begins the reason of a move the model has no plan for.
const noPlan = "no plan"

// move is a change typed on the switch: the plan from what it held to
// what is wanted, the answers and what it holds after.
type move struct {
	label   string
	at      string
	want    conf.Tree
	plan    plan.Plan
	planErr error
	results []session.Result
	err     error
	from    observed
	after   observed
	readErr error
}

// failed says what went wrong with the move, empty if nothing did.
func (m move) failed() string {
	switch {
	case m.planErr != nil:
		return noPlan + ": " + m.planErr.Error()
	case m.err != nil:
		return m.err.Error()
	case m.readErr != nil:
		return m.readErr.Error()
	}
	return ""
}

// apply plans from what the switch holds to want, types the plan and
// reads the switch back.
func (r *runner) apply(ctx context.Context, from observed, want conf.Tree, label string) move {
	m := move{label: label, want: want, from: from, after: from}
	m.plan, m.planErr = plan.New(r.root, from.tree, want)
	if errors.Is(m.planErr, conf.ErrMaskedKey) {
		// No line names an entry by the mask the switch prints its key
		// as; the lines typed name it by its secret.
		if known, ok := r.typedModel(from); ok {
			m.plan, m.planErr = plan.New(r.root, known, want)
		}
	}
	if m.planErr != nil {
		return m
	}
	return r.typed(ctx, m, lines(m.plan))
}

// typed types lines as move m and reads the switch back.
func (r *runner) typed(ctx context.Context, m move, typed []session.Line) move {
	if _, err := r.session(ctx); err != nil {
		m.err = err
		return m
	}
	m.at = r.note("%s", m.label)
	if len(typed) > 0 {
		m.results, m.err = r.configure(ctx, typed)
	}
	m.after, m.readErr = r.read(ctx)
	if m.readErr != nil {
		m.after = m.from
	}
	return m
}
