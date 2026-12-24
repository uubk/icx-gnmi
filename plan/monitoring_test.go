package plan_test

import (
	"errors"
	"testing"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/cli/plan"
	"github.com/uubk/icx-gnmi/v2/fastiron"
)

func TestMonitoringDependencies(t *testing.T) {
	const (
		mirror  = "mirror-port ethernet 1/1/4\n"
		monitor = "interface ethernet 1/1/5\n monitor ethernet 1/1/4 both\n"
		forward = "interface ethernet 1/1/6\n sflow forwarding\n"
		enable  = "sflow enable\n"
	)
	root := fastiron.Grammar()
	for _, tc := range []struct{ name, from, to string }{
		{"missing mirror", "", monitor},
		{"remove used mirror", mirror + monitor, monitor},
		{"self mirror", "", mirror + "interface ethernet 1/1/4\n monitor ethernet 1/1/4 both\n"},
		{"wrong direction", "", "mirror-port ethernet 1/1/4 output\n" + monitor},
		{"multiple destinations", "", mirror + "mirror-port ethernet 1/1/7\n"},
		{"missing enable", "", forward},
		{"remove global enable", enable + forward, forward},
		{"conflicting monitoring", enable + forward, enable + mirror + monitor + forward},
		{"conflicting forwarding", mirror + monitor, enable + mirror + monitor + forward},
		{"five collectors", "", "sflow destination 192.0.2.1\nsflow destination 192.0.2.2\nsflow destination 192.0.2.3\nsflow destination 192.0.2.4\nsflow destination 192.0.2.5\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := plan.New(root, parse(t, tc.from), parse(t, tc.to)); !errors.Is(err, conf.ErrRefused) {
				t.Fatalf("want refusal, got %v", err)
			}
		})
	}
}

func TestMonitoringSyntax(t *testing.T) {
	for _, line := range []string{
		"sflow sample 7", "sflow sample 1073741824", "sflow polling-interval 4294967296",
		"sflow destination 192.0.2.1 0", "sflow source-port 1024", "sflow sample-mode all",
		"mirror-port ethernet 1/1/4 both", "interface ethernet 1/1/5\n monitor ethernet 1/1/4 input",
	} {
		if _, unknown := conf.Parse(fastiron.Grammar(), line); len(unknown) != 1 {
			t.Errorf("expected unsupported command: %q", line)
		}
	}
}
