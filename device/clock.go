package device

import (
	"cmp"
	"regexp"
	"time"
)

var (
	// clockRE reads the time as the switch prints it in "show version" and
	// "show ntp status" (admin guide p.45): "03:21:29.365 GMT+00 Thu Dec 01
	// 2011". That "show clock" prints it so is taken on trust.
	clockRE = regexp.MustCompile(`([0-9]{2}:[0-9]{2}:[0-9]{2})(\.[0-9]{1,9})?\s+GMT([+-][0-9]{2})(?::?([0-9]{2}))?\s+[A-Za-z]{3}\s+([A-Za-z]{3}\s+[0-9]{1,2}\s+[0-9]{4})`)
	// clockSpaces are the blanks between the parts of a date.
	clockSpaces = regexp.MustCompile(`\s+`)
)

// parseClock reads the time "show clock" prints.
func parseClock(text string) (time.Time, bool) {
	m := clockRE.FindStringSubmatch(text)
	if m == nil {
		return time.Time{}, false
	}
	zone := m[3] + ":" + cmp.Or(m[4], "00")
	// Parse takes a fraction after the seconds without the layout naming one.
	t, err := time.Parse("15:04:05 -07:00 Jan 2 2006", m[1]+m[2]+" "+zone+" "+clockSpaces.ReplaceAllString(m[5], " "))
	return t, err == nil
}
