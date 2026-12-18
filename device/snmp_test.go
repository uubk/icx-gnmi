package device_test

import (
	"slices"
	"testing"

	gpb "github.com/openconfig/gnmi/proto/gnmi"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/uubk/icx-gnmi/v2/device"
)

// A Set of an SNMPv3 user's passwords types the user again where they
// differ from the digests the switch holds, localized with the engine ID it
// reads then. The user holds the password of RFC 3414 A.3.1.
func TestSetSNMPPasswords(t *testing.T) {
	const (
		rfcMD5   = "526f5eed9fcce26f8964c2930787d82b"
		user     = "snmp-server user snmpuser default v3 encrypted auth md5 " + rfcMD5 + " priv encrypted des " + rfcMD5 + "\n"
		engineID = "000000000000000000000002"
		path     = "/fastiron/snmp-server/user[name=snmpuser]"
	)
	cases := []struct {
		name     string
		engineID string
		keys     string
		want     []string
		code     codes.Code
		reads    int
	}{
		{name: "the same passwords", engineID: engineID, keys: `{"auth-key":"maplesyrup","priv-key":"maplesyrup"}`, reads: 1},
		{name: "the masks", engineID: engineID, keys: `{"auth-key":".....","priv-key":"....."}`},
		{name: "another password", engineID: engineID, keys: `{"auth-key":"pancakes","priv-key":"maplesyrup"}`, reads: 1,
			want: []string{"no snmp-server user snmpuser default v3", "snmp-server user snmpuser default v3 auth md5 pancakes priv des maplesyrup", "end"}},
		{name: "no engine ID", keys: `{"auth-key":"pancakes","priv-key":"maplesyrup"}`, code: codes.Unavailable, reads: 1},
		{name: "a digest", engineID: engineID, keys: `{"auth-key":"` + rfcMD5 + `"}`, code: codes.InvalidArgument},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := newBench(t, edited(t, capture(t), hostnameLine, hostnameLine+user), device.Options{},
				func(b *bench) { b.sw.EngineID = c.engineID })
			b.wait(loaded)
			_, err := b.c.Set(t.Context(), &gpb.SetRequest{Update: []*gpb.Update{update(path, c.keys)}})
			if status.Code(err) != c.code {
				t.Fatalf("Set: %v; want %v", err, c.code)
			}
			var got []string
			for _, l := range b.sw.Lines() {
				got = append(got, l.Text)
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("the switch received %q; want %q", got, c.want)
			}
			reads := 0
			for _, cmd := range b.sw.Commands() {
				if cmd == "show snmp engineid" {
					reads++
				}
			}
			if reads != c.reads {
				t.Errorf("%d reads of the engine ID; want %d", reads, c.reads)
			}
		})
	}
}
