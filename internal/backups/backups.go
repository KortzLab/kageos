// Package backups backs up folders and databases with restic, to a local
// folder, S3-compatible storage or an SFTP server, on a schedule, and
// restores snapshots into a new folder.
package backups

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/KortzLab/kageos/internal/secrets"
)

// Errors.
var (
	ErrNotFound = errors.New("no such backup plan")
	ErrExists   = errors.New("a backup plan with this name already exists")
)

// InvalidError is a field that cannot be used.
type InvalidError struct{ Field, Message string }

func (e *InvalidError) Error() string { return e.Message }

// Target kinds.
const (
	Local = "local"
	S3    = "s3"
	SFTP  = "sftp"
)

// Schedules.
const (
	Manual = "manual"
	Hourly = "hourly"
	Daily  = "daily"
	Weekly = "weekly"
)

// Target is where a plan's restic repository lives.
type Target struct {
	Kind string `json:"kind"`
	// Path is the folder, for local and SFTP targets.
	Path string `json:"path"`
	// Endpoint, Bucket and AccessKey are for S3: the endpoint is a host,
	// optionally with a port, and the bucket may end in a /prefix.
	Endpoint  string `json:"endpoint"`
	Bucket    string `json:"bucket"`
	AccessKey string `json:"access_key"`
	// SecretKey is never sent back; empty keeps the stored one.
	SecretKey string `json:"secret_key,omitempty"`
	// Host, Port and User are for SFTP.
	Host string `json:"host"`
	Port int    `json:"port"`
	User string `json:"user"`
}

// Plan is one backup plan.
type Plan struct {
	Name        string    `json:"name"`
	Paths       []string  `json:"paths"`
	Databases   bool      `json:"databases"`
	Target      Target    `json:"target"`
	Schedule    string    `json:"schedule"`
	At          string    `json:"at"`
	Weekday     int       `json:"weekday"`
	KeepDaily   int       `json:"keep_daily"`
	KeepWeekly  int       `json:"keep_weekly"`
	KeepMonthly int       `json:"keep_monthly"`
	LastRunAt   time.Time `json:"last_run_at"`
	// LastSnapshot is the ID of the last snapshot made; LastError why the
	// last run failed, empty if it did not.
	LastSnapshot string    `json:"last_snapshot"`
	LastError    string    `json:"last_error"`
	CreatedAt    time.Time `json:"created_at"`
	HasSecret    bool      `json:"has_secret"`
}

