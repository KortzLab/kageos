package compose

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/KortzLab/kageos/internal/catalogue"
	"github.com/KortzLab/kageos/internal/docker"
)

// TestCatalogueWithDocker installs an app from a local copy of the
// catalogue with the real docker compose, then removes it. It needs a
// Docker socket and the docker CLI, so it runs only where
// KAGEOS_CATALOGUE_DIR is set: in a container started by
// scripts/test-distros.sh.
func TestCatalogueWithDocker(t *testing.T) {
	dir := os.Getenv("KAGEOS_CATALOGUE_DIR")
	if dir == "" {
		t.Skip("needs Docker and the catalogue; run through scripts/test-distros.sh")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	files := httptest.NewServer(http.FileServer(http.Dir(dir)))
	defer files.Close()
	cat := &catalogue.Catalogue{URL: files.URL}

	apps, err := cat.Apps(ctx)
	if err != nil || len(apps) < 7 {
		t.Fatalf("Apps() = %d apps, %v", len(apps), err)
	}
	// Every template is valid and asks for nothing risky.
	for _, a := range apps {
		app, yaml, err := cat.App(ctx, a.ID)
		if err != nil {
			t.Fatal(err)
		}
		env, err := catalogue.Env(app, app.Port.Default, nil)
		if err != nil {
			t.Fatal(err)
		}
		warnings, err := Check(ctx, Project{Name: app.ID, YAML: yaml, Env: env})
		if err != nil || len(warnings) > 0 {
			t.Errorf("%s: %v, warnings %q", app.ID, err, warnings)
		}
	}

	app, yaml, err := cat.App(ctx, "redis")
	if err != nil {
		t.Fatal(err)
	}
	env, err := catalogue.Env(app, 16379, nil)
	if err != nil {
		t.Fatal(err)
	}
	store := &Store{Dir: t.TempDir()}
	name := "kageos-test-redis"
	if _, err := store.Save(ctx, Project{Name: name, YAML: yaml, Env: env}, true); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	t.Cleanup(func() { _ = store.Run(context.Background(), name, Down, &out) })
	if err := store.Run(ctx, name, Up, &out); err != nil {
		t.Fatalf("up: %v\n%s", err, out.String())
	}
	containers, err := docker.New().Containers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(containers, func(c docker.Container) bool { return c.Project == name })
	if i < 0 || containers[i].State != "running" {
		t.Fatalf("no running container for %s: %+v", name, containers)
	}
	t.Logf("installed redis: %s, %s", containers[i].Name, containers[i].Status)
	if err := store.Run(ctx, name, Down, &out); err != nil {
		t.Fatalf("down: %v\n%s", err, out.String())
	}
	if err := store.Delete(name); err != nil {
		t.Fatal(err)
	}
}
