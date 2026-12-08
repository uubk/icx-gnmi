package sim

import (
	"fmt"
	"io"
	"strings"
	"time"
)

// What an ICX6430 on 08.0.30u with "logging console" prints on its console
// for "disable" in a port: a log message in the answer, and about 80 ms
// after the prompt a notice of the PoE controller, an empty line, and the
// notice again as a log message, with a blank at its end. A line typed
// meanwhile is echoed after them. The user of a console without a login
// is a guess.
const (
	logStart     = "SYSLOG: <14>"
	logSystem    = " System: "
	portDisabled = " PORT: %s disabled by %s from console session."
	poeDisabled  = "PoE: Power disabled on port %s because of admin off."
	nobody       = "un-authenticated user"
	cmdDisable   = "disable"
)

// Place is where, in what the console sends for the next line typed, it
// prints a text nobody asked for.
type Place int

const (
	// BeforeEcho is after the line is typed, before its echo.
	BeforeEcho Place = iota
	// InEcho is in the middle of the echo.
	InEcho
	// AfterEcho is after the echo, before the output of the line.
	AfterEcho
	// AfterPrompt is after the prompt or the question that follows the
	// line.
	AfterPrompt
	// InOutput is in the middle of the first line the line typed prints,
	// or after its prompt where it prints none.
	InOutput
	places
)

// PrintAt makes the console print text at place of the next line typed,
// as the switch prints a notice: each line in a write of its own, and
// nothing after the last. A log message is such a text with a line end
// before it.
func (c *Console) PrintAt(place Place, text string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.queued[place] = append(c.queued[place], text)
}

// holdsEcho reports whether the echo of the line being typed waits for its
// end, for a text that comes before or within it.
func (c *Console) holdsEcho() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.queued[BeforeEcho])+len(c.queued[InEcho]) > 0
}

// echo writes the echo of a line, or what is left of it, with the texts
// queued for it.
func (c *Console) echo(w io.Writer, echo []byte) error {
	c.mu.Lock()
	q := c.queued
	c.queued = [places][]string{}
	c.due = append(c.due, q[AfterPrompt]...)
	c.cut = q[InOutput]
	c.mu.Unlock()
	cut := 0
	if len(q[InEcho]) > 0 {
		cut = (len(echo) - len(lineEnd) + 1) / 2
	}
	if err := unasked(w, q[BeforeEcho]); err != nil {
		return err
	}
	if cut > 0 {
		if _, err := w.Write(echo[:cut]); err != nil {
			return err
		}
	}
	if err := unasked(w, q[InEcho]); err != nil {
		return err
	}
	if _, err := w.Write(echo[cut:]); err != nil {
		return err
	}
	return unasked(w, q[AfterEcho])
}

// printDue prints the texts that follow a prompt, before the console
// waits for the next line.
func (c *Console) printDue(w io.Writer) error {
	c.mu.Lock()
	due := append(c.due, c.cut...)
	c.due, c.cut = nil, nil
	c.mu.Unlock()
	return unasked(w, due)
}

// cutting writes text, with "\r\n" line ends, and the texts queued for the
// middle of its first line there.
func (c *Console) cutting(w io.Writer, text string) error {
	c.mu.Lock()
	cut := c.cut
	c.cut = nil
	c.mu.Unlock()
	at := 0
	if len(cut) > 0 {
		at = (strings.Index(text, lineEnd) + 1) / 2
	}
	if _, err := io.WriteString(w, text[:at]); err != nil {
		return err
	}
	if err := unasked(w, cut); err != nil {
		return err
	}
	_, err := io.WriteString(w, text[at:])
	return err
}

// unasked writes texts, each line in a write of its own.
func unasked(w io.Writer, texts []string) error {
	for _, text := range texts {
		for _, l := range strings.SplitAfter(text, "\n") {
			if l == "" {
				continue
			}
			if _, err := io.WriteString(w, strings.ReplaceAll(l, "\n", lineEnd)); err != nil {
				return err
			}
		}
	}
	return nil
}

// logMessage is text as "logging console" prints it.
func (s *Switch) logMessage(text string) string {
	return logStart + s.now().Format(time.Stamp) + " " + s.name() + text
}

// noticed prints what the console prints for a config line that ran in
// mode: for "disable" in a port, with ConsoleNotices.
func (c *conn) noticed(mode, cmd string) error {
	port, ok := strings.CutPrefix(mode, portModePrefix)
	if c.line == nil || !c.sw.ConsoleNotices || cmd != cmdDisable || !ok {
		return nil
	}
	port = port[strings.IndexByte(port, '-')+1:]
	user := c.sw.ConsoleUser
	if user == "" {
		user = nobody
	}
	notice := fmt.Sprintf(poeDisabled, port)
	c.line.PrintAt(BeforeEcho, notice+"\n\n"+c.sw.logMessage(logSystem+notice+" ")+"\n")
	return unasked(c.w, []string{"\n" + c.sw.logMessage(fmt.Sprintf(portDisabled, port, user)) + "\n"})
}