var (
	namePattern   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
	hostPattern   = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)
	userPattern   = regexp.MustCompile(`^[a-z_][a-z0-9_.-]{0,31}$`)
	bucketPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9](/[A-Za-z0-9._-]+)*$`)
	keyPattern    = regexp.MustCompile(`^[\x21-\x7e]{1,256}$`)
	timePattern   = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
)

// cleanPath checks an absolute path without .., spaces at the ends or
// control characters, and returns it cleaned.
func cleanPath(field, p string) (string, error) {
	if !strings.HasPrefix(p, "/") || strings.TrimSpace(p) != p || strings.ContainsAny(p, "\x00\n\r\t") {
		return "", &InvalidError{field, "Use absolute paths, such as /var/www, one per line."}
	}
	for _, part := range strings.Split(p, "/") {
		if part == ".." {
			return "", &InvalidError{field, "Paths cannot contain .. parts."}
		}
	}
	return path.Clean(p), nil
}

// Validate checks a plan and cleans its fields.
func Validate(p *Plan) error {
	if !namePattern.MatchString(p.Name) {
		return &InvalidError{"name", "Use lower-case letters, digits and hyphens, up to 40 characters."}
	}
	if len(p.Paths) == 0 && !p.Databases {
		return &InvalidError{"paths", "Choose at least one folder, or the databases."}
	}
	if len(p.Paths) > 100 {
		return &InvalidError{"paths", "Use at most 100 paths."}
	}
	for i, raw := range p.Paths {
		clean, err := cleanPath("paths", raw)
		if err != nil {
			return err
		}
		p.Paths[i] = clean
	}
	t := &p.Target
	switch t.Kind {
	case Local:
		clean, err := cleanPath("target.path", t.Path)
		if err != nil {
			return err
		}
		if clean == "/" {
			return &InvalidError{"target.path", "Choose a folder of its own for the backups."}
		}
		t.Path = clean
		t.Endpoint, t.Bucket, t.AccessKey, t.SecretKey, t.Host, t.Port, t.User = "", "", "", "", "", 0, ""
	case S3:
		host, port, hasPort := strings.Cut(t.Endpoint, ":")
		if !hostPattern.MatchString(host) || (hasPort && !validPort(port)) {
			return &InvalidError{"target.endpoint", "Use the storage's host name, such as s3.eu-central-1.amazonaws.com."}
		}
		if !bucketPattern.MatchString(t.Bucket) {
			return &InvalidError{"target.bucket", "Use the bucket's name, optionally followed by /prefix."}
		}
		if !keyPattern.MatchString(t.AccessKey) {
			return &InvalidError{"target.access_key", "Enter the access key."}
		}
		if t.SecretKey != "" && !keyPattern.MatchString(t.SecretKey) {
			return &InvalidError{"target.secret_key", "The secret key cannot contain spaces or control characters."}
		}
		t.Path, t.Host, t.Port, t.User = "", "", 0, ""
	case SFTP:
		if !hostPattern.MatchString(t.Host) {
			return &InvalidError{"target.host", "Use the server's host name or IP address."}
		}
		if t.Port == 0 {
			t.Port = 22
		}
		if t.Port < 1 || t.Port > 65535 {
			return &InvalidError{"target.port", "Use a port from 1 to 65535."}
		}
		if !userPattern.MatchString(t.User) {
			return &InvalidError{"target.user", "Use the user name on that server."}
		}
		clean, err := cleanPath("target.path", t.Path)
		if err != nil {
			return err
		}
		t.Path = clean
		t.Endpoint, t.Bucket, t.AccessKey, t.SecretKey = "", "", "", ""
	default:
		return &InvalidError{"target.kind", "Choose a folder on this server, S3-compatible storage or an SFTP server."}
	}
	switch p.Schedule {
	case Manual, Hourly, Daily, Weekly:
	default:
		return &InvalidError{"schedule", "Choose manual, hourly, daily or weekly."}
	}
	if p.At == "" {
		p.At = "03:00"
	}
	if !timePattern.MatchString(p.At) {
		return &InvalidError{"at", "Use a time such as 03:00."}
	}
	if p.Weekday < 0 || p.Weekday > 6 {
		return &InvalidError{"weekday", "Choose a day of the week."}
	}
	for field, n := range map[string]int{"keep_daily": p.KeepDaily, "keep_weekly": p.KeepWeekly, "keep_monthly": p.KeepMonthly} {
		if n < 0 || n > 1000 {
			return &InvalidError{field, "Keep from 0 to 1000 snapshots."}
		}
	}
	return nil
}

func validPort(s string) bool {
	var n int
	_, err := fmt.Sscanf(s, "%d", &n)
	return err == nil && n >= 1 && n <= 65535 && fmt.Sprint(n) == s
}

// Next returns when a plan runs next after a time, or the zero time for
// manual plans. Times are the server's local time.
func Next(p Plan, after time.Time) time.Time {
	var hour, minute int
	_, _ = fmt.Sscanf(p.At, "%d:%d", &hour, &minute)
	switch p.Schedule {
	case Hourly:
		t := time.Date(after.Year(), after.Month(), after.Day(), after.Hour(), minute, 0, 0, after.Location())
		if !t.After(after) {
			t = t.Add(time.Hour)
		}
		return t
	case Daily, Weekly:
		t := time.Date(after.Year(), after.Month(), after.Day(), hour, minute, 0, 0, after.Location())
		for !t.After(after) || (p.Schedule == Weekly && int(t.Weekday()) != p.Weekday) {
			t = time.Date(t.Year(), t.Month(), t.Day()+1, hour, minute, 0, 0, t.Location())
		}
		return t
	}
	return time.Time{}
}

// Store keeps backup plans, with their secrets sealed.
type Store struct {
	DB  *sql.DB
	Box *secrets.Box
	Now func() time.Time
}

const (
	passwordPurpose = "backup password"
	secretPurpose   = "backup target secret"
)

// Save creates or changes a plan. Creating makes the repository password.
func (s *Store) Save(ctx context.Context, p Plan, create bool) error {
	if err := Validate(&p); err != nil {
		return err
	}
	var sealedSecret []byte
	if p.Target.SecretKey != "" {
		sealedSecret = s.Box.Seal([]byte(p.Target.SecretKey), secretPurpose)
	}
	p.Target.SecretKey = ""
	paths, _ := json.Marshal(p.Paths)
	// The access key names the key pair; its secret half was taken out above.
	target, _ := json.Marshal(p.Target) //nolint:gosec // see above
	if create {
		if p.Target.Kind == S3 && sealedSecret == nil {
			return &InvalidError{"target.secret_key", "Enter the secret key."}
		}
		b := make([]byte, 32)
		_, _ = rand.Read(b)
		_, err := s.DB.ExecContext(ctx, `INSERT INTO backup_plans (name, paths, databases, target, target_secret, password, schedule, at_time,
			weekday, keep_daily, keep_weekly, keep_monthly, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			p.Name, string(paths), p.Databases, string(target), sealedSecret, s.Box.Seal([]byte(hex.EncodeToString(b)), passwordPurpose),
			p.Schedule, p.At, p.Weekday, p.KeepDaily, p.KeepWeekly, p.KeepMonthly, s.Now().Unix())
		if err != nil && strings.Contains(err.Error(), "UNIQUE") {
			return ErrExists
		}
		return err
	}
	old, err := s.Get(ctx, p.Name)
	if err != nil {
		return err
	}
	// The repository stays where it is: changing it would lose the
	// snapshots and the password that opens them.
	if !sameRepository(old.Target, p.Target) {
		return &InvalidError{"target", "The place a plan backs up to cannot change; make a new plan instead."}
	}
	q := `UPDATE backup_plans SET paths = ?, databases = ?, target = ?, schedule = ?, at_time = ?, weekday = ?,
		keep_daily = ?, keep_weekly = ?, keep_monthly = ?`
	args := []any{string(paths), p.Databases, string(target), p.Schedule, p.At, p.Weekday, p.KeepDaily, p.KeepWeekly, p.KeepMonthly}
	if sealedSecret != nil {
		q += ", target_secret = ?"
		args = append(args, sealedSecret)
	}
	_, err = s.DB.ExecContext(ctx, q+" WHERE name = ?", append(args, p.Name)...)
	return err
}

