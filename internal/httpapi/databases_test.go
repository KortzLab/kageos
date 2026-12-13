package httpapi

import (
	"context"
	"io"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/KortzLab/kageos/internal/databases"
)

type fakeDatabases struct {
	mu      sync.Mutex
	queries []string
}

func (f *fakeDatabases) Status(_ context.Context, kind string) databases.Status {
	return databases.Status{Kind: kind, Installed: kind == databases.PostgreSQL, Running: kind == databases.PostgreSQL, Version: "psql (PostgreSQL) 17.2"}
}
func (f *fakeDatabases) Install(context.Context, string, io.Writer) error { return nil }
func (f *fakeDatabases) Databases(context.Context, string) ([]databases.Database, error) {
	return []databases.Database{{Name: "shop", Size: 8 << 20}}, nil
}
func (f *fakeDatabases) CreateDatabase(_ context.Context, _, name string) error {
	return databases.CheckName("name", name)
}
func (f *fakeDatabases) DropDatabase(context.Context, string, string) error { return nil }
func (f *fakeDatabases) Users(context.Context, string) ([]databases.User, error) {
	return []databases.User{}, nil
}
func (f *fakeDatabases) CreateUser(context.Context, string, string, string, []string) error {
	return nil
}
func (f *fakeDatabases) SetPassword(context.Context, string, string, string) error { return nil }
func (f *fakeDatabases) DropUser(context.Context, string, string) error            { return nil }
func (f *fakeDatabases) Query(_ context.Context, _, _, statement string, readOnly bool) (databases.QueryResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries = append(f.queries, map[bool]string{true: "read ", false: "write "}[readOnly]+statement)
	return databases.QueryResult{Columns: []string{"n"}, Rows: [][]string{{"1"}}}, nil
}
func (f *fakeDatabases) Dump(context.Context, string, string, io.Writer) (string, error) {
	return "", nil
}
func (f *fakeDatabases) Dumps() ([]string, error) {
	return []string{"postgresql-shop-20261213-100000.sql.gz"}, nil
}
func (f *fakeDatabases) DumpPath(name string) (string, error) {
	if name != "postgresql-shop-20261213-100000.sql.gz" {
		return "", &databases.InvalidError{Field: "dump", Message: "Choose one of the listed dumps."}
	}
	return "/nonexistent/" + name, nil
}
func (f *fakeDatabases) Restore(context.Context, string, io.Writer) error { return nil }

func TestDatabases(t *testing.T) {
	fake := &fakeDatabases{}
	srv := newTestServer(t).with(func(o *Options) { o.Databases = fake })
	token, err := srv.auth.PrepareSetup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	admin := &session{t: t, h: srv.h, ip: "192.0.2.10"}
	result := runSetup(t, admin, token, srv.clock.now())
	// Viewers see no database contents unless given read access.
	if rec := enrol(t, srv, admin, "una", "viewer", nil).send(http.MethodGet, "/api/databases", nil); rec.Code != http.StatusForbidden {
		t.Errorf("default viewer = %d", rec.Code)
	}
	viewer := enrol(t, srv, admin, "vic", "viewer", map[string]string{"databases": "read"})
	operator := enrol(t, srv, admin, "olga", "operator", map[string]string{"terminal": "none"})

	status := decode[map[string]any](t, viewer.send(http.MethodGet, "/api/databases", nil))
	if servers, _ := status["servers"].([]any); len(servers) != 4 {
		t.Errorf("servers = %v", status["servers"])
	}
	// Dumps hold all the data, so only those who may change databases see them.
	if dumps, _ := status["dumps"].([]any); len(dumps) != 0 {
		t.Errorf("viewer sees dumps %v", dumps)
	}
	if dumps, _ := decode[map[string]any](t, admin.send(http.MethodGet, "/api/databases", nil))["dumps"].([]any); len(dumps) != 1 {
		t.Errorf("admin's dumps = %v", dumps)
	}
	if rec := viewer.send(http.MethodGet, "/api/databases/oracle/databases", nil); rec.Code != http.StatusNotFound {
		t.Errorf("unknown kind = %d", rec.Code)
	}

	query := func(s *session, readOnly bool) int {
		return s.send(http.MethodPost, "/api/databases/postgresql/query", map[string]any{"database": "shop", "sql": "SELECT 1", "read_only": readOnly}).Code
	}
	if code := query(viewer, true); code != http.StatusOK {
		t.Errorf("viewer's read-only query = %d", code)
	}
	if code := query(viewer, false); code != http.StatusForbidden {
		t.Errorf("viewer's statement = %d", code)
	}
	// Statements run as the server's administrator, so they need terminal
	// access and a confirmation too.
	if code := query(operator, false); code != http.StatusForbidden {
		t.Errorf("operator without terminal access = %d", code)
	}
	rec := admin.send(http.MethodPost, "/api/databases/postgresql/query", map[string]any{"database": "shop", "sql": "DELETE FROM items", "read_only": false})
	if rec.Code != http.StatusForbidden || decode[map[string]errorDetail](t, rec)["error"].Code != "confirmation_required" {
		t.Errorf("unconfirmed statement = %d %s", rec.Code, rec.Body)
	}
	for _, path := range []string{"/api/databases/postgresql/databases/shop", "/api/databases/postgresql/users/shop_app"} {
		if rec := admin.send(http.MethodDelete, path, nil); rec.Code != http.StatusForbidden {
			t.Errorf("unconfirmed DELETE %s = %d", path, rec.Code)
		}
	}
	if rec := admin.send(http.MethodPost, "/api/databases/postgresql/databases", map[string]string{"name": "pg_x"}); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("system name = %d", rec.Code)
	}
	if rec := admin.send(http.MethodPost, "/api/database-dumps/..%2f..%2fetc%2fpasswd/restore", nil); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("restore outside the dump folder = %d", rec.Code)
	}

	srv.clock.t = srv.clock.t.Add(30 * time.Second)
	admin.send(http.MethodPost, "/api/auth/confirm", map[string]string{"password": "correct horse battery", "code": totpCode(t, result.secret, srv.clock.now())})
	if code := query(admin, false); code != http.StatusOK {
		t.Errorf("confirmed statement = %d", code)
	}
	if rec := admin.send(http.MethodDelete, "/api/databases/postgresql/databases/shop", nil); rec.Code != http.StatusNoContent {
		t.Errorf("confirmed drop = %d %s", rec.Code, rec.Body)
	}
	fake.mu.Lock()
	queries := slices.Clone(fake.queries)
	fake.mu.Unlock()
	if !slices.Equal(queries, []string{"read SELECT 1", "write SELECT 1"}) {
		t.Errorf("queries = %q", queries)
	}

	var actions []string
	for _, e := range decode[[]auditEntry](t, admin.send(http.MethodGet, "/api/audit?module=databases", nil)) {
		actions = append(actions, e.Actor+" "+e.Action+" "+e.Result)
	}
	for _, want := range []string{"vic query ok", "admin run statement denied", "admin run statement ok", "admin delete database ok"} {
		if !slices.Contains(actions, want) {
			t.Errorf("audit lacks %q: %q", want, actions)
		}
	}
}
