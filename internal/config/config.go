// Package config loads the kaged configuration from a TOML file and
// KAGEOS_* environment variables.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"
)

// DefaultPath is where the installer writes the configuration file.
const DefaultPath = "/etc/kageos/kageos.toml"

// Config is the daemon configuration.
type Config struct {
	// Listen is the TCP address the HTTPS server binds to.
	Listen string `toml:"listen"`
	// DataDir holds the database, the generated certificate and other state.
	DataDir string  `toml:"data_dir"`
	Log     Log     `toml:"log"`
	TLS     TLS     `toml:"tls"`
	Session Session `toml:"session"`
	// Catalogue is where the app catalogue is read from.
	Catalogue Catalogue `toml:"catalogue"`
	// ACME is where site certificates come from.
	ACME     ACME     `toml:"acme"`
	Terminal Terminal `toml:"terminal"`
	Files    Files    `toml:"files"`
}

// Files configures the file manager.
type Files struct {
	// MaxUploadBytes is the largest file that may be uploaded.
	MaxUploadBytes int64 `toml:"max_upload_bytes"`
}

// Log configures structured logging.
type Log struct {
	Level slog.Level `toml:"level"`
	// Format is "json" or "text".
	Format string `toml:"format"`
}

// TLS names a certificate and key to serve. When both are empty, kaged
// generates a self-signed certificate in the data directory.
type TLS struct {
	CertFile string `toml:"cert_file"`
	KeyFile  string `toml:"key_file"`
}

// ACME configures certificates for sites.
type ACME struct {
	// DirectoryURL is the ACME directory; Let's Encrypt unless set.
	DirectoryURL string `toml:"directory_url"`
	// Email gets expiry notices from the certificate authority; optional.
	Email string `toml:"email"`
}

// Catalogue configures the app catalogue.
type Catalogue struct {
	// URL is the address catalogue.json and the Compose files are read from.
	URL string `toml:"url"`
}

// Session sets how long a browser session lasts.
type Session struct {
	// IdleTimeout is the idle timeout setup preselects for a new account,
	// which can choose another. A session ends after its account's idle
	// timeout without activity.
	IdleTimeout Duration `toml:"idle_timeout"`
	// AbsoluteTimeout ends a session this long after sign-in, however
	// active. At most 24 hours.
	AbsoluteTimeout Duration `toml:"absolute_timeout"`
}

// Terminal configures terminal sessions.
type Terminal struct {
	// IdleTimeout ends a terminal session after this long with no browser
	// attached.
	IdleTimeout Duration `toml:"idle_timeout"`
}

// Duration is a time.Duration written as a string such as "2h" or "90m".
type Duration struct {
	time.Duration
}

// UnmarshalText parses a duration in time.ParseDuration format.
func (d *Duration) UnmarshalText(text []byte) error {
	v, err := time.ParseDuration(string(text))
	if err != nil {
		return err
	}
	d.Duration = v
	return nil
}

// Default returns the configuration used when no file or variable says otherwise.
func Default() Config {
	return Config{
		Listen:    "0.0.0.0:7443",
		DataDir:   "/var/lib/kageos",
		Log:       Log{Level: slog.LevelInfo, Format: "json"},
		Catalogue: Catalogue{URL: "https://raw.githubusercontent.com/KortzLab/kageos-catalogue/main"},
		Session: Session{
			IdleTimeout:     Duration{15 * time.Minute},
			AbsoluteTimeout: Duration{24 * time.Hour},
		},
		Terminal: Terminal{IdleTimeout: Duration{24 * time.Hour}},
		Files:    Files{MaxUploadBytes: 10 << 30},
	}
}

// Load returns the defaults, overlaid with the file at path if it exists, then
// with KAGEOS_* variables read through getenv, and validates the result.
func Load(path string, getenv func(string) string) (Config, error) {
	cfg := Default()

	raw, err := os.ReadFile(path) //nolint:gosec // the operator chooses the config path
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return Config{}, fmt.Errorf("read config: %w", err)
	default:
		if err := decode(raw, &cfg); err != nil {
			return Config{}, fmt.Errorf("config %s: %w", path, err)
		}
	}

	if err := applyEnv(&cfg, getenv); err != nil {
		return Config{}, err
	}
	if err := cfg.validate(); err != nil {
		return Config{}, fmt.Errorf("invalid config: %w", err)
	}
	return cfg, nil
}

