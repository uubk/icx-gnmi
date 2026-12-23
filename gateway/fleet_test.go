package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	gpb "github.com/openconfig/gnmi/proto/gnmi"
	spb "github.com/openconfig/gnoi/system"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/uubk/gnxi-kit/v2/gnmitest"
	"github.com/uubk/icx-gnmi/v2/sim"
)

// subscribed opens a subscription of mode to the hostname of target, and
// reads its first answer up to the sync.
func subscribed(t *testing.T, ctx context.Context, c gpb.GNMIClient, target string, mode gpb.SubscriptionList_Mode) gpb.GNMI_SubscribeClient {
	t.Helper()
	stream, err := c.Subscribe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	list := &gpb.SubscriptionList{Prefix: to(target), Mode: mode, Subscription: []*gpb.Subscription{{Path: gnmitest.Path("/fastiron/hostname")}}}
	if err := stream.Send(&gpb.SubscribeRequest{Request: &gpb.SubscribeRequest_Subscribe{Subscribe: list}}); err != nil {
		t.Fatal(err)
	}
	for {
		resp, err := stream.Recv()
		if err != nil {
			t.Fatalf("subscription to %s: %v", target, err)
		}
		if resp.GetSyncResponse() {
			return stream
		}
	}
}

// ended reads what stream sends until it ends, and returns why.
func ended(stream gpb.GNMI_SubscribeClient) error {
	for {
		if _, err := stream.Recv(); err != nil {
			return err
		}
	}
}

func ownJSON(t *testing.T, value string) *gpb.TypedValue {
	t.Helper()
	return &gpb.TypedValue{Value: &gpb.TypedValue_JsonIetfVal{JsonIetfVal: []byte(value)}}
}

func TestSetWithoutTargetsFile(t *testing.T) {
	file := targetsFile(t, nil)
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	f := serveTargets(t, file, false, slog.New(slog.DiscardHandler))
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("before Set: %v; want no targets file", err)
	}
	srv := listen(t, fake("first"), sim.SSHOptions{User: "admin", Password: "pw"})
	value := fmt.Sprintf(`{"switch":%q,"user":"admin","save":false,"state":"none","password":"pw","host-key":%q}`, srv.Addr(), authorizedKey(srv.HostKey()))
	path := gnmitest.Path("/gateway/target[name=first]")
	req := &gpb.SetRequest{Update: []*gpb.Update{{Path: path, Val: ownJSON(t, value)}}}
	// A file created since startup is an external edit, even if empty.
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.c.Set(t.Context(), req); status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("Set over an externally created file: %v", err)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if _, err := f.c.Set(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(file)
	if err != nil || !strings.Contains(string(data), `"name": "first"`) {
		t.Fatalf("first Set did not persist its target: %v", err)
	}
	if got := f.hostname(t, "first"); got != `"first"` {
		t.Errorf("hostname: %s; want first", got)
	}
}

