package backups

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/KortzLab/kageos/internal/secrets"
	"github.com/KortzLab/kageos/internal/store"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func newStore(t *testing.T, c *clock) *Store {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	db, err := store.Open(ctx, filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := store.Migrate(ctx, db, store.Schema); err != nil {
		t.Fatal(err)
	}
	box, err := secrets.Load(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	return &Store{DB: db, Box: box, Now: c.now}
}

func plan() Plan {
	return Plan{
		Name: "site", Paths: []string{"/var/www/"}, Target: Target{Kind: Local, Path: "/var/backups/site"},
		Schedule: Daily, At: "03:30", KeepDaily: 7,
	}
}

func TestValidate(t *testing.T) {
	p := plan()
	if err := Validate(&p); err != nil || p.Paths[0] != "/var/www" {
		t.Fatalf("valid plan: %v, paths %q", err, p.Paths)
	}
	bad := map[string]func(*Plan){
		"name":        func(p *Plan) { p.Name = "Site 1" },
		"nothing":     func(p *Plan) { p.Paths = nil },
		"relative":    func(p *Plan) { p.Paths = []string{"var/www"} },
		"dotdot":      func(p *Plan) { p.Paths = []string{"/var/../etc"} },
		"newline":     func(p *Plan) { p.Paths = []string{"/var/www\n/etc"} },
		"root target": func(p *Plan) { p.Target.Path = "/" },
		"kind":        func(p *Plan) { p.Target.Kind = "ftp" },
		"s3 host": func(p *Plan) {
			p.Target = Target{Kind: S3, Endpoint: "https://s3.example.com", Bucket: "b-1", AccessKey: "k"}
		},
		"s3 bucket": func(p *Plan) { p.Target = Target{Kind: S3, Endpoint: "s3.example.com", Bucket: "B", AccessKey: "k"} },
		"s3 space": func(p *Plan) {
			p.Target = Target{Kind: S3, Endpoint: "s3.example.com", Bucket: "bkt", AccessKey: "a b"}
		},
		"sftp host": func(p *Plan) { p.Target = Target{Kind: SFTP, Host: "-oProxyCommand=x", User: "u", Path: "/b"} },
		"sftp user": func(p *Plan) { p.Target = Target{Kind: SFTP, Host: "h", User: "u x", Path: "/b"} },
		"sftp port": func(p *Plan) { p.Target = Target{Kind: SFTP, Host: "h", User: "u", Path: "/b", Port: 70000} },
		"schedule":  func(p *Plan) { p.Schedule = "monthly" },
		"time":      func(p *Plan) { p.At = "24:00" },
		"keep":      func(p *Plan) { p.KeepDaily = -1 },
	}
	for name, change := range bad {
		p := plan()
		change(&p)
		var invalid *InvalidError
		if err := Validate(&p); !errors.As(err, &invalid) {
			t.Errorf("%s: Validate = %v", name, err)
		}
	}
	// Fields of other kinds are dropped, and SFTP gets its usual port.
	p = plan()
	p.Target = Target{Kind: SFTP, Host: "backup.example.com", User: "kage", Path: "/srv/backups", AccessKey: "stray"}
	if err := Validate(&p); err != nil || p.Target.Port != 22 || p.Target.AccessKey != "" {
		t.Errorf("SFTP target = %+v, %v", p.Target, err)
	}
	p = plan()
	p.Target = Target{Kind: S3, Endpoint: "minio.local:9000", Bucket: "backups/server-1", AccessKey: "AKIA", SecretKey: "s3cr3t/+="}
	if err := Validate(&p); err != nil {
		t.Errorf("S3 target: %v", err)
	}
}

func TestNext(t *testing.T) {
	loc := time.UTC
	at := func(s string) time.Time {
		v, err := time.ParseInLocation("2006-01-02 15:04", s, loc)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	cases := []struct {
		schedule, at string
		weekday      int
		after, want  string
	}{
		{Daily, "03:30", 0, "2026-12-13 01:00", "2026-12-13 03:30"},
		{Daily, "03:30", 0, "2026-12-13 03:30", "2026-12-14 03:30"},
		{Hourly, "00:15", 0, "2026-12-13 10:20", "2026-12-13 11:15"},
		{Hourly, "00:15", 0, "2026-12-13 10:10", "2026-12-13 10:15"},
		// 2026-12-13 is a Sunday.
		{Weekly, "02:00", 3, "2026-12-13 12:00", "2026-12-16 02:00"},
		{Weekly, "02:00", 0, "2026-12-13 01:00", "2026-12-13 02:00"},
		{Weekly, "02:00", 0, "2026-12-13 02:00", "2026-12-20 02:00"},
	}
	for _, c := range cases {
		p := Plan{Schedule: c.schedule, At: c.at, Weekday: c.weekday}
		if got := Next(p, at(c.after)); !got.Equal(at(c.want)) {
			t.Errorf("%s at %s after %s = %s, want %s", c.schedule, c.at, c.after, got, c.want)
		}
	}
	if !Next(Plan{Schedule: Manual}, at("2026-12-13 01:00")).IsZero() {
		t.Error("a manual plan has a next run")
	}
}

func TestStore(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 13, 1, 0, 0, 0, time.Local)}
	s := newStore(t, c)
	p := plan()
	if err := s.Save(ctx, p, true); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(ctx, p, true); !errors.Is(err, ErrExists) {
		t.Errorf("second create = %v", err)
	}
	s3 := plan()
	s3.Name, s3.Target = "offsite", Target{Kind: S3, Endpoint: "s3.example.com", Bucket: "bkt", AccessKey: "AKIA"}
	var invalid *InvalidError
	if err := s.Save(ctx, s3, true); !errors.As(err, &invalid) || invalid.Field != "target.secret_key" {
		t.Errorf("S3 without its secret = %v", err)
	}
	s3.Target.SecretKey = "s3cr3t"
	if err := s.Save(ctx, s3, true); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(ctx, "offsite")
	if err != nil || !got.HasSecret || got.Target.SecretKey != "" {
		t.Errorf("stored S3 plan = %+v, %v", got, err)
	}
	if secret, err := s.targetSecret(ctx, "offsite"); err != nil || secret != "s3cr3t" {
		t.Errorf("secret = %q, %v", secret, err)
	}
	// Changing keeps the secret when none is given, and the repository
	// cannot move.
	got.Schedule = Manual
	if err := s.Save(ctx, got, false); err != nil {
		t.Fatal(err)
	}
	if secret, _ := s.targetSecret(ctx, "offsite"); secret != "s3cr3t" {
		t.Errorf("secret after change = %q", secret)
	}
	got.Target.Bucket = "other"
	if err := s.Save(ctx, got, false); !errors.As(err, &invalid) {
		t.Errorf("moving the repository = %v", err)
	}
	pw, err := s.Password(ctx, "site")
	if err != nil || len(pw) != 64 {
		t.Errorf("password = %q, %v", pw, err)
	}

	// The daily plan is due once its time has come after its creation.
	if due, _ := s.Due(ctx); len(due) != 0 {
		t.Errorf("due before 03:30 = %q", due)
	}
	c.t = c.t.Add(3 * time.Hour)
	if due, _ := s.Due(ctx); !slices.Equal(due, []string{"site"}) {
		t.Errorf("due after 03:30 = %q", due)
	}
	if err := s.recordRun(ctx, "site", c.t, "abcdef12", nil); err != nil {
		t.Fatal(err)
	}
	if due, _ := s.Due(ctx); len(due) != 0 {
		t.Errorf("due after running = %q", due)
	}
	if err := s.Delete(ctx, "site"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, "site"); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted plan = %v", err)
	}
}

