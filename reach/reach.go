// Package reach is the command-line flags that say how to reach and log in
// to a switch, over SSH, possibly through a jump host, or over its serial
// console, shared by the commands that talk to one.
package reach

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/uubk/gnxi-kit/store"
	"github.com/uubk/icx-gnmi/session"
)

// Flags say how to reach a switch.
type Flags struct {
	Target Hop
	Jump   Hop
	// Serial is the serial device of the switch's console, and Baud its
	// speed, where the command takes one (RegisterSerial).
	Serial string
	Baud   int
	serial bool
	// Secrets holds the passwords the flags name: the command's own, or
	// the directory of RegisterSecrets.
	Secrets store.Store
	// EnablePassword names the enable password in Secrets.
	EnablePassword string
	// The SSH algorithms offered to the switch; empty offers the defaults.
	KeyExchanges      List
	Ciphers           List
	MACs              List
	HostKeyAlgorithms List
	// CommandTimeout bounds one CLI command.
	CommandTimeout time.Duration
	// FirstUse, where not nil, keeps the host key of a switch whose key
	// neither -known-hosts nor -host-key names; nil requires one of them.
	FirstUse FirstUse
}

// FirstUse keeps the host key a switch presents first, which every later
// connection is checked against.
type FirstUse interface {
	// Kept returns the key kept, nil for none.
	Kept(ctx context.Context) (ssh.PublicKey, error)
	Keep(ctx context.Context, key ssh.PublicKey) error
}

// Hop is how to reach and log in to one SSH host.
type Hop struct {
	Addr string
	User string
	// Password names the password of User in the secrets.
	Password   string
	KnownHosts string
	HostKey    string
}

// List is a comma-separated flag value.
type List []string

func (l *List) String() string { return strings.Join(*l, ",") }

func (l *List) Set(s string) error {
	*l = nil
	for _, v := range strings.Split(s, ",") {
		if v = strings.TrimSpace(v); v != "" {
			*l = append(*l, v)
		}
	}
	return nil
}

// Names of the flags.
const (
	flagSwitch = "switch"
	flagJump   = "jump"
	// jumpPrefix starts the names of the flags of the jump host.
	jumpPrefix = "jump-"
	flagSerial = "serial"

	flagBaud    = "baud"
	flagTimeout = "command-timeout"
	flagUser    = "user"
	// flagPassword names the secret of a password.
	flagPassword = "password-secret"
	flagSecrets  = "secrets"
	// sshPrefix starts the names of the flags of the SSH algorithms.
	sshPrefix = "ssh-"
)

const sshPort = "22"

const (
	defaultTimeout = 30 * time.Second
	// serialTimeout is how long one command may take on a console unless
	// -command-timeout says: a line of 9600 baud prints 960 characters a
	// second, a running configuration of 100,000 in 104 seconds.
	serialTimeout = 2 * time.Minute
)

// networkFlags are the flags of the switch that are for SSH only.
var networkFlags = []string{"known-hosts", "host-key"}

// Register adds the flags to fs; switchUsage describes -switch.
func (f *Flags) Register(fs *flag.FlagSet, switchUsage string) {
	fs.StringVar(&f.Target.Addr, flagSwitch, "", switchUsage)
	hopFlags(fs, &f.Target, "", "the switch")
	fs.StringVar(&f.EnablePassword, "enable-"+flagPassword, "", "the secret that holds the enable password, if the switch asks for one")
	fs.StringVar(&f.Jump.Addr, flagJump, "", "reach the switch through the SSH jump host at host[:port]")
	hopFlags(fs, &f.Jump, jumpPrefix, "the jump host")
	fs.Var(&f.KeyExchanges, "ssh-kex", "SSH key exchanges offered to the switch, comma-separated; empty offers the defaults")
	fs.Var(&f.Ciphers, "ssh-ciphers", "SSH ciphers offered to the switch, comma-separated")
	fs.Var(&f.MACs, "ssh-macs", "SSH MACs offered to the switch, comma-separated")
	fs.Var(&f.HostKeyAlgorithms, "ssh-host-key-algorithms", "SSH host key algorithms accepted from the switch, comma-separated")
	fs.DurationVar(&f.CommandTimeout, flagTimeout, defaultTimeout, "how long one CLI command may take")
}

// RegisterSerial adds the flags of a serial console, the other way to the
// switch.
func (f *Flags) RegisterSerial(fs *flag.FlagSet) {
	f.serial = true
	fs.StringVar(&f.Serial, flagSerial, "", "reach the switch over its serial console at this device (\"/dev/ttyUSB0\", \"/dev/cu.usbserial-1420\"), instead of -"+flagSwitch+
		": 8 data bits, no parity, 1 stop bit, no flow control. -"+flagUser+" and its password answer a console that asks for a login; "+
		"-"+flagTimeout+" then defaults to "+serialTimeout.String())
	fs.IntVar(&f.Baud, flagBaud, session.DefaultBaud, "with -"+flagSerial+": the speed the console of the switch runs at, which is left as it is")
}

