package apply

import "time"

// Progress is told what Apply does, as it does it, from the goroutine that
// called Apply.
type Progress interface {
	Event(Event)
}

// ProgressFunc is a function as a Progress.
type ProgressFunc func(Event)

func (f ProgressFunc) Event(e Event) { f(e) }

// Step is a point Apply has reached.
type Step int

const (
	// Identified: the switch told its image and uptime, in Event.Config.
	Identified Step = iota + 1
	// ReadRunning: the running configuration is read; Event.Config holds
	// it whole.
	ReadRunning
	// TypingReloadFirst: the settings that take effect after a reload only
	// are typed first.
	TypingReloadFirst
	// Typed: Event.Lines config lines were typed and taken.
	Typed
	// Saved: "write memory" ran and the saved configuration is the one
	// held.
	Saved
	// Reloading: the switch was told to reload and has Event.Wait to come
	// back.
	Reloading
	// Back: the switch answers again, Event.Wait after the reload. With
	// Event.Trusted it tells no uptime, so that it has restarted is taken
	// on trust.
	Back
	// Held: the switch was read back and holds the configuration wanted;
	// Event.Pending labels what of it takes effect after "write memory" and
	// a reload only.
	Held
)

// Event is one step of Apply, with what belongs to it.
type Event struct {
	Step    Step
	Config  Config
	Lines   int
	Wait    time.Duration
	Trusted bool
	Pending []string
}
