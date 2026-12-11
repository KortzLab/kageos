// Package store opens the kaged SQLite database and applies schema migrations.
package store

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"strconv"
	"strings"

	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

//go:embed migrations/*.sql
var migrations embed.FS

// Schema holds the migrations that define the kaged database.
var Schema, _ = fs.Sub(migrations, "migrations")

// Open opens the database at path, creating it with mode 0600 if needed.
func Open(ctx context.Context, path string) (*sql.DB, error) {
	// SQLite would create the file with the umask applied; create it first so
	// it is private from the start. The WAL and shared-memory files inherit
	// the database file's mode.
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600) //nolint:gosec // path comes from the operator's data_dir
	if err != nil {
		return nil, fmt.Errorf("create database: %w", err)
	}
	if err := f.Close(); err != nil {
		return nil, err
	}

	query := url.Values{
		"_pragma": {"foreign_keys(1)", "journal_mode(WAL)", "synchronous(NORMAL)", "busy_timeout(5000)"},
		// Take the write lock when a transaction starts, so concurrent
		// writers wait on busy_timeout instead of failing on lock upgrade.
		"_txlock": {"immediate"},
	}
	dsn := (&url.URL{Scheme: "file", Path: path, RawQuery: query.Encode()}).String()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("open database: %w", err)
	}
	return db, nil
}

// Migrate applies the migrations in fsys that the database has not seen yet.
//
// Migrations are files named NNNN_description.sql, numbered from 1 without
// gaps. Each runs in its own transaction together with the update of
// PRAGMA user_version, which records the last applied migration.
func Migrate(ctx context.Context, db *sql.DB, fsys fs.FS) error {
	names, err := migrationFiles(fsys)
	if err != nil {
		return err
	}

	var current int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&current); err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}
	if current > len(names) {
		return fmt.Errorf("database schema version %d is newer than this build supports (%d)", current, len(names))
	}

	for i := current; i < len(names); i++ {
		if err := apply(ctx, db, fsys, names[i], i+1); err != nil {
			return fmt.Errorf("migration %s: %w", names[i], err)
		}
	}
	return nil
}

// migrationFiles returns the migration file names ordered by number.
func migrationFiles(fsys fs.FS) ([]string, error) {
	matches, err := fs.Glob(fsys, "*.sql")
	if err != nil {
		return nil, err
	}
	names := make([]string, len(matches))
	for _, name := range matches {
		prefix, _, ok := strings.Cut(name, "_")
		n, err := strconv.Atoi(prefix)
		if !ok || err != nil || len(prefix) != 4 || n < 1 {
			return nil, fmt.Errorf("migration %s: name must look like 0001_description.sql", name)
		}
		if n > len(names) || names[n-1] != "" {
			return nil, fmt.Errorf("migration %s: numbers must run from 0001 without gaps or duplicates", name)
		}
		names[n-1] = name
	}
	return names, nil
}

func apply(ctx context.Context, db *sql.DB, fsys fs.FS, name string, version int) error {
	stmts, err := fs.ReadFile(fsys, name)
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit
	if _, err := tx.ExecContext(ctx, string(stmts)); err != nil {
		return err
	}
	// PRAGMA does not accept bound parameters; version is an int we control.
	if _, err := tx.ExecContext(ctx, "PRAGMA user_version = "+strconv.Itoa(version)); err != nil {
		return err
	}
	return tx.Commit()
}
