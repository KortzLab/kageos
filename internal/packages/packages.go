// Package packages installs and removes software with the system's own
// package manager: apt, dnf or pacman. It runs the package manager's
// programs with argument lists, never through a shell, and accepts only
// package names that cannot be mistaken for options.
package packages

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
)

// Manager is one package manager.
type Manager interface {
	// Name is "apt", "dnf" or "pacman".
	Name() string
	// Installed returns the installed version of a package, or "" if it is
	// not installed.
	Installed(ctx context.Context, name string) (string, error)
	// Install installs packages and what they depend on, writing the
	// package manager's output to out.
	Install(ctx context.Context, names []string, out io.Writer) error
	// Remove removes packages, keeping their configuration where the
	// package manager does.
	Remove(ctx context.Context, names []string, out io.Writer) error
}

// ErrUnsupported means no supported package manager was found.
var ErrUnsupported = errors.New("no supported package manager (apt, dnf or pacman) on this system")

var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9.+_:-]{0,127}$`)

// ValidName reports whether s can be a package name. It never starts with
// a dash, so it cannot be read as an option.
func ValidName(s string) bool { return namePattern.MatchString(s) }

func checkNames(names []string) error {
	if len(names) == 0 {
		return errors.New("no packages named")
	}
	for _, n := range names {
		if !ValidName(n) {
			return fmt.Errorf("%q is not a valid package name", n)
		}
	}
	return nil
}

// Detect returns the package manager of this system.
func Detect() (Manager, error) {
	run := execRunner
	switch {
	case has("apt-get") && has("dpkg-query"):
		return apt{run}, nil
	case has("dnf") && has("rpm"):
		return dnf{run}, nil
	case has("pacman"):
		return pacman{run}, nil
	}
	return nil, ErrUnsupported
}

func has(program string) bool {
	_, err := exec.LookPath(program)
	return err == nil
}

// runner runs a program; tests replace it.
type runner func(ctx context.Context, out io.Writer, env []string, program string, args ...string) error

// execRunner runs program with args, adding env to the environment and
// sending its output to out. A failure carries the last line of output.
func execRunner(ctx context.Context, out io.Writer, env []string, program string, args ...string) error {
	cmd := exec.CommandContext(ctx, program, args...) //nolint:gosec // program is one of the fixed package manager tools; names are validated
	cmd.Env = append(os.Environ(), env...)
	var tail lastLine
	w := io.MultiWriter(out, &tail)
	cmd.Stdout, cmd.Stderr = w, w
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if line := tail.String(); line != "" {
			return fmt.Errorf("%s: %s", program, line)
		}
		return fmt.Errorf("%s: %w", program, err)
	}
	return nil
}

// lastLine remembers the last non-empty line written to it.
type lastLine struct{ cur, last string }

func (l *lastLine) Write(p []byte) (int, error) {
	for _, r := range string(p) {
		if r == '\n' || r == '\r' {
			if s := strings.TrimSpace(l.cur); s != "" {
				l.last = s
			}
			l.cur = ""
		} else if len(l.cur) < 300 {
			l.cur += string(r)
		}
	}
	return len(p), nil
}

func (l *lastLine) String() string {
	if s := strings.TrimSpace(l.cur); s != "" {
		return s
	}
	return l.last
}

// output runs a program and returns what it printed.
func output(ctx context.Context, run runner, program string, args ...string) (string, error) {
	var b strings.Builder
	err := run(ctx, &b, nil, program, args...)
	return b.String(), err
}

type apt struct{ run runner }

func (apt) Name() string { return "apt" }

var aptEnv = []string{"DEBIAN_FRONTEND=noninteractive"}

func (a apt) Installed(ctx context.Context, name string) (string, error) {
	if !ValidName(name) {
		return "", fmt.Errorf("%q is not a valid package name", name)
	}
	out, err := output(ctx, a.run, "dpkg-query", "-W", "-f=${Status}\t${Version}", name)
	if err != nil {
		return "", nil //nolint:nilerr // dpkg-query fails for packages it has never seen
	}
	status, version, _ := strings.Cut(out, "\t")
	if status != "install ok installed" {
		return "", nil
	}
	return strings.TrimSpace(version), nil
}

func (a apt) Install(ctx context.Context, names []string, out io.Writer) error {
	if err := checkNames(names); err != nil {
		return err
	}
	if err := a.run(ctx, out, aptEnv, "apt-get", "update", "-q"); err != nil {
		return err
	}
	return a.run(ctx, out, aptEnv, "apt-get", append([]string{"install", "-y", "-q", "--no-install-recommends"}, names...)...)
}

func (a apt) Remove(ctx context.Context, names []string, out io.Writer) error {
	if err := checkNames(names); err != nil {
		return err
	}
	return a.run(ctx, out, aptEnv, "apt-get", append([]string{"remove", "-y", "-q"}, names...)...)
}

type dnf struct{ run runner }

func (dnf) Name() string { return "dnf" }

func (d dnf) Installed(ctx context.Context, name string) (string, error) {
	if !ValidName(name) {
		return "", fmt.Errorf("%q is not a valid package name", name)
	}
	out, err := output(ctx, d.run, "rpm", "-q", "--qf", "%{VERSION}-%{RELEASE}", name)
	if err != nil {
		return "", nil //nolint:nilerr // rpm -q fails for packages that are not installed
	}
	return strings.TrimSpace(out), nil
}

func (d dnf) Install(ctx context.Context, names []string, out io.Writer) error {
	if err := checkNames(names); err != nil {
		return err
	}
	return d.run(ctx, out, nil, "dnf", append([]string{"install", "-y"}, names...)...)
}

func (d dnf) Remove(ctx context.Context, names []string, out io.Writer) error {
	if err := checkNames(names); err != nil {
		return err
	}
	return d.run(ctx, out, nil, "dnf", append([]string{"remove", "-y"}, names...)...)
}

type pacman struct{ run runner }

func (pacman) Name() string { return "pacman" }

func (p pacman) Installed(ctx context.Context, name string) (string, error) {
	if !ValidName(name) {
		return "", fmt.Errorf("%q is not a valid package name", name)
	}
	out, err := output(ctx, p.run, "pacman", "-Q", name)
	if err != nil {
		return "", nil //nolint:nilerr // pacman -Q fails for packages that are not installed
	}
	_, version, _ := strings.Cut(strings.TrimSpace(out), " ")
	return version, nil
}

// Install does not refresh the package databases on its own: on Arch that
// would be a partial upgrade. A stale database fails with a clear message.
func (p pacman) Install(ctx context.Context, names []string, out io.Writer) error {
	if err := checkNames(names); err != nil {
		return err
	}
	return p.run(ctx, out, nil, "pacman", append([]string{"-S", "--needed", "--noconfirm"}, names...)...)
}

func (p pacman) Remove(ctx context.Context, names []string, out io.Writer) error {
	if err := checkNames(names); err != nil {
		return err
	}
	return p.run(ctx, out, nil, "pacman", append([]string{"-R", "--noconfirm"}, names...)...)
}
