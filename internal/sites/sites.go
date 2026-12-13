// Package sites serves websites through nginx: reverse proxies to local
// ports, static folders and PHP sites, with certificates from Let's
// Encrypt. KageOS writes one nginx file per site, checks the whole
// configuration with nginx -t before reloading, and puts the previous file
// back if nginx refuses the new one.
package sites

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"text/template"
	"time"
)

// Kinds of site.
const (
	Proxy  = "proxy"
	Static = "static"
	PHP    = "php"
)

// Errors.
var (
	ErrNotFound = errors.New("no such site")
	ErrExists   = errors.New("a site with this domain already exists")
)

// InvalidError is a site setting that cannot be used.
type InvalidError struct{ Field, Message string }

func (e *InvalidError) Error() string { return e.Message }

// Site is one website.
type Site struct {
	Domain string `json:"domain"`
	Kind   string `json:"kind"`
	// Target is the upstream URL of a proxy, or the folder of a static or
	// PHP site.
	Target    string    `json:"target"`
	TLS       bool      `json:"tls"`
	TLSError  string    `json:"tls_error"`
	CreatedAt time.Time `json:"created_at"`
}

var (
	domainPattern = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{0,61}[a-z0-9]$`)
	// Folders go into nginx's configuration, so they may not hold anything
	// nginx reads as syntax.
	folderPattern = regexp.MustCompile(`^/[A-Za-z0-9._/@+-]*$`)
	hostPattern   = regexp.MustCompile(`^([a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?\.)*[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$|^\[[0-9a-fA-F:]+\]$`)
)

// Normalize checks a site and puts its fields into the form KageOS keeps:
// a lower-case domain, and a proxy target as http://127.0.0.1:<port> when
// only a port is given.
func Normalize(s Site) (Site, error) {
	s.Domain = strings.ToLower(strings.TrimSpace(s.Domain))
	s.Target = strings.TrimSpace(s.Target)
	if !domainPattern.MatchString(s.Domain) || len(s.Domain) > 253 {
		return s, &InvalidError{"domain", "Give a domain name such as example.com or app.example.com."}
	}
	switch s.Kind {
	case Proxy:
		if port, err := strconv.Atoi(s.Target); err == nil {
			if port < 1 || port > 65535 {
				return s, &InvalidError{"target", "Give a port from 1 to 65535."}
			}
			s.Target = "http://127.0.0.1:" + strconv.Itoa(port)
		}
		u, err := url.Parse(s.Target)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || !hostPattern.MatchString(u.Hostname()) ||
			u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
			return s, &InvalidError{"target", "Give a local port such as 8080, or an address such as http://127.0.0.1:8080."}
		}
		if p := u.Port(); p != "" {
			if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
				return s, &InvalidError{"target", "Give a port from 1 to 65535."}
			}
		}
		s.Target = u.Scheme + "://" + u.Host
	case Static, PHP:
		if !folderPattern.MatchString(s.Target) || filepath.Clean(s.Target) != s.Target || s.Target == "/" {
			return s, &InvalidError{"target", "Give the full path of a folder, such as /var/www/example, using letters, digits and . _ - @ + only."}
		}
	default:
		return s, &InvalidError{"kind", "Choose a reverse proxy, static files or PHP."}
	}
	return s, nil
}

// Paths are where the site machinery keeps its files.
type Paths struct {
	// NginxDir is where the site files go, such as /etc/nginx/conf.d.
	NginxDir string
	// Webroot holds the files Let's Encrypt fetches to check a domain.
	Webroot string
	// Certs holds each domain's certificate in a folder of its own.
	Certs string
}

// DefaultPaths are the paths on a server. The webroot must be readable by
// nginx's unprivileged user, so it is not under KageOS's root-only data
// directory; certificates are under /etc/ssl so sites keep working if
// KageOS is uninstalled.
var DefaultPaths = Paths{
	NginxDir: "/etc/nginx/conf.d",
	Webroot:  "/var/lib/kageos-webroot",
	Certs:    "/etc/ssl/kageos",
}

// Manager keeps sites in the database and in nginx.
type Manager struct {
	DB    *sql.DB
	Paths Paths
	Now   func() time.Time
	// Nginx runs nginx's checks and reloads; tests replace it.
	Nginx Nginx
}

// Nginx is what the manager needs from nginx.
type Nginx interface {
	// Test checks the whole configuration, as nginx -t does.
	Test(ctx context.Context) error
	// Reload makes nginx read its configuration, starting it if stopped.
	Reload(ctx context.Context) error
	// PHPSocket returns the PHP-FPM socket, or an error saying how to get one.
	PHPSocket() (string, error)
}

// List returns every site, by domain.
func (m *Manager) List(ctx context.Context) ([]Site, error) {
	rows, err := m.DB.QueryContext(ctx, "SELECT domain, kind, target, tls, tls_error, created_at FROM sites ORDER BY domain")
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // rows.Err is checked below
	list := []Site{}
	for rows.Next() {
		var s Site
		var created int64
		if err := rows.Scan(&s.Domain, &s.Kind, &s.Target, &s.TLS, &s.TLSError, &created); err != nil {
			return nil, err
		}
		s.CreatedAt = time.Unix(created, 0)
		list = append(list, s)
	}
	return list, rows.Err()
}

// Get returns one site.
func (m *Manager) Get(ctx context.Context, domain string) (Site, error) {
	var s Site
	var created int64
	err := m.DB.QueryRowContext(ctx, "SELECT domain, kind, target, tls, tls_error, created_at FROM sites WHERE domain = ?", domain).
		Scan(&s.Domain, &s.Kind, &s.Target, &s.TLS, &s.TLSError, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return Site{}, ErrNotFound
	}
	s.CreatedAt = time.Unix(created, 0)
	return s, err
}

// Save creates or changes a site and puts it into nginx. With create, an
// existing site of the same domain is an error. If nginx refuses the new
// configuration, nothing changes.
func (m *Manager) Save(ctx context.Context, s Site, create bool) (Site, error) {
	s, err := Normalize(s)
	if err != nil {
		return Site{}, err
	}
	old, err := m.Get(ctx, s.Domain)
	switch {
	case err == nil && create:
		return Site{}, ErrExists
	case errors.Is(err, ErrNotFound) && !create:
		return Site{}, ErrNotFound
	case err != nil && !errors.Is(err, ErrNotFound):
		return Site{}, err
	}
	if create {
		s.CreatedAt = m.Now()
	} else {
		s.CreatedAt, s.TLS, s.TLSError = old.CreatedAt, old.TLS, old.TLSError
	}
	if err := m.apply(ctx, s); err != nil {
		return Site{}, err
	}
	_, err = m.DB.ExecContext(ctx, `
		INSERT INTO sites (domain, kind, target, tls, tls_error, created_at) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (domain) DO UPDATE SET kind = excluded.kind, target = excluded.target`,
		s.Domain, s.Kind, s.Target, s.TLS, s.TLSError, s.CreatedAt.Unix())
	return s, err
}

// Delete takes a site out of nginx and forgets it. Its certificate files
// are removed; its content folder is not touched.
func (m *Manager) Delete(ctx context.Context, domain string) error {
	if _, err := m.Get(ctx, domain); err != nil {
		return err
	}
	if err := m.replace(ctx, m.confPath(domain), nil); err != nil {
		return err
	}
	if _, err := m.DB.ExecContext(ctx, "DELETE FROM sites WHERE domain = ?", domain); err != nil {
		return err
	}
	return os.RemoveAll(filepath.Join(m.Paths.Certs, domain))
}

func (m *Manager) confPath(domain string) string {
	return filepath.Join(m.Paths.NginxDir, "kageos-"+domain+".conf")
}

// certFiles returns where a domain's certificate and key are kept.
func (m *Manager) certFiles(domain string) (cert, key string) {
	dir := filepath.Join(m.Paths.Certs, domain)
	return filepath.Join(dir, "fullchain.pem"), filepath.Join(dir, "key.pem")
}

// apply renders a site's nginx file and puts it in place.
func (m *Manager) apply(ctx context.Context, s Site) error {
	conf, err := m.render(s)
	if err != nil {
		return err
	}
	return m.replace(ctx, m.confPath(s.Domain), conf)
}

// replace writes content to path (removes it if content is nil), checks
// nginx's configuration and reloads it. If the check fails, the previous
// file is put back and nginx's message returned.
func (m *Manager) replace(ctx context.Context, path string, content []byte) error {
	previous, readErr := os.ReadFile(path) //nolint:gosec // a site file KageOS names
	hadPrevious := readErr == nil
	restore := func() {
		if hadPrevious {
			_ = os.WriteFile(path, previous, 0o644) //nolint:gosec // nginx files are world-readable
		} else {
			_ = os.Remove(path)
		}
	}
	if content == nil {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	} else {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil { //nolint:gosec // nginx's folder is world-readable
			return err
		}
		if err := os.WriteFile(path, content, 0o644); err != nil { //nolint:gosec // as above
			return err
		}
	}
	if err := m.Nginx.Test(ctx); err != nil {
		restore()
		return &InvalidError{"nginx", "nginx refused the configuration, so nothing changed: " + err.Error()}
	}
	if err := m.Nginx.Reload(ctx); err != nil {
		restore()
		return err
	}
	return nil
}

var confTemplate = template.Must(template.New("site").Parse(`# Managed by KageOS for {{.Domain}}. Changes made here are overwritten;
# change the site in the KageOS Sites app.
server {
    listen 80;
    listen [::]:80;
    server_name {{.Domain}};

    # Let's Encrypt checks the domain through this folder.
    location ^~ /.well-known/acme-challenge/ {
        root {{.Webroot}};
        default_type text/plain;
    }
{{if .TLS}}
    location / {
        return 301 https://$host$request_uri;
    }
}

server {
    listen 443 ssl http2;
    listen [::]:443 ssl http2;
    server_name {{.Domain}};

    ssl_certificate {{.Cert}};
    ssl_certificate_key {{.Key}};
    ssl_protocols TLSv1.2 TLSv1.3;
    ssl_session_cache shared:kageos:10m;
    add_header Strict-Transport-Security "max-age=31536000" always;
{{end}}
{{.Body}}}
`))

var proxyBody = `
    client_max_body_size 100m;

    location / {
        proxy_pass {{.Target}};
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        # WebSocket connections are passed through.
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection $http_connection;
        proxy_read_timeout 300s;
    }
`

var staticBody = `
    root {{.Target}};
    index index.html index.htm;

    location / {
        try_files $uri $uri/ =404;
    }
`

var phpBody = `
    root {{.Target}};
    index index.php index.html;
    client_max_body_size 100m;

    location / {
        try_files $uri $uri/ /index.php?$args;
    }

    location ~ \.php$ {
        try_files $uri =404;
        include fastcgi_params;
        fastcgi_param SCRIPT_FILENAME $document_root$fastcgi_script_name;
        fastcgi_pass unix:{{.Socket}};
    }
`

func (m *Manager) render(s Site) ([]byte, error) {
	body := map[string]string{Proxy: proxyBody, Static: staticBody, PHP: phpBody}[s.Kind]
	socket := ""
	if s.Kind == PHP {
		var err error
		if socket, err = m.Nginx.PHPSocket(); err != nil {
			return nil, &InvalidError{"kind", err.Error()}
		}
	}
	var b bytes.Buffer
	if err := template.Must(template.New("body").Parse(body)).Execute(&b, map[string]string{"Target": s.Target, "Socket": socket}); err != nil {
		return nil, err
	}
	cert, key := m.certFiles(s.Domain)
	var out bytes.Buffer
	err := confTemplate.Execute(&out, map[string]any{
		"Domain": s.Domain, "Webroot": m.Paths.Webroot, "TLS": s.TLS, "Cert": cert, "Key": key, "Body": b.String(),
	})
	return out.Bytes(), err
}

// SystemNginx runs the nginx installed on this server.
type SystemNginx struct{}

// Test runs nginx -t and returns its complaint.
func (SystemNginx) Test(ctx context.Context) error {
	out, err := exec.CommandContext(ctx, "nginx", "-t").CombinedOutput()
	if err != nil {
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		for _, l := range lines {
			if strings.Contains(l, "[emerg]") || strings.Contains(l, "[error]") {
				return errors.New(strings.TrimSpace(l))
			}
		}
		return fmt.Errorf("nginx -t: %w", err)
	}
	return nil
}

// Reload reloads nginx, or starts it if it is not running.
func (SystemNginx) Reload(ctx context.Context) error {
	if err := exec.CommandContext(ctx, "systemctl", "is-active", "--quiet", "nginx").Run(); err != nil {
		return exec.CommandContext(ctx, "systemctl", "enable", "--now", "nginx").Run()
	}
	return exec.CommandContext(ctx, "systemctl", "reload", "nginx").Run()
}

// PHPSocket finds the PHP-FPM socket, which each distribution puts in a
// place of its own.
func (SystemNginx) PHPSocket() (string, error) {
	for _, pattern := range []string{"/run/php/php*-fpm.sock", "/run/php-fpm/www.sock", "/run/php-fpm/php-fpm.sock", "/var/run/php-fpm/www.sock"} {
		if matches, _ := filepath.Glob(pattern); len(matches) > 0 {
			return matches[len(matches)-1], nil
		}
	}
	return "", errors.New("PHP-FPM is not running; install php-fpm and start it, then try again")
}
