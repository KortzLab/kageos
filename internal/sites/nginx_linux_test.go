package sites

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/KortzLab/kageos/internal/store"
)

// get fetches url from nginx on this machine, as host.
func get(t *testing.T, url, host string) (int, string) {
	t.Helper()
	client := &http.Client{
		Timeout: 10 * time.Second,
		// Redirects are checked, not followed.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true, ServerName: host}, //nolint:gosec // a test certificate from Pebble
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				_, port, _ := net.SplitHostPort(addr)
				return (&net.Dialer{}).DialContext(ctx, network, "127.0.0.1:"+port)
			},
		},
	}
	req, _ := http.NewRequest(http.MethodGet, url, nil)
	req.Host = host
	resp, err := client.Do(req)
	if err != nil {
		// Not yet listening, for example while nginx reloads.
		return 0, err.Error()
	}
	defer resp.Body.Close() //nolint:errcheck // test
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

// eventually fetches url until check accepts the answer: nginx takes a
// moment after a reload before its new workers answer.
func eventually(t *testing.T, url, host string, check func(int, string) bool) (int, string) {
	t.Helper()
	var code int
	var body string
	for range 50 {
		code, body = get(t, url, host)
		if check(code, body) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	return code, body
}

// TestNginxAndACME runs the real nginx and gets a certificate from a
// Pebble ACME server. It changes nginx's configuration, so it runs only in
// a throwaway container started by scripts/test-distros.sh, which sets
// KAGEOS_ACME_TEST to Pebble's directory URL.
func TestNginxAndACME(t *testing.T) {
	directory := os.Getenv("KAGEOS_ACME_TEST")
	if directory == "" {
		t.Skip("changes nginx; run through scripts/test-distros.sh")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(ctx, db, store.Schema); err != nil {
		t.Fatal(err)
	}
	data := t.TempDir()
	// The real paths, so nginx's unprivileged user meets the same
	// permissions as on a server.
	m := &Manager{DB: db, Now: time.Now, Nginx: SystemNginx{}, Paths: DefaultPaths}
	if err := m.Prepare(); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll("/srv/site", 0o755); err != nil { //nolint:gosec // served by nginx
		t.Fatal(err)
	}
	if err := os.WriteFile("/srv/site/index.html", []byte("hello from kageos\n"), 0o644); err != nil { //nolint:gosec // as above
		t.Fatal(err)
	}

	const domain = "site.kageos.test"
	if _, err := m.Save(ctx, Site{Domain: domain, Kind: Static, Target: "/srv/site"}, true); err != nil {
		t.Fatal(err)
	}
	served := func(code int, body string) bool { return code == 200 && strings.Contains(body, "hello from kageos") }
	if code, body := eventually(t, "http://"+domain+"/", domain, served); !served(code, body) {
		t.Fatalf("site over HTTP = %d %q", code, body)
	}
	challenge := filepath.Join(m.Paths.Webroot, ".well-known", "acme-challenge", "probe")
	if err := os.WriteFile(challenge, []byte("probe"), 0o644); err != nil { //nolint:gosec // as above
		t.Fatal(err)
	}
	if code, body := get(t, "http://"+domain+"/.well-known/acme-challenge/probe", domain); code != 200 || body != "probe" {
		t.Fatalf("challenge file = %d %q", code, body)
	}

	var out strings.Builder
	if err := m.Issue(ctx, domain, ACME{DirectoryURL: directory, AccountDir: filepath.Join(data, "acme")}, &out); err != nil {
		t.Fatalf("Issue() error = %v\n%s", err, out.String())
	}
	if code, body := eventually(t, "https://"+domain+"/", domain, served); !served(code, body) {
		t.Fatalf("site over HTTPS = %d %q", code, body)
	}
	redirects := func(code int, _ string) bool { return code == http.StatusMovedPermanently }
	if code, _ := eventually(t, "http://"+domain+"/", domain, redirects); code != http.StatusMovedPermanently {
		t.Errorf("HTTP after the certificate = %d, want a redirect", code)
	}
	expiry, err := m.Expiry(domain)
	if err != nil || !expiry.After(time.Now()) {
		t.Errorf("Expiry() = %v, %v", expiry, err)
	}
	t.Logf("certificate issued, expires %s", expiry.Format(time.DateOnly))

	if err := m.Delete(ctx, domain); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(m.confPath(domain)); !os.IsNotExist(err) {
		t.Error("the site's nginx file is still there")
	}
}
