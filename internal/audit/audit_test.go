package audit

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/KortzLab/kageos/internal/store"
)

func newLog(t *testing.T) (*Log, *time.Time) {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := store.Migrate(ctx, db, store.Schema); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)
	return New(db, slog.New(slog.DiscardHandler), func() time.Time { return now }), &now
}

func TestRecordAndList(t *testing.T) {
	l, now := newLog(t)
	ctx := context.Background()
	l.Record(ctx, Entry{AccountID: 1, Actor: "admin", IP: "192.0.2.10", Module: "files", Action: "write", Target: "/etc/hosts"})
	*now = now.Add(time.Second)
	result, detail := ResultOf(errors.New("permission denied"))
	l.Record(ctx, Entry{AccountID: 1, Actor: "admin", IP: "192.0.2.10", Module: "processes", Action: "signal", Target: "1234 TERM", Result: result, Detail: detail})
	l.Record(ctx, Entry{Actor: "mallory", IP: "198.51.100.9", Module: "auth", Action: "sign-in", Result: Denied})

	all, err := l.List(ctx, Query{})
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 || all[0].Actor != "mallory" || all[2].Target != "/etc/hosts" {
		t.Fatalf("List() = %+v", all)
	}
	if all[0].AccountID != 0 || all[1].Result != Failed || all[1].Detail != "permission denied" || all[2].Result != OK {
		t.Errorf("entries = %+v", all)
	}
	if !all[1].Time.Equal(now.Truncate(time.Millisecond)) {
		t.Errorf("time = %v, want %v", all[1].Time, *now)
	}

	files, _ := l.List(ctx, Query{Module: "files"})
	if len(files) != 1 {
		t.Errorf("module filter gave %d entries", len(files))
	}
	mine, _ := l.List(ctx, Query{AccountID: 1})
	if len(mine) != 2 {
		t.Errorf("account filter gave %d entries", len(mine))
	}
	older, _ := l.List(ctx, Query{Before: all[0].ID, Limit: 1})
	if len(older) != 1 || older[0].ID != all[1].ID {
		t.Errorf("paging gave %+v", older)
	}
}

func TestAppendOnly(t *testing.T) {
	l, _ := newLog(t)
	ctx := context.Background()
	l.Record(ctx, Entry{Actor: "admin", Module: "files", Action: "write"})
	for _, q := range []string{"UPDATE audit SET actor = 'someone else'", "DELETE FROM audit"} {
		if _, err := l.DB.ExecContext(ctx, q); err == nil || !strings.Contains(err.Error(), "append-only") {
			t.Errorf("%s: error = %v, want append-only", q, err)
		}
	}
}

func TestLongFieldsAreClipped(t *testing.T) {
	l, _ := newLog(t)
	ctx := context.Background()
	l.Record(ctx, Entry{Actor: "admin", Module: "files", Action: "write", Target: "/" + strings.Repeat("é", 2000)})
	got, _ := l.List(ctx, Query{})
	if len(got[0].Target) > maxTarget+len("…") || !strings.HasSuffix(got[0].Target, "…") {
		t.Errorf("target is %d bytes", len(got[0].Target))
	}
}
