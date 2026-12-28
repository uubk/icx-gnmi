package fastiron_test

import (
	"encoding/hex"
	"errors"
	"reflect"
	"testing"

	"github.com/uubk/gnxi-kit/v2/cli/conf"
	"github.com/uubk/gnxi-kit/v2/cli/plan"
	"github.com/uubk/icx-gnmi/v2/fastiron"
)

// The vectors of RFC 3414 A.3.1 and A.3.2.
const (
	rfcPassword = "maplesyrup"
	rfcEngineID = "000000000000000000000002"
	rfcMD5      = "526f5eed9fcce26f8964c2930787d82b"
	rfcSHA      = "6695febc9288e36282235fc7151f128497b38f3f"
)

func TestLocalize(t *testing.T) {
	id, _ := hex.DecodeString(rfcEngineID)
	for _, c := range []struct{ auth, want string }{{"md5", rfcMD5}, {"sha", rfcSHA}} {
		key, err := fastiron.Localize(c.auth, rfcPassword, id)
		if got := hex.EncodeToString(key); err != nil || got != c.want {
			t.Errorf("Localize(%s) = %s, %v; want %s", c.auth, got, err, c.want)
		}
	}
}

// What a plan types for an SNMPv3 user stated with passwords, a mask or a
// digest, against a switch that holds the RFC's password as digests.
func TestSNMPUserPasswords(t *testing.T) {
	root := fastiron.Grammar()
	const (
		user     = "snmp-server user u g v3 encrypted auth md5 " + rfcMD5 + " priv encrypted des " + rfcMD5
		shaUser  = "snmp-server user u g v3 encrypted auth sha " + rfcSHA + " priv encrypted aes 6695febc9288e36282235fc7151f1284"
		mask     = "....."
		password = "maplesyrup"
	)
	held := func(text string) conf.Tree {
		tree, unparsed := conf.Parse(root, text+"\n")
		if len(unparsed) > 0 {
			t.Fatalf("unparsed: %v", unparsed)
		}
		return tree
	}
	stated := func(group, auth, authKey, priv, privKey string) conf.Tree {
		return conf.Tree{"snmp-server": conf.Tree{"user": []conf.Tree{{
			"name": "u", "group": group, "auth": auth, "auth-key": authKey, "priv": priv, "priv-key": privKey,
		}}}}
	}
	cases := []struct {
		name  string
		held  string
		state conf.Tree
		want  []string
		reads int
	}{
		{name: "the same passwords", held: user, state: stated("g", "md5", password, "des", password), reads: 1},
		{name: "the same passwords with SHA and AES", held: shaUser, state: stated("g", "sha", password, "aes", password), reads: 1},
		{name: "another auth password", held: user, state: stated("g", "md5", "pancakes", "des", password), reads: 1,
			want: []string{"no snmp-server user u g v3", "snmp-server user u g v3 auth md5 pancakes priv des maplesyrup"}},
		{name: "another priv password", held: user, state: stated("g", "md5", password, "des", "pancakes"), reads: 1,
			want: []string{"no snmp-server user u g v3", "snmp-server user u g v3 auth md5 maplesyrup priv des pancakes"}},
		{name: "masks", held: user, state: stated("g", "md5", mask, "des", mask)},
		{name: "masks in another group", held: user, state: stated("h", "md5", mask, "des", mask),
			want: []string{"no snmp-server user u g v3", "snmp-server user u h v3 encrypted auth md5 " + rfcMD5 + " priv encrypted des " + rfcMD5}},
		{name: "a new password with the priv key masked", held: user, state: stated("g", "md5", "pancakes", "des", mask), reads: 1,
			want: []string{"no snmp-server user u g v3", "snmp-server user u g v3 auth md5 pancakes priv encrypted des " + rfcMD5}},
		{name: "another algorithm", held: user, state: stated("g", "sha", password, "des", password),
			want: []string{"no snmp-server user u g v3", "snmp-server user u g v3 auth sha maplesyrup priv des maplesyrup"}},
		{name: "a new user", held: "", state: stated("g", "md5", password, "des", password),
			want: []string{"snmp-server user u g v3 auth md5 maplesyrup priv des maplesyrup"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			have := held(c.held)
			desired, err := conf.Held(root, have, c.state)
			if err != nil {
				t.Fatal(err)
			}
			reads := 0
			desired, err = fastiron.HeldSNMPKeys(desired, have, func() ([]byte, error) {
				reads++
				return hex.DecodeString(rfcEngineID)
			})
			if err != nil {
				t.Fatal(err)
			}
			p, err := plan.New(root, have, desired)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, s := range p.Steps {
				got = append(got, s.Line)
			}
			if !reflect.DeepEqual(got, c.want) || reads != c.reads {
				t.Errorf("lines %q, %d reads of the engine ID; want %q, %d", got, reads, c.want, c.reads)
			}
		})
	}
}