func TestCommandKeepsSecretsOutOfArguments(t *testing.T) {
	ctx := context.Background()
	s := newStore(t, &clock{time.Now()})
	m := &Manager{Store: s, Paths: DefaultPaths}
	p := plan()
	p.Name, p.Target = "offsite", Target{Kind: S3, Endpoint: "s3.example.com", Bucket: "bkt/server", AccessKey: "AKIA", SecretKey: "s3cr3t"}
	if err := s.Save(ctx, p, true); err != nil {
		t.Fatal(err)
	}
	p, _ = s.Get(ctx, "offsite")
	cmd, err := m.command(ctx, p, "snapshots")
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Join(cmd.Args, " ")
	pw, _ := s.Password(ctx, "offsite")
	if strings.Contains(args, "s3cr3t") || strings.Contains(args, pw) {
		t.Errorf("secrets in arguments: %s", args)
	}
	for _, want := range []string{"RESTIC_REPOSITORY=s3:https://s3.example.com/bkt/server", "AWS_SECRET_ACCESS_KEY=s3cr3t", "RESTIC_PASSWORD=" + pw} {
		if !slices.Contains(cmd.Env, want) {
			t.Errorf("environment lacks %s", want)
		}
	}

	p.Name, p.Target = "remote", Target{Kind: SFTP, Host: "backup.example.com", Port: 2222, User: "kage", Path: "/srv/b"}
	if err := s.Save(ctx, p, true); err != nil {
		t.Fatal(err)
	}
	p, _ = s.Get(ctx, "remote")
	cmd, _ = m.command(ctx, p, "snapshots")
	if !slices.Contains(cmd.Env, "RESTIC_REPOSITORY=sftp:kage@backup.example.com:/srv/b") ||
		!strings.Contains(strings.Join(cmd.Args, " "), "sftp.command=ssh -i /root/.ssh/kageos_backup -p 2222 -o BatchMode=yes") {
		t.Errorf("SFTP command = %q %q", cmd.Args, cmd.Env)
	}
}

func TestReadProgress(t *testing.T) {
	in := `{"message_type":"status","percent_done":0.05}
{"message_type":"status","percent_done":0.5}
{"message_type":"error","error":{"message":"permission denied"},"during":"scan","item":"/var/www/secret"}
{"message_type":"summary","files_new":3,"files_changed":1,"data_added":2048,"total_bytes_processed":10485760,"snapshot_id":"0123456789abcdef"}
`
	var out bytes.Buffer
	if id := readProgress(strings.NewReader(in), &out); id != "0123456789abcdef" {
		t.Errorf("snapshot = %q", id)
	}
	want := "5%\n50%\ncannot read /var/www/secret: permission denied\nSnapshot 01234567: 3 new and 1 changed files, 2.0 KB added of 10.0 MB\n"
	if out.String() != want {
		t.Errorf("progress =\n%s\nwant\n%s", out.String(), want)
	}
}

