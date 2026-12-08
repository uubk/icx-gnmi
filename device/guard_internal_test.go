package device

import (
	"testing"
	"time"
)

// A guard reload is taken to be pending until its time has passed.
func TestGuarded(t *testing.T) {
	now := time.Now()
	cases := []struct {
		until time.Time
		want  bool
	}{
		{time.Time{}, false},
		{now.Add(time.Minute), true},
		{now, false},
		{now.Add(-time.Second), false},
	}
	s := New(nil, Options{})
	for _, c := range cases {
		s.guard = guard{status: guardPending, until: c.until}
		if got := s.guarded(now); got != c.want {
			t.Errorf("until %v: %t; want %t", c.until.Sub(now), got, c.want)
		}
	}
}
