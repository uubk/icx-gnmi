package sim

import (
	"errors"
	"io"
	"strings"
)

// Keys of the line editor (command reference p.39, p.40).
const (
	// keyBreak drops the line typed and shows a fresh prompt (Ctrl+C).
	keyBreak = 0x03
	// keyKill deletes the line typed so far (Ctrl+U).
	keyKill = 0x15
	// eraseChar is what the switch is taken to send to wipe a character.
	eraseChar = "\b \b"
)

// errInterrupt reports a line dropped with Ctrl+C.
var errInterrupt = errors.New("interrupted")

// print writes text with "\r\n" line ends, in one write but after each
// line that looks like a prompt (it ends in "#" or ">"): a reader sees the
// output end right after such a line, and the rest in the next read.
func (c *conn) print(text string) error {
	if text == "" {
		return nil
	}
	if c.line != nil && c.paging {
		return c.paged(text)
	}
	var b strings.Builder
	for _, l := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
		b.WriteString(l)
		if strings.HasSuffix(l, "#") || strings.HasSuffix(l, ">") {
			if err := c.write(b.String()); err != nil {
				return err
			}
			b.Reset()
		}
		b.WriteString(lineEnd)
	}
	return c.write(b.String())
}

// write writes output, on a console with the texts queued for the middle
// of it.
func (c *conn) write(text string) error {
	if c.line != nil {
		return c.line.cutting(c.w, text)
	}
	_, err := io.WriteString(c.w, text)
	return err
}

// readLine reads a line ended by "\r", "\n" or "\r\n", echoing what is typed
// if echo is set, and the line end always. Ctrl+U empties the line; Ctrl+C
// drops it, with a line end, and returns errInterrupt.
func (c *conn) readLine(echo bool) (string, error) {
	var line, out []byte
	if c.line != nil {
		if err := c.line.printDue(c.w); err != nil {
			return "", err
		}
	}
	for {
		b, err := c.r.ReadByte()
		if err != nil {
			return "", err
		}
		if c.skipLF {
			c.skipLF = false
			if b == '\n' {
				continue
			}
		}
		end := b == '\r' || b == '\n'
		switch {
		case b == keyBreak:
			if _, err := c.w.Write(append(out, lineEnd...)); err != nil {
				return "", err
			}
			return "", errInterrupt
		case b == keyKill:
			if echo {
				out = append(out, strings.Repeat(eraseChar, len(line))...)
			}
			line = line[:0]
		case end:
			c.skipLF = b == '\r'
			out = append(out, lineEnd...)
		case echo:
			line = append(line, b)
			out = append(out, b)
		default:
			line = append(line, b)
		}
		switch {
		case end && c.line != nil:
			if err := c.line.echo(c.w, out); err != nil {
				return "", err
			}
		case len(out) > 0 && (end || c.r.Buffered() == 0 && (c.line == nil || !c.line.holdsEcho())):
			if _, err := c.w.Write(out); err != nil {
				return "", err
			}
			out = out[:0]
		}
		if end {
			return string(line), nil
		}
	}
}
