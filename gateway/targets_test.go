package gateway

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseTargets(t *testing.T) {
	const (
		reach = `"user": "admin", "host-key": "k"`
		a     = `{"name": "a", "switch": "192.0.2.1", "save": false, ` + reach + `}`
	)
	cases := []struct {
		name string
		file string
		// err is part of the error; empty for none.
		err string
	}{
		{"one switch", `{"gateway":{"target": [` + a + `]}}`, ""},
		{"defaults", `{"gateway":{"defaults": {"save": true, ` + reach + `}, "target": [{"name": "a", "switch": "192.0.2.1"}, {"name": "b", "switch": "192.0.2.2", "save": false}]}}`, ""},
		{"a file beside a switch, without the defaults of switches",
			`{"gateway":{"defaults": {"save": true, ` + reach + `}, "target": [{"name": "a", "switch": "192.0.2.1"}, {"name": "lab", "config": "lab.conf", "poll": "10s"}]}}`, ""},
		{"every kind of value", `{"gateway":{"target": [{"name": "a", "switch": "192.0.2.1:22", "save": true, "reload-guard": "10m", "state-max-macs": "100",
			"ssh-kex": "diffie-hellman-group14-sha1,diffie-hellman-group1-sha1", "ssh-ciphers": "aes128-ctr,aes256-ctr", "state": "interfaces=30s,lldp",
			"syslog-sender": "192.0.2.1", "record": "transcripts/a", "jump": "bastion", "jump-user": "j", "jump-known-hosts": "k", ` + reach + `}]}}`,
			"-syslog-sender needs -syslog-listen"},

		{"not JSON", `targets:`, "JSON"},
		{"not an object", `[]`, "is not a JSON object"},
		{"two values", `{"gateway":{"target": [` + a + `]}} {}`, "text follows the object"},
		{"an unknown member of the file", `{"gateway":{"switches": []}}`, `unknown member "switches"`},
		{"no targets", `{"gateway":{"defaults": {}}}`, `"target", the list of the targets, is required`},
		{"an empty list", `{"gateway":{"target": []}}`, ""},
		{"targets by name", `{"gateway":{"target": {"a": {}}}}`, `"target" is a list of objects`},
		{"a member twice", `{"gateway":{"target": [{"name": "a", "switch": "192.0.2.1", "switch": "192.0.2.2", "save": false, ` + reach + `}]}}`, `target 1: the member "switch" stands twice`},
		{"the list twice", `{"gateway":{"target": [], "target": [` + a + `]}}`, `the member "target" stands twice`},
		{"an unknown member", `{"gateway":{"target": [{"name": "a", "switch": "192.0.2.1", "password": "secret"}]}}`, `target "a": "password" belongs in -secrets`},
		{"a flag of the process", `{"gateway":{"target": [{"name": "a", "switch": "192.0.2.1", "listen": ":9339"}]}}`, `target "a": unknown member "listen"`},
		{"the settings in a target", `{"gateway":{"target": [{"name": "a", "settings": "more"}]}}`, `unknown member "settings"`},
		{"the secrets in a target", `{"gateway":{"target": [{"name": "a", "secrets": "secret:other"}]}}`, `unknown member "secrets"`},
		{"no name", `{"gateway":{"target": [{"switch": "192.0.2.1", "save": false, ` + reach + `}]}}`, `target 1: "name" is required`},
		{"an empty name", `{"gateway":{"target": [{"name": "", "switch": "192.0.2.1", "save": false, ` + reach + `}]}}`, `"name" is empty`},
		{"a name of every target", `{"gateway":{"target": [{"name": "*", "switch": "192.0.2.1", "save": false, ` + reach + `}]}}`, `would read as every target`},
		{"a name with a blank", `{"gateway":{"target": [{"name": "a b", "switch": "192.0.2.1", "save": false, ` + reach + `}]}}`, `holds a blank`},
		{"a name twice", `{"gateway":{"target": [` + a + `, {"name": "a", "switch": "192.0.2.2", "save": false, ` + reach + `}]}}`, `target "a": the name is that of another target`},
		{"a switch twice", `{"gateway":{"target": [` + a + `, {"name": "b", "switch": "192.0.2.1", "save": false, ` + reach + `}]}}`, `target "b": the switch 192.0.2.1 is that of the target "a"`},
		{"a record directory twice", `{"gateway":{"defaults": {"save": false, ` + reach + `}, "target": [{"name": "a", "switch": "192.0.2.1", "record": "r"}, {"name": "b", "switch": "192.0.2.2", "record": "r"}]}}`,
			`the record directory r is that of the target "a"`},
		{"neither a switch nor a file", `{"gateway":{"target": [{"name": "a", "save": false}]}}`, `target "a": config or switch is required`},
		{"a switch and a file", `{"gateway":{"target": [{"name": "a", "switch": "192.0.2.1", "config": "c"}]}}`, "exclude each other"},
		{"save not stated", `{"gateway":{"target": [{"name": "a", "switch": "192.0.2.1", ` + reach + `}]}}`, `target "a": -save is required`},
		{"save stated for one switch only", `{"gateway":{"defaults": {` + reach + `}, "target": [` + a + `, {"name": "b", "switch": "192.0.2.2"}]}}`, `target "b": -save is required`},
		{"save that is no boolean", `{"gateway":{"target": [{"name": "a", "switch": "192.0.2.1", "save": "sometimes", ` + reach + `}]}}`, `target "a": "save": takes a boolean`},
		{"a duration as a number", `{"gateway":{"target": [{"name": "a", "switch": "192.0.2.1", "save": false, "reread": 300, ` + reach + `}]}}`, `"reread": takes a string`},
		{"a value that is an object", `{"gateway":{"target": [{"name": "a", "switch": "192.0.2.1", "save": false, "jump": {"user": "j"}, ` + reach + `}]}}`, `"jump": takes a string`},
		{"a null", `{"gateway":{"target": [{"name": "a", "switch": "192.0.2.1", "save": null, ` + reach + `}]}}`, `"save": takes a boolean`},
		{"a list of numbers", `{"gateway":{"target": [{"name": "a", "switch": "192.0.2.1", "save": false, "ssh-kex": [1], ` + reach + `}]}}`, `"ssh-kex": takes a string`},
		{"no user", `{"gateway":{"target": [{"name": "a", "switch": "192.0.2.1", "save": false, "host-key": "k"}]}}`, `target "a": -switch needs -user`},
		{"a password file", `{"gateway":{"target": [{"name": "a", "switch": "192.0.2.1", "save": false, "password-file": "f", ` + reach + `}]}}`, `unknown member "password-file"`},
		{"no host key, which the first contact keeps", `{"gateway":{"target": [{"name": "a", "switch": "192.0.2.1", "save": false, "user": "u"}]}}`, ""},
		{"two host keys", `{"gateway":{"target": [{"name": "a", "switch": "192.0.2.1", "save": false, "user": "u", "host-key": "k", "known-hosts": "f"}]}}`, "-known-hosts and -host-key"},
		{"a guard that is no minute", `{"gateway":{"target": [{"name": "a", "switch": "192.0.2.1", "save": false, "reload-guard": "90s", ` + reach + `}]}}`, "-reload-guard must be whole minutes"},
		{"a state poll below a second", `{"gateway":{"target": [{"name": "a", "switch": "192.0.2.1", "save": false, "state-poll": "500ms", ` + reach + `}]}}`, "-state-poll must be at least 1s"},
		{"an area that is none", `{"gateway":{"target": [{"name": "a", "switch": "192.0.2.1", "save": false, "state": "weather", ` + reach + `}]}}`, `"state": invalid value "weather": "weather" is no area of state`},
		{"a flag of a switch for a file", `{"gateway":{"target": [{"name": "lab", "config": "lab.conf", "save": false}]}}`, `target "lab": -save is for a switch`},
		{"a name in the defaults", `{"gateway":{"defaults": {"name": "a"}, "target": [` + a + `]}}`, `"defaults": "name" is stated for each target`},
		{"a switch in the defaults", `{"gateway":{"defaults": {"switch": "192.0.2.1"}, "target": [` + a + `]}}`, `"defaults": "switch" is stated for each target`},
		{"an unknown default", `{"gateway":{"defaults": {"usr": "admin"}, "target": [` + a + `]}}`, `"defaults": unknown member "usr"`},
		{"a default that every target replaces", `{"gateway":{"defaults": {"reread": "often"}, "target": [{"name": "a", "switch": "192.0.2.1", "save": false, "reread": "1m", ` + reach + `}]}}`, `"defaults": "reread": invalid value "often": parse error`},
		{"defaults that are a list", `{"gateway":{"defaults": [], "target": [` + a + `]}}`, `"defaults": is not a JSON object`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			doc, err := readDoc([]byte(c.file))
			if err == nil {
				doc.passwords = passwords{"password.a": "pw", "password.b": "pw", "jump-password.a": "j"}
				_, err = doc.options(options{})
			}
			if c.err == "" && err != nil || c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)) {
				t.Errorf("parseTargets: %v; want %q", err, c.err)
			}
		})
	}
}

