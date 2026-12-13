package sites

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/KortzLab/kageos/internal/store"
)

type fakeNginx struct {
	refuse  bool
	reloads int
}

func (f *fakeNginx) Test(context.Context) error {
	if f.refuse {
		return errors.New(`nginx: [emerg] unknown directive "oops"`)
	}
	return nil
}
func (f *fakeNginx) Reload(context.Context) error { f.reloads++; return nil }
func (f *fakeNginx) PHPSocket() (string, error)   { return "/run/php/php8.4-fpm.sock", nil }

func newManager(t *testing.T) (*Manager, *fakeNginx) {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := store.Migrate(ctx, db, store.Schema); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	nginx := &fakeNginx{}
	m := &Manager{
		DB: db, Nginx: nginx, Now: func() time.Time { return time.Unix(1_800_000_000, 0) },
		Paths: Paths{NginxDir: filepath.Join(dir, "conf.d"), Webroot: filepath.Join(dir, "webroot"), Certs: filepath.Join(dir, "certs")},
	}
	if err := m.Prepare(); err != nil {
		t.Fatal(err)
	}
	return m, nginx
}

func TestNormalize(t *testing.T) {
	good := []struct{ in, target Site }{
		{Site{Domain: "App.Example.com", Kind: Proxy, Target: "8080"}, Site{Domain: "app.example.com", Kind: Proxy, Target: "http://127.0.0.1:8080"}},
		{Site{Domain: "example.com", Kind: Proxy, Target: "https://10.0.0.5:8443/"}, Site{Domain: "example.com", Kind: Proxy, Target: "https://10.0.0.5:8443"}},
		{Site{Domain: "www.example.org", Kind: Static, Target: "/var/www/example"}, Site{Domain: "www.example.org", Kind: Static, Target: "/var/www/example"}},
	}
	for _, g := range good {
		got, err := Normalize(g.in)
		if err != nil || got.Domain != g.target.Domain || got.Target != g.target.Target {
			t.Errorf("Normalize(%+v) = %+v, %v", g.in, got, err)
		}
	}
	bad := []Site{
		{Domain: "localhost", Kind: Proxy, Target: "80"},
		{Domain: "example.com; include /etc/passwd", Kind: Proxy, Target: "80"},
		{Domain: "example.com", Kind: Proxy, Target: "70000"},
		{Domain: "example.com", Kind: Proxy, Target: "http://127.0.0.1:80; return 200"},
		{Domain: "example.com", Kind: Proxy, Target: "http://user:pass@127.0.0.1:80"}, //nolint:gosec // a refused example, not a credential
		{Domain: "example.com", Kind: Proxy, Target: "file:///etc/passwd"},
		{Domain: "example.com", Kind: Static, Target: "/var/www/x;}"},
		{Domain: "example.com", Kind: Static, Target: "/var/www/../../etc"},
		{Domain: "example.com", Kind: Static, Target: "relative/path"},
		{Domain: "example.com", Kind: Static, Target: "/"},
		{Domain: "example.com", Kind: "redirect", Target: "/x"},
	}
	for _, b := range bad {
		var inv *InvalidError
		if _, err := Normalize(b); !errors.As(err, &inv) {
			t.Errorf("Normalize(%+v) accepted it", b)
		}
	}
}

func TestSaveRenderAndRollback(t *testing.T) {
	m, nginx := newManager(t)
	ctx := context.Background()
	if _, err := m.Save(ctx, Site{Domain: "app.example.com", Kind: Proxy, Target: "3000"}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Save(ctx, Site{Domain: "app.example.com", Kind: Proxy, Target: "3000"}, true); !errors.Is(err, ErrExists) {
		t.Errorf("creating twice: %v", err)
	}
	conf, err := os.ReadFile(m.confPath("app.example.com"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"server_name app.example.com;", "proxy_pass http://127.0.0.1:3000;", "acme-challenge", "Managed by KageOS"} {
		if !strings.Contains(string(conf), want) {
			t.Errorf("config lacks %q:\n%s", want, conf)
		}
	}
	if strings.Contains(string(conf), "443") {
		t.Error("a site without a certificate listens on 443")
	}

	// A change nginx refuses leaves the previous file and record in place.
	nginx.refuse = true
	var inv *InvalidError
	if _, err := m.Save(ctx, Site{Domain: "app.example.com", Kind: Proxy, Target: "4000"}, false); !errors.As(err, &inv) || !strings.Contains(err.Error(), "unknown directive") {
		t.Errorf("refused change: %v", err)
	}
	after, _ := os.ReadFile(m.confPath("app.example.com"))
	if string(after) != string(conf) {
		t.Error("the previous configuration was not put back")
	}
	if s, _ := m.Get(ctx, "app.example.com"); s.Target != "http://127.0.0.1:3000" {
		t.Errorf("record changed after a refused change: %+v", s)
	}
	if _, err := m.Save(ctx, Site{Domain: "new.example.com", Kind: Static, Target: "/srv/new"}, true); err == nil {
		t.Error("a refused new site was created")
	}
	if _, err := os.Stat(m.confPath("new.example.com")); !errors.Is(err, os.ErrNotExist) {
		t.Error("a refused new site's file was left behind")
	}
	nginx.refuse = false

	// With a certificate, port 80 redirects and 443 serves.
	site, _ := m.Get(ctx, "app.example.com")
	site.TLS = true
	tlsConf, err := m.render(site)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"listen 443 ssl http2;", "return 301 https://$host$request_uri;", "ssl_certificate " + filepath.Join(m.Paths.Certs, "app.example.com", "fullchain.pem")} {
		if !strings.Contains(string(tlsConf), want) {
			t.Errorf("TLS config lacks %q", want)
		}
	}
	php, err := m.render(Site{Domain: "blog.example.com", Kind: PHP, Target: "/var/www/blog"})
	if err != nil || !strings.Contains(string(php), "fastcgi_pass unix:/run/php/php8.4-fpm.sock;") {
		t.Errorf("PHP config: %v\n%s", err, php)
	}

	if err := m.Delete(ctx, "app.example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(m.confPath("app.example.com")); !errors.Is(err, os.ErrNotExist) {
		t.Error("the deleted site's file is still there")
	}
	if list, _ := m.List(ctx); len(list) != 0 {
		t.Errorf("List() after delete = %+v", list)
	}
	if nginx.reloads < 2 {
		t.Errorf("nginx reloaded %d times", nginx.reloads)
	}
}

func TestPrepareAddsInclude(t *testing.T) {
	dir := t.TempDir()
	conf := filepath.Join(dir, "nginx.conf")
	original := "events {}\nhttp {\n    server { listen 80; }\n}\n"
	if err := os.WriteFile(conf, []byte(original), 0o644); err != nil { //nolint:gosec // a test nginx.conf
		t.Fatal(err)
	}
	m := &Manager{Paths: Paths{NginxDir: filepath.Join(dir, "conf.d"), Webroot: filepath.Join(dir, "w"), Certs: filepath.Join(dir, "c")}}
	for range 2 {
		if err := m.Prepare(); err != nil {
			t.Fatal(err)
		}
	}
	data, _ := os.ReadFile(conf) //nolint:gosec // the test's own file
	if strings.Count(string(data), "conf.d/*.conf") != 1 {
		t.Errorf("nginx.conf = %s", data)
	}
	if backup, _ := os.ReadFile(conf + ".kageos-backup"); string(backup) != original { //nolint:gosec // as above
		t.Error("no copy of the original nginx.conf")
	}
}
