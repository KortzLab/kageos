package config

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoad(t *testing.T) {
	tests := []struct {
		name    string
		file    string // written to the config path when not empty
		env     map[string]string
		want    func(*Config)
		wantErr string
	}{
		{
			name: "missing file uses defaults",
			want: func(*Config) {},
		},
		{
			name: "file overrides defaults",
			file: `
listen = "127.0.0.1:8443"
data_dir = "/srv/kageos"

[log]
level = "debug"
format = "text"

[tls]
cert_file = "/etc/kageos/cert.pem"
key_file = "/etc/kageos/key.pem"

[session]
idle_timeout = "30m"
absolute_timeout = "12h"

[terminal]
idle_timeout = "4h"

[files]
max_upload_bytes = 1048576
`,
			want: func(c *Config) {
				c.Listen = "127.0.0.1:8443"
				c.DataDir = "/srv/kageos"
				c.Log = Log{Level: slog.LevelDebug, Format: "text"}
				c.TLS = TLS{CertFile: "/etc/kageos/cert.pem", KeyFile: "/etc/kageos/key.pem"}
				c.Session = Session{IdleTimeout: Duration{30 * time.Minute}, AbsoluteTimeout: Duration{12 * time.Hour}}
				c.Terminal = Terminal{IdleTimeout: Duration{4 * time.Hour}}
				c.Files = Files{MaxUploadBytes: 1 << 20}
			},
		},
		{
			name: "environment overrides file",
			file: "listen = \"127.0.0.1:8443\"\n[log]\nlevel = \"debug\"\n",
			env: map[string]string{
				"KAGEOS_LISTEN":    "[::1]:9443",
				"KAGEOS_LOG_LEVEL": "warn",
				"KAGEOS_DATA_DIR":  "/tmp/kageos",

				"KAGEOS_SESSION_IDLE_TIMEOUT": "15m",
			},
			want: func(c *Config) {
				c.Listen = "[::1]:9443"
				c.DataDir = "/tmp/kageos"
				c.Log.Level = slog.LevelWarn
				c.Session.IdleTimeout = Duration{15 * time.Minute}
			},
		},
		{
			name:    "unknown key",
			file:    "listen = \"127.0.0.1:8443\"\nport = 80\n",
			wantErr: "unknown keys: port (line 2)",
		},
		{
			name:    "unknown nested key",
			file:    "[log]\ncolour = true\n",
			wantErr: "unknown keys: log.colour",
		},
		{
			name:    "malformed file",
			file:    "listen = \n",
			wantErr: "config ",
		},
		{
			name:    "invalid level in file",
			file:    "[log]\nlevel = \"loud\"\n",
			wantErr: "loud",
		},
		{
			name:    "invalid level in environment",
			env:     map[string]string{"KAGEOS_LOG_LEVEL": "loud"},
			wantErr: "KAGEOS_LOG_LEVEL",
		},
		{
			name:    "listen without port",
			env:     map[string]string{"KAGEOS_LISTEN": "127.0.0.1"},
			wantErr: "listen",
		},
		{
			name:    "port out of range",
			env:     map[string]string{"KAGEOS_LISTEN": ":70000"},
			wantErr: "port must be between 1 and 65535",
		},
		{
			name:    "relative data dir",
			env:     map[string]string{"KAGEOS_DATA_DIR": "var/lib/kageos"},
			wantErr: "must be an absolute path",
		},
		{
			name:    "unsupported log format",
			env:     map[string]string{"KAGEOS_LOG_FORMAT": "xml"},
			wantErr: "must be json or text",
		},
		{
			name:    "malformed duration",
			file:    "[session]\nidle_timeout = \"two hours\"\n",
			wantErr: "two hours",
		},
		{
			name:    "idle timeout too short",
			env:     map[string]string{"KAGEOS_SESSION_IDLE_TIMEOUT": "30s"},
			wantErr: "at least 5m",
		},
		{
			name:    "absolute shorter than idle",
			env:     map[string]string{"KAGEOS_SESSION_IDLE_TIMEOUT": "2h", "KAGEOS_SESSION_ABSOLUTE_TIMEOUT": "1h"},
			wantErr: "must not be shorter",
		},
		{
			name:    "absolute longer than a day",
			env:     map[string]string{"KAGEOS_SESSION_ABSOLUTE_TIMEOUT": "48h"},
			wantErr: "at most 24h",
		},
		{
			name:    "terminal idle timeout too short",
			env:     map[string]string{"KAGEOS_TERMINAL_IDLE_TIMEOUT": "10s"},
			wantErr: "terminal.idle_timeout must be at least 1m",
		},
		{
			name:    "zero upload limit",
			file:    "[files]\nmax_upload_bytes = 0\n",
			wantErr: "files.max_upload_bytes must be positive",
		},
		{
			name:    "certificate without key",
			env:     map[string]string{"KAGEOS_TLS_CERT_FILE": "/etc/kageos/cert.pem"},
			wantErr: "must be set together",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "kageos.toml")
			if tt.file != "" {
				if err := os.WriteFile(path, []byte(tt.file), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			got, err := Load(path, func(name string) string { return tt.env[name] })

			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Load() error = %v, want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			want := Default()
			tt.want(&want)
			if got != want {
				t.Errorf("Load() = %+v, want %+v", got, want)
			}
		})
	}
}

func TestLoadUnreadableFile(t *testing.T) {
	// A directory in place of the file fails to read without being "not found".
	_, err := Load(t.TempDir(), func(string) string { return "" })
	if err == nil || !strings.Contains(err.Error(), "read config") {
		t.Fatalf("Load() error = %v, want a read error", err)
	}
}