// TestRestic backs up and restores for real. It needs restic, so it runs
// only with KAGEOS_BACKUP_TEST set, in the containers of
// scripts/test-distros.sh. With KAGEOS_BACKUP_SFTP_USER it also backs up
// over SFTP to that user on this machine.
func TestRestic(t *testing.T) {
	if os.Getenv("KAGEOS_BACKUP_TEST") == "" {
		t.Skip("needs restic; run through scripts/test-distros.sh")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	dir := t.TempDir()
	paths := Paths{Staging: filepath.Join(dir, "staging"), Restore: filepath.Join(dir, "restore"), Cache: filepath.Join(dir, "cache"), SSHKey: filepath.Join(dir, "ssh", "key")}
	c := &clock{time.Now()}
	m := &Manager{Store: newStore(t, c), Paths: paths}
	t.Logf("%s", m.Available(ctx))
	src := filepath.Join(dir, "site")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(src, "uploads"), 0o750))
	must(os.WriteFile(filepath.Join(src, "index.html"), []byte("version 1"), 0o600))
	must(os.WriteFile(filepath.Join(src, "uploads", "a.txt"), []byte("upload"), 0o600))
	var dumped bool
	m.Dump = func(_ context.Context, dir string, _ io.Writer) error {
		dumped = true
		return os.WriteFile(filepath.Join(dir, "mariadb-shop.sql.gz"), []byte("dump"), 0o600)
	}

	targets := []Target{{Kind: Local, Path: filepath.Join(dir, "repo")}}
	if user := os.Getenv("KAGEOS_BACKUP_SFTP_USER"); user != "" {
		key, err := m.PublicKey(ctx)
		must(err)
		home := filepath.Join("/home", user)
		must(os.MkdirAll(filepath.Join(home, ".ssh"), 0o700))                                       //nolint:gosec // the test's own SFTP user
		must(os.WriteFile(filepath.Join(home, ".ssh", "authorized_keys"), []byte(key+"\n"), 0o600)) //nolint:gosec // as above
		must(exec.Command("chown", "-R", user+":"+user, home).Run())                                //nolint:gosec // a test user
		targets = append(targets, Target{Kind: SFTP, Host: "127.0.0.1", User: user, Path: home + "/repo"})
	}
	for _, target := range targets {
		t.Run(target.Kind, func(t *testing.T) {
			p := Plan{Name: "site-" + target.Kind, Paths: []string{src}, Databases: true, Target: target, Schedule: Manual, KeepDaily: 1}
			must(m.Store.Save(ctx, p, true))
			var out strings.Builder
			if err := m.Run(ctx, p.Name, &out); err != nil {
				t.Fatalf("first run: %v\n%s", err, out.String())
			}
			if !dumped || !strings.Contains(out.String(), "Snapshot ") {
				t.Errorf("first run output:\n%s", out.String())
			}
			must(os.WriteFile(filepath.Join(src, "index.html"), []byte("version 2"), 0o600))
			c.t = c.t.Add(time.Second)
			if err := m.Run(ctx, p.Name, &out); err != nil {
				t.Fatalf("second run: %v\n%s", err, out.String())
			}
			snaps, err := m.Snapshots(ctx, p.Name)
			must(err)
			// Keeping one a day leaves the newest.
			if len(snaps) != 1 {
				t.Fatalf("snapshots = %+v", snaps)
			}
			got, _ := m.Store.Get(ctx, p.Name)
			if got.LastError != "" || !strings.HasPrefix(got.LastSnapshot, snaps[0].ID[:8]) {
				t.Errorf("plan after runs = %+v, snapshots %+v", got, snaps)
			}
			must(os.WriteFile(filepath.Join(src, "index.html"), []byte("broken"), 0o600))
			folder, err := m.Restore(ctx, p.Name, snaps[0].ID, filepath.Join(src, "index.html"), &out)
			if err != nil {
				t.Fatalf("restore: %v\n%s", err, out.String())
			}
			restored, err := os.ReadFile(filepath.Join(folder, src, "index.html")) //nolint:gosec // the test's own folder
			if err != nil || string(restored) != "version 2" {
				t.Errorf("restored index.html = %q, %v", restored, err)
			}
			if _, err := os.Stat(filepath.Join(folder, src, "uploads", "a.txt")); err == nil {
				t.Error("restored more than the chosen path")
			}
			if live, _ := os.ReadFile(filepath.Join(src, "index.html")); string(live) != "broken" { //nolint:gosec // the test's own folder
				t.Error("restoring changed the live file")
			}
			if _, err := m.Restore(ctx, p.Name, "--help", "", &out); err == nil {
				t.Error("restored an option-like snapshot")
			}
		})
	}
}
