//go:build darwin || linux

package sim

import (
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"
)

// ptyPoll is how often the pseudo-terminal is looked at for output.
const ptyPoll = 500 * time.Microsecond

// PTY is a pseudo-terminal that stands for a serial adapter with its cable
// in a console: what a program writes to the device at Path reaches the
// stream, and what the stream sends is read there.
type PTY struct {
	// Path is the device to open.
	Path string

	rw     io.ReadWriteCloser
	master int
	// held keeps the device open, and raw, while no program has it open:
	// the terminal would echo what the stream sends back to it.
	held   int
	closed atomic.Bool
	wg     sync.WaitGroup
}

// OpenPTY makes a pseudo-terminal for rw, as Console.Attach returns it.
// Close ends it and closes rw.
func OpenPTY(rw io.ReadWriteCloser) (*PTY, error) {
	master, path, err := openMaster()
	if err != nil {
		rw.Close()
		return nil, fmt.Errorf("pseudo-terminal: %w", err)
	}
	p := &PTY{Path: path, rw: rw, master: master}
	if p.held, err = openRaw(path); err == nil {
		err = unix.SetNonblock(master, true)
	}
	if err != nil {
		unix.Close(master)
		rw.Close()
		return nil, fmt.Errorf("pseudo-terminal %s: %w", path, err)
	}
	p.wg.Add(2)
	go p.toStream()
	go p.fromStream()
	return p, nil
}

// openRaw opens the device at path and makes it a raw line.
func openRaw(path string) (int, error) {
	fd, err := unix.Open(path, unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return 0, err
	}
	t, err := unix.IoctlGetTermios(fd, ioctlGetTermios)
	if err == nil {
		t.Iflag, t.Oflag, t.Lflag = 0, 0, 0
		err = unix.IoctlSetTermios(fd, ioctlSetTermios, t)
	}
	if err != nil {
		unix.Close(fd)
		return 0, err
	}
	return fd, nil
}

// toStream passes what is written to the device on to the stream.
func (p *PTY) toStream() {
	defer p.wg.Done()
	buf := make([]byte, 4096)
	for !p.closed.Load() {
		n, err := unix.Read(p.master, buf)
		if n > 0 && err == nil {
			if _, err := p.rw.Write(buf[:n]); err != nil {
				return
			}
			continue
		}
		// Nothing there, or no program has the device open.
		time.Sleep(ptyPoll)
	}
}

// fromStream passes what the stream sends on to the device.
func (p *PTY) fromStream() {
	defer p.wg.Done()
	buf := make([]byte, 4096)
	for {
		n, err := p.rw.Read(buf)
		for b := buf[:n]; len(b) > 0 && !p.closed.Load(); {
			w, werr := unix.Write(p.master, b)
			switch {
			case werr == nil:
				b = b[w:]
			case errors.Is(werr, unix.EAGAIN), errors.Is(werr, unix.EINTR):
				time.Sleep(ptyPoll)
			default:
				return
			}
		}
		if err != nil {
			return
		}
	}
}

// Close ends the pseudo-terminal and closes the stream.
func (p *PTY) Close() error {
	if p.closed.Swap(true) {
		return nil
	}
	err := p.rw.Close()
	p.wg.Wait()
	unix.Close(p.held)
	unix.Close(p.master)
	return err
}
