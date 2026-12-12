package terminal

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/KortzLab/kageos/internal/store"
)

func newSnippets(t *testing.T) *Snippets {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "kageos.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := store.Migrate(ctx, db, store.Schema); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int{1, 2} {
		if _, err := db.Exec(`INSERT INTO accounts (id, username, password_hash, linux_user, role, totp_secret, created_at)
			VALUES (?, ?, 'x', 'root', 'admin', x'00', 0)`, id, fmt.Sprintf("user%d", id)); err != nil {
			t.Fatal(err)
		}
	}
	return &Snippets{DB: db, Now: time.Now}
}

func TestSnippets(t *testing.T) {
	s := newSnippets(t)
	ctx := context.Background()

	first, err := s.Add(ctx, 1, "  Disk usage  ", "df -h")
	if err != nil {
		t.Fatalf("Add() error = %v", err)
	}
	if first.Name != "Disk usage" {
		t.Errorf("name = %q, want it trimmed", first.Name)
	}
	if _, err := s.Add(ctx, 1, "Follow nginx log", "journalctl -fu nginx\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Add(ctx, 2, "Other account", "uptime"); err != nil {
		t.Fatal(err)
	}

	list, err := s.List(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].Name != "Disk usage" || list[1].Command != "journalctl -fu nginx\n" {
		t.Errorf("List() = %+v", list)
	}

	if err := s.Delete(ctx, 2, first.ID); !errors.Is(err, ErrSnippetNotFound) {
		t.Errorf("Delete(other account) error = %v, want ErrSnippetNotFound", err)
	}
	if err := s.Delete(ctx, 1, first.ID); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if list, _ := s.List(ctx, 1); len(list) != 1 {
		t.Errorf("List() after Delete has %d snippets, want 1", len(list))
	}
}

func TestSnippetValidation(t *testing.T) {
	s := newSnippets(t)
	tests := []struct {
		name, snippetName, command, field string
	}{
		{"empty name", "  ", "ls", "name"},
		{"long name", strings.Repeat("n", 65), "ls", "name"},
		{"two-line name", "a\nb", "ls", "name"},
		{"blank command", "List", " \n", "command"},
		{"long command", "List", strings.Repeat("x", 4097), "command"},
		{"invalid text", "List", "ls \xff", "command"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := s.Add(context.Background(), 1, tt.snippetName, tt.command)
			var serr *SnippetError
			if !errors.As(err, &serr) || serr.Field != tt.field {
				t.Errorf("Add() error = %v, want a SnippetError for %s", err, tt.field)
			}
		})
	}
}

func TestSnippetLimit(t *testing.T) {
	s := newSnippets(t)
	ctx := context.Background()
	for range MaxSnippetsPerAccount {
		if _, err := s.Add(ctx, 1, "x", "true"); err != nil {
			t.Fatal(err)
		}
	}
	var serr *SnippetError
	if _, err := s.Add(ctx, 1, "one more", "true"); !errors.As(err, &serr) {
		t.Errorf("Add() over the limit error = %v, want a SnippetError", err)
	}
	if _, err := s.Add(ctx, 2, "other account", "true"); err != nil {
		t.Errorf("Add() for another account error = %v", err)
	}
}
