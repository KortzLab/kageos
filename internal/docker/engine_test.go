package docker

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

func TestValidation(t *testing.T) {
	for _, ok := range []string{"web", "my_app.1", "3f2a9c1b0d4e", "a"} {
		if !ValidName(ok) {
			t.Errorf("ValidName(%q) = false", ok)
		}
	}
	for _, bad := range []string{"", "-it", "a b", "../x", "x;rm", "/web"} {
		if ValidName(bad) {
			t.Errorf("ValidName(%q) = true", bad)
		}
	}
	for _, ok := range []string{"nginx", "nginx:1.27", "library/redis:7-alpine", "ghcr.io/owner/app:v1", "localhost:5000/app"} {
		if !ValidImage(ok) {
			t.Errorf("ValidImage(%q) = false", ok)
		}
	}
	for _, bad := range []string{"", "-v", "Nginx", "nginx:", "a b", "nginx;rm"} {
		if ValidImage(bad) {
			t.Errorf("ValidImage(%q) = true", bad)
		}
	}
	if !Stop.Destructive() || !Remove.Destructive() || Start.Destructive() || Restart.Destructive() {
		t.Error("Destructive() is wrong")
	}
}

// TestEngine drives a real Docker Engine. It creates and removes a
// container and a volume, so it runs only where KAGEOS_DOCKER_TEST is set:
// in a container given the Docker socket by scripts/test-distros.sh.
func TestEngine(t *testing.T) {
	if os.Getenv("KAGEOS_DOCKER_TEST") == "" {
		t.Skip("changes Docker; run through scripts/test-distros.sh")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	e := New()
	version, err := e.Version(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("docker %s", version)

	var progress strings.Builder
	if err := e.Pull(ctx, "alpine:3.21", &progress); err != nil {
		t.Fatalf("Pull() error = %v\n%s", err, progress.String())
	}
	if err := e.Pull(ctx, "kageos-no-such-image:never", &progress); err == nil {
		t.Error("pulling a missing image succeeded")
	}

	// Containers are created by Compose in KageOS; the test makes one directly.
	c, _ := e.client(ctx)
	name := "kageos-test-" + time.Now().Format("150405")
	created, err := c.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name:   name,
		Config: &container.Config{Image: "alpine:3.21", Cmd: []string{"sh", "-c", "echo hello from kageos; sleep 300"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Do(context.Background(), created.ID, Remove) })

	if err := e.Do(ctx, name, Start); err != nil {
		t.Fatal(err)
	}
	list, err := e.Containers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(list, func(c Container) bool { return c.Name == name })
	if i < 0 || list[i].State != "running" || list[i].Image != "alpine:3.21" {
		t.Fatalf("container %s not running: %+v", name, list)
	}
	var logs strings.Builder
	time.Sleep(time.Second)
	if err := e.Logs(ctx, name, 10, &logs); err != nil || !strings.Contains(logs.String(), "hello from kageos") {
		t.Errorf("Logs() = %q, %v", logs.String(), err)
	}
	stats, err := e.Stats(ctx, name)
	if err != nil || stats.Memory == 0 {
		t.Errorf("Stats() = %+v, %v", stats, err)
	}
	t.Logf("stats: %.1f%% CPU, %d bytes memory", stats.CPUPercent, stats.Memory)
	if err := e.Do(ctx, name, Stop); err != nil {
		t.Fatal(err)
	}
	if err := e.Do(ctx, name, Remove); err != nil {
		t.Fatal(err)
	}
	if err := e.Do(ctx, name, Start); !errors.Is(err, ErrNotFound) {
		t.Errorf("starting a removed container: %v, want ErrNotFound", err)
	}

	images, err := e.Images(ctx)
	if err != nil || !slices.ContainsFunc(images, func(i Image) bool { return slices.Contains(i.Tags, "alpine:3.21") }) {
		t.Errorf("Images() has no alpine:3.21: %v", err)
	}
	if _, err := c.VolumeCreate(ctx, client.VolumeCreateOptions{Name: name}); err != nil {
		t.Fatal(err)
	}
	volumes, _ := e.Volumes(ctx)
	if !slices.ContainsFunc(volumes, func(v Volume) bool { return v.Name == name }) {
		t.Errorf("Volumes() has no %s", name)
	}
	if err := e.RemoveVolume(ctx, name); err != nil {
		t.Fatal(err)
	}
	networks, err := e.Networks(ctx)
	if err != nil || !slices.ContainsFunc(networks, func(n Network) bool { return n.Name == "bridge" }) {
		t.Errorf("Networks() = %v, %v", networks, err)
	}
	if err := e.RemoveNetwork(ctx, "bridge"); !errors.Is(err, ErrInvalid) {
		t.Errorf("removing the bridge network: %v", err)
	}
}

// TestInstall installs Docker Engine on this system. It runs only in a
// throwaway container with systemd, started by scripts/test-distros.sh.
func TestInstall(t *testing.T) {
	if os.Getenv("KAGEOS_DOCKER_INSTALL_TEST") == "" {
		t.Skip("installs Docker; run through scripts/test-distros.sh")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	var out strings.Builder
	if err := Install(ctx, &out); err != nil {
		t.Fatalf("Install() error = %v\n%s", err, out.String())
	}
	version, err := New().Version(ctx)
	if err != nil {
		t.Fatalf("Docker does not answer after installing: %v\n%s", err, out.String())
	}
	t.Logf("installed docker %s", version)
}
