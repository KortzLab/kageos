package httpapi

import (
	"context"
	"io"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/KortzLab/kageos/internal/docker"
	"github.com/KortzLab/kageos/internal/jobs"
)

// fakeDocker answers like a Docker Engine with one container.
type fakeDocker struct {
	mu      sync.Mutex
	down    bool
	actions []string
}

func (f *fakeDocker) Version(context.Context) (string, error) {
	if f.down {
		return "", docker.ErrUnavailable
	}
	return "29.1.0", nil
}

func (f *fakeDocker) Containers(context.Context) ([]docker.Container, error) {
	if f.down {
		return nil, docker.ErrUnavailable
	}
	return []docker.Container{{ID: "abc123", Name: "web", Image: "nginx:1.27", State: "running", Ports: []docker.Port{}}}, nil
}

func (f *fakeDocker) Do(_ context.Context, id string, action docker.Action) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if id != "web" {
		return docker.ErrNotFound
	}
	f.actions = append(f.actions, string(action)+" "+id)
	return nil
}

func (f *fakeDocker) Logs(_ context.Context, _ string, _ int, w io.Writer) error {
	_, err := io.WriteString(w, "2026-12-13T10:00:00Z started\n")
	return err
}
func (f *fakeDocker) Stats(context.Context, string) (docker.Stats, error) {
	return docker.Stats{CPUPercent: 1.5, Memory: 1 << 20}, nil
}
func (f *fakeDocker) Images(context.Context) ([]docker.Image, error) { return []docker.Image{}, nil }
func (f *fakeDocker) Pull(_ context.Context, ref string, out io.Writer) error {
	_, err := io.WriteString(out, "pulled "+ref+"\n")
	return err
}
func (f *fakeDocker) RemoveImage(context.Context, string) error        { return nil }
func (f *fakeDocker) PruneImages(context.Context) (uint64, error)      { return 1 << 30, nil }
func (f *fakeDocker) Volumes(context.Context) ([]docker.Volume, error) { return []docker.Volume{}, nil }
func (f *fakeDocker) RemoveVolume(context.Context, string) error       { return nil }
func (f *fakeDocker) Networks(context.Context) ([]docker.Network, error) {
	return []docker.Network{}, nil
}
func (f *fakeDocker) RemoveNetwork(context.Context, string) error { return nil }

func TestDocker(t *testing.T) {
	fake := &fakeDocker{}
	srv := newTestServer(t).with(func(o *Options) { o.Docker = fake })
	token, err := srv.auth.PrepareSetup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	admin := &session{t: t, h: srv.h, ip: "192.0.2.10"}
	result := runSetup(t, admin, token, srv.clock.now())
	viewer := enrol(t, srv, admin, "vic", "viewer", nil)

	status := decode[map[string]any](t, admin.send(http.MethodGet, "/api/docker", nil))
	if status["available"] != true || status["version"] != "29.1.0" {
		t.Errorf("status = %v", status)
	}
	if got := decode[[]docker.Container](t, viewer.send(http.MethodGet, "/api/docker/containers", nil)); len(got) != 1 || got[0].Name != "web" {
		t.Errorf("viewer's containers = %v", got)
	}
	if rec := viewer.send(http.MethodPost, "/api/docker/containers/web/restart", nil); rec.Code != http.StatusForbidden {
		t.Errorf("viewer restarting = %d", rec.Code)
	}
	if logs := decode[map[string]string](t, admin.send(http.MethodGet, "/api/docker/containers/web/logs?tail=50", nil)); logs["logs"] == "" {
		t.Error("no logs")
	}

	// Restarting runs as a job; stopping needs a confirmation first.
	rec := admin.send(http.MethodPost, "/api/docker/containers/web/restart", nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("restart = %d %s", rec.Code, rec.Body)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if info, _ := srv.jobs.Wait(ctx, decode[map[string]string](t, rec)["job"]); info.State != jobs.Succeeded {
		t.Errorf("restart job = %+v", info)
	}
	for _, path := range []string{"/api/docker/containers/web/stop", "/api/docker/containers/web/remove"} {
		if rec := admin.send(http.MethodPost, path, nil); rec.Code != http.StatusForbidden {
			t.Errorf("unconfirmed %s = %d", path, rec.Code)
		}
	}
	if rec := admin.send(http.MethodDelete, "/api/docker/volumes/data", nil); rec.Code != http.StatusForbidden {
		t.Errorf("unconfirmed volume removal = %d", rec.Code)
	}
	if rec := admin.send(http.MethodPost, "/api/docker/containers/-it/start", nil); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("option-like name = %d", rec.Code)
	}
	if rec := admin.send(http.MethodPost, "/api/docker/images/pull", map[string]string{"image": "--help"}); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("option-like image = %d", rec.Code)
	}

	srv.clock.t = srv.clock.t.Add(30 * time.Second)
	admin.send(http.MethodPost, "/api/auth/confirm", map[string]string{"password": "correct horse battery", "code": totpCode(t, result.secret, srv.clock.now())})
	rec = admin.send(http.MethodPost, "/api/docker/containers/web/stop", nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("confirmed stop = %d", rec.Code)
	}
	if _, err := srv.jobs.Wait(ctx, decode[map[string]string](t, rec)["job"]); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	actions := slices.Clone(fake.actions)
	fake.mu.Unlock()
	if !slices.Equal(actions, []string{"restart web", "stop web"}) {
		t.Errorf("actions = %q", actions)
	}

	// Without Docker, the status says so and lists answer 503.
	fake.down = true
	if status := decode[map[string]any](t, admin.send(http.MethodGet, "/api/docker", nil)); status["available"] != false {
		t.Errorf("status without docker = %v", status)
	}
	if rec := admin.send(http.MethodGet, "/api/docker/containers", nil); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("containers without docker = %d", rec.Code)
	}
}