// A client states a password or the mask, not the digest the switch prints.
func TestSNMPUserRefusesDigest(t *testing.T) {
	root := fastiron.Grammar()
	have, _ := conf.Parse(root, "snmp-server user u g v3 encrypted auth md5 "+rfcMD5+"\n")
	for _, c := range []struct {
		key string
		ok  bool
	}{{"maplesyrup", true}, {".....", true}, {rfcMD5, false}, {"0123456789abcdef0123456789abcdef", false}} {
		state := conf.Tree{"snmp-server": conf.Tree{"user": []conf.Tree{{"name": "u", "group": "g", "auth": "md5", "auth-key": c.key}}}}
		if _, err := conf.Held(root, have, state); (err == nil) != c.ok {
			t.Errorf("auth-key %q: %v; want ok %v", c.key, err, c.ok)
		}
	}
	for key, ok := range map[string]bool{"maplesyrup": true, "short": false} {
		data := `{"icx-fastiron:fastiron": {"snmp-server": {"user": [{"name": "u", "group": "g", "auth": "md5", "auth-key": "` + key + `"}]}}}`
		if _, err := conf.UnmarshalJSON(fastiron.YANGModule(), root, []byte(data)); (err == nil) != ok {
			t.Errorf("decoding auth-key %q: %v; want ok %v", key, err, ok)
		}
	}
}

// The ICX6430 refuses a privacy password of more than 16 characters, and
// takes an SHA authentication password of 20.
func TestSNMPPasswordLengths(t *testing.T) {
	root := fastiron.Grammar()
	for _, c := range []struct {
		authKey, privKey string
		ok               bool
	}{
		{"abcdefghijklmnopqrst", "abcdefghijklmnop", true},
		{"abcdefghijklmnopqrst", "abcdefghijklmnopq", false},
		{"abcdefghijklmnopqrstu", "abcdefghijklmnop", false},
	} {
		data := `{"icx-fastiron:fastiron": {"snmp-server": {"user": [{"name": "u", "group": "g", "auth": "sha", "auth-key": "` +
			c.authKey + `", "priv": "aes", "priv-key": "` + c.privKey + `"}]}}}`
		if _, err := conf.UnmarshalJSON(fastiron.YANGModule(), root, []byte(data)); (err == nil) != c.ok {
			t.Errorf("auth-key of %d, priv-key of %d: %v; want ok %v", len(c.authKey), len(c.privKey), err, c.ok)
		}
	}
}

func TestSNMPEngineIDError(t *testing.T) {
	root := fastiron.Grammar()
	have, _ := conf.Parse(root, "snmp-server user u g v3 encrypted auth md5 "+rfcMD5+"\n")
	want := conf.Tree{"snmp-server": conf.Tree{"user": []conf.Tree{{"name": "u", "group": "g", "auth": "md5", "auth-key": "pancakes"}}}}
	failed := errors.New("no session")
	if _, err := fastiron.HeldSNMPKeys(want, have, func() ([]byte, error) { return nil, failed }); !errors.Is(err, failed) {
		t.Errorf("HeldSNMPKeys = %v; want %v", err, failed)
	}
}
