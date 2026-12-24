package fastiron

import (
	"context"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"

	"github.com/uubk/gnxi-kit/v2/cli/session"
)

const cmdShowEngineID = "show snmp engineid"

// engineIDRE finds the local engine ID in "show snmp engineid".
var engineIDRE = regexp.MustCompile(`(?im)^\s*Local SNMP Engine ID\s*:\s*([0-9a-f]+)\s*$`)

// EngineID reads the local SNMP engine ID from "show snmp engineid".
func EngineID(ctx context.Context, sess *session.Session) ([]byte, error) {
	out, err := sess.Exec(ctx, cmdShowEngineID)
	if err != nil {
		return nil, err
	}
	id, ok := ParseEngineID(out)
	if !ok {
		return nil, fmt.Errorf("%q: %w: %q", cmdShowEngineID, session.ErrUnknownOutput, strings.TrimSpace(out))
	}
	return id, nil
}

// ParseEngineID reads the line "Local SNMP Engine ID: 800007c70300e05290ab60"
// of "show snmp engineid", as the admin guide of 08.0.30 (p159) prints it;
// no switch printed it here. An engine ID is 5 to 32 octets (RFC 3411).
func ParseEngineID(text string) ([]byte, bool) {
	m := engineIDRE.FindStringSubmatch(text)
	if m == nil {
		return nil, false
	}
	id, err := hex.DecodeString(m[1])
	return id, err == nil && len(id) >= 5 && len(id) <= 32
}
