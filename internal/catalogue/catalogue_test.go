package catalogue

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const doc = `{"version": 1, "apps": [
  {"id": "wordpress", "name": "WordPress", "compose": "apps/wordpress/compose.yaml",
   "port": {"variable": "PORT", "default": 8080, "label": "Web port"},
   "variables": [{"name": "DB_PASSWORD", "label": "Database password", "generate": "password"},
                 {"name": "TZ", "label": "Time zone", "default": "UTC"}]},
  {"id": "evil", "name": "Evil", "compose": "../../etc/passwd", "port": {"variable": "PORT", "default": 1, "label": "x"}},
  {"id": "Bad", "name": "Bad", "compose": "apps/bad/compose.yaml", "port": {"variable": "PORT", "default": 1, "label": "x"}}
]}`

func server(t *testing.T) *Catalogue {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/catalogue.json":
			_, _ = w.Write([]byte(doc))
		case "/apps/wordpress/compose.yaml":
			_, _ = w.Write([]byte("services:\n  wordpress:\n    image: wordpress:7.2-apache\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return &Catalogue{URL: srv.URL}
}

func TestApps(t *testing.T) {
	c := server(t)
	apps, err := c.Apps(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(apps) != 1 || apps[0].ID != "wordpress" {
		t.Fatalf("Apps() = %+v; malformed entries must be left out", apps)
	}
	app, yaml, err := c.App(context.Background(), "wordpress")
	if err != nil || app.Name != "WordPress" || !strings.Contains(yaml, "wordpress:7.2-apache") {
		t.Errorf("App() = %+v, %q, %v", app, yaml, err)
	}
	if _, _, err := c.App(context.Background(), "evil"); !errors.Is(err, ErrNotFound) {
		t.Errorf("App(evil) error = %v", err)
	}
}

func TestEnv(t *testing.T) {
	apps, _ := server(t).Apps(context.Background())
	env, err := Env(apps[0], 9000, map[string]string{"TZ": "Europe/Berlin"})
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(env), "\n")
	if len(lines) != 3 || lines[0] != "PORT=9000" || lines[2] != "TZ=Europe/Berlin" {
		t.Fatalf("Env() = %q", env)
	}
	password := strings.TrimPrefix(lines[1], "DB_PASSWORD=")
	if len(password) != 24 {
		t.Errorf("generated password %q", password)
	}
	other, _ := Env(apps[0], 9000, nil)
	if strings.Contains(other, password) {
		t.Error("two installs got the same generated password")
	}
	if _, err := Env(apps[0], 9000, map[string]string{"TZ": "UTC\nEVIL=1"}); err == nil {
		t.Error("a value with a line break was accepted")
	}
	if _, err := Env(apps[0], 70000, nil); err == nil {
		t.Error("an out-of-range port was accepted")
	}
	if s := generate("secret"); len(s) < 40 {
		t.Errorf("secret %q is short", s)
	}
}