func TestRotateSwitchPasswords(t *testing.T) {
	for _, tc := range []struct {
		name, alias, command string
	}{
		{name: "confirmed"},
		{name: "wrong-login", alias: "username admin password wrong", command: "username admin password new-login"},
		{name: "wrong-enable", alias: "enable super-user-password wrong", command: "enable super-user-password new-enable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sw := fake("sw")
			sw.TrackPasswords = true
			sw.RunningConfig = "hostname sw\naaa authentication login privilege-mode\nusername admin password old-login\nend\n"
			if tc.alias != "" {
				sw.Deviate.Alias = map[string]string{tc.command: tc.alias}
			}
			srv := listen(t, sw, sim.SSHOptions{User: "admin", Password: "old-login"})
			file := targetsFile(t, nil)
			f := serveTargets(t, file, false, slog.New(slog.DiscardHandler))
			update := func(path, value string) *gpb.Update {
				return &gpb.Update{Path: gnmitest.Path(path), Val: ownJSON(t, value)}
			}
			const target = "/gateway/target[name=sw]"
			entry := fmt.Sprintf(`{"switch":%q,"user":"admin","save":true,"reload-guard":"2m","state":"none","password":"old-login","host-key":%q}`, srv.Addr(), authorizedKey(srv.HostKey()))
			if _, err := f.c.Set(t.Context(), &gpb.SetRequest{Update: []*gpb.Update{update(target, entry)}}); err != nil {
				t.Fatal(err)
			}
			f.hostname(t, "sw")
			_, err := f.c.Set(t.Context(), &gpb.SetRequest{Prefix: to("sw"), Update: []*gpb.Update{
				update("/fastiron/username[name=admin]/password", `"new-login"`),
				update("/fastiron/enable/super-user-password", `"new-enable"`),
			}})
			if (err != nil) != (tc.alias != "") {
				t.Fatalf("rotation: %v", err)
			}
			secrets := filepath.Join(filepath.Dir(filepath.Dir(file)), "secrets")
			want := "new-login"
			if tc.alias != "" {
				want = "old-login"
				if !sw.Fire() {
					t.Fatal("failed confirmation cancelled the guard")
				}
				if _, err := os.Stat(filepath.Join(secrets, "enable-password.sw")); !os.IsNotExist(err) {
					t.Fatalf("unconfirmed enable password on disk: %v", err)
				}
			} else {
				if _, armed := sw.Reload(); armed {
					t.Fatal("successful rotation left the guard armed")
				}
				if b, err := os.ReadFile(filepath.Join(secrets, "enable-password.sw")); err != nil || string(b) != "new-enable" {
					t.Fatalf("enable password not kept: %v", err)
				}
				if got := get(t, f.c, target+"/enable-password"); got != `"redacted"` {
					t.Fatal("rotated enable password is missing or unmasked")
				}
			}
			if b, err := os.ReadFile(filepath.Join(secrets, "password.sw")); err != nil || string(b) != want {
				t.Fatalf("wrong password kept: %v", err)
			}
		})
	}
}

func TestGatewayPasswords(t *testing.T) {
	const passA, passB = "switch-pw-1", "switch-pw-2"
	target := func(name, password string) object {
		s := listen(t, fake(name), sim.SSHOptions{User: "admin", Password: password})
		return object{"name": name, "switch": s.Addr(), "host-key": authorizedKey(s.HostKey())}
	}
	file := targetsFile(t, nil, target("a", passA), target("b", passB))
	f := serveTargets(t, file, false, slog.New(slog.DiscardHandler))
	const b = "/gateway/target[name=b]"
	set := func(updates ...*gpb.Update) {
		t.Helper()
		if _, err := f.c.Set(t.Context(), &gpb.SetRequest{Update: updates}); err != nil {
			t.Fatal(err)
		}
	}
	update := func(path, value string) *gpb.Update {
		return &gpb.Update{Path: gnmitest.Path(path), Val: ownJSON(t, value)}
	}
	for _, member := range []string{"password", "enable-password"} {
		u := update("/gateway/defaults/"+member, `"invalid"`)
		if _, err := f.c.Set(t.Context(), &gpb.SetRequest{Update: []*gpb.Update{u}}); status.Code(err) != codes.InvalidArgument && status.Code(err) != codes.NotFound {
			t.Fatalf("default %s: %v", member, err)
		}
	}
	const a = "/gateway/target[name=a]/password"
	set(update(a, `"`+passA+`"`), update(b, `{"password":"`+passB+`","enable-password":"privileged"}`))
	for _, name := range []string{"a", "b"} {
		if got := f.hostname(t, name); got != `"`+name+`"` {
			t.Fatalf("%s hostname: %s", name, got)
		}
	}
	for _, p := range []string{a, b + "/password", b + "/enable-password"} {
		if got := get(t, f.c, p); got != `"redacted"` {
			t.Fatalf("%s not redacted", p)
		}
		set(update(p, `"redacted"`))
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "password") {
		t.Fatal("password member in gateway.json")
	}
	keys := map[string]string{"password.a": passA, "password.b": passB, "enable-password.b": "privileged"}
	secrets := filepath.Join(filepath.Dir(filepath.Dir(file)), "secrets")
	for k, want := range keys {
		got, err := os.ReadFile(filepath.Join(secrets, k))
		if err != nil || string(got) != want {
			t.Fatalf("%s not preserved: %v", k, err)
		}
	}
	srv := listen(t, fake("new-b"), sim.SSHOptions{User: "admin", Password: "new-pw"})
	move := update(b+"/switch", fmt.Sprintf("%q", srv.Addr()))
	login := update(b+"/password", `"new-pw"`)
	enable := update(b+"/enable-password", `"new-enable"`)
	for _, tc := range []struct {
		updates []*gpb.Update
		secret  string
	}{
		{[]*gpb.Update{move, enable}, "password.b"},
		{[]*gpb.Update{move, login}, "enable-password.b"},
	} {
		if _, err := f.c.Set(t.Context(), &gpb.SetRequest{Update: tc.updates}); status.Code(err) != codes.InvalidArgument || !strings.Contains(err.Error(), tc.secret) {
			t.Errorf("moving b without restating %s: %v", tc.secret, err)
		}
	}
	set(move, login, enable, update(b+"/host-key", fmt.Sprintf("%q", authorizedKey(srv.HostKey()))))
	if got := f.hostname(t, "b"); got != `"new-b"` {
		t.Errorf("b hostname after moving: %s; want new-b", got)
	}
	if _, err := f.c.Set(t.Context(), &gpb.SetRequest{Delete: []*gpb.Path{gnmitest.Path(b)}}); err != nil {
		t.Fatal(err)
	}
	for k := range keys {
		_, err := os.Stat(filepath.Join(secrets, k))
		if k == "password.a" && err != nil || k != "password.a" && !os.IsNotExist(err) {
			t.Fatalf("after removing b, %s: %v", k, err)
		}
	}
}

