package gateway

import (
	"context"
	"errors"
	"fmt"

	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	gpb "github.com/openconfig/gnmi/proto/gnmi"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	kitaccess "github.com/uubk/gnxi-kit/v2/access"
	"github.com/uubk/gnxi-kit/v2/cli/gnmi"
	"github.com/uubk/gnxi-kit/v2/cli/reach"
	"github.com/uubk/gnxi-kit/v2/cli/session"
	"github.com/uubk/gnxi-kit/v2/gnmitest"
	"github.com/uubk/gnxi-kit/v2/metrics"
	"github.com/uubk/icx-gnmi/v2/device"
	"github.com/uubk/icx-gnmi/v2/fastiron"
	"github.com/uubk/icx-gnmi/v2/sim"
	"github.com/uubk/icx-gnmi/v2/state"
)

// scrape gets a path of the metrics listener.
func scrape(t *testing.T, addr, path string) (code int, body string) {
	t.Helper()
	resp, err := http.Get("http://" + addr + path)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	text, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(text)
}

// sample is the value of the series in the text of a scrape; ok is false
// when it is not there.
func sample(text, series string) (v float64, ok bool) {
	for _, line := range strings.Split(text, "\n") {
		if rest, found := strings.CutPrefix(line, series+" "); found {
			v, err := strconv.ParseFloat(rest, 64)
			return v, err == nil
		}
	}
	return 0, false
}

// typed counts all a switch was made to do: the commands of privileged
// EXEC, show commands among them, and the lines of config mode.
func typed(sw *sim.Switch) int { return len(sw.Commands()) + len(sw.Lines()) }

