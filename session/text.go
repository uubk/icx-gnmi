package session

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// showPrefix starts every command Show types.
const showPrefix = "show "

// Commands Probe types, each followed by its arguments.
const (
	CmdPing       = "ping"
	CmdTraceroute = "traceroute"
)

// ctrlC ends a probe: ping and traceroute print "Type Control-c to abort".
const ctrlC = "\x03"

// ErrInterrupted is wrapped by the error of a probe that ctx or its timeout
// ended and Ctrl-C stopped on the switch: the session is as before it.
var ErrInterrupted = errors.New("the probe is stopped with Ctrl-C")

// Show runs a show command in privileged EXEC and returns what it prints,
// one "\n"-terminated line per line, without echo and prompt. Unlike Exec it
// judges no line: the output of a show command may hold lines that read as
// errors, and what a refusal means is the caller's to tell. It types
// nothing but a show command.
func (s *Session) Show(ctx context.Context, command string) (string, error) {
	if !strings.HasPrefix(command, showPrefix) {
		return "", fmt.Errorf("%q: not a show command", command)
	}
	return s.printed(ctx, command)
}

// Probe runs ping or traceroute as Show runs a show command, bounded by
// timeout in place of Options.Timeout: it waits on the network. It types
// nothing but these.
func (s *Session) Probe(ctx context.Context, command string, timeout time.Duration) (string, error) {
	if !strings.HasPrefix(command, CmdPing+" ") && !strings.HasPrefix(command, CmdTraceroute+" ") {
		return "", fmt.Errorf("%q: not a probe", command)
	}
	text, err := s.probe(ctx, command, timeout)
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		if ierr := s.interrupt(command); ierr != nil {
			return "", fmt.Errorf("%w; Ctrl-C did not stop it: %w", err, ierr)
		}
		return "", fmt.Errorf("%w: %w", ErrInterrupted, err)
	}
	return text, err
}

// probe runs command within timeout.
func (s *Session) probe(ctx context.Context, command string, timeout time.Duration) (string, error) {
	defer func(t time.Duration) { s.opts.Timeout = t }(s.opts.Timeout)
	s.opts.Timeout = timeout
	return s.printed(ctx, command)
}

// interrupt stops command, which the switch still runs, with Ctrl-C and
// waits for the prompt of privileged EXEC, as long as for that of any
// command; then the session works again. Where it does not come, the
// session stays failed.
func (s *Session) interrupt(command string) error {
	ctx, cancel := context.WithTimeout(context.Background(), s.opts.Timeout)
	defer cancel()
	if err := s.write(ctx, ctrlC); err != nil {
		return s.fail(fmt.Errorf("%q: Ctrl-C: %w", command, err))
	}
	lines, err := s.settle(ctx, "Ctrl-C", normalize(s.takeHeld()), s.prompted)
	if err != nil {
		return err
	}
	if mode, _ := s.modeOf(lines[len(lines)-1]); mode != ModePrivileged {
		return s.fail(fmt.Errorf("%q: after Ctrl-C: %w: %s", command, ErrMode, mode))
	}
	s.broken = nil
	s.log.Info("a probe is stopped with Ctrl-C", "command", command)
	return nil
}

// printed runs command in privileged EXEC and returns what it prints.
func (s *Session) printed(ctx context.Context, command string) (string, error) {
	if err := s.needPrivileged(); err != nil {
		return "", fmt.Errorf("%q: %w", command, err)
	}
	out, err := s.command(ctx, command, nil, nil)
	if err != nil {
		return "", err
	}
	if s.mode != ModePrivileged {
		return "", fmt.Errorf("%q: %w: %s", command, ErrMode, s.mode)
	}
	return joinLines(out), nil
}
