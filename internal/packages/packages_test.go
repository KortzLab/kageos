package packages

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
)

// fake records commands and answers them from replies, keyed by program.
type fake struct {
	calls   [][]string
	replies map[string]string
	fail    map[string]bool
}

func (f *fake) run(_ context.Context, out io.Writer, env []string, program string, args ...string) error {
	f.calls = append(f.calls, append(append(slices.Clone(env), program), args...))
	_, _ = io.WriteString(out, f.replies[program])
	if f.fail[program] {
		return errors.New(program + " failed")
	}
	return nil
}

func TestValidName(t *testing.T) {
	for _, ok := range []string{"nginx", "libssl3", "g++", "python3.12", "lib32-glibc", "docker-ce", "ca-certificates", "pkg:amd64"} {
		if !ValidName(ok) {
			t.Errorf("ValidName(%q) = false", ok)
		}
	}
	for _, bad := range []string{"", "-y", "--allow-unauthenticated", "Nginx", "a b", "a;rm", "../x", "a\nb", strings.Repeat("a", 129)} {
		if ValidName(bad) {
			t.Errorf("ValidName(%q) = true", bad)
		}
	}
}

func TestCommands(t *testing.T) {
	tests := []struct {
		name    string
		manager func(runner) Manager
		install [][]string
		remove  [][]string
	}{
		{"apt", func(r runner) Manager { return apt{r} },
			[][]string{
				{"DEBIAN_FRONTEND=noninteractive", "apt-get", "update", "-q"},
				{"DEBIAN_FRONTEND=noninteractive", "apt-get", "install", "-y", "-q", "--no-install-recommends", "nginx", "tree"},
			},
			[][]string{{"DEBIAN_FRONTEND=noninteractive", "apt-get", "remove", "-y", "-q", "nginx", "tree"}}},
		{"dnf", func(r runner) Manager { return dnf{r} },
			[][]string{{"dnf", "install", "-y", "nginx", "tree"}},
			[][]string{{"dnf", "remove", "-y", "nginx", "tree"}}},
		{"pacman", func(r runner) Manager { return pacman{r} },
			[][]string{{"pacman", "-S", "--needed", "--noconfirm", "nginx", "tree"}},
			[][]string{{"pacman", "-R", "--noconfirm", "nginx", "tree"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fake{}
			m := tt.manager(f.run)
			if err := m.Install(context.Background(), []string{"nginx", "tree"}, io.Discard); err != nil {
				t.Fatal(err)
			}
			if !slices.EqualFunc(f.calls, tt.install, slices.Equal) {
				t.Errorf("install ran %q, want %q", f.calls, tt.install)
			}
			f.calls = nil
			if err := m.Remove(context.Background(), []string{"nginx", "tree"}, io.Discard); err != nil {
				t.Fatal(err)
			}
			if !slices.EqualFunc(f.calls, tt.remove, slices.Equal) {
				t.Errorf("remove ran %q, want %q", f.calls, tt.remove)
			}
			f.calls = nil
			if err := m.Install(context.Background(), []string{"nginx", "--force"}, io.Discard); err == nil || len(f.calls) != 0 {
				t.Errorf("an option-like name was passed on: %v, %q", err, f.calls)
			}
		})
	}
}

func TestInstalled(t *testing.T) {
	tests := []struct {
		name    string
		manager func(runner) Manager
		reply   map[string]string
		fail    bool
		want    string
	}{
		{"apt installed", func(r runner) Manager { return apt{r} }, map[string]string{"dpkg-query": "install ok installed\t1.24.0-2"}, false, "1.24.0-2"},
		{"apt removed, config left", func(r runner) Manager { return apt{r} }, map[string]string{"dpkg-query": "deinstall ok config-files\t1.24.0-2"}, false, ""},
		{"apt unknown", func(r runner) Manager { return apt{r} }, nil, true, ""},
		{"dnf installed", func(r runner) Manager { return dnf{r} }, map[string]string{"rpm": "1.26.2-1.fc45"}, false, "1.26.2-1.fc45"},
		{"dnf missing", func(r runner) Manager { return dnf{r} }, map[string]string{"rpm": "package nginx is not installed"}, true, ""},
		{"pacman installed", func(r runner) Manager { return pacman{r} }, map[string]string{"pacman": "nginx 1.28.0-1\n"}, false, "1.28.0-1"},
		{"pacman missing", func(r runner) Manager { return pacman{r} }, nil, true, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fake{replies: tt.reply, fail: map[string]bool{"dpkg-query": tt.fail, "rpm": tt.fail, "pacman": tt.fail}}
			got, err := tt.manager(f.run).Installed(context.Background(), "nginx")
			if err != nil || got != tt.want {
				t.Errorf("Installed() = %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}

func TestFailureCarriesLastLine(t *testing.T) {
	err := execRunner(context.Background(), io.Discard, nil, "sh", "-c", "echo working; echo 'E: Unable to locate package nope' >&2; exit 100")
	if err == nil || !strings.Contains(err.Error(), "E: Unable to locate package nope") {
		t.Errorf("error = %v", err)
	}
}
