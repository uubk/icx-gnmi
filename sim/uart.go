package sim

import (
	"io"
	"sync"
	"time"

	"github.com/uubk/gnxi-kit/v2/cli/fake"
)

// uart is the switch's end of the console line: what it writes goes to the
// stream attached, or nowhere, and its reads wait for one.
//
// A paced uart keeps the time of a serial line: a character takes pace to
// send, and the log messages that fall due meanwhile (storm) go out
// between two characters, as the switch prints them. What is typed is
// taken when it arrives, by what the switch is in the middle of (phase),
// and read once the CLI runs.
type uart struct {
	mu     sync.Mutex
	cond   *sync.Cond
	end    *fake.End
	closed bool

	pace time.Duration
	// busy is held by who writes on a paced line, done closed with it.
	busy chan struct{}
	done chan struct{}
	// phase tells what takes the keys typed, in the keys they are kept
	// for the CLI.
	phase phase
	in    []byte
	// storm are the texts still to come unasked, in the order of their
	// times.
	storm []stormText
	// storms counts the storms set; framed frames a log message.
	storms int
	framed func(text string) string
}

// phase is what a paced console does with the keys typed to it.
type phase int

const (
	// online hands them to the CLI.
	online phase = iota
	// deaf drops them: the boot code stops for no key but b.
	deaf
	// echoing keeps them for the CLI and answers Enter with a line end;
	// keeping keeps them without.
	echoing
	keeping
)

// stormText is a text the console prints at a time of its own: a notice,
// printed as it is between two writes of the CLI, or the text of a log
// message, printed with the time it then is and framed in line ends,
// wherever the line stands.
type stormText struct {
	at     time.Time
	text   string
	notice bool
}

func newUART(pace time.Duration, framed func(text string) string) *uart {
	u := &uart{pace: pace, framed: framed, busy: make(chan struct{}, 1), done: make(chan struct{})}
	u.cond = sync.NewCond(&u.mu)
	return u
}

func (u *uart) attach(end *fake.End) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.end != nil {
		u.end.Close()
	}
	u.end = end
	u.cond.Broadcast()
	if u.pace > 0 {
		go u.listen(end)
	}
}

// listen takes what is typed on end of a paced line until end closes.
func (u *uart) listen(end *fake.End) {
	buf := make([]byte, 256)
	for {
		n, err := end.Read(buf)
		if err != nil {
			u.mu.Lock()
			if u.end == end {
				u.end = nil
			}
			u.mu.Unlock()
			return
		}
		u.mu.Lock()
		ph := u.phase
		if ph != deaf {
			u.in = append(u.in, buf[:n]...)
			u.cond.Broadcast()
		}
		u.mu.Unlock()
		for _, b := range buf[:n] {
			if ph == echoing && b == '\r' {
				_, _ = u.Write([]byte(lineEnd))
			}
		}
	}
}

// enter starts a phase.
func (u *uart) enter(ph phase) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.phase = ph
	u.cond.Broadcast()
}

func (u *uart) Read(b []byte) (int, error) {
	if u.pace > 0 {
		u.mu.Lock()
		defer u.mu.Unlock()
		for (len(u.in) == 0 || u.phase != online) && !u.closed {
			u.cond.Wait()
		}
		if u.closed {
			return 0, io.EOF
		}
		n := copy(b, u.in)
		u.in = u.in[n:]
		return n, nil
	}
	for {
		u.mu.Lock()
		for u.end == nil && !u.closed {
			u.cond.Wait()
		}
		end := u.end
		if u.closed {
			u.mu.Unlock()
			return 0, io.EOF
		}
		u.mu.Unlock()
		if n, err := end.Read(b); err == nil {
			return n, nil
		}
		// The stream is closed: the line waits for the next.
		u.mu.Lock()
		if u.end == end {
			u.end = nil
		}
		u.mu.Unlock()
	}
}

func (u *uart) Write(b []byte) (int, error) {
	if u.pace == 0 {
		u.send(b)
		return len(b), nil
	}
	if !u.hold() {
		return len(b), nil
	}
	defer u.release()
	for i := range b {
		u.overdue(false)
		if !u.sendPaced(b[i : i+1]) {
			break
		}
	}
	return len(b), nil
}

// send writes to the stream attached. A stream closed meanwhile loses the
// output, as no stream does.
func (u *uart) send(b []byte) {
	u.mu.Lock()
	end := u.end
	u.mu.Unlock()
	if end != nil {
		_, _ = end.Write(b)
	}
}

// sendPaced sends b a character at a time, each taking pace, and reports
// whether the line is still open.
func (u *uart) sendPaced(b []byte) bool {
	for i := range b {
		u.send(b[i : i+1])
		select {
		case <-time.After(u.pace):
		case <-u.done:
			return false
		}
	}
	return true
}

// hold takes a paced line for a write, unless it is closed.
func (u *uart) hold() bool {
	select {
	case u.busy <- struct{}{}:
		return true
	case <-u.done:
		return false
	}
}

func (u *uart) release() { <-u.busy }

// overdue sends the texts of the storm whose time has come, by who holds
// the line: the log messages, and with notices those too.
func (u *uart) overdue(notices bool) {
	for {
		u.mu.Lock()
		at := -1
		for i, t := range u.storm {
			if t.at.After(time.Now()) {
				break
			}
			if !t.notice || notices {
				at = i
				break
			}
		}
		if at < 0 {
			u.mu.Unlock()
			return
		}
		text := u.storm[at].text
		if !u.storm[at].notice {
			text = u.framed(text)
		}
		u.storm = append(u.storm[:at:at], u.storm[at+1:]...)
		u.mu.Unlock()
		if !u.sendPaced([]byte(text)) {
			return
		}
	}
}

// rage sets the storm and prints it as its texts fall due, until all are
// printed, another storm is set or the line closes.
func (u *uart) rage(storm []stormText) {
	u.mu.Lock()
	u.storm = storm
	u.storms++
	mine := u.storms
	u.mu.Unlock()
	go func() {
		for {
			u.mu.Lock()
			if len(u.storm) == 0 || u.storms != mine {
				u.mu.Unlock()
				return
			}
			wait := time.Until(u.storm[0].at)
			u.mu.Unlock()
			select {
			case <-time.After(max(wait, u.pace)):
			case <-u.done:
				return
			}
			if !u.hold() {
				return
			}
			u.overdue(true)
			u.release()
		}
	}()
}

func (u *uart) Close() error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if !u.closed {
		close(u.done)
	}
	u.closed = true
	if u.end != nil {
		u.end.Close()
	}
	u.cond.Broadcast()
	return nil
}