// RegisterSecrets adds the flag of the directory that holds the passwords,
// for a command that keeps no secrets of its own.
func (f *Flags) RegisterSecrets(fs *flag.FlagSet) {
	fs.Func(flagSecrets, "the directory whose files hold the passwords, each named as a -*"+flagPassword+" flag names it; a last line break is not part of one",
		func(s string) error {
			if s == "" {
				return errors.New("no directory")
			}
			f.Secrets = store.Dir(s)
			return nil
		})
}

func hopFlags(fs *flag.FlagSet, h *Hop, prefix, name string) {
	fs.StringVar(&h.User, prefix+flagUser, "", "user name on "+name)
	fs.StringVar(&h.Password, prefix+flagPassword, "", "the secret that holds the password of the user on "+name)
	fs.StringVar(&h.KnownHosts, prefix+"known-hosts", "", "known_hosts file that holds the host key of "+name)
	fs.StringVar(&h.HostKey, prefix+"host-key", "", "the host key of "+name+", as a line of authorized_keys (\"ssh-ed25519 AAAA...\")")
}

// Check checks the flags of a switch; set holds the names of the flags
// given.
func (f *Flags) Check(set map[string]bool) error {
	if f.CommandTimeout <= 0 {
		return errors.New("-command-timeout must be positive")
	}
	switch {
	case f.Serial != "":
		return f.checkSerial(set)
	case set[flagBaud]:
		return fmt.Errorf("-%s needs -%s", flagBaud, flagSerial)
	case f.serial && f.Target.Addr == "":
		return fmt.Errorf("-%s <host> or -%s <device> is required", flagSwitch, flagSerial)
	}
	if err := checkHop(f.Target, "", "-"+flagSwitch, f.FirstUse != nil); err != nil {
		return err
	}
	if f.Jump.Addr == "" {
		for name := range set {
			if strings.HasPrefix(name, jumpPrefix) {
				return fmt.Errorf("-%s needs -%s", name, flagJump)
			}
		}
		return nil
	}
	return checkHop(f.Jump, jumpPrefix, "-"+flagJump, false)
}

// checkSerial checks the flags of a switch reached over its console, where
// no flag of SSH applies and a login is given only if the console asks.
func (f *Flags) checkSerial(set map[string]bool) error {
	if f.Target.Addr != "" {
		return fmt.Errorf("-%s and -%s exclude each other", flagSwitch, flagSerial)
	}
	for name := range set {
		if name == flagJump || strings.HasPrefix(name, jumpPrefix) || strings.HasPrefix(name, sshPrefix) || slices.Contains(networkFlags, name) {
			return fmt.Errorf("-%s is for -%s; -%s reaches the console", name, flagSwitch, flagSerial)
		}
	}
	if f.Target.User != "" && f.Target.Password == "" {
		return fmt.Errorf("-%s needs -%s", flagUser, flagPassword)
	}
	if !set[flagTimeout] {
		f.CommandTimeout = serialTimeout
	}
	return session.CheckBaud(f.Baud)
}

// checkHop checks the flags of h; firstUse lets it name no host key.
func checkHop(h Hop, prefix, name string, firstUse bool) error {
	switch {
	case h.User == "":
		return fmt.Errorf("%s needs -%suser", name, prefix)
	case h.Password == "":
		return fmt.Errorf("%s needs -%s%s", name, prefix, flagPassword)
	case h.KnownHosts != "" && h.HostKey != "":
		return fmt.Errorf("%s needs one of -%[2]sknown-hosts and -%[2]shost-key to check the host key", name, prefix)
	case h.KnownHosts == "" && h.HostKey == "" && !firstUse:
		return fmt.Errorf("%s needs one of -%[2]sknown-hosts and -%[2]shost-key to check the host key", name, prefix)
	}
	return nil
}

// Resolve reads the secrets and host keys the flags name and returns how to
// dial the switch and the options of its session.
func (f *Flags) Resolve(ctx context.Context) (session.SSH, session.Options, error) {
	target, err := f.sshHop(ctx, f.Target, "switch", f.FirstUse)
	if err != nil {
		return session.SSH{}, session.Options{}, err
	}
	target.KeyExchanges, target.Ciphers, target.MACs, target.HostKeyAlgorithms = f.KeyExchanges, f.Ciphers, f.MACs, f.HostKeyAlgorithms
	if f.Jump.Addr != "" {
		jump, err := f.sshHop(ctx, f.Jump, "jump host", nil)
		if err != nil {
			return session.SSH{}, session.Options{}, err
		}
		target.Jump = &jump
	}
	opts := session.Options{Timeout: f.CommandTimeout}
	if opts.EnablePassword, err = f.enable(ctx); err != nil {
		return session.SSH{}, session.Options{}, err
	}
	return target, opts, nil
}

