package device

import (
	"testing"
	"time"
)

func TestParseClock(t *testing.T) {
	cases := []struct {
		text string
		want time.Time
		ok   bool
	}{
		{"03:21:29.365 GMT+00 Thu Dec 01 2011\n", time.Date(2011, 12, 1, 3, 21, 29, 365e6, time.UTC), true},
		{"01:07:31 GMT+00 Sat Sep 05 2026", time.Date(2026, 9, 5, 1, 7, 31, 0, time.UTC), true},
		{"14:05:01.5 GMT+01 Mon Sep  7 2026", time.Date(2026, 9, 7, 13, 5, 1, 5e8, time.UTC), true},
		{"09:00:00 GMT-05:30 Tue Feb 03 2026", time.Date(2026, 2, 3, 14, 30, 0, 0, time.UTC), true},
		{"Invalid input -> clock", time.Time{}, false},
		{"", time.Time{}, false},
	}
	for _, c := range cases {
		got, ok := parseClock(c.text)
		if ok != c.ok || !got.Equal(c.want) {
			t.Errorf("parseClock(%q) = %v, %t; want %v, %t", c.text, got, ok, c.want, c.ok)
		}
	}
}
