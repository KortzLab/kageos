package docker

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Docker's official package repositories. KageOS installs Docker Engine
// from them, as Docker documents, so every distribution gets a current
// Engine with the Compose plugin; Arch uses its own packages.
const repoBase = "https://download.docker.com/linux"

var enginePackages = []string{"docker-ce", "docker-ce-cli", "containerd.io", "docker-buildx-plugin", "docker-compose-plugin"}

// osRelease reads /etc/os-release.
func osRelease() (map[string]string, error) {
	f, err := os.Open("/etc/os-release")
	if err != nil {
		return nil, err
	}
	defer f.Close() //nolint:errcheck // read-only
	out := map[string]string{}
	s := bufio.NewScanner(f)
	for s.Scan() {
		if k, v, ok := strings.Cut(s.Text(), "="); ok {
			out[k] = strings.Trim(v, `"'`)
		}
	}
	return out, s.Err()
}

// Install installs Docker Engine and the Compose plugin and starts the
// service, writing each step and the package manager's output to out.
func Install(ctx context.Context, out io.Writer) error {
	rel, err := osRelease()
	if err != nil {
		return err
	}
	step := func(format string, args ...any) { _, _ = fmt.Fprintf(out, "==> "+format+"\n", args...) }
	run := func(env []string, program string, args ...string) error {
		_, _ = fmt.Fprintf(out, "$ %s %s\n", program, strings.Join(args, " "))
		cmd := exec.CommandContext(ctx, program, args...) //nolint:gosec // fixed programs and arguments
		cmd.Env = append(os.Environ(), env...)
		cmd.Stdout, cmd.Stderr = out, out
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("%s failed: %w", program, err)
		}
		return nil
	}
	apt := []string{"DEBIAN_FRONTEND=noninteractive"}

	switch rel["ID"] {
	case "debian", "ubuntu":
		codename := rel["VERSION_CODENAME"]
		if codename == "" {
			return errors.New("os-release has no VERSION_CODENAME")
		}
		step("Adding Docker's package repository for %s %s", rel["ID"], codename)
		if err := os.MkdirAll("/etc/apt/keyrings", 0o755); err != nil { //nolint:gosec // apt's keyring directory is world-readable
			return err
		}
		if err := download(ctx, repoBase+"/"+rel["ID"]+"/gpg", "/etc/apt/keyrings/docker.asc"); err != nil {
			return err
		}
		arch, err := exec.CommandContext(ctx, "dpkg", "--print-architecture").Output()
		if err != nil {
			return err
		}
		sources := fmt.Sprintf("Types: deb\nURIs: %s/%s\nSuites: %s\nComponents: stable\nArchitectures: %s\nSigned-By: /etc/apt/keyrings/docker.asc\n",
			repoBase, rel["ID"], codename, strings.TrimSpace(string(arch)))
		if err := os.WriteFile("/etc/apt/sources.list.d/docker.sources", []byte(sources), 0o644); err != nil { //nolint:gosec // apt sources are world-readable
			return err
		}
		step("Installing Docker Engine")
		if err := run(apt, "apt-get", "update", "-q"); err != nil {
			return err
		}
		if err := run(apt, "apt-get", append([]string{"install", "-y", "-q"}, enginePackages...)...); err != nil {
			return err
		}
	case "fedora", "rocky", "almalinux", "rhel":
		family := "rhel"
		if rel["ID"] == "fedora" {
			family = "fedora"
		}
		step("Adding Docker's package repository for %s", family)
		if err := download(ctx, repoBase+"/"+family+"/docker-ce.repo", "/etc/yum.repos.d/docker-ce.repo"); err != nil {
			return err
		}
		step("Installing Docker Engine")
		if err := run(nil, "dnf", append([]string{"install", "-y"}, enginePackages...)...); err != nil {
			return err
		}
	case "arch":
		step("Installing Docker from the Arch repositories")
		if err := run(nil, "pacman", "-S", "--needed", "--noconfirm", "docker", "docker-compose", "docker-buildx"); err != nil {
			return err
		}
	default:
		return fmt.Errorf("installing Docker on %s is not supported", rel["PRETTY_NAME"])
	}

	step("Starting Docker")
	if err := run(nil, "systemctl", "enable", "--now", "docker.service"); err != nil {
		return err
	}
	step("Docker is installed")
	return nil
}

// download saves url to path, readable by everyone, as package manager
// keys and repository files are.
func download(ctx context.Context, url, path string) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("download %s: %w", url, err)
	}
	defer resp.Body.Close() //nolint:errcheck // read fully below
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: %s", url, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644) //nolint:gosec // keys and repository files are world-readable
}
