// Package gnsi is what gNSI Credentialz rotates on a FastIron switch
// beside passwords: its client keys and its host keys.
package gnsi

import (
	"context"

	crpb "github.com/openconfig/gnsi/credentialz"
	"golang.org/x/crypto/ssh"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	kit "github.com/uubk/gnxi-kit/v2/cli/gnsi"
	"github.com/uubk/icx-gnmi/v2/device"
)

// Keys are the SSH keys of the switch: it takes one list of RSA keys of
// 2048 bits for every account. generate_keys for RSA 2048 replaces the RSA
// host key and removes the DSA key, over the console only; generate_keys
// for no key removes the DSA key alone.
type Keys struct {
	Switch *device.Switch
}

// Takes is true for RSA keys of 2048 bits: an ICX6430 on 08.0.30u stores
// RSA keys of 3072 and 4096 bits but logs in with none of them, and refuses
// a file that starts with one of 4096.
func (Keys) Takes(kind crpb.KeyType) bool { return kind == crpb.KeyType_KEY_TYPE_RSA_2048 }

func (Keys) Kinds() string { return "the switch logs in with RSA keys of 2048 bits" }

func (Keys) Shared() bool { return true }

func (Keys) MaxClientKeys() int { return device.MaxClientKeys }

func (k Keys) ClientKeys(ctx context.Context) ([]kit.ClientKey, error) {
	held, err := k.Switch.ClientKeys(ctx)
	if err != nil || held == nil {
		return nil, err
	}
	out := make([]kit.ClientKey, len(held))
	for i, h := range held {
		out[i] = kit.ClientKey{Key: h.Key, Comment: h.Comment}
	}
	return out, nil
}

func (k Keys) SetClientKeys(ctx context.Context, keys []kit.ClientKey) error {
	out := make([]device.ClientKey, len(keys))
	for i, key := range keys {
		out[i] = device.ClientKey{Key: key.Key, Comment: key.Comment}
	}
	return k.Switch.SetClientKeys(ctx, out)
}

func (k Keys) CanGenerate(params crpb.KeyGen) bool {
	return params == crpb.KeyGen_KEY_GEN_SSH_KEY_TYPE_RSA_2048 && k.Switch.Console()
}

func (k Keys) GenerateHostKeys(ctx context.Context, params []crpb.KeyGen, host ssh.PublicKey) (*crpb.GenerateKeysResponse, error) {
	rsa, err := generates(params)
	if err != nil {
		return nil, err
	}
	if host != nil && host.Type() == ssh.InsecureKeyAlgoDSA { //nolint:staticcheck // names the DSA key the gateway may still check against
		return nil, status.Error(codes.FailedPrecondition, "the gateway checks the switch against its DSA host key, which this removes: "+
			"check it against its RSA host key first")
	}
	if err := k.Switch.HostKeys(ctx, rsa); err != nil {
		return nil, err
	}
	resp := &crpb.GenerateKeysResponse{}
	if !rsa && host != nil {
		resp.PublicKeys = []*crpb.PublicKey{kit.PublicKey(host)}
	}
	return resp, nil
}

// generates tells whether key params ask for an RSA key: RSA 2048 alone
// does, no key keeps the one the switch has.
func generates(params []crpb.KeyGen) (bool, error) {
	switch {
	case len(params) == 0:
		return false, nil
	case len(params) == 1 && params[0] == crpb.KeyGen_KEY_GEN_SSH_KEY_TYPE_RSA_2048:
		return true, nil
	}
	return false, status.Errorf(codes.InvalidArgument, "the switch generates an RSA key of 2048 bits, asked for alone; "+
		"no key removes the DSA key and keeps the RSA key; asked for %v", params)
}
