package store

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func openTest(t *testing.T) *sql.DB {
	t.Helper()
	db, err := Open(context.Background(), filepath.Join(t.TempDir(), "kageos.db"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func schemaVersion(t *testing.T, db *sql.DB) int {
	t.Helper()
	var v int
	if err := db.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestOpen(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "kageos.db")

	db, err := Open(context.Background(), path)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	pragmas := map[string]string{
		"foreign_keys": "1",
		"journal_mode": "wal",
		"synchronous":  "1",
		"busy_timeout": "5000",
	}
	for name, want := range pragmas {
		var got string
		if err := db.QueryRow("PRAGMA " + name).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("PRAGMA %s = %s, want %s", name, got, want)
		}
	}

	if _, err := db.Exec("CREATE TABLE t (id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"kageos.db", "kageos.db-wal", "kageos.db-shm"} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("mode of %s = %v, want 0600", name, info.Mode().Perm())
		}
	}
}

func TestOpenMissingDirectory(t *testing.T) {
	_, err := Open(context.Background(), filepath.Join(t.TempDir(), "missing", "kageos.db"))
	if err == nil {
		t.Fatal("Open() succeeded in a directory that does not exist")
	}
}

func TestMigrate(t *testing.T) {
	migrations := fstest.MapFS{
		"0001_accounts.sql": {Data: []byte("CREATE TABLE accounts (id INTEGER PRIMARY KEY, name TEXT NOT NULL);")},
		"0002_sessions.sql": {Data: []byte(`
CREATE TABLE sessions (id TEXT PRIMARY KEY, account_id INTEGER NOT NULL REFERENCES accounts (id));
CREATE INDEX sessions_account_id ON sessions (account_id);`)},
	}
	db := openTest(t)

	if err := Migrate(context.Background(), db, migrations); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	if v := schemaVersion(t, db); v != 2 {
		t.Errorf("schema version = %d, want 2", v)
	}
	if _, err := db.Exec("INSERT INTO sessions (id, account_id) VALUES ('s', 1)"); err == nil {
		t.Error("foreign key to a missing account was accepted")
	}

	// Running again with nothing new is a no-op.
	if err := Migrate(context.Background(), db, migrations); err != nil {
		t.Fatalf("second Migrate() error = %v", err)
	}

	// A later build adds a migration; only that one runs.
	migrations["0003_audit.sql"] = &fstest.MapFile{Data: []byte("CREATE TABLE audit (id INTEGER PRIMARY KEY);")}
	if err := Migrate(context.Background(), db, migrations); err != nil {
		t.Fatalf("third Migrate() error = %v", err)
	}
	if v := schemaVersion(t, db); v != 3 {
		t.Errorf("schema version = %d, want 3", v)
	}
}

func TestSchemaApplies(t *testing.T) {
	db := openTest(t)
	if err := Migrate(context.Background(), db, Schema); err != nil {
		t.Fatalf("Migrate(Schema) error = %v", err)
	}
	if v := schemaVersion(t, db); v < 1 {
		t.Errorf("schema version = %d, want at least 1", v)
	}
}

func TestMigrateFailureRollsBack(t *testing.T) {
	db := openTest(t)
	migrations := fstest.MapFS{
		"0001_accounts.sql": {Data: []byte("CREATE TABLE accounts (id INTEGER PRIMARY KEY);")},
		"0002_broken.sql":   {Data: []byte("CREATE TABLE half (id INTEGER PRIMARY KEY); CREATE TABLE oops (;")},
	}

	err := Migrate(context.Background(), db, migrations)
	if err == nil || !strings.Contains(err.Error(), "0002_broken.sql") {
		t.Fatalf("Migrate() error = %v, want an error naming 0002_broken.sql", err)
	}
	if v := schemaVersion(t, db); v != 1 {
		t.Errorf("schema version = %d, want 1", v)
	}
	var n int
	if err := db.QueryRow("SELECT count(*) FROM sqlite_schema WHERE name = 'half'").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Error("statements from the failed migration were kept")
	}
}

func TestMigrateRejectsBadSets(t *testing.T) {
	stmt := &fstest.MapFile{Data: []byte("SELECT 1;")}
	tests := []struct {
		name    string
		files   fstest.MapFS
		wantErr string
	}{
		{"gap", fstest.MapFS{"0001_a.sql": stmt, "0003_c.sql": stmt}, "without gaps"},
		{"duplicate number", fstest.MapFS{"0001_a.sql": stmt, "0001_b.sql": stmt}, "without gaps"},
		{"starts at zero", fstest.MapFS{"0000_a.sql": stmt}, "0001_description.sql"},
		{"no description", fstest.MapFS{"0001.sql": stmt}, "0001_description.sql"},
		{"short number", fstest.MapFS{"1_a.sql": stmt}, "0001_description.sql"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := Migrate(context.Background(), openTest(t), tt.files)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("Migrate() error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestMigrateRefusesNewerDatabase(t *testing.T) {
	db := openTest(t)
	if _, err := db.Exec("PRAGMA user_version = 5"); err != nil {
		t.Fatal(err)
	}
	err := Migrate(context.Background(), db, fstest.MapFS{
		"0001_a.sql": {Data: []byte("SELECT 1;")},
	})
	if err == nil || !strings.Contains(err.Error(), "newer than this build") {
		t.Fatalf("Migrate() error = %v, want a newer-schema error", err)
	}
}