// await scrapes the metrics until cond holds for them.
func await(t *testing.T, addr, what string, cond func(text string) bool) string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		_, text := scrape(t, addr, metrics.PathMetrics)
		if cond(text) {
			return text
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s:\n%s", what, text)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// tokenElsewhere is the token of a caller limited to a switch the gateway
// of TestMetrics does not serve.
const tokenElsewhere = "tok-elsewhere-4d1f8a27"

// metricsGateway serves sw with every area of state, the syslog listener
// and the metrics, and reads the switch once: no read is due again within
// the test. It returns the gateway's addresses for gNMI and metrics, and
// where the syslog messages go.
func metricsGateway(t *testing.T, p pki, sw *sim.Switch) (gnmiAddr, metricsAddr string, syslogAddr net.Addr, name string) {
	t.Helper()
	target := listen(t, sw, sim.SSHOptions{User: "admin", Password: "pw"})
	secrets := switchSecrets(t, "pw\n")
	areas := allAreas()
	for i := range areas {
		areas[i].interval = time.Hour
	}
	l := listeners{}
	var err error
	if l.gnmi, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	if l.metrics, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	if l.syslog, err = net.ListenPacket("udp4", "127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	writeSecret(t, secrets, kitaccess.CredentialsKey, credentialsText("token elsewhere read-only "+tokenElsewhere+" targets=elsewhere"))
	serving(t, options{
		places: kitaccess.Flags{TLS: p.tls, Secrets: secrets},
		reach: reach.Flags{
			Target:         reach.Hop{Addr: target.Addr(), User: "admin", Password: switchPasswordKey, HostKey: authorizedKey(target.HostKey())},
			CommandTimeout: 5 * time.Second,
		},
		reread:       time.Hour,
		state:        areas,
		stateTimeout: 5 * time.Second,
		stateDetail:  1,
		stateMaxMACs: 100,
	}, l, slog.New(slog.DiscardHandler))
	return l.gnmi.Addr().String(), l.metrics.Addr().String(), l.syslog.LocalAddr(), target.Addr()
}

// settled waits until the configuration and every area of state are read
// once, after which the gateway types nothing of its own for an hour.
func settled(t *testing.T, addr, target string) {
	t.Helper()
	await(t, addr, "the switch is not read", func(text string) bool {
		if v, _ := sample(text, fmt.Sprintf(`icx_gnmi_config_loaded{target=%q}`, target)); v != 1 {
			return false
		}
		for _, a := range state.Areas(state.Options{}) {
			if v, _ := sample(text, fmt.Sprintf(`icx_gnmi_state_reads_total{target=%q,area=%q}`, target, a.Name)); v < 1 {
				return false
			}
		}
		return true
	})
}

// A scrape of the metrics, of /healthz and of /readyz reports what the
// gateway holds in memory: the switch is typed nothing for it.
func TestScrapeTypesNothing(t *testing.T) {
	sw := routerSwitch(t)
	_, addr, _, _ := metricsGateway(t, newPKI(t), sw)
	target := ""
	await(t, addr, "no target", func(text string) bool {
		m := regexp.MustCompile(`icx_gnmi_config_loaded\{target="([^"]+)"\}`).FindStringSubmatch(text)
		if m != nil {
			target = m[1]
		}
		return m != nil
	})
	settled(t, addr, target)

	before := typed(sw)
	if before == 0 {
		t.Fatal("the switch counts no command of the reads before")
	}
	commands := fmt.Sprintf(`icx_gnmi_session_commands_total{target=%q,session="config"}`, target)
	_, first := scrape(t, addr, metrics.PathMetrics)
	for range 50 {
		for _, path := range []string{metrics.PathMetrics, metrics.PathHealthy, metrics.PathReady} {
			if code, body := scrape(t, addr, path); code != http.StatusOK {
				t.Fatalf("%s: %d %s", path, code, body)
			}
		}
	}
	_, last := scrape(t, addr, metrics.PathMetrics)
	if after := typed(sw); after != before {
		t.Errorf("the scrapes made the gateway type %d commands: %q", after-before, sw.Commands()[len(sw.Commands())-(after-before):])
	}
	for _, s := range []string{commands, fmt.Sprintf(`icx_gnmi_session_commands_total{target=%q,session="state"}`, target)} {
		a, ok := sample(first, s)
		b, _ := sample(last, s)
		if !ok || a == 0 || a != b {
			t.Errorf("%s went from %v to %v over the scrapes; want it to stay above 0", s, a, b)
		}
	}
	// The count the gateway keeps is the count of the switch.
	if got, _ := sample(last, commands); int(got) > before {
		t.Errorf("the gateway counts %v commands of its session, the switch %d of both", got, before)
	}
}

// A scrape of a gateway whose switch cannot be reached opens no session.
func TestScrapeDialsNothing(t *testing.T) {
	m := newInstruments()
	dial := func(context.Context) (io.ReadWriteCloser, error) {
		t.Error("a scrape dialled the switch")
		return nil, errors.New("no switch")
	}
	sw := device.New(fastiron.Grammar(), device.Options{Dial: dial, Changed: m.changed("sw")})
	oper := newOperState(allAreas(), state.Options{}, dial, session.Options{Dialect: fastiron.Dialect(), Timeout: time.Second}, slog.New(slog.DiscardHandler))
	m.add(&Target{name: "sw", source: sw, sw: sw, oper: oper,
		server: gnmi.NewServer(gnmi.Model{Root: fastiron.Grammar(), Module: fastiron.YANGModule(), Source: sw}, slog.New(slog.DiscardHandler))})
	srv := httptest.NewServer(metrics.Handler(m.reg, m.status))
	defer srv.Close()
	addr := strings.TrimPrefix(srv.URL, "http://")
	code, text := scrape(t, addr, metrics.PathMetrics)
	if code != http.StatusOK {
		t.Fatalf("%d %s", code, text)
	}
	for series, want := range map[string]float64{
		`icx_gnmi_config_loaded{target="sw"}`:                                       0,
		`icx_gnmi_session_up{target="sw",session="config"}`:                         0,
		`icx_gnmi_session_up{target="sw",session="state"}`:                          0,
		`icx_gnmi_state_area_status{target="sw",area="interfaces",status="unread"}`: 1,
		`icx_gnmi_reload_guard_status{target="sw",status="none"}`:                   1,
	} {
		if got, ok := sample(text, series); !ok || got != want {
			t.Errorf("%s = %v, %t; want %v", series, got, ok, want)
		}
	}
	for _, absent := range []string{"icx_gnmi_config_last_read_timestamp_seconds{", "icx_gnmi_config_saved_differs{", "icx_gnmi_state_last_read_timestamp_seconds{"} {
		if strings.Contains(text, absent) {
			t.Errorf("%s has a value before a read", absent)
		}
	}
	if code, _ := scrape(t, addr, metrics.PathHealthy); code != http.StatusOK {
		t.Errorf("%s: %d", metrics.PathHealthy, code)
	}
	if code, body := scrape(t, addr, metrics.PathReady); code != http.StatusServiceUnavailable || !strings.Contains(body, "nothing is loaded") {
		t.Errorf("%s: %d %s; want 503 while no configuration is loaded", metrics.PathReady, code, body)
	}
	if resp, err := http.Post(srv.URL+metrics.PathMetrics, "text/plain", nil); err != nil || resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("POST: %v, %v; want 405", resp, err)
	}
}

// What the gateway does shows in its metrics.
func TestMetrics(t *testing.T) {
	const refused = "no lldp run"
	sw := routerSwitch(t)
	sw.Responses = map[string]sim.Response{refused: {Output: "Error - refused for the test", Reject: true}}
	p := newPKI(t)
	gnmiAddr, addr, syslogAddr, name := metricsGateway(t, p, sw)
	roots := p.ca.pool()
	rw := dial(t, gnmiAddr, name, roots, client{md: bearerToken(tokenWrite)})
	ro := dial(t, gnmiAddr, name, roots, client{md: bearerToken(tokenRead)})
	anon := dial(t, gnmiAddr, name, roots, client{})
	elsewhere := dial(t, gnmiAddr, name, roots, client{md: bearerToken(tokenElsewhere)})
	getHostname(t, rw)
	_, text := scrape(t, addr, metrics.PathMetrics)
	m := regexp.MustCompile(`icx_gnmi_config_loaded\{target="([^"]+)"\}`).FindStringSubmatch(text)
	if m == nil {
		t.Fatalf("no target:\n%s", text)
	}
	tgt := m[1]
	settled(t, addr, tgt)

	hostname := &gpb.GetRequest{Path: []*gpb.Path{gnmitest.Path("/fastiron/hostname")}, Encoding: gpb.Encoding_JSON_IETF}
	if _, err := anon.Get(t.Context(), hostname); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("Get without a token: %v", err)
	}
	if _, err := ro.Set(t.Context(), lldpDelete); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("Set with a read-only token: %v", err)
	}
	if _, err := elsewhere.Get(t.Context(), hostname); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("Get by a caller limited to another switch: %v", err)
	}
	// A name the gateway does not serve is counted without it.
	nowhere := &gpb.GetRequest{Prefix: &gpb.Path{Target: "nowhere"}, Path: hostname.Path, Encoding: gpb.Encoding_JSON_IETF}
	if _, err := ro.Get(t.Context(), nowhere); status.Code(err) != codes.NotFound {
		t.Fatalf("Get of a target that is not served: %v", err)
	}
	// The switch refuses the line; the change is taken back.
	if _, err := rw.Set(t.Context(), lldpDelete); status.Code(err) != codes.Aborted {
		t.Fatalf("Set of a line the switch refuses: %v", err)
	}
	// A Set of what the switch holds types no line.
	same := &gpb.SetRequest{Update: []*gpb.Update{{Path: gnmitest.Path("/fastiron/lldp/run"),
		Val: &gpb.TypedValue{Value: &gpb.TypedValue_BoolVal{BoolVal: true}}}}}
	if _, err := rw.Set(t.Context(), same); err != nil {
		t.Fatal(err)
	}
	rename := &gpb.SetRequest{Update: []*gpb.Update{{Path: gnmitest.Path("/fastiron/hostname"),
		Val: &gpb.TypedValue{Value: &gpb.TypedValue_StringVal{StringVal: "sw-metrics"}}}}}
	if _, err := rw.Set(t.Context(), rename); err != nil {
		t.Fatal(err)
	}
	// A subscription that ends is counted by its target.
	once := subscribe(t, ro, &gpb.SubscriptionList{Mode: gpb.SubscriptionList_ONCE,
		Subscription: []*gpb.Subscription{subscription("/fastiron/hostname", gpb.SubscriptionMode_TARGET_DEFINED, 0)}})
	for {
		if _, err := once.Recv(); err == io.EOF {
			break
		} else if err != nil {
			t.Fatalf("a subscription once: %v", err)
		}
	}
	sub := subscribe(t, ro, &gpb.SubscriptionList{Mode: gpb.SubscriptionList_STREAM,
		Subscription: []*gpb.Subscription{subscription("/fastiron/hostname", gpb.SubscriptionMode_ON_CHANGE, 0)}})
	recv(t, sub)
	recv(t, sub)
	conn, err := net.Dial("udp4", syslogAddr.String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	for _, msg := range []string{"<190>sw Security: running-config was changed from ssh", "<190>sw System: Interface ethernet 1/1/2, state up"} {
		if _, err := conn.Write([]byte(msg)); err != nil {
			t.Fatal(err)
		}
	}

	const gnmiService = `service="gnmi.gNMI"`
	target := fmt.Sprintf("target=%q", tgt)
	const gateway = `target=""`
	exact := map[string]float64{
		`icx_gnmi_rpcs_total{` + gateway + `,` + gnmiService + `,method="Get",code="Unauthenticated"}`:     1,
		`icx_gnmi_rpcs_total{` + gateway + `,` + gnmiService + `,method="Get",code="NotFound"}`:            1,
		`icx_gnmi_rpcs_total{` + target + `,` + gnmiService + `,method="Get",code="PermissionDenied"}`:     1,
		`icx_gnmi_rpcs_total{` + gateway + `,` + gnmiService + `,method="Set",code="PermissionDenied"}`:    1,
		`icx_gnmi_rpcs_total{` + target + `,` + gnmiService + `,method="Set",code="Aborted"}`:              1,
		`icx_gnmi_rpcs_total{` + target + `,` + gnmiService + `,method="Set",code="OK"}`:                   2,
		`icx_gnmi_rpcs_total{` + target + `,` + gnmiService + `,method="Subscribe",code="OK"}`:             1,
		`icx_gnmi_rpc_duration_seconds_count{` + target + `,` + gnmiService + `,method="Set"}`:             3,
		`icx_gnmi_rpc_duration_seconds_bucket{` + gateway + `,` + gnmiService + `,method="Set",le="+Inf"}`: 1,
		`icx_gnmi_rpcs_in_flight{` + gnmiService + `,method="Subscribe"}`:                                  1,
		`icx_gnmi_rpcs_in_flight{` + gnmiService + `,method="Set"}`:                                        0,
		`icx_gnmi_auth_failures_total{` + gateway + `,method="none",reason="unauthenticated"}`:             1,
		`icx_gnmi_auth_failures_total{` + gateway + `,method="token",reason="permission_denied"}`:          1,
		`icx_gnmi_auth_failures_total{` + target + `,method="token",reason="permission_denied"}`:           1,
		`icx_gnmi_subscriptions{` + target + `,mode="stream"}`:                                             1,
		`icx_gnmi_subscriptions{` + target + `,mode="once"}`:                                               0,
		`icx_gnmi_subscriptions{` + target + `,mode="poll"}`:                                               0,
		`icx_gnmi_sets_total{` + target + `,outcome="rolled_back"}`:                                        1,
		`icx_gnmi_sets_total{` + target + `,outcome="unchanged"}`:                                          1,
		`icx_gnmi_sets_total{` + target + `,outcome="applied"}`:                                            1,
		`icx_gnmi_set_rollbacks_total{` + target + `,result="restored"}`:                                   1,
		`icx_gnmi_set_duration_seconds_count{` + target + `}`:                                              3,
		`icx_gnmi_session_up{` + target + `,session="config"}`:                                             1,
		`icx_gnmi_session_up{` + target + `,session="state"}`:                                              1,
		`icx_gnmi_session_connects_total{` + target + `,session="config"}`:                                 1,
		`icx_gnmi_session_connects_total{` + target + `,session="state"}`:                                  1,
		`icx_gnmi_config_loaded{` + target + `}`:                                                           1,
		`icx_gnmi_config_stale{` + target + `}`:                                                            0,
		`icx_gnmi_config_unparsed_lines{` + target + `}`:                                                   0,
		`icx_gnmi_config_read_failures_total{` + target + `}`:                                              0,
		`icx_gnmi_config_saved_differs{` + target + `}`:                                                    1,
		`icx_gnmi_reload_guard_status{` + target + `,status="none"}`:                                       1,
		`icx_gnmi_reload_guard_status{` + target + `,status="pending"}`:                                    0,
		`icx_gnmi_state_area_status{` + target + `,area="interfaces",status="served"}`:                     1,
		`icx_gnmi_state_area_status{` + target + `,area="interfaces",status="unread"}`:                     0,
		`icx_gnmi_state_reads_total{` + target + `,area="lldp"}`:                                           1,
		`icx_gnmi_state_read_failures_total{` + target + `,area="lldp"}`:                                   0,
		`icx_gnmi_state_skipped_lines{` + target + `,area="interfaces"}`:                                   0,
		`icx_gnmi_syslog_messages_total{` + target + `,result="config_change"}`:                            1,
		`icx_gnmi_syslog_messages_total{` + target + `,result="other"}`:                                    1,
		`icx_gnmi_syslog_dropped_total`:                                                                    0,
	}
	// The syslog message makes the gateway read the switch again.
	text = await(t, addr, "the metrics do not settle", func(text string) bool {
		for series, want := range exact {
			if got, ok := sample(text, series); !ok || got != want {
				return false
			}
		}
		return true
	})
	for series, want := range exact {
		if got, ok := sample(text, series); !ok || got != want {
			t.Errorf("%s = %v, %t; want %v", series, got, ok, want)
		}
	}
	positive := []string{
		`icx_gnmi_start_time_seconds`,
		`icx_gnmi_rpcs_total{` + target + `,` + gnmiService + `,method="Get",code="OK"}`,
		`icx_gnmi_rpc_duration_seconds_sum{` + target + `,` + gnmiService + `,method="Set"}`,
		`icx_gnmi_set_commands_total{` + target + `}`,
		`icx_gnmi_set_duration_seconds_sum{` + target + `}`,
		`icx_gnmi_session_commands_total{` + target + `,session="config"}`,
		`icx_gnmi_session_commands_total{` + target + `,session="state"}`,
		`icx_gnmi_config_last_read_timestamp_seconds{` + target + `}`,
		`icx_gnmi_state_last_read_timestamp_seconds{` + target + `,area="hardware"}`,
		`icx_gnmi_state_read_duration_seconds{` + target + `,area="interfaces"}`,
	}
	for _, series := range positive {
		if got, ok := sample(text, series); !ok || got <= 0 {
			t.Errorf("%s = %v, %t; want it above 0", series, got, ok)
		}
	}
	if !regexp.MustCompile(`(?m)^icx_gnmi_build_info\{version="[^"]*",revision="[^"]*",goversion="go[^"]+"\} 1$`).MatchString(text) {
		t.Errorf("no build info:\n%s", text)
	}
	// What the gateway counts as typed is what the switch was typed, and
	// the "enable" of each session, which sim does not count. The read the
	// syslog message asked for may still run.
	await(t, addr, "the gateway and the switch count other lines typed", func(text string) bool {
		config, _ := sample(text, `icx_gnmi_session_commands_total{`+target+`,session="config"}`)
		oper, _ := sample(text, `icx_gnmi_session_commands_total{`+target+`,session="state"}`)
		return int(config+oper) == typed(sw)+2
	})
	checkFormat(t, text, tgt)
}

