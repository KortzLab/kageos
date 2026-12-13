package httpapi

import (
	"context"
	"net/http"
	"testing"
	"time"
)

func TestBackups(t *testing.T) {
	srv := newTestServer(t)
	token, err := srv.auth.PrepareSetup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	admin := &session{t: t, h: srv.h, ip: "192.0.2.10"}
	result := runSetup(t, admin, token, srv.clock.now())
	viewer := enrol(t, srv, admin, "vic", "viewer", nil)
	operator := enrol(t, srv, admin, "olga", "operator", map[string]string{"terminal": "none"})

	plan := map[string]any{
		"name": "site", "paths": []string{"/var/www"}, "databases": true,
		"target":   map[string]any{"kind": "local", "path": "/var/backups/site"},
		"schedule": "daily", "at": "03:30", "keep_daily": 7,
	}
	// A plan reads any file as root, so making one needs terminal access.
	if rec := operator.send(http.MethodPost, "/api/backups", plan); rec.Code != http.StatusForbidden {
		t.Errorf("operator without terminal access = %d", rec.Code)
	}
	if rec := viewer.send(http.MethodPost, "/api/backups", plan); rec.Code != http.StatusForbidden {
		t.Errorf("viewer creating = %d", rec.Code)
	}
	rec := admin.send(http.MethodPost, "/api/backups", plan)
	if rec.Code != http.StatusOK {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	password := decode[map[string]string](t, rec)["password"]
	if len(password) != 64 {
		t.Errorf("password = %q", password)
	}
	plan["paths"] = []string{"relative/path"}
	if rec := admin.send(http.MethodPut, "/api/backups/site", plan); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("relative path = %d", rec.Code)
	}

	list := decode[map[string]any](t, viewer.send(http.MethodGet, "/api/backups", nil))
	plans, _ := list["plans"].([]any)
	if list["restic"] != "" || len(plans) != 1 {
		t.Fatalf("list = %v", list)
	}
	if p, _ := plans[0].(map[string]any); p["next_run"] == nil || p["name"] != "site" {
		t.Errorf("plan = %v", p)
	}

	if rec := admin.send(http.MethodPost, "/api/backups/site/restore", map[string]string{"snapshot": "--target=/etc"}); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("option-like snapshot = %d", rec.Code)
	}
	if rec := admin.send(http.MethodPost, "/api/backups/nope/run", nil); rec.Code != http.StatusNotFound {
		t.Errorf("unknown plan = %d", rec.Code)
	}
	// Without restic, a run fails as a job and the plan says why.
	rec = admin.send(http.MethodPost, "/api/backups/site/run", nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("run = %d", rec.Code)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if info, _ := srv.jobs.Wait(ctx, decode[map[string]string](t, rec)["job"]); info.Error == "" {
		t.Errorf("run without restic = %+v", info)
	}

	// The password and deleting need a confirmation.
	if rec := admin.send(http.MethodPost, "/api/backups/site/password", nil); rec.Code != http.StatusForbidden {
		t.Errorf("unconfirmed password = %d", rec.Code)
	}
	if rec := admin.send(http.MethodDelete, "/api/backups/site", nil); rec.Code != http.StatusForbidden {
		t.Errorf("unconfirmed delete = %d", rec.Code)
	}
	srv.clock.t = srv.clock.t.Add(30 * time.Second)
	admin.send(http.MethodPost, "/api/auth/confirm", map[string]string{"password": "correct horse battery", "code": totpCode(t, result.secret, srv.clock.now())})
	if got := decode[map[string]string](t, admin.send(http.MethodPost, "/api/backups/site/password", nil))["password"]; got != password {
		t.Errorf("shown password = %q, want %q", got, password)
	}
	if rec := admin.send(http.MethodDelete, "/api/backups/site", nil); rec.Code != http.StatusNoContent {
		t.Errorf("confirmed delete = %d", rec.Code)
	}
}
