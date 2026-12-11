// Package terminal runs shells on pseudo-terminals as the Linux user mapped
// to a panel account, and keeps them running while no browser is attached.
package terminal

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/creack/pty"
)

const (
	// replaySize is how much recent output a session keeps for reattaching.
	replaySize = 1 << 20
	// attachQueue is how many output chunks may wait for a slow browser.
	// When it is full the browser is detached rather than stalling the
	// shell; it reattaches and catches up from the replay buffer.
	attachQueue = 256
	readChunk   = 32 << 10
	// drainGrace is how long output may keep arriving after the shell exits.
	drainGrace = time.Second
)

// Session is one shell on a pseudo-terminal.
type Session struct {
	ID        string
	AccountID int64
	CreatedAt time.Time

	cmd *exec.Cmd
	pty *os.File
	now func() time.Time

	mu         sync.Mutex
	output     *ring
	attached   *Attachment
	lastActive time.Time

	done     chan struct{}
	exitCode int
}

// DetachReason says why an attachment ended.
type DetachReason int

const (
	// Detached means the attachment's owner called Detach.
	Detached DetachReason = iota
	// Replaced means another browser attached to the session.
	Replaced
	// TooSlow means the browser fell too far behind the output.
	TooSlow
	// Exited means the shell exited.
	Exited
)

// Attachment receives a session's output while a browser is connected.
type Attachment struct {
	output chan []byte
	closed bool
	reason DetachReason
}

// Output delivers output chunks. It is closed when the attachment ends; see
// Reason for why.
func (a *Attachment) Output() <-chan []byte {
	return a.output
}

// Reason says why the attachment ended. It is valid once Output is closed:
// it is set before the channel is closed.
func (a *Attachment) Reason() DetachReason {
	return a.reason
}

func newSession(id string, accountID int64, cmd *exec.Cmd, ptmx *os.File, now func() time.Time) *Session {
	s := &Session{
		ID:         id,
		AccountID:  accountID,
		CreatedAt:  now(),
		cmd:        cmd,
		pty:        ptmx,
		now:        now,
		output:     newRing(replaySize),
		lastActive: now(),
		done:       make(chan struct{}),
	}
	go s.run()
	return s
}

// run copies shell output into the replay buffer and to the attached
// browser until the shell exits, then records its exit status.
func (s *Session) run() {
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		buf := make([]byte, readChunk)
		for {
			n, err := s.pty.Read(buf)
			if n > 0 {
				s.deliver(append([]byte(nil), buf[:n]...))
			}
			if err != nil {
				return
			}
		}
	}()

	code := exitCode(s.cmd.Wait())
	// Normally reading ends on its own once the shell's last output is
	// read. A background job that still holds the terminal would keep it
	// open, so after a grace period the terminal is closed, which hangs the
	// job up.
	select {
	case <-readDone:
	case <-time.After(drainGrace):
	}
	_ = s.pty.Close()
	<-readDone

	s.mu.Lock()
	s.exitCode = code
	s.detachLocked(Exited)
	s.mu.Unlock()
	close(s.done)
}

func exitCode(err error) int {
	var exit *exec.ExitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &exit):
		return exit.ExitCode()
	default:
		return -1
	}
}

func (s *Session) deliver(chunk []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.output.Write(chunk)
	s.lastActive = s.now()
	if s.attached == nil {
		return
	}
	select {
	case s.attached.output <- chunk:
	default:
		s.detachLocked(TooSlow)
	}
}

// Attach connects a browser, replacing any browser already attached. It
// returns the buffered output to show first.
func (s *Session) Attach() (replay []byte, a *Attachment) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.detachLocked(Replaced)
	a = &Attachment{output: make(chan []byte, attachQueue)}
	select {
	case <-s.done:
		a.reason, a.closed = Exited, true
		close(a.output)
	default:
		s.attached = a
	}
	s.lastActive = s.now()
	return s.output.Bytes(), a
}

// Detach ends an attachment, if it is still the current one.
func (s *Session) Detach(a *Attachment) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.attached == a {
		s.detachLocked(Detached)
		s.lastActive = s.now()
	}
}

func (s *Session) detachLocked(reason DetachReason) {
	if s.attached != nil && !s.attached.closed {
		s.attached.reason, s.attached.closed = reason, true
		close(s.attached.output)
	}
	s.attached = nil
}

// Write sends keyboard input to the shell.
func (s *Session) Write(p []byte) error {
	s.mu.Lock()
	s.lastActive = s.now()
	s.mu.Unlock()
	_, err := s.pty.Write(p)
	if errors.Is(err, os.ErrClosed) || errors.Is(err, io.EOF) {
		return ErrExited
	}
	return err
}

// Resize changes the terminal size the shell sees.
func (s *Session) Resize(cols, rows uint16) error {
	return pty.Setsize(s.pty, &pty.Winsize{Cols: cols, Rows: rows})
}

// Done is closed when the shell has exited.
func (s *Session) Done() <-chan struct{} {
	return s.done
}

// ExitCode is the shell's exit status, valid once Done is closed. It is -1
// when the shell was ended by a signal.
func (s *Session) ExitCode() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.exitCode
}

// Info describes a session for the session list.
type Info struct {
	ID         string
	CreatedAt  time.Time
	LastActive time.Time
	Attached   bool
}

func (s *Session) info() Info {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Info{ID: s.ID, CreatedAt: s.CreatedAt, LastActive: s.lastActive, Attached: s.attached != nil}
}

// idleSince reports when the session was last active, and whether it is
// idle at all: a session with a browser attached never is.
func (s *Session) idleSince() (time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastActive, s.attached == nil
}
