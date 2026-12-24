package gateway

import (
	"flag"
	"strings"
	"testing"
)

// The flags of the state of a target refuse what no area can take.
func TestStateFlags(t *testing.T) {
	for _, c := range []struct{ args, err string }{
		{"", ""},
		{"-state-detail-every 0 -state-max-macs 100 -state-max-routes 0", ""},
		{"-state-detail-every -1", "-state-detail-every takes a number of reads"},
		{"-state-max-macs -1", "-state-max-macs takes a number of entries"},
		{"-state-max-routes -1", "-state-max-routes takes a number of routes"},
	} {
		fs := flag.NewFlagSet("", flag.ContinueOnError)
		areas := stateFlags(fs)
		if err := fs.Parse(strings.Fields(c.args)); err != nil {
			t.Fatal(err)
		}
		got, err := areas()
		if c.err == "" && (err != nil || len(got) == 0) || c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)) {
			t.Errorf("%q: %d areas, %v; want %q", c.args, len(got), err, c.err)
		}
	}
}
