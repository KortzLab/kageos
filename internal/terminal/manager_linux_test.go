package terminal

import (
	"bytes"
	"errors"
	"log/slog"
	"os"
	"os/user"
	"strings"
	"testing"
	"time"

	"github.com/KortzLab/kageos/internal/sysusers"
)

const wait = 10 * time.Second

func newTestManager() *Manager {
	return NewManager(time.Hour, slog.New(slog.DiscardHandler))
}

// currentUser is the user the tests run as, which kaged can always start
// shells as.
func currentUser(t *testing.T) sysusers.User {
	t.Helper()
	cur, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	u, err := sysusers.Lookup(cur.Username)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// startSh runs a POSIX shell, without a profile, for predictable output.
func startSh(t *testing.T, m *Manager, accountID int64, script string) *Session {
	t.Helper()
	s, err := m.start(accountID, currentUser(t), []string{"/bin/sh", "sh", "-c", script}, 80, 24)
	if err != nil {
		t.Fatalf("start() error = %v", err)
	}
	t.Cleanup(func() { terminate(s) })
	return s
}

// readUntil collects output from a until it contains want.
func readUntil(t *testing.T, a *Attachment, want string) {
	t.Helper()
	readOn(t, a, nil, want)
}

// attachAndRead attaches and waits for want, counting what the session
// printed before the attachment. A shell that prints on its own may do so
// before Attach, and then that output is only in the replay.
func attachAndRead(t *testing.T, s *Session, want string) (*Attachment, string) {
	t.Helper()
	replay, a := s.Attach()
	return a, readOn(t, a, replay, want)
}

func readOn(t *testing.T, a *Attachment, start []byte, want string) string {
	t.Helper()
	var got bytes.Buffer
	got.Write(start)
	deadline := time.After(wait)
	for !strings.Contains(got.String(), want) {
		select {
		case chunk, ok := <-a.Output():
			if !ok {
				t.Fatalf("attachment closed before %q appeared; got %q", want, got.String())
			}
			got.Write(chunk)
		case <-deadline:
			t.Fatalf("timed out waiting for %q; got %q", want, got.String())
		}
	}
	return got.String()
}

func waitDone(t *testing.T, s *Session) {
	t.Helper()
	select {
	case <-s.Done():
	case <-time.After(wait):
		t.Fatal("session did not end")
	}
}

func TestInputAndOutput(t *testing.T) {
	m := newTestManager()
	s := startSh(t, m, 1, "read line; echo got:$line")
	_, a := s.Attach()

	if err := s.Write([]byte("hello\n")); err != nil {
		t.Fatal(err)
	}
	readUntil(t, a, "got:hello")
}

func TestResize(t *testing.T) {
	m := newTestManager()
	s := startSh(t, m, 1, "read go; stty size")
	_, a := s.Attach()

	if err := s.Resize(132, 43); err != nil {
		t.Fatal(err)
	}
	if err := s.Write([]byte("\n")); err != nil {
		t.Fatal(err)
	}
	readUntil(t, a, "43 132")
}

func TestExit(t *testing.T) {
	m := newTestManager()
	s := startSh(t, m, 1, "exit 3")
	waitDone(t, s)

	if _, a := s.Attach(); a.Reason() != Exited {
		t.Errorf("attaching to an exited session gave reason %v, want Exited", a.Reason())
	}
	if code := s.ExitCode(); code != 3 {
		t.Errorf("ExitCode() = %d, want 3", code)
	}
	deadline := time.Now().Add(wait)
	for len(m.List(1)) > 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := len(m.List(1)); n != 0 {
		t.Errorf("List() has %d sessions after the shell exited", n)
	}
	if err := s.Write([]byte("x")); !errors.Is(err, ErrExited) {
		t.Errorf("Write() after exit error = %v, want ErrExited", err)
	}
}

func TestReattachReplaysOutput(t *testing.T) {
	m := newTestManager()
	s := startSh(t, m, 1, "echo before; read go; echo after; read stop")

	a, _ := attachAndRead(t, s, "before")

	// A second browser takes over: the first attachment ends, and the new
	// one starts with what was already printed.
	replay, b := s.Attach()
	for range a.Output() {
		// Drain what was queued before the takeover; the loop ends because
		// the takeover closed the channel.
	}
	if a.Reason() != Replaced {
		t.Errorf("first attachment ended with reason %v, want Replaced", a.Reason())
	}
	if !strings.Contains(string(replay), "before") {
		t.Errorf("replay = %q, want it to contain the earlier output", replay)
	}
	if err := s.Write([]byte("\n")); err != nil {
		t.Fatal(err)
	}
	readUntil(t, b, "after")

	if info := m.List(1)[0]; !info.Attached {
		t.Error("session not reported as attached")
	}
	s.Detach(b)
	if info := m.List(1)[0]; info.Attached {
		t.Error("session still reported as attached after Detach")
	}
}

func TestSessionsBelongToTheirAccount(t *testing.T) {
	m := newTestManager()
	s := startSh(t, m, 1, "read stop")

	if _, err := m.Get(2, s.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get(other account) error = %v, want ErrNotFound", err)
	}
	if err := m.Close(2, s.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("Close(other account) error = %v, want ErrNotFound", err)
	}
	if n := len(m.List(2)); n != 0 {
		t.Errorf("List(other account) has %d sessions", n)
	}
	if err := m.Close(1, s.ID); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	waitDone(t, s)
}

func TestSessionLimit(t *testing.T) {
	m := newTestManager()
	for range MaxSessionsPerAccount {
		startSh(t, m, 1, "read stop")
	}
	if _, err := m.start(1, currentUser(t), []string{"/bin/sh", "sh"}, 80, 24); !errors.Is(err, ErrLimit) {
		t.Errorf("start() over the limit error = %v, want ErrLimit", err)
	}
	// Other accounts have their own allowance.
	startSh(t, m, 2, "read stop")
}

func TestIdleSessionsEnd(t *testing.T) {
	m := newTestManager()
	now := time.Now()
	m.now = func() time.Time { return now }
	attached := startSh(t, m, 1, "read stop")
	idle := startSh(t, m, 1, "read stop")
	_, a := attached.Attach()
	defer attached.Detach(a)

	now = now.Add(2 * time.Hour)
	m.reapIdle()

	waitDone(t, idle)
	select {
	case <-attached.Done():
		t.Error("a session with a browser attached was ended as idle")
	default:
	}
}

func TestCloseHangsUpTheProcessGroup(t *testing.T) {
	m := newTestManager()
	// The background sleep would keep the terminal open if only the shell
	// were signalled.
	s := startSh(t, m, 1, "sleep 600 & read stop")
	if err := m.Close(1, s.ID); err != nil {
		t.Fatal(err)
	}
	waitDone(t, s)
}

func TestShellRunsAsMappedUser(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root to start a shell as another user; runs in the dev container")
	}
	nobody, err := sysusers.Lookup("nobody")
	if err != nil {
		t.Skip("no nobody user on this system")
	}
	m := newTestManager()
	s, err := m.start(1, nobody, []string{"/bin/sh", "sh", "-c", "echo uid=$(id -u) gid=$(id -g) home=$HOME path=$PATH; read stop"}, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer terminate(s)
	_, out := attachAndRead(t, s, "path=")
	for _, want := range []string{"uid=65534", "gid=65534", "home=" + nobody.Home, "path=" + defaultPath} {
		if !strings.Contains(out, want) {
			t.Errorf("output %q does not contain %q", out, want)
		}
	}
}

func TestStartRefusesOtherUsersWithoutRoot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root may start shells as any user")
	}
	m := newTestManager()
	_, err := m.start(1, sysusers.User{Name: "someone", UID: os.Geteuid() + 1}, []string{"/bin/sh", "sh"}, 80, 24)
	if err == nil {
		t.Fatal("start() succeeded as another user without root")
	}
}