// Open reads the secrets and host keys the flags name and returns how to
// open a stream to the switch, over SSH or to its console, and the options
// of its session.
func (f *Flags) Open(ctx context.Context) (func(context.Context) (io.ReadWriteCloser, error), session.Options, error) {
	if f.Serial == "" {
		target, opts, err := f.Resolve(ctx)
		return func(ctx context.Context) (io.ReadWriteCloser, error) { return session.DialSSH(ctx, target) }, opts, err
	}
	opts := session.Options{Timeout: f.CommandTimeout, Console: &session.Console{User: f.Target.User}}
	var err error
	if f.Target.Password != "" {
		if opts.Console.Password, err = f.secret(ctx, f.Target.Password); err != nil {
			return nil, opts, fmt.Errorf("password of the console: %w", err)
		}
	}
	if opts.EnablePassword, err = f.enable(ctx); err != nil {
		return nil, opts, err
	}
	port := session.Serial{Device: f.Serial, Baud: f.Baud}
	return func(context.Context) (io.ReadWriteCloser, error) { return session.OpenSerial(port) }, opts, nil
}

// enable reads the enable password, empty where none is named.
func (f *Flags) enable(ctx context.Context) (string, error) {
	if f.EnablePassword == "" {
		return "", nil
	}
	password, err := f.secret(ctx, f.EnablePassword)
	if err != nil {
		return "", fmt.Errorf("enable password: %w", err)
	}
	return password, nil
}

// Name names the switch as the flags do: its console's device, or its host
// and port.
func (f *Flags) Name() string { return cmp.Or(f.Serial, f.Target.Addr) }

// Host is the host of the switch, without the port.
func (f *Flags) Host() string {
	if h, _, err := net.SplitHostPort(f.Target.Addr); err == nil {
		return h
	}
	return f.Target.Addr
}

// sshHop reads the secrets and host keys of h; first keeps its host key
// where h names none.
func (f *Flags) sshHop(ctx context.Context, h Hop, name string, first FirstUse) (session.SSH, error) {
	addr := h.Addr
	if _, _, err := net.SplitHostPort(addr); err != nil {
		addr = net.JoinHostPort(addr, sshPort)
	}
	password, err := f.secret(ctx, h.Password)
	if err != nil {
		return session.SSH{}, fmt.Errorf("password of the %s: %w", name, err)
	}
	var check ssh.HostKeyCallback
	if h.KnownHosts == "" && h.HostKey == "" && first != nil {
		check, err = firstUse(ctx, first)
	} else {
		check, err = hostKey(h)
	}
	if err != nil {
		return session.SSH{}, fmt.Errorf("host key of the %s: %w", name, err)
	}
	return session.SSH{Addr: addr, User: h.User, Auth: session.PasswordAuth(password), HostKey: check}, nil
}

// secret reads the secret of the name from Secrets.
func (f *Flags) secret(ctx context.Context, name string) (string, error) {
	if f.Secrets == nil {
		return "", fmt.Errorf("the secret %s: no secrets hold passwords", name)
	}
	return store.Secret(ctx, f.Secrets, name)
}

// hostKey is the check of the host key of h.
func hostKey(h Hop) (ssh.HostKeyCallback, error) {
	if h.KnownHosts != "" {
		return knownhosts.New(h.KnownHosts)
	}
	key, _, _, rest, err := ssh.ParseAuthorizedKey([]byte(h.HostKey))
	switch {
	case err != nil:
		return nil, err
	case len(strings.TrimSpace(string(rest))) > 0:
		return nil, errors.New("more than one key")
	}
	return ssh.FixedHostKey(key), nil
}

// firstUse checks a host against the key first kept, and keeps the key it
// presents where none is.
func firstUse(ctx context.Context, first FirstUse) (ssh.HostKeyCallback, error) {
	kept, err := first.Kept(ctx)
	if err != nil {
		return nil, err
	}
	// A key is kept for as long as the dialer lives, past the call that
	// made it.
	ctx = context.WithoutCancel(ctx)
	var mu sync.Mutex
	return func(host string, remote net.Addr, key ssh.PublicKey) error {
		mu.Lock()
		defer mu.Unlock()
		if kept == nil {
			if err := first.Keep(ctx, key); err != nil {
				return fmt.Errorf("keeping the host key: %w", err)
			}
			kept = key
		}
		return ssh.FixedHostKey(kept)(host, remote, key)
	}, nil
}
