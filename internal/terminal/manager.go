package terminal

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/KortzLab/kageos/internal/sysusers"
)

const (
	// MaxSessionsPerAccount bounds how many shells one account can keep.
	MaxSessionsPerAccount = 20
	// hangupGrace is how long a shell gets to exit after SIGHUP before it is
	// killed.
	hangupGrace = 5 * time.Second
)

var (
	// ErrNotFound means the session does not exist or belongs to another
	// account; the two are not told apart.
	ErrNotFound = errors.New("terminal session not found")
	// ErrLimit means the account already has MaxSessionsPerAccount sessions.
	ErrLimit = errors.New("too many terminal sessions")
	// ErrExited means the shell has already exited.
	ErrExited = errors.New("terminal session has exited")
)

// Manager owns every running terminal session.
type Manager struct {
	idleTimeout time.Duration
	log         *slog.Logger
	now         func() time.Time

	mu       sync.Mutex
	sessions map[string]*Session
}

// NewManager returns a Manager whose sessions end after idleTimeout with no
// browser attached.
func NewManager(idleTimeout time.Duration, log *slog.Logger) *Manager {
	return &Manager{idleTimeout: idleTimeout, log: log, now: time.Now, sessions: map[string]*Session{}}
}

// Start opens a login shell as the named Linux user.
func (m *Manager) Start(accountID int64, linuxUser string, cols, rows uint16) (*Session, error) {
	u, err := sysusers.Lookup(linuxUser)
	if err != nil {
		return nil, err
	}
	shell := u.Shell
	if shell == "" {
		shell = "/bin/sh"
	}
	// A leading dash in argv[0] makes the shell a login shell, which reads
	// the user's profile.
	return m.start(accountID, u, []string{shell, "-" + shell[strings.LastIndexByte(shell, '/')+1:]}, cols, rows)
}

// StartProgram is Start with a given program in place of the login shell,
// such as a shell inside a container. program is an absolute path chosen by
// KageOS, never by the person; args are its arguments.
func (m *Manager) StartProgram(accountID int64, linuxUser, program string, args []string, cols, rows uint16) (*Session, error) {
	u, err := sysusers.Lookup(linuxUser)
	if err != nil {
		return nil, err
	}
	argv := append([]string{program, program[strings.LastIndexByte(program, '/')+1:]}, args...)
	return m.start(accountID, u, argv, cols, rows)
}

// start runs argv[0] with argv[1:] as its own argument list, argv[1] being
// what the program sees as its name.
func (m *Manager) start(accountID int64, u sysusers.User, argv []string, cols, rows uint16) (*Session, error) {
	m.mu.Lock()
	count := 0
	for _, s := range m.sessions {
		if s.AccountID == accountID {
			count++
		}
	}
	m.mu.Unlock()
	if count >= MaxSessionsPerAccount {
		return nil, ErrLimit
	}

	cmd, ptmx, err := spawn(u, argv, cols, rows)
	if err != nil {
		return nil, fmt.Errorf("start shell as %s: %w", u.Name, err)
	}
	s := newSession(newID(), accountID, cmd, ptmx, m.now)

	m.mu.Lock()
	m.sessions[s.ID] = s
	m.mu.Unlock()
	m.log.Info("terminal session started", "session", s.ID, "account_id", accountID, "linux_user", u.Name, "pid", cmd.Process.Pid)

	go func() {
		<-s.Done()
		m.mu.Lock()
		delete(m.sessions, s.ID)
		m.mu.Unlock()
		m.log.Info("terminal session ended", "session", s.ID, "exit_code", s.ExitCode())
	}()
	return s, nil
}

// Get returns one of the account's sessions.
func (m *Manager) Get(accountID int64, id string) (*Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[id]
	if !ok || s.AccountID != accountID {
		return nil, ErrNotFound
	}
	return s, nil
}

// List returns the account's sessions, oldest first.
func (m *Manager) List(accountID int64) []Info {
	m.mu.Lock()
	var list []Info
	for _, s := range m.sessions {
		if s.AccountID == accountID {
			list = append(list, s.info())
		}
	}
	m.mu.Unlock()
	slices.SortFunc(list, func(a, b Info) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return list
}

// Close ends one of the account's sessions and waits until its shell is gone.
func (m *Manager) Close(accountID int64, id string) error {
	s, err := m.Get(accountID, id)
	if err != nil {
		return err
	}
	terminate(s)
	return nil
}

// Run ends idle sessions until ctx is cancelled, then ends every session.
func (m *Manager) Run(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			m.reapIdle()
		case <-ctx.Done():
			m.closeAll()
			return
		}
	}
}

func (m *Manager) reapIdle() {
	now := m.now()
	for _, s := range m.snapshot() {
		if since, idle := s.idleSince(); idle && now.Sub(since) > m.idleTimeout {
			m.log.Info("ending idle terminal session", "session", s.ID, "idle_since", since)
			go terminate(s)
		}
	}
}

func (m *Manager) closeAll() {
	var wg sync.WaitGroup
	for _, s := range m.snapshot() {
		wg.Go(func() { terminate(s) })
	}
	wg.Wait()
}

func (m *Manager) snapshot() []*Session {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := make([]*Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		list = append(list, s)
	}
	return list
}

// terminate hangs up the shell and its process group, kills them if they
// are still there after hangupGrace, and waits for the session to end.
func terminate(s *Session) {
	signalGroup(s.cmd.Process.Pid, hangup)
	select {
	case <-s.Done():
		return
	case <-time.After(hangupGrace):
	}
	signalGroup(s.cmd.Process.Pid, kill)
	<-s.Done()
}

func newID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b) // never fails since Go 1.24
	return base64.RawURLEncoding.EncodeToString(b)
}
