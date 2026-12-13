package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/user"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"

	"github.com/KortzLab/kageos/internal/assistant"
	"github.com/KortzLab/kageos/internal/audit"
	"github.com/KortzLab/kageos/internal/auth"
	"github.com/KortzLab/kageos/internal/backups"
	"github.com/KortzLab/kageos/internal/deploys"
	"github.com/KortzLab/kageos/internal/files"
	"github.com/KortzLab/kageos/internal/jobs"
	"github.com/KortzLab/kageos/internal/secrets"
	"github.com/KortzLab/kageos/internal/store"
	"github.com/KortzLab/kageos/internal/stream"
	"github.com/KortzLab/kageos/internal/sysusers"
	"github.com/KortzLab/kageos/internal/terminal"
)

var static = fstest.MapFS{
	"index.html":            {Data: []byte("<!doctype html><title>KageOS</title>")},
	"favicon.svg":           {Data: []byte("<svg/>")},
	"assets/index-abc12.js": {Data: []byte("console.log(1)")},
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func currentUser(t *testing.T) string {
	t.Helper()
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	return u.Username
}

// testHub has one topic, "ticks", that counts up every 10 ms.
func testHub(log *slog.Logger) *stream.Hub {
	hub := stream.NewHub(log)
	hub.Register("ticks", 10*time.Millisecond, func() stream.Producer {
		n := 0
		return func(context.Context) (any, error) {
			n++
			return n, nil
		}
	})
	return hub
}

type testServer struct {
	h     http.Handler
	db    *sql.DB
	clock *clock
	auth  *auth.Service
	jobs  *jobs.Manager
	opts  Options
}

// with returns the server rebuilt with changed options, sharing its
// database, clock and services.
func (s testServer) with(change func(*Options)) testServer {
	change(&s.opts)
	s.h = New(s.opts)
	return s
}

func newTestHandler(t *testing.T) (http.Handler, *sql.DB) {
	srv := newTestServer(t)
	return srv.h, srv.db
}

func newTestServer(t *testing.T) testServer {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(context.Background(), filepath.Join(dir, "kageos.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := store.Migrate(context.Background(), db, store.Schema); err != nil {
		t.Fatal(err)
	}
	box, err := secrets.Load(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	c := &clock{t: time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)}
	log := slog.New(slog.DiscardHandler)
	svc := auth.New(auth.Options{
		DB: db, Box: box, Log: log,
		IdleTimeout: 2 * time.Hour, AbsoluteTimeout: 24 * time.Hour,
		Hostname: "vps-1",
		LinuxUsers: func() ([]sysusers.User, error) {
			users := []sysusers.User{{Name: "root", Home: "/root"}, {Name: "alice", UID: 1000, Home: "/home/alice"}}
			// The user running the tests is listed too, so terminal tests
			// can start shells without root.
			if name := currentUser(t); name != "root" {
				users = append(users, sysusers.User{Name: name})
			}
			return users, nil
		},
		Now: c.now,
	})
	jobManager := jobs.NewManager(nil)
	opts := Options{
		DB: db, Auth: svc, Static: static, Log: log,
		Audit:     audit.New(db, log, c.now),
		Jobs:      jobManager,
		Assistant: &assistant.Manager{Store: &assistant.Store{DB: db, Box: box}, Now: c.now, System: "You help."},
		Backups:   &backups.Manager{Store: &backups.Store{DB: db, Box: box, Now: c.now}, Restic: "/nonexistent/restic"},
		Deploys: &deploys.Manager{
			DB: db, Box: box, Paths: deploys.Paths{Source: filepath.Join(dir, "apps"), Config: filepath.Join(dir, "apps-config"), Units: filepath.Join(dir, "units")},
			Now: c.now, LinuxUsers: svc.LinuxUsers,
			Systemctl: func(context.Context, ...string) error { return nil },
		},
		Terminal:       terminal.NewManager(time.Hour, log),
		Snippets:       &terminal.Snippets{DB: db, Now: c.now},
		Stream:         testHub(log),
		Files:          &files.Client{Exe: os.Args[0]},
		Uploads:        files.NewUploads(),
		MaxUpload:      1 << 20,
		SessionRecheck: 50 * time.Millisecond,
	}
	return testServer{h: New(opts), db: db, clock: c, auth: svc, jobs: jobManager, opts: opts}
}

func do(h http.Handler, method, target string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

type errorBody struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func decodeError(t *testing.T, rec *httptest.ResponseRecorder) errorBody {
	t.Helper()
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	var body errorBody
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode error body: %v", err)
	}
	return body
}

func TestHealth(t *testing.T) {
	h, db := newTestHandler(t)

	rec := do(h, http.MethodGet, "/api/health")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var body map[string]string
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body["status"] != "ok" {
		t.Errorf("body = %v, want status ok", body)
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	rec = do(h, http.MethodGet, "/api/health")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status with closed database = %d, want 503", rec.Code)
	}
	if got := decodeError(t, rec).Error.Code; got != "unavailable" {
		t.Errorf("error code = %q, want unavailable", got)
	}
}

func TestUnknownAPIPath(t *testing.T) {
	h, _ := newTestHandler(t)
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		rec := do(h, method, "/api/nope")
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s status = %d, want 404", method, rec.Code)
		}
		if got := decodeError(t, rec).Error.Code; got != "not_found" {
			t.Errorf("%s error code = %q, want not_found", method, got)
		}
	}
}