func decode(raw []byte, cfg *Config) error {
	err := toml.NewDecoder(bytes.NewReader(raw)).DisallowUnknownFields().Decode(cfg)
	var strict *toml.StrictMissingError
	if errors.As(err, &strict) {
		keys := make([]string, len(strict.Errors))
		for i, e := range strict.Errors {
			row, _ := e.Position()
			keys[i] = fmt.Sprintf("%s (line %d)", strings.Join(e.Key(), "."), row)
		}
		return fmt.Errorf("unknown keys: %s", strings.Join(keys, ", "))
	}
	return err
}

func applyEnv(cfg *Config, getenv func(string) string) error {
	strs := []struct {
		name string
		dst  *string
	}{
		{"KAGEOS_LISTEN", &cfg.Listen},
		{"KAGEOS_DATA_DIR", &cfg.DataDir},
		{"KAGEOS_LOG_FORMAT", &cfg.Log.Format},
		{"KAGEOS_TLS_CERT_FILE", &cfg.TLS.CertFile},
		{"KAGEOS_TLS_KEY_FILE", &cfg.TLS.KeyFile},
		{"KAGEOS_CATALOGUE_URL", &cfg.Catalogue.URL},
		{"KAGEOS_ACME_DIRECTORY_URL", &cfg.ACME.DirectoryURL},
		{"KAGEOS_ACME_EMAIL", &cfg.ACME.Email},
	}
	for _, s := range strs {
		if v := getenv(s.name); v != "" {
			*s.dst = v
		}
	}
	texts := []struct {
		name string
		dst  interface{ UnmarshalText([]byte) error }
	}{
		{"KAGEOS_LOG_LEVEL", &cfg.Log.Level},
		{"KAGEOS_SESSION_IDLE_TIMEOUT", &cfg.Session.IdleTimeout},
		{"KAGEOS_SESSION_ABSOLUTE_TIMEOUT", &cfg.Session.AbsoluteTimeout},
		{"KAGEOS_TERMINAL_IDLE_TIMEOUT", &cfg.Terminal.IdleTimeout},
	}
	for _, t := range texts {
		if v := getenv(t.name); v != "" {
			if err := t.dst.UnmarshalText([]byte(v)); err != nil {
				return fmt.Errorf("%s: %w", t.name, err)
			}
		}
	}
	return nil
}

func (c Config) validate() error {
	_, port, err := net.SplitHostPort(c.Listen)
	if err != nil {
		return fmt.Errorf("listen %q: %w", c.Listen, err)
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("listen %q: port must be between 1 and 65535", c.Listen)
	}
	if !filepath.IsAbs(c.DataDir) {
		return fmt.Errorf("data_dir %q must be an absolute path", c.DataDir)
	}
	if c.Log.Format != "json" && c.Log.Format != "text" {
		return fmt.Errorf("log.format %q must be json or text", c.Log.Format)
	}
	if (c.TLS.CertFile == "") != (c.TLS.KeyFile == "") {
		return errors.New("tls.cert_file and tls.key_file must be set together")
	}
	if c.Session.IdleTimeout.Duration < 5*time.Minute || c.Session.IdleTimeout.Duration%time.Minute != 0 {
		return errors.New("session.idle_timeout must be whole minutes, at least 5m")
	}
	if c.Session.AbsoluteTimeout.Duration > 24*time.Hour {
		return errors.New("session.absolute_timeout must be at most 24h")
	}
	if c.Session.AbsoluteTimeout.Duration < c.Session.IdleTimeout.Duration {
		return errors.New("session.absolute_timeout must not be shorter than session.idle_timeout")
	}
	if c.Files.MaxUploadBytes < 1 {
		return errors.New("files.max_upload_bytes must be positive")
	}
	if c.Terminal.IdleTimeout.Duration < time.Minute {
		return errors.New("terminal.idle_timeout must be at least 1m")
	}
	return nil
}
