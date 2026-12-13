package httpapi

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAppWebhook(t *testing.T) {
	srv := newTestServer(t)
	token, err := srv.auth.PrepareSetup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	admin := &session{t: t, h: srv.h, ip: "192.0.2.10"}
	runSetup(t, admin, token, srv.clock.now())

	app := map[string]any{
		"name": "site", "repo": "https://github.com/owner/site.git", "branch": "main", "runtime": "node",
		"build": "npm ci", "start": "node server.js", "port": 3000, "run_user": "alice",
	}
	rec := admin.send(http.MethodPost, "/api/apps", app)
	if rec.Code != http.StatusOK {
		t.Fatalf("create app = %d %s", rec.Code, rec.Body)
	}
	secret := decode[map[string]string](t, rec)["webhook_secret"]
	if len(secret) != 64 {
		t.Fatalf("webhook secret = %q", secret)
	}
	// Commands run on the server, so changing apps needs terminal access.
	operator := enrol(t, srv, admin, "olga", "operator", map[string]string{"terminal": "none"})
	if rec := operator.send(http.MethodPost, "/api/apps", map[string]any{"name": "other"}); rec.Code != http.StatusForbidden {
		t.Errorf("operator without terminal access creating an app = %d", rec.Code)
	}

	hook := func(body string, headers map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "https://kageos.test/api/hooks/apps/site", bytes.NewReader([]byte(body)))
		req.RemoteAddr = "140.82.112.1:443"
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		srv.h.ServeHTTP(rec, req)
		return rec
	}
	sign := func(body string) string {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(body))
		return "sha256=" + hex.EncodeToString(mac.Sum(nil))
	}

	push := `{"ref":"refs/heads/main"}`
	if rec := hook(push, map[string]string{"X-Hub-Signature-256": "sha256=" + strings.Repeat("0", 64)}); rec.Code != http.StatusUnauthorized {
		t.Errorf("forged signature = %d", rec.Code)
	}
	if rec := hook(push, nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("no signature = %d", rec.Code)
	}
	if rec := hook(`{"zen":"hi"}`, map[string]string{"X-Hub-Signature-256": sign(`{"zen":"hi"}`), "X-GitHub-Event": "ping"}); rec.Code != http.StatusOK {
		t.Errorf("ping = %d %s", rec.Code, rec.Body)
	}
	other := `{"ref":"refs/heads/dev"}`
	if rec := hook(other, map[string]string{"X-Hub-Signature-256": sign(other)}); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "ignored") {
		t.Errorf("push to another branch = %d %s", rec.Code, rec.Body)
	}
	rec = hook(push, map[string]string{"X-Hub-Signature-256": sign(push)})
	if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), "deploying") {
		t.Errorf("signed push = %d %s", rec.Code, rec.Body)
	}

	entries := decode[[]auditEntry](t, admin.send(http.MethodGet, "/api/audit?module=sites", nil))
	var denied int
	for _, e := range entries {
		if e.Actor == "webhook" && e.Result == "denied" {
			denied++
		}
	}
	if denied != 2 {
		t.Errorf("audit has %d refused webhooks, want 2", denied)
	}
}
