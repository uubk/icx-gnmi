package device

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/crypto/ssh"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/uubk/gnxi-kit/v2/cli/session"
)

// The SSH credentials of a switch, as an ICX6430 on 08.0.30u keeps them: in
// flash, not in the configuration. The SSH server takes one list of client
// keys for every account, which a copy by SCP to scpClientKeys replaces
// and "show ip client-pub-key" prints, each key in the format of RFC 4716.
// A host key is replaced by removing it ("zeroize") and generating one;
// removing the RSA key ends every SSH session at once, and the lines sent
// after it with them, so it is replaced over the console only. Removing the
// DSA key ends none.
const (
	scpClientKeys      = "sshPubKey"
	cmdShowClientKeys  = "show ip client-pub-key"
	lineRemoveKeys     = "ip ssh pub-key-file remove"
	lineZeroizeRSA     = "crypto key zeroize rsa"
	lineGenerateRSA    = "crypto key generate rsa modulus 2048"
	lineZeroizeDSA     = "crypto key zeroize dsa"
	rfc4716Begin       = "---- BEGIN SSH2 PUBLIC KEY ----"
	rfc4716End         = "---- END SSH2 PUBLIC KEY ----"
	rfc4716LineLength  = 70
	clientKeysFileName = "authorized_keys"
	// MaxClientKeys is how many client keys the switch holds.
	MaxClientKeys = 16
)

// What the key lines print when they succeed. "DSA Key pair is
// successfully deleted", "Creating RSA key pair, please wait..." and,
// for removing the client keys, "Removing public key , please wait..."
// then "Successfully deleted" are seen on an ICX6430 on 08.0.30u over SSH;
// the others are guesses. Removing a DSA key where there is none prints
// nothing.
var (
	removeNotes   = []*regexp.Regexp{regexp.MustCompile(`^Removing public key`), regexp.MustCompile(`^Successfully deleted$`)}
	zeroizeNotes  = []*regexp.Regexp{regexp.MustCompile(`(?i)key pair .*(deleted|zeroized|does not exist)`)}
	generateNotes = []*regexp.Regexp{regexp.MustCompile(`(?i)creating rsa key pair|please wait|key pair .*generated`)}
)

// ClientKey is a client key and the comment the switch prints with it.
type ClientKey struct {
	Key     ssh.PublicKey
	Comment string
}

// Console tells whether the gateway reaches the switch over its console.
func (s *Switch) Console() bool { return s.opts.Session.Console != nil }

// ClientKeys reads the public keys the SSH server of the switch takes.
func (s *Switch) ClientKeys(ctx context.Context) ([]ClientKey, error) {
	if err := s.acquire(ctx); err != nil {
		return nil, err
	}
	defer s.release()
	return s.clientKeys(ctx)
}

// clientKeys is ClientKeys with turn held.
func (s *Switch) clientKeys(ctx context.Context) ([]ClientKey, error) {
	sess, err := s.session(ctx)
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "cannot read the client keys: %v", err)
	}
	text, err := sess.Exec(ctx, cmdShowClientKeys)
	if err != nil {
		s.dropUnlessSynced(err)
		return nil, status.Errorf(codes.Unavailable, "cannot read the client keys: %v", err)
	}
	keys, err := ParseRFC4716(text)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "%q: %v", cmdShowClientKeys, err)
	}
	return keys, nil
}

// SetClientKeys makes keys the client keys of the switch: it copies them to
// it, which replaces those it holds, or removes all for none, and reads
// them back. A key without a comment is written with its type as one.
func (s *Switch) SetClientKeys(ctx context.Context, keys []ClientKey) error {
	switch {
	case len(keys) > MaxClientKeys:
		return status.Errorf(codes.InvalidArgument, "%d client keys; the switch holds %d", len(keys), MaxClientKeys)
	case len(keys) > 0 && s.opts.Upload == nil:
		return status.Error(codes.FailedPrecondition, "the gateway has no way to copy a file to the switch")
	}
	if len(keys) > 0 {
		if err := s.scpRefused(); err != nil {
			return err
		}
		// A second copy over SCP while an image is copied fails one of them.
		if s.installing.Load() {
			return status.Error(codes.Unavailable, "an image is being copied to the switch; the client keys are copied after it")
		}
	}
	if err := s.acquire(ctx); err != nil {
		return err
	}
	defer s.release()
	if len(keys) == 0 {
		if err := typedStatus(s.typeConfig(ctx, []session.Line{{Text: lineRemoveKeys, Notes: removeNotes}}), "the client keys are not removed"); err != nil {
			return err
		}
	} else {
		data := FormatRFC4716(keys)
		up := session.Upload{Remote: scpClientKeys, Name: clientKeysFileName, Size: int64(len(data)), Data: bytes.NewReader(data)}
		if err := s.opts.Upload(ctx, up); err != nil {
			return status.Errorf(codes.Unavailable, "the client keys are not copied: %v", err)
		}
	}
	held, err := s.clientKeys(ctx)
	if err != nil {
		return err
	}
	if !sameKeys(held, keys) {
		return status.Errorf(codes.Internal, "the switch holds %d client keys, not the %d sent", len(held), len(keys))
	}
	s.logOf(ctx).Warn("client keys replaced", "keys", len(keys))
	return nil
}

