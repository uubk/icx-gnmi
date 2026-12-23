package applycli

import (
	"context"
	"io"
	"regexp"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

// heard keeps what a line sends.
type heard struct {
	io.ReadWriteCloser
	mu   *sync.Mutex
	text *strings.Builder
}

func (h heard) Read(b []byte) (int, error) {
	n, err := h.ReadWriteCloser.Read(b)
	h.mu.Lock()
	h.text.Write(b[:n])
	h.mu.Unlock()
	return n, err
}

// The reload for jumbo over a console that keeps the time of the ICX6430's:
// the boot takes its 48 seconds, the session that waits it out types
// nothing the switch takes for a login, and the sessions after it read and
// type among the log messages of the ports that come up, which cut echoes
// and lines in two.
// The switch is back within the time of the boot and a few attempts, and
// holds the configuration wanted.
func TestApplyWithReloadIntoTheLogMessages(t *testing.T) {
	const user, password = "exampleCo-admin", "c0nsole-pw"
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		sw := &sim.Switch{
			Hostname: "ICX6430-24 Switch", RunningConfig: factory, Grammar: fastiron.Grammar(), Image: conf.SwitchImage, Notes: true,
			Version: showVersion, Booted: start.Add(-time.Hour),
			ConsoleUser: user, ConsolePassword: password, ConsoleBaud: 9600,
		}
		console := sw.Console()
		defer console.Close()
		var mu sync.Mutex
		var text strings.Builder
		dial := func(context.Context) (io.ReadWriteCloser, error) {
			return heard{console.Attach(), &mu, &text}, nil
		}
		sopts := session.Options{Dialect: fastiron.Dialect(), Console: &session.Console{User: user, Password: password}, Timeout: 2 * time.Minute}
		o := options{save: true, reload: true, reloadSet: true, wait: 5 * time.Minute, retry: 5 * time.Second}
		var out strings.Builder
		if err := run(t.Context(), o, parse(t, wantedText), dial, sopts, &out); err != nil {
			mu.Lock()
			defer mu.Unlock()
			t.Fatalf("%v\n%s\nthe console sent, at its end: %q", err, out.String(), text.String()[max(len(text.String())-3000, 0):])
		}
		t.Log(out.String())
		if took := time.Since(start); took > 3*time.Minute {
			t.Errorf("the run took %v", took)
		}
		if reloads(sw) != 1 || sw.Saves() != 2 {
			t.Errorf("%d reloads, %d saves; commands %q", reloads(sw), sw.Saves(), sw.Commands())
		}
		holds(t, "the running configuration", runningOf(t, sw))
		holds(t, "the saved configuration", sw.Saved())
		if got := console.State(); got != sim.LoggedOut {
			t.Errorf("the console is left %s", got)
		}
		// What the sessions read after the boot holds the storm: log
		// messages in the middle of lines.
		mu.Lock()
		defer mu.Unlock()
		after := text.String()[strings.LastIndex(text.String(), "console going online")+1:]
		cut := regexp.MustCompile(`[^\r\n>#]\r\nSYSLOG: <14>`).FindAllString(after, -1)
		logs := strings.Count(after, "SYSLOG: <14>")
		t.Logf("%d log messages after the boot, %d in the middle of a line, %d logins failed", logs, len(cut), console.FailedLogins())
		if n := console.FailedLogins(); n != 0 {
			t.Errorf("%d console logins failed", n)
		}
		if logs < 20 || len(cut) == 0 {
			t.Errorf("%d log messages after the boot, %d in the middle of a line", logs, len(cut))
		}
	})
}
