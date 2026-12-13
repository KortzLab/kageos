package httpapi

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KortzLab/kageos/internal/jobs"
)

// fakePackages records what it is asked to do.
type fakePackages struct {
	mu        sync.Mutex
	installed map[string]string
	calls     []string
}

func (f *fakePackages) Name() string { return "apt" }

func (f *fakePackages) Installed(_ context.Context, name string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.installed[name], nil
}

func (f *fakePackages) Install(_ context.Context, names []string, out io.Writer) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "install "+strings.Join(names, " "))
	_, _ = io.WriteString(out, "Setting up "+names[0]+"\n")
	return nil
}

func (f *fakePackages) Remove(_ context.Context, names []string, _ io.Writer) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "remove "+strings.Join(names, " "))
	return nil
}

func TestPackageJobs(t *testing.T) {
	srv := newTestServer(t)
	fake := &fakePackages{installed: map[string]string{"nginx": "1.24.0-2"}}
	srv = srv.with(func(o *Options) { o.Packages = fake })
	token, err := srv.auth.PrepareSetup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	browser := &session{t: t, h: srv.h, ip: "192.0.2.10"}
	result := runSetup(t, browser, token, srv.clock.now())

	info := decode[map[string]any](t, browser.send(http.MethodGet, "/api/packages/nginx", nil))
	if info["installed"] != true || info["version"] != "1.24.0-2" || info["manager"] != "apt" {
		t.Errorf("package info = %v", info)
	}
	if rec := browser.send(http.MethodGet, "/api/packages/-y", nil); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("option-like name status = %d", rec.Code)
	}
	if rec := browser.send(http.MethodPost, "/api/packages/install", map[string]any{"names": []string{"tree", "--force-yes"}}); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("install with an option-like name status = %d", rec.Code)
	}

	// Installing starts a job; its output and result can be read back.
	rec := browser.send(http.MethodPost, "/api/packages/install", map[string]any{"names": []string{"tree"}})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("install status = %d %s", rec.Code, rec.Body)
	}
	id := decode[map[string]string](t, rec)["job"]
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if done, err := srv.jobs.Wait(ctx, id); err != nil || done.State != jobs.Succeeded {
		t.Fatalf("job = %+v, %v", done, err)
	}
	job := decode[map[string]any](t, browser.send(http.MethodGet, "/api/jobs/"+id+"?from=0", nil))
	if job["output"] != "Setting up tree\n" {
		t.Errorf("job output = %v", job)
	}

	// Removing needs a confirmation.
	if rec := browser.send(http.MethodPost, "/api/packages/remove", map[string]any{"names": []string{"nginx"}}); rec.Code != http.StatusForbidden {
		t.Errorf("unconfirmed remove status = %d", rec.Code)
	}
	srv.clock.t = srv.clock.t.Add(30 * time.Second)
	browser.send(http.MethodPost, "/api/auth/confirm", map[string]string{"password": "correct horse battery", "code": totpCode(t, result.secret, srv.clock.now())})
	rec = browser.send(http.MethodPost, "/api/packages/remove", map[string]any{"names": []string{"nginx"}})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("confirmed remove status = %d %s", rec.Code, rec.Body)
	}
	if _, err := srv.jobs.Wait(ctx, decode[map[string]string](t, rec)["job"]); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	calls := slices.Clone(fake.calls)
	fake.mu.Unlock()
	if !slices.Equal(calls, []string{"install tree", "remove nginx"}) {
		t.Errorf("package manager calls = %q", calls)
	}
}
