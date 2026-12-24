package fastiron

import (
	"bytes"
	"crypto/md5"  //nolint:gosec // RFC 3414 localizes SNMPv3 keys with MD5
	"crypto/sha1" //nolint:gosec // RFC 3414 localizes SNMPv3 keys with SHA-1
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"strings"

	. "github.com/uubk/gnxi-kit/v2/cli/conf" //nolint:staticcheck // the grammar reads as a table with the constructors unqualified
)

// expandedPassword is how many bytes of the password repeated RFC 3414
// (A.2) hashes.
const expandedPassword = 1 << 20

// Localize is the key RFC 3414 (A.2) makes of password for the engine
// engineID: the digest of the password repeated to 1048576 bytes, then the
// digest of that around the engine ID. auth names the hash, md5 or sha.
func Localize(auth, password string, engineID []byte) ([]byte, error) {
	var h func() hash.Hash
	switch auth {
	case authMD5:
		h = md5.New
	case authSHA:
		h = sha1.New
	default:
		return nil, fmt.Errorf("%q: no SNMPv3 authentication algorithm", auth)
	}
	if password == "" {
		return nil, errors.New("an empty password localizes to no key")
	}
	d := h()
	d.Write(bytes.Repeat([]byte(password), expandedPassword/len(password)+1)[:expandedPassword])
	ku := d.Sum(nil)
	d = h()
	d.Write(ku)
	d.Write(engineID)
	d.Write(ku)
	return d.Sum(nil), nil
}

// HeldSNMPKeys is desired with the passwords of each SNMPv3 user that
// localize to the digests have holds for it (Localize, with the engine ID
// engineID reads) replaced by those digests, so that a plan types the user
// again only where a password differs. A user gets the digests only where
// every password it states matches. The privacy key is localized with the
// hash of the authentication; a digest the switch prints shorter than the
// key is its start. engineID is called where there is a digest to compare
// with, at most once.
func HeldSNMPKeys(desired, have Tree, engineID func() ([]byte, error)) (Tree, error) {
	wants, _ := tree(desired, "snmp-server")["user"].([]Tree)
	if len(wants) == 0 {
		return desired, nil
	}
	held, _ := tree(have, "snmp-server")["user"].([]Tree)
	out := Clone(desired)
	users, _ := tree(out, "snmp-server")["user"].([]Tree)
	var id []byte
	for _, u := range users {
		var h Tree
		for _, e := range held {
			if e["name"] == u["name"] {
				h = e
			}
		}
		auth, _ := u[leafAuth].(string)
		if h == nil || h[leafAuth] != auth {
			continue
		}
		digests := map[string]string{}
		same := true
		for _, leaf := range []string{leafAuthKey, leafPrivKey} {
			password, ok := u[leaf].(string)
			if !ok || password == secretMask || isDigest(password) {
				continue
			}
			digest, _ := h[leaf].(string)
			if !isDigest(digest) || leaf == leafPrivKey && h[leafPriv] != u[leafPriv] {
				same = false
				break
			}
			if id == nil {
				var err error
				if id, err = engineID(); err != nil {
					return nil, fmt.Errorf("the SNMP engine ID: %w", err)
				}
			}
			key, err := Localize(auth, password, id)
			if err != nil {
				return nil, err
			}
			k := hex.EncodeToString(key)
			if len(digest) > len(k) || !strings.EqualFold(k[:len(digest)], digest) {
				same = false
				break
			}
			digests[leaf] = digest
		}
		if !same {
			continue
		}
		for leaf, digest := range digests {
			u[leaf] = digest
		}
	}
	return out, nil
}
