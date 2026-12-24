package fastiron_test

import (
	"strings"
	"testing"

	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/fastiron"
)

func TestDialectClassifies(t *testing.T) {
	cases := []struct {
		out    string
		status session.Status
	}{
		{"", session.StatusOK},
		{"Warning: Please revalidate these values.", session.StatusWarning},
		{"Error - cannot configure secondary ports of a trunk", session.StatusError},
		{"error - port ethe 1/1/4 to 1/1/6 are not member of default vlan", session.StatusError},
		{"ERROR: vlan 3001 not defined or active", session.StatusError},
		{"Invalid input -> foo\nType ? for a list", session.StatusError},
		{"Incomplete command.", session.StatusError},
		{"Ambiguous input -> 1000-full", session.StatusError},
		{"Empty string not allowed!", session.StatusError},
		{"port 1/1/1 is in use", session.StatusError},
	}
	for _, c := range cases {
		if got := fastiron.Dialect().Classify(strings.Split(c.out, "\n"), nil); got != c.status {
			t.Errorf("Classify(%q) = %v; want %v", c.out, got, c.status)
		}
	}
}

func TestDialectSchedulesAReload(t *testing.T) {
	d := fastiron.Dialect()
	if got := d.ScheduleReload(24*60+61, ""); got != "reload after 01:01:01" {
		t.Errorf("ScheduleReload = %q", got)
	}
	if got := d.ScheduleReload(5, fastiron.FlashSecondary); got != "reload after 00:00:05 secondary" {
		t.Errorf("ScheduleReload from a flash = %q", got)
	}
}