func sameKeys(a, b []ClientKey) bool {
	wire := func(keys []ClientKey) []string {
		out := make([]string, len(keys))
		for i, k := range keys {
			out[i] = string(k.Key.Marshal())
		}
		slices.Sort(out)
		return slices.Compact(out)
	}
	return slices.Equal(wire(a), wire(b))
}

// HostKeys removes the DSA host key and, with rsa, replaces the RSA host
// key by one of 2048 bits, which only a switch reached over its console
// does (FailedPrecondition otherwise).
func (s *Switch) HostKeys(ctx context.Context, rsa bool) error {
	if rsa && !s.Console() {
		return status.Error(codes.FailedPrecondition, "replacing the RSA host key ends every SSH session of the switch before the new key is made: "+
			"it is replaced over the console of the switch")
	}
	if err := s.acquire(ctx); err != nil {
		return err
	}
	defer s.release()
	var lines []session.Line
	if rsa {
		lines = append(lines, session.Line{Text: lineZeroizeRSA, Notes: zeroizeNotes}, session.Line{Text: lineGenerateRSA, Notes: generateNotes})
	}
	lines = append(lines, session.Line{Text: lineZeroizeDSA, Notes: zeroizeNotes})
	if err := typedStatus(s.typeConfig(ctx, lines), "the host keys are not replaced"); err != nil {
		return err
	}
	if rsa {
		s.logOf(ctx).Warn("the RSA host key is replaced and the DSA host key removed")
	} else {
		s.logOf(ctx).Warn("the DSA host key is removed")
	}
	return nil
}

// typedStatus is err of typeConfig as a status, after what: a line the
// switch refuses is FailedPrecondition, a session that fails, also while
// it types a line, Unavailable.
func typedStatus(err error, what string) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, session.ErrRejected), errors.Is(err, session.ErrMode):
		return status.Errorf(codes.FailedPrecondition, "%s: %v", what, err)
	}
	return status.Errorf(codes.Unavailable, "%s: %v", what, err)
}

// typeConfig types lines in config mode. Called with turn held.
func (s *Switch) typeConfig(ctx context.Context, lines []session.Line) error {
	sess, err := s.session(ctx)
	if err != nil {
		return err
	}
	if err := sess.EnterConfig(ctx); err != nil {
		s.drop()
		return err
	}
	_, err = s.typeLines(ctx, sess, lines)
	if xerr := sess.ExitConfig(ctx); xerr != nil {
		s.drop()
	}
	return err
}

// ParseRFC4716 reads the public keys of text, each in the format of RFC
// 4716, with what stands around them, and their comments.
func ParseRFC4716(text string) ([]ClientKey, error) {
	var keys []ClientKey
	var body, comment strings.Builder
	in, continued, inComment := false, false, false
	for _, l := range strings.Split(text, "\n") {
		// A continued header keeps its leading blanks: they are of its value.
		if l = strings.TrimRight(l, " \t\r"); !continued {
			l = strings.TrimLeft(l, " \t")
		}
		switch {
		case l == rfc4716Begin:
			in, continued, inComment = true, false, false
			body.Reset()
			comment.Reset()
		case l == rfc4716End && in:
			in = false
			wire, err := base64.StdEncoding.DecodeString(body.String())
			if err != nil {
				return nil, fmt.Errorf("key %d: %w", len(keys)+1, err)
			}
			k, err := ssh.ParsePublicKey(wire)
			if err != nil {
				return nil, fmt.Errorf("key %d: %w", len(keys)+1, err)
			}
			keys = append(keys, ClientKey{Key: k, Comment: unquote(comment.String())})
		case !in:
		case continued || strings.Contains(l, ":"):
			// A header, which a backslash at its end continues.
			if !continued {
				tag, value, _ := strings.Cut(l, ":")
				inComment, l = strings.EqualFold(tag, "Comment"), strings.TrimSpace(value)
			}
			continued = strings.HasSuffix(l, `\`)
			if inComment {
				comment.WriteString(strings.TrimSuffix(l, `\`))
			}
		default:
			body.WriteString(l)
		}
	}
	if in {
		return nil, fmt.Errorf("key %d has no end", len(keys)+1)
	}
	return keys, nil
}

func unquote(s string) string {
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		return s[1 : len(s)-1]
	}
	return s
}

// FormatRFC4716 writes keys in the format of RFC 4716, each with a
// comment, as ssh-keygen -e writes them: its own, else its type. A comment
// holds no quote or line break.
func FormatRFC4716(keys []ClientKey) []byte {
	var b bytes.Buffer
	for _, k := range keys {
		b.WriteString(rfc4716Begin + "\n")
		c := strings.Map(func(r rune) rune {
			if r == '"' || r == '\\' || r < ' ' {
				return -1
			}
			return r
		}, k.Comment)
		if c == "" {
			c = k.Key.Type()
		}
		// A header line holds at most 72 bytes; a backslash continues it.
		for line := "Comment: \"" + c + "\""; ; line = line[rfc4716LineLength:] {
			if len(line) <= rfc4716LineLength+2 {
				b.WriteString(line + "\n")
				break
			}
			b.WriteString(line[:rfc4716LineLength] + "\\\n")
		}
		enc := base64.StdEncoding.EncodeToString(k.Key.Marshal())
		for len(enc) > 0 {
			n := min(rfc4716LineLength, len(enc))
			b.WriteString(enc[:n] + "\n")
			enc = enc[n:]
		}
		b.WriteString(rfc4716End + "\n")
	}
	return b.Bytes()
}
