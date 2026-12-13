// Package compose keeps Docker Compose projects, each a folder with a
// compose.yaml and a .env file, and runs them with the docker compose CLI.
// Files are checked with the reference Compose parser before they are
// saved, and settings that hand a container the server are pointed out.
package compose

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/compose-spec/compose-go/v2/loader"
	"github.com/compose-spec/compose-go/v2/types"
)

// Errors.
var (
	ErrInvalidName = errors.New("use 1 to 63 lower-case letters, digits, dashes or underscores, starting with a letter or digit")
	ErrNotFound    = errors.New("no such project")
	ErrExists      = errors.New("a project with this name already exists")
)

// ValidationError is a Compose file the parser refused.
type ValidationError struct{ Message string }

func (e *ValidationError) Error() string { return e.Message }

var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

// ValidName reports whether s can name a project; Compose wants lower case.
func ValidName(s string) bool { return namePattern.MatchString(s) }

// Store keeps projects under Dir, one folder each.
type Store struct {
	Dir string
}

// Project is a stored project.
type Project struct {
	Name string `json:"name"`
	// YAML is compose.yaml; Env is the .env file beside it.
	YAML string `json:"yaml"`
	Env  string `json:"env"`
}

func (s *Store) dir(name string) (string, error) {
	if !ValidName(name) {
		return "", ErrInvalidName
	}
	return filepath.Join(s.Dir, name), nil
}

// Names lists the stored projects.
func (s *Store) Names() ([]string, error) {
	entries, err := os.ReadDir(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	names := []string{}
	for _, e := range entries {
		if e.IsDir() && ValidName(e.Name()) {
			names = append(names, e.Name())
		}
	}
	slices.Sort(names)
	return names, nil
}

// Get reads a project.
func (s *Store) Get(name string) (Project, error) {
	dir, err := s.dir(name)
	if err != nil {
		return Project{}, err
	}
	// dir is under the store's own folder: the name was validated above.
	data, err := os.ReadFile(filepath.Join(dir, "compose.yaml")) //nolint:gosec // see above
	if errors.Is(err, os.ErrNotExist) {
		return Project{}, ErrNotFound
	}
	if err != nil {
		return Project{}, err
	}
	env, err := os.ReadFile(filepath.Join(dir, ".env")) //nolint:gosec // as above
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Project{}, err
	}
	return Project{Name: name, YAML: string(data), Env: string(env)}, nil
}

// Save checks and writes a project. With create, an existing project of the
// same name is an error. The folder and the .env file, which holds
// passwords, are readable by root only.
func (s *Store) Save(ctx context.Context, p Project, create bool) ([]string, error) {
	dir, err := s.dir(p.Name)
	if err != nil {
		return nil, err
	}
	warnings, err := Check(ctx, p)
	if err != nil {
		return nil, err
	}
	if create {
		if _, err := os.Stat(dir); err == nil {
			return nil, ErrExists
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := writeFile(filepath.Join(dir, ".env"), p.Env); err != nil {
		return nil, err
	}
	return warnings, writeFile(filepath.Join(dir, "compose.yaml"), p.YAML)
}

// writeFile replaces path atomically, so a crash never leaves half a file.
func writeFile(path, content string) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Delete removes a project's folder. Run Down first; volumes are Docker's
// and are not touched here.
func (s *Store) Delete(name string) error {
	dir, err := s.dir(name)
	if err != nil {
		return err
	}
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		return ErrNotFound
	}
	return os.RemoveAll(dir)
}

// parseEnv reads KEY=value lines, as Compose reads a .env file.
func parseEnv(env string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(env, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok {
			out[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	return out
}

// Check parses a project with the reference Compose parser and returns
// warnings about settings that give a container the server: privileged
// mode, the host's network or processes, and bind mounts of system paths.
func Check(ctx context.Context, p Project) ([]string, error) {
	if !ValidName(p.Name) {
		return nil, ErrInvalidName
	}
	project, err := loader.LoadWithContext(ctx, types.ConfigDetails{
		WorkingDir:  "/",
		ConfigFiles: []types.ConfigFile{{Filename: "compose.yaml", Content: []byte(p.YAML)}},
		Environment: parseEnv(p.Env),
	}, func(o *loader.Options) {
		o.SetProjectName(p.Name, true)
		o.SkipResolveEnvironment = true
	})
	if err != nil {
		return nil, &ValidationError{Message: err.Error()}
	}
	if len(project.Services) == 0 {
		return nil, &ValidationError{Message: "the file defines no services"}
	}
	var warnings []string
	for _, name := range slices.Sorted(func(yield func(string) bool) {
		for n := range project.Services {
			if !yield(n) {
				return
			}
		}
	}) {
		svc := project.Services[name]
		if svc.Privileged {
			warnings = append(warnings, name+" runs privileged, with full access to the server")
		}
		if svc.NetworkMode == "host" {
			warnings = append(warnings, name+" uses the server's network directly")
		}
		if svc.Pid == "host" {
			warnings = append(warnings, name+" sees every process on the server")
		}
		for _, v := range svc.Volumes {
			if v.Type == types.VolumeTypeBind && systemPath(v.Source) {
				warnings = append(warnings, fmt.Sprintf("%s mounts %s from the server", name, v.Source))
			}
		}
	}
	return warnings, nil
}

// systemPath reports whether a bind mount source exposes the system.
func systemPath(p string) bool {
	p = filepath.Clean(p)
	if p == "/" || p == "/var/run/docker.sock" || p == "/run/docker.sock" {
		return true
	}
	for _, dir := range []string{"/etc", "/root", "/boot", "/proc", "/sys", "/dev", "/usr", "/bin", "/sbin", "/lib", "/var/lib/kageos"} {
		if p == dir || strings.HasPrefix(p, dir+"/") {
			return true
		}
	}
	return false
}

// Command is something done to a whole project.
type Command string

// Commands.
const (
	Up      Command = "up"
	Down    Command = "down"
	Pull    Command = "pull"
	Restart Command = "restart"
)

// Run runs docker compose for a stored project, writing its output to out.
// Up starts or updates the services in the background, removing services
// no longer in the file; Down stops and removes them, keeping volumes.
func (s *Store) Run(ctx context.Context, name string, c Command, out io.Writer) error {
	dir, err := s.dir(name)
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(dir, "compose.yaml")); err != nil {
		return ErrNotFound
	}
	args := []string{"compose", "--project-name", name, "--project-directory", dir, "--file", filepath.Join(dir, "compose.yaml")}
	switch c {
	case Up:
		args = append(args, "up", "--detach", "--remove-orphans", "--wait", "--wait-timeout", "300")
	case Down:
		args = append(args, "down", "--remove-orphans")
	case Pull:
		args = append(args, "pull")
	case Restart:
		args = append(args, "restart")
	default:
		return fmt.Errorf("unknown command %q", c)
	}
	docker, err := exec.LookPath("docker")
	if err != nil {
		return errors.New("the docker command is not installed; install Docker first")
	}
	_, _ = fmt.Fprintf(out, "$ docker %s\n", strings.Join(args, " "))
	cmd := exec.CommandContext(ctx, docker, args...) //nolint:gosec // fixed program; the name and paths are validated
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = out, out
	// Plain progress output, without colours or redrawing lines.
	cmd.Env = append(os.Environ(), "COMPOSE_PROGRESS=plain", "COMPOSE_ANSI=never")
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("docker compose %s failed: %w", c, err)
	}
	return nil
}
