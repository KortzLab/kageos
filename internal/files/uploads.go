package files

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"path/filepath"
	"sync"
	"time"

	"github.com/KortzLab/kageos/internal/sysusers"
)

// UploadIdle is how long an unfinished upload is kept without a chunk
// arriving before it is abandoned.
const UploadIdle = 24 * time.Hour

// ErrUnknownUpload means no upload has that ID for the account.
var ErrUnknownUpload = errors.New("no such upload")

// Upload is a file arriving in chunks. Its data goes to a hidden temporary
// file next to the destination, written by the user, and is moved into
// place when complete.
type Upload struct {
	ID        string
	AccountID int64
	User      sysusers.User
	Path      string
	Temp      string
	Size      int64

	mu       sync.Mutex
	offset   int64
	lastSeen time.Time
}

// Offset is how many bytes have arrived.
func (u *Upload) Offset() int64 {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.offset
}

// ErrOffset means a chunk does not start where the upload stands.
var ErrOffset = errors.New("chunk does not continue the upload")

// Append runs write for a chunk that starts at offset, one chunk at a time
// per upload, and records the offset write returns. A chunk at any other
// offset is refused with ErrOffset and the current offset, so a client
// that lost a response resumes from the right place.
func (u *Upload) Append(offset int64, now time.Time, write func() (int64, error)) (int64, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if offset != u.offset {
		return u.offset, ErrOffset
	}
	next, err := write()
	if err != nil {
		return u.offset, err
	}
	u.offset, u.lastSeen = next, now
	return next, nil
}

// Uploads tracks unfinished uploads in memory. A restart of kaged forgets
// them; their temporary files stay behind, hidden, for the user to remove.
type Uploads struct {
	mu      sync.Mutex
	uploads map[string]*Upload
}

// NewUploads returns an empty registry.
func NewUploads() *Uploads {
	return &Uploads{uploads: map[string]*Upload{}}
}

// Start registers an upload to path of size bytes.
func (r *Uploads) Start(accountID int64, user sysusers.User, path string, size int64, now time.Time) *Upload {
	raw := make([]byte, 12)
	_, _ = rand.Read(raw) // never fails since Go 1.24
	id := base64.RawURLEncoding.EncodeToString(raw)
	u := &Upload{
		ID: id, AccountID: accountID, User: user, Path: path, Size: size,
		Temp:     filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+".kageos-upload-"+id),
		lastSeen: now,
	}
	r.mu.Lock()
	r.uploads[id] = u
	r.mu.Unlock()
	return u
}

// Get returns one of the account's uploads.
func (r *Uploads) Get(accountID int64, id string) (*Upload, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	u, ok := r.uploads[id]
	if !ok || u.AccountID != accountID {
		return nil, ErrUnknownUpload
	}
	return u, nil
}

// Remove forgets an upload.
func (r *Uploads) Remove(id string) {
	r.mu.Lock()
	delete(r.uploads, id)
	r.mu.Unlock()
}

// Idle removes and returns uploads with no chunk since before cutoff.
func (r *Uploads) Idle(cutoff time.Time) []*Upload {
	r.mu.Lock()
	defer r.mu.Unlock()
	var idle []*Upload
	for id, u := range r.uploads {
		u.mu.Lock()
		stale := u.lastSeen.Before(cutoff)
		u.mu.Unlock()
		if stale {
			idle = append(idle, u)
			delete(r.uploads, id)
		}
	}
	return idle
}
