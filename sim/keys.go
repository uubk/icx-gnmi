package sim

import (
	"strings"
)

// The SSH keys of a switch. An ICX6430 on 08.0.30u replaces its client
// keys with a file copied by SCP to scpClientKeys and prints them with
// cmdShowClientKeys in the format of RFC 4716; that copy prints them as it
// took them is a simplification. Over SSH it answers lineRemoveKeys with
// keysRemoved, lineZeroizeDSA with dsaDeleted and, without a DSA key, with
// nothing, and lineGenerateRSA with rsaCreating; what it answers the other
// lines, and over the console, is a guess.
const (
	scpClientKeys     = "sshPubKey"
	cmdShowClientKeys = "show ip client-pub-key"
	lineRemoveKeys    = "ip ssh pub-key-file remove"
	lineZeroizeRSA    = "crypto key zeroize rsa"
	lineZeroizeDSA    = "crypto key zeroize dsa"
	lineGenerateRSA   = "crypto key generate rsa modulus 2048"
	keysRemoved       = "Removing public key , please wait...\nSuccessfully deleted"
	dsaDeleted        = "DSA Key pair is successfully deleted"
	rsaDeleted        = "RSA Key pair is successfully deleted"
	rsaCreating       = "Creating RSA key pair, please wait..."
	keyExists         = "Key already exists. Please zeroize it."
)

// HostKeys are the kinds of host key a switch holds.
type HostKeys struct {
	RSA, DSA bool
	// Generated counts the RSA keys generated.
	Generated int
}

// keyCommand runs a line of the SSH keys in config mode; known is false for
// any other line.
func (c *conn) keyCommand(cmd string) (known bool, err error) {
	sw := c.sw
	sw.mu.Lock()
	text := ""
	switch cmd {
	case lineRemoveKeys:
		sw.ClientKeys, text = "", keysRemoved
	case lineZeroizeDSA:
		if sw.HostKeys.DSA {
			text = dsaDeleted
		}
		sw.HostKeys.DSA = false
	case lineZeroizeRSA:
		sw.HostKeys.RSA, text = false, rsaDeleted
	case lineGenerateRSA:
		text = keyExists
		if !sw.HostKeys.RSA {
			sw.HostKeys.RSA, text = true, rsaCreating
			sw.HostKeys.Generated++
		}
	default:
		sw.mu.Unlock()
		return false, nil
	}
	sw.mu.Unlock()
	if text == "" {
		return true, nil
	}
	return true, c.print(text + "\n")
}

// keysShow prints the client keys; known is false for any other command.
func (c *conn) keysShow(cmd string) (known bool, err error) {
	if cmd != cmdShowClientKeys {
		return false, nil
	}
	c.sw.mu.Lock()
	keys := c.sw.ClientKeys
	c.sw.mu.Unlock()
	return true, c.print(keys)
}

// storeClientKeys takes the file copied to scpClientKeys.
func (s *Switch) storeClientKeys(data []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ClientKeys = strings.ReplaceAll(string(data), "\r\n", "\n")
}

// Keys is the client keys and the host keys the switch holds.
func (s *Switch) Keys() (client string, host HostKeys) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ClientKeys, s.HostKeys
}
