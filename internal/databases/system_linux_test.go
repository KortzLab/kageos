package databases

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/KortzLab/kageos/internal/packages"
)

func TestParse(t *testing.T) {
	rows, err := parse(MariaDB, "a\tb\nx\\ty\tline\\nbreak\n")
	if err != nil || len(rows) != 2 || rows[1][0] != "x\ty" || rows[1][1] != "line\nbreak" {
		t.Errorf("MariaDB rows = %q, %v", rows, err)
	}
	rows, err = parse(PostgreSQL, "a,b\n\"x,y\",\"say \"\"hi\"\"\"\n")
	if err != nil || len(rows) != 2 || rows[1][0] != "x,y" || rows[1][1] != `say "hi"` {
		t.Errorf("PostgreSQL rows = %q, %v", rows, err)
	}
}

// TestServers installs MariaDB and PostgreSQL and manages them for real.
// It changes the system, so it runs only with KAGEOS_DATABASES_TEST set,
// in the containers of scripts/test-distros.sh.
func TestServers(t *testing.T) {
	if os.Getenv("KAGEOS_DATABASES_TEST") == "" {
		t.Skip("installs database servers; run through scripts/test-distros.sh")
	}
	pm, err := packages.Detect()
	if err != nil {
		t.Fatal(err)
	}
	m := &Manager{Packages: pm, DumpDir: t.TempDir()}
	for _, kind := range []string{MariaDB, PostgreSQL} {
		t.Run(kind, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
			defer cancel()
			var out strings.Builder
			if err := m.Install(ctx, kind, &out); err != nil {
				t.Fatalf("install: %v\n%s", err, out.String())
			}
			st := m.Status(ctx, kind)
			if !st.Installed || !st.Running || st.Version == "" {
				t.Fatalf("status after install = %+v", st)
			}
			t.Logf("%s: %s", kind, st.Version)
			serverChecks(ctx, t, m, kind)
		})
	}
}