func sameRepository(a, b Target) bool {
	return a.Kind == b.Kind && a.Path == b.Path && a.Endpoint == b.Endpoint && a.Bucket == b.Bucket && a.Host == b.Host && a.Port == b.Port && a.User == b.User
}

const columns = `name, paths, databases, target, target_secret IS NOT NULL, schedule, at_time, weekday,
	keep_daily, keep_weekly, keep_monthly, last_run_at, last_snapshot, last_error, created_at`

func scan(row interface{ Scan(...any) error }) (Plan, error) {
	var p Plan
	var paths, target string
	var lastRun, created int64
	err := row.Scan(&p.Name, &paths, &p.Databases, &target, &p.HasSecret, &p.Schedule, &p.At, &p.Weekday,
		&p.KeepDaily, &p.KeepWeekly, &p.KeepMonthly, &lastRun, &p.LastSnapshot, &p.LastError, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	if err != nil {
		return p, err
	}
	if err := errors.Join(json.Unmarshal([]byte(paths), &p.Paths), json.Unmarshal([]byte(target), &p.Target)); err != nil {
		return p, err
	}
	if lastRun > 0 {
		p.LastRunAt = time.Unix(lastRun, 0)
	}
	p.CreatedAt = time.Unix(created, 0)
	return p, nil
}

// Get returns a plan, without its secrets.
func (s *Store) Get(ctx context.Context, name string) (Plan, error) {
	return scan(s.DB.QueryRowContext(ctx, "SELECT "+columns+" FROM backup_plans WHERE name = ?", name))
}

// List returns the plans by name.
func (s *Store) List(ctx context.Context) ([]Plan, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT "+columns+" FROM backup_plans ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // read-only
	list := []Plan{}
	for rows.Next() {
		p, err := scan(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, p)
	}
	return list, rows.Err()
}

// Delete removes a plan. Its repository and snapshots stay where they are.
func (s *Store) Delete(ctx context.Context, name string) error {
	res, err := s.DB.ExecContext(ctx, "DELETE FROM backup_plans WHERE name = ?", name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Password returns a plan's repository password, needed to restore from
// its snapshots without KageOS.
func (s *Store) Password(ctx context.Context, name string) (string, error) {
	var sealed []byte
	err := s.DB.QueryRowContext(ctx, "SELECT password FROM backup_plans WHERE name = ?", name).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	plain, err := s.Box.Open(sealed, passwordPurpose)
	return string(plain), err
}

func (s *Store) targetSecret(ctx context.Context, name string) (string, error) {
	var sealed []byte
	if err := s.DB.QueryRowContext(ctx, "SELECT target_secret FROM backup_plans WHERE name = ?", name).Scan(&sealed); err != nil || sealed == nil {
		return "", err
	}
	plain, err := s.Box.Open(sealed, secretPurpose)
	return string(plain), err
}

// recordRun stores the outcome of a run.
func (s *Store) recordRun(ctx context.Context, name string, at time.Time, snapshot string, runErr error) error {
	msg := ""
	if runErr != nil {
		msg = runErr.Error()
	}
	q := "UPDATE backup_plans SET last_run_at = ?, last_error = ?"
	args := []any{at.Unix(), msg}
	if snapshot != "" {
		q += ", last_snapshot = ?"
		args = append(args, snapshot)
	}
	_, err := s.DB.ExecContext(ctx, q+" WHERE name = ?", append(args, name)...)
	return err
}

// Claim marks a plan as started now, so it is not due again while it
// runs.
func (s *Store) Claim(ctx context.Context, name string) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE backup_plans SET last_run_at = ? WHERE name = ?", s.Now().Unix(), name)
	return err
}

// Due returns the plans whose next run, after their last run or their
// creation, has come. A server that was off runs each missed plan once.
func (s *Store) Due(ctx context.Context) ([]string, error) {
	plans, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	now := s.Now()
	var due []string
	for _, p := range plans {
		after := p.CreatedAt
		if p.LastRunAt.After(after) {
			after = p.LastRunAt
		}
		if next := Next(p, after.In(now.Location())); !next.IsZero() && !next.After(now) {
			due = append(due, p.Name)
		}
	}
	return due, nil
}
