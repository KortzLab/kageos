// Package audit records every state-changing action: who, when, from
// where, what and with which result. The log is append-only; the database
// refuses to change or delete an entry.
package audit

import (
	"context"
	"database/sql"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"
)

// Result is how an action ended.
type Result string

// Results.
const (
	OK     Result = "ok"
	Failed Result = "failed"
	// Denied is an action refused for lack of permission or confirmation.
	Denied Result = "denied"
)

// Ways an action can come in, besides the desktop.
const (
	ViaCLI = "cli"
)

// Limits keep one entry from bloating the log.
const (
	maxTarget = 1024
	maxDetail = 512
)

// Entry is one recorded action.
type Entry struct {
	ID   int64
	Time time.Time
	// AccountID is zero when no account acted, as in a failed sign-in.
	AccountID int64
	Actor     string
	IP        string
	Module    string
	Action    string
	Target    string
	Result    Result
	// Detail is a short reason when the action failed. Never a secret.
	Detail string
	Via    string
}

// Log writes and reads the audit log.
type Log struct {
	DB *sql.DB
	// Log receives entries that could not be written, so they are not lost
	// without a trace.
	Log *slog.Logger
	Now func() time.Time
}

// New returns a Log. A nil now means time.Now.
func New(db *sql.DB, log *slog.Logger, now func() time.Time) *Log {
	if now == nil {
		now = time.Now
	}
	return &Log{DB: db, Log: log, Now: now}
}

// Record appends an entry, stamped with the current time. A failure to
// write does not undo or block the action it describes; it is logged as
// an error with the entry, for the server log to keep instead.
func (l *Log) Record(ctx context.Context, e Entry) {
	if e.Result == "" {
		e.Result = OK
	}
	e.Time = l.Now()
	var account any
	if e.AccountID != 0 {
		account = e.AccountID
	}
	_, err := l.DB.ExecContext(context.WithoutCancel(ctx), `
		INSERT INTO audit (at, account_id, actor, ip, module, action, target, result, detail, via)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.Time.UnixMilli(), account, e.Actor, e.IP, e.Module, e.Action,
		clip(e.Target, maxTarget), string(e.Result), clip(e.Detail, maxDetail), e.Via)
	if err != nil {
		l.Log.Error("audit entry not written", "err", err, "actor", e.Actor, "module", e.Module,
			"action", e.Action, "target", e.Target, "result", e.Result)
	}
}

// ResultOf turns an action's error into a result and detail.
func ResultOf(err error) (Result, string) {
	if err == nil {
		return OK, ""
	}
	return Failed, err.Error()
}

// Query selects entries, newest first.
type Query struct {
	// Before returns entries older than this ID; zero starts at the newest.
	Before int64
	Module string
	// AccountID limits the entries to one account; zero means all.
	AccountID int64
	// Limit is at most 200; zero means 50.
	Limit int
}

// List returns entries matching q, newest first.
func (l *Log) List(ctx context.Context, q Query) ([]Entry, error) {
	if q.Limit <= 0 {
		q.Limit = 50
	}
	q.Limit = min(q.Limit, 200)
	where := []string{"1 = 1"}
	var args []any
	if q.Before > 0 {
		where = append(where, "id < ?")
		args = append(args, q.Before)
	}
	if q.Module != "" {
		where = append(where, "module = ?")
		args = append(args, q.Module)
	}
	if q.AccountID != 0 {
		where = append(where, "account_id = ?")
		args = append(args, q.AccountID)
	}
	args = append(args, q.Limit)
	// Only the fixed conditions above are joined; every value is a parameter.
	query := "SELECT id, at, COALESCE(account_id, 0), actor, ip, module, action, target, result, detail, via FROM audit WHERE " + //nolint:gosec // see above
		strings.Join(where, " AND ") + " ORDER BY id DESC LIMIT ?"
	rows, err := l.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // rows.Err is checked below
	var list []Entry
	for rows.Next() {
		var e Entry
		var at int64
		var result string
		if err := rows.Scan(&e.ID, &at, &e.AccountID, &e.Actor, &e.IP, &e.Module, &e.Action, &e.Target, &result, &e.Detail, &e.Via); err != nil {
			return nil, err
		}
		e.Time, e.Result = time.UnixMilli(at), Result(result)
		list = append(list, e)
	}
	return list, rows.Err()
}

// clip shortens s to at most n bytes without splitting a character.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s + "…"
}