func serverChecks(ctx context.Context, t *testing.T, m *Manager, kind string) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	query := func(db, sql string, readOnly bool) (QueryResult, error) {
		return m.Query(ctx, kind, db, sql, readOnly)
	}
	must(m.CreateDatabase(ctx, kind, "shop"))
	must(m.CreateDatabase(ctx, kind, "other"))
	must(m.CreateUser(ctx, kind, "shop_app", `pa'ss\word "12;`, []string{"shop"}))
	if _, err := query("shop", "CREATE TABLE items (id int PRIMARY KEY, name varchar(50)); INSERT INTO items VALUES (1, 'tea, green'), (2, 'it''s')", false); err != nil {
		t.Fatal(err)
	}
	if _, err := query("other", "CREATE TABLE secret (v int); INSERT INTO secret VALUES (42)", false); err != nil {
		t.Fatal(err)
	}

	dbs, err := m.Databases(ctx, kind)
	must(err)
	if len(dbs) != 2 || dbs[0].Name != "other" || dbs[1].Name != "shop" {
		t.Errorf("databases = %+v", dbs)
	}
	users, err := m.Users(ctx, kind)
	must(err)
	if len(users) != 1 || users[0].Name != "shop_app" || len(users[0].Databases) != 1 || users[0].Databases[0] != "shop" {
		t.Errorf("users = %+v", users)
	}

	res, err := query("shop", "SELECT id, name FROM items ORDER BY id;", true)
	must(err)
	if len(res.Columns) != 2 || len(res.Rows) != 2 || res.Rows[0][1] != "tea, green" || res.Rows[1][1] != "it's" {
		t.Errorf("read-only select = %+v", res)
	}
	// Read-only mode refuses writes, a second statement, switching back to
	// the administrator, and other databases (MariaDB grants only one).
	for _, sql := range []string{
		"DELETE FROM items",
		"SELECT 1; DELETE FROM items",
		"SELECT 'a\\'; DELETE FROM items; --'",
		"RESET ROLE",
		"SET ROLE postgres",
		"CREATE TABLE x (v int)",
		"\\! touch /tmp/kageos-escaped",
	} {
		if _, err := query("shop", sql, true); err == nil && sql != "RESET ROLE" {
			t.Errorf("read-only %q ran", sql)
		}
	}
	// Not even in the administrator's mode, and not behind the refusal
	// either: psql gets every statement with a leading space.
	if _, err := query("shop", "\\! touch /tmp/kageos-escaped", false); err == nil {
		t.Error("a client command was accepted")
	}
	if _, err := sqlClient(ctx, kind, "shop", "\\! touch /tmp/kageos-escaped"); err == nil {
		t.Error("a client command reached the client")
	}
	if _, err := os.Stat("/tmp/kageos-escaped"); err == nil {
		t.Error("a client command ran a shell")
	}
	if kind == MariaDB {
		if _, err := query("shop", "SELECT v FROM other.secret", true); err == nil {
			t.Error("read-only query read another database")
		}
		if _, err := query("shop", "SELECT authentication_string FROM mysql.user", true); err == nil {
			t.Error("read-only query read password hashes")
		}
	} else {
		if _, err := query("shop", "SELECT pg_read_file('/etc/passwd')", true); err == nil {
			t.Error("read-only query read a server file")
		}
		if _, err := query("shop", "COPY (SELECT 1) TO PROGRAM 'touch /tmp/kageos-escaped'", true); err == nil {
			t.Error("read-only query ran a program")
		}
		// Switching role inside one statement, then reading as the
		// administrator, fails because the login is not one.
		if _, err := query("shop", "SELECT set_config('role', 'postgres', false), query_to_xml('SELECT pg_read_file(''/etc/passwd'')', true, false, '')", true); err == nil {
			t.Error("read-only query switched to the administrator")
		}
		if _, err := query("shop", "SELECT rolpassword FROM pg_authid", true); err == nil {
			t.Error("read-only query read password hashes")
		}
	}
	res, err = query("shop", "SELECT count(*) FROM items", true)
	must(err)
	if res.Rows[0][0] != "2" {
		t.Errorf("rows after refused writes = %v", res.Rows)
	}

	must(m.SetPassword(ctx, kind, "shop_app", "another password"))
	var out strings.Builder
	path, err := m.Dump(ctx, kind, "shop", &out)
	if err != nil {
		t.Fatalf("dump: %v\n%s", err, out.String())
	}
	if _, err := query("shop", "DELETE FROM items", false); err != nil {
		t.Fatal(err)
	}
	dumps, err := m.Dumps()
	must(err)
	if len(dumps) == 0 || !strings.HasSuffix(path, dumps[0]) {
		t.Fatalf("dumps = %v, want %s", dumps, path)
	}
	var name string
	for _, d := range dumps {
		if strings.HasPrefix(d, kind+"-shop-") {
			name = d
		}
	}
	if err := m.Restore(ctx, name, &out); err != nil {
		t.Fatalf("restore: %v\n%s", err, out.String())
	}
	res, err = query("shop", "SELECT count(*) FROM items", true)
	must(err)
	if res.Rows[0][0] != "2" {
		t.Errorf("rows after restore = %v", res.Rows)
	}
	if err := m.Restore(ctx, "../../etc/passwd", &out); err == nil {
		t.Error("restored from outside the dump folder")
	}

	must(m.DropUser(ctx, kind, "shop_app"))
	must(m.DropDatabase(ctx, kind, "shop"))
	must(m.DropDatabase(ctx, kind, "other"))
	if err := m.DropDatabase(ctx, kind, "mysql"); !errors.Is(err, ErrSystem) {
		t.Errorf("dropping a system database = %v", err)
	}
	dbs, err = m.Databases(ctx, kind)
	must(err)
	users, err = m.Users(ctx, kind)
	must(err)
	if len(dbs) != 0 || len(users) != 0 {
		t.Errorf("left over: %+v %+v", dbs, users)
	}
}