// A target is its own members over the defaults, and what neither states
// is as the flags default.
func TestTargetsFile(t *testing.T) {
	settings := t.TempDir()
	file := filepath.Join(settings, gatewayKey)
	secrets := t.TempDir()
	writeSecret(t, secrets, "password.sw-a1", "pw1")
	writeSecret(t, secrets, "password.sw-a2", "pw2")
	writeSecret(t, secrets, "jump-password.sw-a2", "jp")
	text := `{"gateway":{
  "defaults": {
    "user": "gnmi", "known-hosts": "/etc/icx-gnmi/known_hosts",
    "ssh-kex": "diffie-hellman-group14-sha1", "save": false, "reload-guard": "10m", "state": "interfaces=30s,lldp", "state-poll": "45s"
  },
  "target": [
    {"name": "sw-a1", "switch": "192.0.2.11"},
    {"name": "sw-a2", "switch": "192.0.2.12:2222", "save": true, "state": "none", "syslog-sender": "192.0.2.12,2001:db8::12",
     "jump": "bastion.example", "jump-user": "jump", "jump-host-key": "k", "record": "/var/lib/icx-gnmi/sw-a2"},
    {"name": "lab", "config": "/srv/lab.conf"}
  ]
}}`
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	o, err := parseFlags(t.Context(), []string{"-insecure", "-settings", settings, "-secrets", secrets, "-syslog-listen", ":514", "-metrics-listen", ":9100"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if len(o.targets) != 3 {
		t.Fatalf("%d targets", len(o.targets))
	}
	a1, a2, lab := o.targets[0], o.targets[1], o.targets[2]
	if a1.name != "sw-a1" || a1.reach.Target.Addr != "192.0.2.11" || a1.reach.Target.User != "gnmi" || a1.save || a1.guard != 10*time.Minute ||
		a1.state.String() != "interfaces=30s,lldp" || a1.statePoll != 45*time.Second || a1.reread != 5*time.Minute || strings.Join(a1.reach.KeyExchanges, " ") != "diffie-hellman-group14-sha1" {
		t.Errorf("sw-a1: %+v", a1)
	}
	if a2.name != "sw-a2" || !a2.save || a2.guard != 10*time.Minute || a2.state.String() != "none" || a2.reach.Jump.Addr != "bastion.example" ||
		a2.reach.Target.Password != "password.sw-a2" || a2.reach.Jump.Password != "jump-password.sw-a2" || strings.Join(a2.syslogSenders, " ") != "192.0.2.12 2001:db8::12" || a2.record != "/var/lib/icx-gnmi/sw-a2" {
		t.Errorf("sw-a2: %+v", a2)
	}
	if lab.name != "lab" || lab.config != "/srv/lab.conf" || lab.poll != 2*time.Second || lab.reach.Target.User != "" {
		t.Errorf("lab: %+v", lab)
	}

	for _, c := range []struct{ args, err string }{
		{"-insecure -settings " + settings + " -switch 192.0.2.1", "flag provided but not defined: -switch"},
		{"-insecure -settings " + settings + " -save=false", "flag provided but not defined: -save"},
		{"-insecure -settings " + settings + " -name gw", "flag provided but not defined: -name"},
		{"-insecure -settings " + settings + " -config c", "flag provided but not defined: -config"},
		{"-insecure -settings " + t.TempDir() + " -secrets " + secrets, "gateway.json"},
		{"-insecure -settings " + settings + " -syslog-sender 192.0.2.1", "flag provided but not defined: -syslog-sender"},
	} {
		if _, err := parseFlags(t.Context(), strings.Fields(c.args), io.Discard); err == nil || !strings.Contains(err.Error(), c.err) {
			t.Errorf("parseFlags(t.Context(), %q) = %v; want %q", c.args, err, c.err)
		}
	}
	// A sender of syslog messages needs the listener of the process.
	if _, err := parseFlags(t.Context(), []string{"-insecure", "-settings", settings, "-secrets", secrets}, io.Discard); err == nil || !strings.Contains(err.Error(), `target "sw-a2": -syslog-sender needs -syslog-listen`) {
		t.Errorf("parseFlags without -syslog-listen: %v", err)
	}
	for _, member := range []string{"jump-password", "password"} {
		key := member + ".sw-a2"
		if err := os.Remove(filepath.Join(secrets, key)); err != nil {
			t.Fatal(err)
		}
		writeSecret(t, secrets, member, "unused")
		if _, err := parseFlags(t.Context(), []string{"-settings", settings, "-secrets", secrets, "-syslog-listen", ":514"}, io.Discard); err == nil || !strings.Contains(err.Error(), key+" in -secrets") {
			t.Fatalf("without %s: %v", key, err)
		}
		writeSecret(t, secrets, key, "restored")
	}
}