func TestFrontend(t *testing.T) {
	h, _ := newTestHandler(t)
	tests := []struct {
		name      string
		target    string
		wantCode  int
		wantBody  string
		wantCache string
	}{
		{"root serves the app", "/", 200, "<!doctype html><title>KageOS</title>", "no-cache"},
		{"client-side route serves the app", "/settings/security", 200, "<!doctype html><title>KageOS</title>", "no-cache"},
		{"directory serves the app, never a listing", "/assets/", 200, "<!doctype html><title>KageOS</title>", "no-cache"},
		{"hashed asset is cached for good", "/assets/index-abc12.js", 200, "console.log(1)", "public, max-age=31536000, immutable"},
		{"other files are revalidated", "/favicon.svg", 200, "<svg/>", "no-cache"},
		{"missing asset is not found", "/assets/index-gone.js", 404, "", ""},
		{"unclean path is redirected to its clean form", "/../../etc/passwd", http.StatusTemporaryRedirect, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := do(h, http.MethodGet, tt.target)
			if rec.Code != tt.wantCode {
				t.Fatalf("status = %d, want %d", rec.Code, tt.wantCode)
			}
			if tt.wantCode != http.StatusOK {
				return
			}
			body, _ := io.ReadAll(rec.Body)
			if string(body) != tt.wantBody {
				t.Errorf("body = %q, want %q", body, tt.wantBody)
			}
			if got := rec.Header().Get("Cache-Control"); got != tt.wantCache {
				t.Errorf("Cache-Control = %q, want %q", got, tt.wantCache)
			}
		})
	}
}

func TestFrontendRejectsWrites(t *testing.T) {
	h, _ := newTestHandler(t)
	rec := do(h, http.MethodPost, "/")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
	if got := rec.Header().Get("Allow"); got != "GET, HEAD" {
		t.Errorf("Allow = %q, want GET, HEAD", got)
	}
}

func TestSecurityHeaders(t *testing.T) {
	h, _ := newTestHandler(t)
	want := map[string]string{
		"Content-Security-Policy":    contentSecurityPolicy,
		"X-Content-Type-Options":     "nosniff",
		"Referrer-Policy":            "no-referrer",
		"Cross-Origin-Opener-Policy": "same-origin",
	}
	for _, target := range []string{"/", "/api/health", "/api/nope", "/missing.js"} {
		rec := do(h, http.MethodGet, target)
		for name, value := range want {
			if got := rec.Header().Get(name); got != value {
				t.Errorf("%s: %s = %q, want %q", target, name, got, value)
			}
		}
	}
}