// checkFormat checks the text of a scrape: every sample belongs to a metric
// of the gateway that a HELP and a TYPE line introduce, and no label holds
// what grows with the network. The empty target is the gateway itself.
func checkFormat(t *testing.T, text, target string) {
	t.Helper()
	line := regexp.MustCompile(`^(icx_gnmi_[a-z_]+)(\{[^}]*\})? (\S+)$`)
	label := regexp.MustCompile(`([a-z]+)="([^"]*)"`)
	allowed := map[string]bool{"service": true, "method": true, "code": true, "reason": true, "mode": true, "outcome": true, "version": true,
		"revision": true, "goversion": true, labelTarget: true, labelSession: true, labelArea: true, labelStatus: true, labelResult: true, "le": true}
	types := map[string]string{}
	helped := map[string]bool{}
	series := 0
	for _, l := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
		if rest, ok := strings.CutPrefix(l, "# HELP "); ok {
			name, help, _ := strings.Cut(rest, " ")
			helped[name] = help != ""
			continue
		}
		if rest, ok := strings.CutPrefix(l, "# TYPE "); ok {
			name, kind, _ := strings.Cut(rest, " ")
			if !helped[name] {
				t.Errorf("%s has a TYPE before a HELP", name)
			}
			types[name] = kind
			continue
		}
		m := line.FindStringSubmatch(l)
		if m == nil {
			t.Errorf("line %q is no sample of the gateway", l)
			continue
		}
		series++
		family := m[1]
		if types[family] == "" {
			for _, suffix := range []string{"_bucket", "_sum", "_count"} {
				if base, ok := strings.CutSuffix(family, suffix); ok && types[base] == "histogram" {
					family = base
				}
			}
		}
		kind := types[family]
		if kind == "" {
			t.Errorf("%s has no TYPE", m[1])
		}
		if kind == "counter" && !strings.HasSuffix(family, "_total") {
			t.Errorf("the counter %s does not end in _total", family)
		}
		if _, err := strconv.ParseFloat(m[3], 64); err != nil {
			t.Errorf("line %q: %v", l, err)
		}
		for _, kv := range label.FindAllStringSubmatch(m[2], -1) {
			if !allowed[kv[1]] {
				t.Errorf("line %q has the label %s", l, kv[1])
			}
			if kv[1] == labelTarget && kv[2] != target && kv[2] != "" {
				t.Errorf("line %q names another target than %s or the gateway", l, target)
			}
		}
	}
	// One switch with seven areas: a few hundred series, however many
	// ports, neighbours and clients there are.
	if series > 400 {
		t.Errorf("%d series", series)
	}
}