// A Set of the empty target adds, changes and removes targets, rewrites the
// targets file, and ends the subscriptions of those it changes or removes;
// those it keeps go on.
func TestSetTheGateway(t *testing.T) {
	c := fake("sw-c")
	srvC := listen(t, c, sim.SSHOptions{User: "admin", Password: "pw"})
	objB := simTarget(t, "b", fake("sw-b"), nil)
	// The defaults hold the host key of c, so c inherits it.
	g := serveOperated(t, true, object{"host-key": authorizedKey(srvC.HostKey())}, simTarget(t, "a", fake("sw-a"), nil), objB)
	admin, writer := by(t.Context(), tokenAdmin), by(t.Context(), tokenWrite)
	file := g.file
	for _, target := range []string{"a", "b"} {
		until(t, "no configuration of "+target, func() bool {
			_, err := g.gnmi.Get(admin, &gpb.GetRequest{Prefix: to(target), Path: []*gpb.Path{gnmitest.Path("/fastiron/hostname")}})
			return err == nil
		})
	}
	set := func(ctx context.Context, req *gpb.SetRequest) error {
		req.Prefix = to("")
		_, err := g.gnmi.Set(ctx, req)
		return err
	}
	update := func(path, value string) *gpb.SetRequest {
		return &gpb.SetRequest{Update: []*gpb.Update{{Path: gnmitest.Path(path), Val: ownJSON(t, value)}}}
	}
	// The name of the added target sorts before a: the file keeps the
	// order of the list.
	const added = "0c"
	pathC := "/gateway/target[name=" + added + "]"
	for _, tc := range []struct {
		req     *gpb.SetRequest
		missing string
	}{
		{update(pathC, `{"switch":"`+srvC.Addr()+`"}`), "password." + added},
		{&gpb.SetRequest{Delete: []*gpb.Path{gnmitest.Path("/gateway/target[name=a]/password")}}, "password.a"},
	} {
		if err := set(admin, tc.req); status.Code(err) != codes.InvalidArgument || !strings.Contains(err.Error(), tc.missing) {
			t.Fatalf("Set without %s: %v", tc.missing, err)
		}
	}
	addC := update(pathC, `{"name": "`+added+`", "switch": "`+srvC.Addr()+`", "password":"pw"}`)
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	refused := []struct {
		name string
		ctx  context.Context
		req  *gpb.SetRequest
		code codes.Code
	}{
		{"by a caller of the role read-write", writer, addC, codes.PermissionDenied},
		{"by a caller limited to a switch", by(t.Context(), tokenOfA), addC, codes.PermissionDenied},
		{"that names a secret the targets file does not", admin,
			update("/gateway/target[name="+added+"]", `{"name": "`+added+`", "switch": "`+srvC.Addr()+`", "password-secret": "credentials"}`), codes.InvalidArgument},
		{"that names a known_hosts file the targets file does not", admin,
			update("/gateway/target[name=a]/known-hosts", `"untrusted_known_hosts"`), codes.InvalidArgument},
		{"that names a record directory the targets file does not", admin, update("/gateway/target[name=a]/record", `"`+t.TempDir()+`"`), codes.InvalidArgument},
		{"whose target fails the checks of its flags", admin, update("/gateway/target[name=a]/reread", `"0s"`), codes.InvalidArgument},
	}
	for _, r := range refused {
		if err := set(r.ctx, r.req); status.Code(err) != r.code {
			t.Errorf("a Set of the gateway %s: %v; want %v", r.name, err, r.code)
		}
	}
	if after, _ := os.ReadFile(file); string(after) != string(before) {
		t.Fatalf("a refused Set rewrote the targets file:\n%s", after)
	}

	// What a Get tells, host keys with their blanks included, a Replace
	// takes back, and changes nothing.
	streamA := subscribed(t, admin, g.gnmi, "a", gpb.SubscriptionList_STREAM)
	resp, err := g.gnmi.Get(admin, &gpb.GetRequest{Prefix: to(""), Path: []*gpb.Path{gnmitest.Path("/gateway")}, Encoding: gpb.Encoding_JSON_IETF})
	if err != nil {
		t.Fatal(err)
	}
	if err := set(admin, &gpb.SetRequest{Replace: []*gpb.Update{{Path: gnmitest.Path("/gateway"), Val: resp.GetNotification()[0].GetUpdate()[0].GetVal()}}}); err != nil {
		t.Fatalf("a Replace with what a Get tells: %v", err)
	}
	if after, _ := os.ReadFile(file); string(after) != string(before) {
		t.Errorf("a Set that changes nothing rewrote the targets file:\n%s", after)
	}

	// A switch with a reload that may be pending is not changed.
	if _, err := g.system.Reboot(on(admin, "a"), &spb.RebootRequest{Method: spb.RebootMethod_COLD, Delay: uint64(time.Hour), Force: true}); err != nil {
		t.Fatal(err)
	}
	before, _ = os.ReadFile(file)
	if err := set(admin, update("/gateway/target[name=a]/save", `true`)); status.Code(err) != codes.FailedPrecondition {
		t.Errorf("changing a with a reload pending: %v; want FailedPrecondition", err)
	}
	if after, _ := os.ReadFile(file); string(after) != string(before) {
		t.Errorf("a Set refused for a busy switch rewrote the targets file:\n%s", after)
	}
	if _, err := g.system.CancelReboot(on(admin, "a"), &spb.CancelRebootRequest{}); err != nil {
		t.Fatal(err)
	}
	// Nor is a file another hand changed.
	if err := os.WriteFile(file, append(before, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := set(admin, addC); status.Code(err) != codes.FailedPrecondition {
		t.Errorf("a Set of a targets file changed by hand: %v; want FailedPrecondition", err)
	}
	if err := os.WriteFile(file, before, 0o600); err != nil {
		t.Fatal(err)
	}

	pollB := subscribed(t, admin, g.gnmi, "b", gpb.SubscriptionList_POLL)
	if err := set(admin, addC); err != nil {
		t.Fatalf("adding %s: %v", added, err)
	}
	if want := `msg="a Set of the gateway changes its targets" by=root auth=token started=[` + added + `] stopped=[]`; !strings.Contains(g.log.String(), want) {
		t.Errorf("the log lacks %q:\n%s", want, g.log.String())
	}
	until(t, "no configuration of "+added, func() bool {
		resp, err := g.gnmi.Get(admin, &gpb.GetRequest{Prefix: to(added), Path: []*gpb.Path{gnmitest.Path("/fastiron/hostname")}, Encoding: gpb.Encoding_JSON_IETF})
		return err == nil && string(resp.GetNotification()[0].GetUpdate()[0].GetVal().GetJsonIetfVal()) == `"sw-c"`
	})
	streamC := subscribed(t, admin, g.gnmi, added, gpb.SubscriptionList_STREAM)
	if err := set(admin, &gpb.SetRequest{Delete: []*gpb.Path{gnmitest.Path("/gateway/target[name=b]")}}); err != nil {
		t.Fatalf("removing b: %v", err)
	}
	if err := ended(pollB); status.Code(err) != codes.Unavailable {
		t.Errorf("the POLL subscription of the removed b: %v; want Unavailable", err)
	}
	if _, err := g.gnmi.Get(admin, &gpb.GetRequest{Prefix: to("b"), Path: []*gpb.Path{gnmitest.Path("/fastiron/hostname")}}); status.Code(err) != codes.NotFound {
		t.Errorf("Get of the removed b: %v; want NotFound", err)
	}
	if resp, err := http.Get("http://" + g.metrics + "/readyz?target=b"); err != nil || resp.StatusCode != http.StatusNotFound {
		t.Errorf("/readyz of the removed b: %v, %v; want 404", resp, err)
	} else {
		resp.Body.Close()
	}
	if err := set(admin, update("/gateway/target[name=a]/save", `true`)); err != nil {
		t.Fatalf("changing a: %v", err)
	}
	if err := ended(streamA); status.Code(err) != codes.Unavailable {
		t.Errorf("the STREAM subscription of the changed a: %v; want Unavailable", err)
	}
	// The subscription of the target the Sets kept goes on.
	if _, err := g.gnmi.Set(admin, rename(added, "sw-renamed")); err != nil {
		t.Fatal(err)
	}
	for {
		resp, err := streamC.Recv()
		if err != nil {
			t.Fatalf("the subscription of the kept %s: %v", added, err)
		}
		if u := resp.GetUpdate().GetUpdate(); len(u) > 0 && strings.Contains(u[0].GetVal().String(), "sw-renamed") {
			break
		}
	}

	var fileDoc struct {
		Gateway struct {
			Defaults map[string]any   `json:"defaults"`
			Targets  []map[string]any `json:"target"`
		} `json:"gateway"`
	}
	data, err := os.ReadFile(file)
	if err == nil {
		err = json.Unmarshal(data, &fileDoc)
	}
	if err != nil {
		t.Fatalf("the targets file: %v", err)
	}
	var names []string
	doc := fileDoc.Gateway
	for _, e := range doc.Targets {
		names = append(names, e["name"].(string))
	}
	switch {
	case strings.Join(names, ",") != "a,"+added:
		t.Errorf("the targets file lists %v; want a, %s", names, added)
	case doc.Targets[0]["save"] != true || doc.Defaults["reread"] != "1h" || doc.Defaults["save"] != false:
		t.Errorf("the targets file holds %s", data)
	}
	// The gateway serves what it wrote.
	resp, err = g.gnmi.Get(admin, &gpb.GetRequest{Prefix: to(""), Path: []*gpb.Path{gnmitest.Path("/gateway/target[name=" + added + "]/switch")}, Encoding: gpb.Encoding_JSON_IETF})
	if err != nil || string(resp.GetNotification()[0].GetUpdate()[0].GetVal().GetJsonIetfVal()) != `"`+srvC.Addr()+`"` {
		t.Errorf("Get of the switch of %s: %v, %v", added, resp, err)
	}

	// The last targets leave too.
	if err := set(admin, &gpb.SetRequest{Delete: []*gpb.Path{gnmitest.Path("/gateway/target")}}); err != nil {
		t.Fatalf("removing every target: %v", err)
	}
	if _, err := g.gnmi.Get(admin, &gpb.GetRequest{Prefix: to("a"), Path: []*gpb.Path{gnmitest.Path("/fastiron/hostname")}}); status.Code(err) != codes.NotFound {
		t.Errorf("Get of the removed a: %v; want NotFound", err)
	}
	if data, err = os.ReadFile(file); err == nil {
		err = json.Unmarshal(data, &fileDoc)
	}
	if err != nil || len(fileDoc.Gateway.Targets) != 0 {
		t.Errorf("after removing every target, the targets file holds %s: %v", data, err)
	}
}

// A Set that gives a switch the syslog sender of another is refused, as the
// start refuses the file, wherever the two stand in the list.
func TestSetTheGatewaySenders(t *testing.T) {
	f := serveTargets(t, targetsFile(t, nil, simTarget(t, "a", fake("sw-a"), nil),
		simTarget(t, "b", fake("sw-b"), object{"syslog-sender": "192.0.2.7"})), true, slog.New(slog.DiscardHandler))
	_, err := f.c.Set(t.Context(), &gpb.SetRequest{Prefix: to(""), Update: []*gpb.Update{{
		Path: gnmitest.Path("/gateway/target[name=a]/syslog-sender"), Val: ownJSON(t, `"192.0.2.7"`)}}})
	if status.Code(err) != codes.InvalidArgument || !strings.Contains(err.Error(), "192.0.2.7") {
		t.Errorf("giving a the syslog sender of b: %v; want InvalidArgument", err)
	}
}

// The status model at the empty target tells how each target stands, as
// soon as a Set removes one too.
func TestGatewayStatus(t *testing.T) {
	down := deadTarget(t, "down")
	down["state"] = "interfaces=1h,loop-detection=1h"
	up := routerSwitch(t)
	up.Version = versionICX6430
	f := serveTargets(t, targetsFile(t, nil, simTarget(t, "up", up, object{"state": "interfaces=1h,loop-detection=1h"}), down,
		object{"name": "file", "config": captureFile}), false, slog.New(slog.DiscardHandler))
	statusOf := func() map[string]map[string]any {
		resp, err := f.c.Get(t.Context(), &gpb.GetRequest{Prefix: to(""), Path: []*gpb.Path{gnmitest.Path("/gateway-oper")}, Encoding: gpb.Encoding_JSON_IETF})
		if err != nil {
			t.Fatalf("Get of the status: %v", err)
		}
		var top map[string][]map[string]any
		if err := json.Unmarshal(resp.GetNotification()[0].GetUpdate()[0].GetVal().GetJsonIetfVal(), &top); err != nil {
			t.Fatal(err)
		}
		out := map[string]map[string]any{}
		for _, e := range top[Kind().StatusModule().Name+":"+ownTarget] {
			out[e["name"].(string)] = e
		}
		return out
	}
	// areas are the areas of an entry by name.
	areas := func(e map[string]any) map[string]map[string]any {
		out := map[string]map[string]any{}
		list, _ := e["area"].([]any)
		for _, a := range list {
			if a, ok := a.(map[string]any); ok {
				out[fmt.Sprint(a["name"])] = a
			}
		}
		return out
	}
	until(t, "the status of up and down", func() bool {
		st := statusOf()
		read := areas(st["up"])
		return st["up"]["config-time"] != nil && read["interfaces"]["read-time"] != nil && read["loop-detection"]["read-time"] != nil &&
			st["down"]["error"] != nil && st["file"]["reachable"] == true
	})
	st := statusOf()
	switch up, down := st["up"], st["down"]; {
	case up["kind"] != "switch" || up["session"] != true || up["reachable"] != true || up["since"] == nil || up["error"] != nil ||
		up["software-version"] == nil || up["read-failures"] != "0":
		t.Errorf("the status of the switch that answers: %v", up)
	case down["config-time"] != nil || down["session"] != false || down["reachable"] != false || down["since"] == nil || down["read-failures"] == "0":
		t.Errorf("the status of the switch that does not: %v", down)
	case st["file"]["kind"] != "file" || st["file"]["config-time"] == nil || st["file"]["since"] == nil || st["file"]["read-failures"] != "0":
		t.Errorf("the status of the file: %v", st["file"])
	}
	// Each area has its own status: one the switch serves and one it does
	// not run.
	for name, want := range map[string]string{"interfaces": "served", "loop-detection": "unconfigured"} {
		up, down := areas(st["up"])[name], areas(st["down"])[name]
		if up["status"] != want || up["read-failures"] != "0" || up["skipped"] != float64(0) {
			t.Errorf("the area %s of the switch that answers: %v; want it %s", name, up, want)
		}
		if down["status"] != "unread" || down["read-time"] != nil {
			t.Errorf("the area %s of the switch that does not answer: %v", name, down)
		}
	}
	if n := len(areas(st["up"])); n != 2 {
		t.Errorf("%d areas; want 2", n)
	}
	_, err := f.c.Set(t.Context(), &gpb.SetRequest{Prefix: to(""), Delete: []*gpb.Path{gnmitest.Path("/gateway/target[name=down]")}})
	if err != nil {
		t.Fatal(err)
	}
	if st := statusOf(); len(st) != 2 || st["up"] == nil || st["file"] == nil {
		t.Errorf("the status after down is removed: %v", st)
	}
}

// A switch whose host key the targets file names none of is trusted on
// first use: the gateway keeps the key it presents in the settings, tells
// it, refuses another, and forgets it with the target.
func TestHostKeyFirstUse(t *testing.T) {
	srvA := listen(t, fake("a"), sim.SSHOptions{User: "admin", Password: "pw"})
	srvB := listen(t, fake("b"), sim.SSHOptions{User: "admin", Password: "pw"})
	file := targetsFile(t, nil, object{"name": "a", "switch": srvA.Addr()}, object{"name": "b", "switch": srvB.Addr()})
	settings := filepath.Dir(file)
	// b is said to have presented a's key before.
	writeSecret(t, settings, hostKeyPrefix+"b", authorizedKey(srvA.HostKey())+"\n")
	f := serveTargets(t, file, false, slog.New(slog.DiscardHandler))

	if got := f.hostname(t, "a"); got != `"a"` {
		t.Fatalf("a hostname: %s", got)
	}
	keyA := authorizedKey(srvA.HostKey())
	if kept, err := os.ReadFile(filepath.Join(settings, hostKeyPrefix+"a")); err != nil || strings.TrimSpace(string(kept)) != keyA {
		t.Errorf("the key kept of a: %q, %v; want %q", kept, err, keyA)
	}
	oper := func(target, leaf string) string {
		resp, err := f.c.Get(t.Context(), &gpb.GetRequest{Path: []*gpb.Path{gnmitest.Path("/gateway-oper/target[name=" + target + "]/" + leaf)}, Encoding: gpb.Encoding_JSON_IETF})
		if err != nil || len(resp.GetNotification()) == 0 || len(resp.GetNotification()[0].GetUpdate()) == 0 {
			return ""
		}
		return string(resp.GetNotification()[0].GetUpdate()[0].GetVal().GetJsonIetfVal())
	}
	until(t, "the status model tells the key kept of a", func() bool { return oper("a", stHostKey) == `"`+keyA+`"` })
	until(t, "b's switch refused for another key than the one kept", func() bool {
		return oper("b", stReachable) == "false" && strings.Contains(oper("b", stError), "host key")
	})

	srvC := listen(t, fake("c"), sim.SSHOptions{User: "admin", Password: "new-pw"})
	value := fmt.Sprintf(`{"switch":%q,"password":"new-pw"}`, srvC.Addr())
	if _, err := f.c.Set(t.Context(), &gpb.SetRequest{Update: []*gpb.Update{{Path: gnmitest.Path("/gateway/target[name=a]"), Val: ownJSON(t, value)}}}); err != nil {
		t.Fatalf("moving a: %v", err)
	}
	if got := f.hostname(t, "a"); got != `"c"` {
		t.Fatalf("a hostname after moving: %s; want c", got)
	}
	keyC := authorizedKey(srvC.HostKey())
	if kept, err := os.ReadFile(filepath.Join(settings, hostKeyPrefix+"a")); err != nil || strings.TrimSpace(string(kept)) != keyC {
		t.Errorf("the key kept of a after moving: %q, %v; want %q", kept, err, keyC)
	}
	keyB := fmt.Sprintf("%q", authorizedKey(srvB.HostKey()))
	if _, err := f.c.Set(t.Context(), &gpb.SetRequest{Update: []*gpb.Update{{Path: gnmitest.Path("/gateway/target[name=b]/host-key"), Val: ownJSON(t, keyB)}}}); err != nil {
		t.Fatalf("pinning b's key: %v", err)
	}
	if got := f.hostname(t, "b"); got != `"b"` {
		t.Errorf("b hostname after pinning its key: %s; want b", got)
	}
	if _, err := os.Stat(filepath.Join(settings, hostKeyPrefix+"b")); !os.IsNotExist(err) {
		t.Errorf("the key kept of b after pinning: %v; want no saved key", err)
	}

	if _, err := f.c.Set(t.Context(), &gpb.SetRequest{Delete: []*gpb.Path{gnmitest.Path("/gateway/target[name=a]")}}); err != nil {
		t.Fatalf("removing a: %v", err)
	}
	if _, err := os.Stat(filepath.Join(settings, hostKeyPrefix+"a")); !os.IsNotExist(err) {
		t.Errorf("the key kept of the removed a: %v", err)
	}
}
