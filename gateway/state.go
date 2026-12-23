package gateway

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/oper"

	"github.com/uubk/gnxi-kit/v2/cli/gnmi"
	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/state"
)

// minStateInterval is the shortest time between two reads of an area.
const minStateInterval = time.Second

// Values of -state that name no area.
const (
	stateAll  = "all"
	stateNone = "none"
)

// stateArea is an area of operational state to read, every interval; zero
// for the area's own.
type stateArea struct {
	name     string
	interval time.Duration
}

// stateAreas is the value of -state.
type stateAreas []stateArea

func allAreas() stateAreas {
	var out stateAreas
	for _, a := range state.Areas(state.Options{}) {
		out = append(out, stateArea{name: a.Name})
	}
	return out
}

// stateUsage lists the areas with their intervals.
func stateUsage() string {
	var parts []string
	for _, a := range state.Areas(state.Options{}) {
		parts = append(parts, fmt.Sprintf("%s (every %v)", a.Name, a.Every))
	}
	return strings.Join(parts, ", ")
}

func (s *stateAreas) String() string {
	if len(*s) == 0 {
		return stateNone
	}
	parts := make([]string, len(*s))
	for i, a := range *s {
		parts[i] = a.name
		if a.interval > 0 {
			parts[i] += "=" + a.interval.String()
		}
	}
	return strings.Join(parts, ",")
}

func (s *stateAreas) Set(v string) error {
	switch v {
	case stateAll:
		*s = allAreas()
		return nil
	case stateNone:
		*s = nil
		return nil
	}
	var out stateAreas
	for _, part := range strings.Split(v, ",") {
		name, every, timed := strings.Cut(strings.TrimSpace(part), "=")
		a := stateArea{name: name}
		if timed {
			d, err := time.ParseDuration(every)
			if err != nil || d < minStateInterval {
				return fmt.Errorf("the interval %q of %s is not a duration of at least %v", every, name, minStateInterval)
			}
			a.interval = d
		}
		out = append(out, a)
		if err := out.check(); err != nil {
			return err
		}
	}
	*s = out
	return nil
}

// operState is the pollers of the areas of operational state, and the
// session they share.
type operState struct {
	conn *oper.Conn
	// names are the areas of pollers, in their order.
	names   []string
	pollers []*oper.Poller
	models  []gnmi.Model
}

// check refuses a name that is no area, and one named twice.
func (s stateAreas) check() error {
	known := allAreas()
	for i, a := range s {
		switch {
		case !slices.ContainsFunc(known, func(k stateArea) bool { return k.name == a.name }):
			return fmt.Errorf("%q is no area of state; the areas are %s", a.name, known.String())
		case slices.ContainsFunc(s[:i], func(k stateArea) bool { return k.name == a.name }):
			return fmt.Errorf("the area %s is named twice", a.name)
		}
	}
	return nil
}

// newOperState returns the pollers of areas, which read the switch over a
// session of their own, opened with dial: a read of the state never waits
// for a change of the configuration, nor a change for a read, and a state
// session that is lost leaves the other alone.
func newOperState(areas stateAreas, opts state.Options, dial func(context.Context) (io.ReadWriteCloser, error), sopts session.Options, log *slog.Logger) *operState {
	s := &operState{conn: oper.NewConn(dial, sopts, log, time.Now)}
	for _, a := range state.Areas(opts) {
		i := slices.IndexFunc(areas, func(k stateArea) bool { return k.name == a.Name })
		if i < 0 {
			continue
		}
		p := oper.NewPoller(a, s.conn, state.Replies, areas[i].interval, log, time.Now)
		s.names = append(s.names, a.Name)
		s.pollers = append(s.pollers, p)
		s.models = append(s.models, gnmi.Model{StateSchema: a.Schema, Source: p})
	}
	return s
}

// run polls every area until ctx ends, then closes the session.
func (s *operState) run(ctx context.Context) {
	var wg sync.WaitGroup
	for _, p := range s.pollers {
		wg.Go(func() { p.Run(ctx) })
	}
	wg.Wait()
	s.conn.Close()
}
