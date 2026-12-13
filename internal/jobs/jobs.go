// Package jobs runs long privileged operations, such as installing a
// package, in the background. A job has a typed operation behind it, never
// a shell string; its output is kept so the desktop can show it as it
// arrives; it can be cancelled; and jobs that share a lock, such as the
// package manager's, run one at a time.
package jobs

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"slices"
	"sync"
	"time"
)

// State is where a job is in its life.
type State string

// States.
const (
	Queued    State = "queued"
	Running   State = "running"
	Succeeded State = "succeeded"
	Failed    State = "failed"
	Cancelled State = "cancelled"
)

// Done reports whether the job has ended.
func (s State) Done() bool { return s == Succeeded || s == Failed || s == Cancelled }

// Limits.
const (
	// maxOutput is how much output a job keeps; older output is dropped.
	maxOutput = 1 << 20
	// keepFinished is how many ended jobs are remembered.
	keepFinished = 50
)

// ErrNotFound means no job has that ID.
var ErrNotFound = errors.New("no such job")

// Spec describes a job to start.
type Spec struct {
	// Module and Action name it in the audit log, as "packages" and "install".
	Module string
	Action string
	// Target is what it acts on, as "nginx".
	Target string
	// Title is the sentence the desktop shows, as "Install nginx".
	Title string
	// Lock makes jobs with the same value run one at a time; empty for none.
	Lock string
	// Who started it.
	AccountID int64
	Actor     string
	IP        string
}

// Func is the work of a job. It writes progress to out and returns when
// done; it must stop when ctx is cancelled.
type Func func(ctx context.Context, out *Output) error

// Info is a snapshot of a job.
type Info struct {
	ID       string    `json:"id"`
	Title    string    `json:"title"`
	Module   string    `json:"module"`
	Action   string    `json:"action"`
	Target   string    `json:"target"`
	Actor    string    `json:"actor"`
	State    State     `json:"state"`
	Error    string    `json:"error"`
	Created  time.Time `json:"created"`
	Started  time.Time `json:"started"`
	Ended    time.Time `json:"ended"`
	LastLine string    `json:"last_line"`
	// spec is kept for the finish hook.
	spec Spec
}

// Spec returns what the job was started with.
func (i Info) Spec() Spec { return i.spec }

type job struct {
	Info
	out    *Output
	cancel context.CancelFunc
}

// Manager runs jobs and remembers recent ones.
type Manager struct {
	// OnFinish is called once for every job that ends, for the audit log.
	OnFinish func(Info)
	Now      func() time.Time

	mu    sync.Mutex
	jobs  []*job // in start order
	locks map[string]*sync.Mutex
}

// NewManager returns a Manager. A nil onFinish does nothing.
func NewManager(onFinish func(Info)) *Manager {
	if onFinish == nil {
		onFinish = func(Info) {}
	}
	return &Manager{OnFinish: onFinish, Now: time.Now, locks: map[string]*sync.Mutex{}}
}

// Start queues a job and returns its ID at once; fn runs in the background
// as soon as the job's lock is free.
func (m *Manager) Start(spec Spec, fn Func) string {
	ctx, cancel := context.WithCancel(context.Background())
	j := &job{
		Info:   Info{ID: newID(), Title: spec.Title, Module: spec.Module, Action: spec.Action, Target: spec.Target, Actor: spec.Actor, spec: spec},
		out:    newOutput(),
		cancel: cancel,
	}
	m.mu.Lock()
	j.State, j.Created = Queued, m.Now()
	m.jobs = append(m.jobs, j)
	m.forgetOld()
	var lock *sync.Mutex
	if spec.Lock != "" {
		if m.locks[spec.Lock] == nil {
			m.locks[spec.Lock] = &sync.Mutex{}
		}
		lock = m.locks[spec.Lock]
	}
	m.mu.Unlock()

	go m.run(ctx, j, lock, fn)
	return j.ID
}

func (m *Manager) run(ctx context.Context, j *job, lock *sync.Mutex, fn Func) {
	defer j.cancel()
	if lock != nil {
		if !acquire(ctx, lock) {
			m.finish(j, context.Canceled)
			return
		}
		defer lock.Unlock()
	}
	// Cancelled while queued, even if the lock came free at that moment.
	if ctx.Err() != nil {
		m.finish(j, context.Canceled)
		return
	}
	m.mu.Lock()
	j.State, j.Started = Running, m.Now()
	m.mu.Unlock()
	m.finish(j, fn(ctx, j.out))
}

// acquire takes lock unless ctx ends first.
func acquire(ctx context.Context, lock *sync.Mutex) bool {
	if ctx.Err() != nil {
		return false
	}
	for !lock.TryLock() {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(100 * time.Millisecond):
		}
	}
	return true
}

// finish records how a job ended. The finish hook runs before the job
// shows as ended, so anyone who sees it ended also finds its audit entry.
func (m *Manager) finish(j *job, err error) {
	state, message := Succeeded, ""
	switch {
	case errors.Is(err, context.Canceled):
		state, message = Cancelled, "cancelled"
	case err != nil:
		state, message = Failed, err.Error()
	}
	m.mu.Lock()
	j.out.close()
	info := m.snapshot(j)
	info.State, info.Error, info.Ended = state, message, m.Now()
	m.mu.Unlock()

	m.OnFinish(info)

	m.mu.Lock()
	j.State, j.Error, j.Ended = info.State, info.Error, info.Ended
	m.mu.Unlock()
}

// forgetOld drops the oldest ended jobs beyond keepFinished. m.mu is held.
func (m *Manager) forgetOld() {
	ended := 0
	for i := len(m.jobs) - 1; i >= 0; i-- {
		if m.jobs[i].State.Done() {
			ended++
			if ended > keepFinished {
				m.jobs = slices.Delete(m.jobs, i, i+1)
			}
		}
	}
}

func (m *Manager) snapshot(j *job) Info {
	info := j.Info
	info.LastLine = j.out.lastLine()
	return info
}

// List returns every remembered job, newest first.
func (m *Manager) List() []Info {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := make([]Info, 0, len(m.jobs))
	for i := len(m.jobs) - 1; i >= 0; i-- {
		list = append(list, m.snapshot(m.jobs[i]))
	}
	return list
}

func (m *Manager) find(id string) *job {
	for _, j := range m.jobs {
		if j.ID == id {
			return j
		}
	}
	return nil
}

// Get returns a job and its output from byte offset from on. It returns
// the offset to ask for next time, and whether output before it was
// dropped for space.
func (m *Manager) Get(id string, from int64) (info Info, output []byte, next int64, dropped bool, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j := m.find(id)
	if j == nil {
		return Info{}, nil, 0, false, ErrNotFound
	}
	output, next, dropped = j.out.since(from)
	return m.snapshot(j), output, next, dropped, nil
}

// Cancel stops a queued or running job. Cancelling an ended job does
// nothing.
func (m *Manager) Cancel(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	j := m.find(id)
	if j == nil {
		return ErrNotFound
	}
	j.cancel()
	return nil
}

// Wait blocks until the job ends or ctx is cancelled, for tests and for
// callers that need the result.
func (m *Manager) Wait(ctx context.Context, id string) (Info, error) {
	for {
		m.mu.Lock()
		j := m.find(id)
		var info Info
		if j != nil {
			info = m.snapshot(j)
		}
		m.mu.Unlock()
		if j == nil {
			return Info{}, ErrNotFound
		}
		if info.State.Done() {
			return info, nil
		}
		select {
		case <-ctx.Done():
			return info, ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
