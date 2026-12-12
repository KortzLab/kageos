package files

import (
	"errors"
	"testing"
	"time"

	"github.com/KortzLab/kageos/internal/sysusers"
)

func TestUploads(t *testing.T) {
	r := NewUploads()
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	u := r.Start(1, sysusers.User{Name: "alice"}, "/home/alice/big.iso", 100, now)

	if u.Temp != "/home/alice/.big.iso.kageos-upload-"+u.ID {
		t.Errorf("Temp = %q", u.Temp)
	}
	if _, err := r.Get(2, u.ID); !errors.Is(err, ErrUnknownUpload) {
		t.Errorf("Get(other account) error = %v", err)
	}

	next, err := u.Append(0, now, func() (int64, error) { return 60, nil })
	if err != nil || next != 60 {
		t.Fatalf("Append(0) = %d, %v", next, err)
	}
	if cur, err := u.Append(0, now, func() (int64, error) { return 0, errors.New("must not run") }); !errors.Is(err, ErrOffset) || cur != 60 {
		t.Errorf("repeated chunk = %d, %v; want ErrOffset at 60", cur, err)
	}
	if cur, err := u.Append(60, now, func() (int64, error) { return 0, errors.New("disk full") }); err == nil || cur != 60 || u.Offset() != 60 {
		t.Errorf("failed chunk moved the offset to %d", u.Offset())
	}

	if idle := r.Idle(now.Add(-time.Hour)); len(idle) != 0 {
		t.Errorf("Idle() before the cutoff = %v", idle)
	}
	if idle := r.Idle(now.Add(time.Hour)); len(idle) != 1 || idle[0] != u {
		t.Errorf("Idle() = %v", idle)
	}
	if _, err := r.Get(1, u.ID); !errors.Is(err, ErrUnknownUpload) {
		t.Error("idle upload still registered")
	}
}
