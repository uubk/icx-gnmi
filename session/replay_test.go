package session_test

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/uubk/icx-gnmi/v2/internal/transcript"
	"github.com/uubk/icx-gnmi/v2/session"
	"github.com/uubk/icx-gnmi/v2/sim"
)

// Recordings of an ICX6430-C12 on its switch image, 08.0.30u, anonymised.
// The session starts in privileged EXEC ("aaa authentication login
// privilege-mode"); "show running-config" prints a header and a blank line
// after "end", "show configuration" a header of three lines and a blank
// line after "end".
const (
	recordedRead   = "testdata/icx6430-switch-image.transcript"
	recordedUptime = "testdata/icx6430-uptime-no-minutes.transcript"
	recordedConfig = "../fastiron/testdata/icx6430-switch-image.conf"
)

const day = 24 * time.Hour

func replay(t *testing.T, file string) (*session.Session, *transcript.Replay) {
	t.Helper()
	r, err := transcript.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	s, err := session.New(t.Context(), r, fast)
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s, r
}

func TestReplayVersion(t *testing.T) {
	cases := []struct {
		file   string
		uptime time.Duration
	}{
		{recordedRead, 83*day + 16*time.Hour + 12*time.Minute + 59*time.Second},
		{recordedUptime, 83*day + 16*time.Hour + 31*time.Second},
	}
	for _, c := range cases {
		t.Run(c.file, func(t *testing.T) {
			s, _ := replay(t, c.file)
			if s.Mode() != session.ModePrivileged {
				t.Errorf("mode %s after login", s.Mode())
			}
			text, up, err := s.Version(t.Context())
			if err != nil || up != c.uptime || !strings.Contains(text, "labeled as ICX64S08030u") {
				t.Errorf("Version: %v, %v; want %v", err, up, c.uptime)
			}
		})
	}
}

// The reads of a configuration end at the prompt after the blank line that
// follows "end", and give the configuration without its header.
func TestReplayRead(t *testing.T) {
	want, err := os.ReadFile(recordedConfig)
	if err != nil {
		t.Fatal(err)
	}
	s, r := replay(t, recordedRead)
	ctx := t.Context()
	if _, _, err := s.Version(ctx); err != nil {
		t.Fatal(err)
	}
	ports, err := s.Exec(ctx, "show interfaces brief")
	if err != nil || !strings.HasPrefix(ports, "\nPort ") || !strings.Contains(ports, "\nmgmt1 ") {
		t.Errorf("show interfaces brief: %v\n%s", err, ports)
	}
	running, err := s.RunningConfig(ctx)
	if err != nil || running != string(want) {
		t.Errorf("RunningConfig: %v\n%s", err, running)
	}
	startup, err := s.StartupConfig(ctx)
	if err != nil || startup != string(want) {
		t.Errorf("StartupConfig: %v\n%s", err, startup)
	}
	if !r.Done() || r.Err() != nil {
		t.Errorf("replay done %t, %v", r.Done(), r.Err())
	}
}

// The fake switch frames the configuration as the switch does, and the
// session reads it.
func TestSimFraming(t *testing.T) {
	want, err := os.ReadFile(recordedConfig)
	if err != nil {
		t.Fatal(err)
	}
	sw := &sim.Switch{Hostname: "sw", RunningConfig: string(want)}
	s := open(t, sw, sim.PrefixSSH, fast)
	ctx := t.Context()
	for name, read := range map[string]func() (string, error){
		"running": func() (string, error) { return s.RunningConfig(ctx) },
		"startup": func() (string, error) { return s.StartupConfig(ctx) },
	} {
		if got, err := read(); err != nil || got != string(want) {
			t.Errorf("%s: %v\n%s", name, err, got)
		}
	}
	raw, err := s.Exec(ctx, "show configuration")
	if err != nil || !strings.HasPrefix(raw, "!\nStartup-config data location is flash memory\n!\nStartup configuration:\n!\nver ") ||
		!strings.HasSuffix(raw, "\nend\n\n") {
		t.Errorf("show configuration: %v\n%q", err, raw)
	}
}
