package gnmi_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/gnmi"

	"github.com/uubk/icx-gnmi/v2/fastiron"
)

// waitLoaded waits until src holds a configuration.
func waitLoaded(t *testing.T, src gnmi.Source) *gnmi.Snapshot {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		snap, changed := src.Current()
		if snap != nil {
			return snap
		}
		select {
		case <-changed:
		case <-deadline:
			t.Fatal("no configuration loaded")
		}
	}
}

func TestFileSourceReloads(t *testing.T) {
	file := filepath.Join(t.TempDir(), "running-config")
	// write replaces the file whole, so that a poll never reads it half
	// written or before its time is set.
	write := func(text string, mod time.Time) {
		t.Helper()
		tmp := file + ".tmp"
		if err := os.WriteFile(tmp, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(tmp, mod, mod); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, file); err != nil {
			t.Fatal(err)
		}
	}
	start := time.Now().Add(-time.Hour).Truncate(time.Second)
	write("hostname first\nend\n", start)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	src := gnmi.NewFileSource(fastiron.Grammar(), file, 5*time.Millisecond, quiet)
	go src.Run(ctx)
	snap := waitLoaded(t, src)
	if snap.Tree["hostname"] != "first" || !snap.Time.Equal(start) {
		t.Fatalf("loaded %v at %v", snap.Tree, snap.Time)
	}
	if st := src.Stats(); !st.Reachable || st.Since.IsZero() || st.LastRead.IsZero() || st.LastRead.Equal(start) || st.Error != "" || st.ReadFailures != 0 {
		t.Errorf("stats after a read: %+v", st)
	}

	_, changed := src.Current()
	write("hostname second\nend\n", start.Add(time.Second))
	select {
	case <-changed:
	case <-time.After(5 * time.Second):
		t.Fatal("no reload")
	}
	if snap, _ := src.Current(); snap.Tree["hostname"] != "second" {
		t.Errorf("reloaded %v", snap.Tree)
	}

	// A file that disappears keeps the last configuration.
	_, changed = src.Current()
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	select {
	case <-changed:
		t.Error("a missing file replaced the configuration")
	case <-time.After(50 * time.Millisecond):
	}
}

func TestFileSourceWithoutFile(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	src := gnmi.NewFileSource(fastiron.Grammar(), filepath.Join(t.TempDir(), "missing"), time.Millisecond, quiet)
	done := make(chan struct{})
	go func() {
		defer close(done)
		src.Run(ctx)
	}()
	time.Sleep(10 * time.Millisecond)
	if snap, _ := src.Current(); snap != nil {
		t.Errorf("loaded %v from a missing file", snap)
	}
	if st := src.Stats(); st.Reachable || st.Since.IsZero() || st.Error == "" || st.ReadFailures == 0 {
		t.Errorf("stats of a missing file: %+v", st)
	}
	cancel()
	<-done
}
