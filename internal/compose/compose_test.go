package compose

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const web = `services:
  web:
    image: nginx:1.27
    ports:
      - "${PORT:-8080}:80"
`

func TestSaveGetDelete(t *testing.T) {
	s := &Store{Dir: filepath.Join(t.TempDir(), "compose")}
	ctx := context.Background()
	if _, err := s.Save(ctx, Project{Name: "site", YAML: web, Env: "PORT=9000\nPASSWORD=s3cret\n"}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Save(ctx, Project{Name: "site", YAML: web}, true); !errors.Is(err, ErrExists) {
		t.Errorf("creating twice: %v", err)
	}
	p, err := s.Get("site")
	if err != nil || p.YAML != web || !strings.Contains(p.Env, "s3cret") {
		t.Fatalf("Get() = %+v, %v", p, err)
	}
	info, _ := os.Stat(filepath.Join(s.Dir, "site", ".env"))
	if info.Mode().Perm() != 0o600 {
		t.Errorf(".env mode = %v", info.Mode().Perm())
	}
	if names, _ := s.Names(); len(names) != 1 || names[0] != "site" {
		t.Errorf("Names() = %v", names)
	}
	if err := s.Delete("site"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get("site"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get() after delete: %v", err)
	}
	for _, bad := range []string{"", "Site", "-x", "../x", "a b", strings.Repeat("a", 64)} {
		if _, err := s.Save(ctx, Project{Name: bad, YAML: web}, true); !errors.Is(err, ErrInvalidName) {
			t.Errorf("Save(%q): %v", bad, err)
		}
	}
}

func TestCheck(t *testing.T) {
	ctx := context.Background()
	var verr *ValidationError
	if _, err := Check(ctx, Project{Name: "x", YAML: "services: [oops"}); !errors.As(err, &verr) {
		t.Errorf("broken YAML: %v", err)
	}
	if _, err := Check(ctx, Project{Name: "x", YAML: "services:\n  web:\n    image: nginx\n    ports: banana\n"}); !errors.As(err, &verr) {
		t.Errorf("invalid ports: %v", err)
	}
	if _, err := Check(ctx, Project{Name: "x", YAML: "volumes: {}\n"}); !errors.As(err, &verr) {
		t.Errorf("no services: %v", err)
	}
	warnings, err := Check(ctx, Project{Name: "x", YAML: web})
	if err != nil || len(warnings) != 0 {
		t.Errorf("plain file: %v, %v", warnings, err)
	}
	risky := `services:
  agent:
    image: portainer/agent
    privileged: true
    network_mode: host
    pid: host
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock
      - /:/host
      - ./data:/data
`
	warnings, err = Check(ctx, Project{Name: "x", YAML: risky})
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 5 {
		t.Errorf("warnings = %q", warnings)
	}
}
