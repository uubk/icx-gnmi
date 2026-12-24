package gateway

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	kit "github.com/uubk/gnxi-kit/v2/cli/gateway"

	gpb "github.com/openconfig/gnmi/proto/gnmi"

	kitaccess "github.com/uubk/gnxi-kit/v2/access"
	"github.com/uubk/gnxi-kit/v2/cli/reach"
	"github.com/uubk/gnxi-kit/v2/cli/transcript"
	"github.com/uubk/gnxi-kit/v2/gnmitest"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
)

// lockedBuffer is a buffer the gateway's goroutines log to.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// No secret the gateway is given or types reaches its transcripts, its log
// at debug level or the status of a Set: not when the switch takes the
// secret, not when it refuses the line with the line in its answer, and
// not when the value is no valid secret.
func TestSecretsStayOut(t *testing.T) {
	const (
		user      = "admin"
		password  = "switch-pw-4f2a"
		enable    = "enable-pw-9c1d"
		taken     = "radius-key-7b3e"
		refused   = "radius-key-d81f"
		malformed = "user pw 0e5c"
	)
	secrets := []string{password, enable, taken, refused, "0e5c"}
	text, err := os.ReadFile(captureFile)
	if err != nil {
		t.Fatal(err)
	}
	refusal := "radius-server key " + refused
	sw := &sim.Switch{
		Hostname: "sw", RunningConfig: string(text), Grammar: fastiron.Grammar(), Notes: true, EnablePassword: enable,
		Responses: map[string]sim.Response{refusal: {Output: "Error: cannot take " + refusal, Reject: true}},
	}
	target := listen(t, sw, sim.SSHOptions{User: user, Password: password})
	dir := t.TempDir()
	held := switchSecrets(t, password+"\n")
	writeSecret(t, held, "enable", enable+"\n")
	record := filepath.Join(dir, "transcripts")
	var logged lockedBuffer
	c := startLogged(t, kit.Options{
		Places: kitaccess.Flags{Secrets: held},
		Reach: reach.Flags{
			Target:         reach.Hop{Addr: target.Addr(), User: user, Password: switchPasswordKey, HostKey: authorizedKey(target.HostKey())},
			EnablePassword: "enable",
			CommandTimeout: 5 * time.Second,
		},
		Reread: time.Hour,
		Record: record,
	}, nil, slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug})))
	getHostname(t, c)

	key := func(v string) *gpb.SetRequest {
		return &gpb.SetRequest{Update: []*gpb.Update{{Path: gnmitest.Path("/fastiron/radius-server/key"),
			Val: &gpb.TypedValue{Value: &gpb.TypedValue_StringVal{StringVal: v}}}}}
	}
	user1 := &gpb.SetRequest{Update: []*gpb.Update{{Path: gnmitest.Path("/fastiron/username[name=lab]"),
		Val: &gpb.TypedValue{Value: &gpb.TypedValue_JsonIetfVal{JsonIetfVal: []byte(`{"name": "lab", "password": "` + malformed + `"}`)}}}}}
	var errs []string
	for _, req := range []*gpb.SetRequest{key(taken), key(refused), user1} {
		_, err := c.Set(t.Context(), req)
		if err != nil {
			errs = append(errs, err.Error())
		}
	}
	if len(errs) != 2 {
		t.Errorf("Set errors %q; want the refusal and the malformed value", errs)
	}
	if typed := sw.Lines(); !strings.Contains(typedText(typed), refusal) || !strings.Contains(typedText(typed), "radius-server key "+taken) {
		t.Errorf("the switch did not get the keys: %v", typed)
	}

	files, err := transcript.Files(record)
	if err != nil || len(files) == 0 {
		t.Fatalf("transcripts %v, %v", files, err)
	}
	places := map[string]string{"the log": logged.String(), "the Set errors": strings.Join(errs, "\n")}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		places[f] = string(data)
	}
	if !strings.Contains(places[files[0]], "radius-server key "+transcript.Mask) {
		t.Errorf("the transcript does not show the masked key")
	}
	for where, text := range places {
		for _, secret := range secrets {
			if strings.Contains(text, secret) {
				t.Errorf("%s holds the secret %q:\n%s", where, secret, text)
			}
		}
	}
}

func typedText(lines []sim.Line) string {
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(l.Text + "\n")
	}
	return b.String()
}
