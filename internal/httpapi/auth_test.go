package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"
)

// session drives the API like a browser on https://kageos.test: it sends
// same-origin fetch headers and keeps the session cookie.
type session struct {
	t      *testing.T
	h      http.Handler
	cookie *http.Cookie
	ip     string
}

func (s *session) send(method, target string, body any) *httptest.ResponseRecorder {
	s.t.Helper()
	var payload string
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			s.t.Fatal(err)
		}
		payload = string(raw)
	}
	req := httptest.NewRequest(method, "https://kageos.test"+target, strings.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.RemoteAddr = s.ip + ":50000"
	if s.cookie != nil {
		req.AddCookie(s.cookie)
	}
	rec := httptest.NewRecorder()
	s.h.ServeHTTP(rec, req)
	for _, c := range rec.Result().Cookies() {
		if c.Name == sessionCookie {
			s.cookie = c
			if c.MaxAge < 0 {
				s.cookie = nil
			}
		}
	}
	return rec
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.NewDecoder(rec.Body).Decode(&v); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), err)
	}
	return v
}

func totpCode(t *testing.T, secret string, now time.Time) string {
	t.Helper()
	code, err := totp.GenerateCodeCustom(secret, now, totp.ValidateOpts{Period: 30, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1})
	if err != nil {
		t.Fatal(err)
	}
	return code
}

type setupResult struct {
	secret string
	codes  []string
}

// runSetup completes the setup wizard through the API as the given browser.
func runSetup(t *testing.T, s *session, token string, now time.Time) setupResult {
	t.Helper()
	rec := s.send(http.MethodPost, "/api/setup/start", map[string]string{"token": token})
	if rec.Code != http.StatusOK {
		t.Fatalf("setup/start status = %d: %s", rec.Code, rec.Body)
	}
	start := decode[struct {
		Secret     string `json:"totp_secret"`
		URL        string `json:"totp_url"`
		LinuxUsers []struct {
			Name string `json:"name"`
		} `json:"linux_users"`
	}](t, rec)
	if len(start.LinuxUsers) < 2 || !strings.HasPrefix(start.URL, "otpauth://totp/") {
		t.Fatalf("setup/start = %+v", start)
	}

	rec = s.send(http.MethodPost, "/api/setup/complete", map[string]any{
		"token": token, "username": "admin", "password": "correct horse battery",
		"linux_user": "alice", "code": totpCode(t, start.Secret, now), "session_timeout_minutes": 30,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("setup/complete status = %d: %s", rec.Code, rec.Body)
	}
	done := decode[struct {
		Codes []string `json:"recovery_codes"`
	}](t, rec)
	return setupResult{secret: start.Secret, codes: done.Codes}
}

func TestSetupAndSignIn(t *testing.T) {
	srv := newTestServer(t)
	h, c := srv.h, srv.clock
	svc := srv.auth
	browser := &session{t: t, h: h, ip: "192.0.2.10"}

	rec := browser.send(http.MethodGet, "/api/setup", nil)
	if got := decode[map[string]bool](t, rec); got["complete"] {
		t.Fatal("setup reported complete on a new database")
	}
	rec = browser.send(http.MethodPost, "/api/setup/start", map[string]string{"token": "guessed"})
	if rec.Code != http.StatusForbidden {
		t.Errorf("setup/start with a wrong token status = %d, want 403", rec.Code)
	}

	token, err := svc.PrepareSetup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	result := runSetup(t, browser, token, c.now())
	if len(result.codes) != 10 {
		t.Errorf("got %d recovery codes, want 10", len(result.codes))
	}

	// Setup signs the new admin in.
	rec = browser.send(http.MethodGet, "/api/auth/session", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("session after setup status = %d", rec.Code)
	}
	// alice is not a real user in the test environment, so she has no home.
	// Setup chose a 30-minute idle timeout; the session ends 24 hours after
	// it began however active.
	want := accountResponse{
		Username: "admin", LinuxUser: "alice", Role: "admin",
		SessionTimeout: 30, SessionExpiresAt: c.now().Add(24 * time.Hour),
	}
	got := decode[accountResponse](t, rec)
	perms := got.Permissions
	got.Permissions = nil
	if !reflect.DeepEqual(got, want) {
		t.Errorf("session = %+v, want %+v", got, want)
	}
	if perms["accounts"] != "write" || perms["terminal"] != "write" {
		t.Errorf("admin permissions = %v", perms)
	}
	rec = browser.send(http.MethodGet, "/api/setup", nil)
	if got := decode[map[string]bool](t, rec); !got["complete"] {
		t.Error("setup not reported complete")
	}
	rec = browser.send(http.MethodPost, "/api/setup/start", map[string]string{"token": token})
	if rec.Code != http.StatusConflict {
		t.Errorf("setup/start after setup status = %d, want 409", rec.Code)
	}

	// Sign out, then sign in on a second browser with the next TOTP code.
	rec = browser.send(http.MethodPost, "/api/auth/logout", nil)
	if rec.Code != http.StatusNoContent || browser.cookie != nil {
		t.Fatalf("logout status = %d, cookie kept = %v", rec.Code, browser.cookie != nil)
	}
	if rec := browser.send(http.MethodGet, "/api/auth/session", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("session after logout status = %d, want 401", rec.Code)
	}

	c.t = c.t.Add(30 * time.Second)
	other := &session{t: t, h: h, ip: "192.0.2.20"}
	rec = other.send(http.MethodPost, "/api/auth/login", map[string]string{
		"username": "admin", "password": "wrong horse battery", "code": totpCode(t, result.secret, c.now()),
	})
	if rec.Code != http.StatusUnauthorized || decodeError(t, rec).Error.Code != "invalid_credentials" {
		t.Fatalf("login with a wrong password status = %d", rec.Code)
	}
	rec = other.send(http.MethodPost, "/api/auth/login", map[string]string{
		"username": "admin", "password": "correct horse battery", "code": result.codes[0],
	})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("login with a recovery code status = %d: %s", rec.Code, rec.Body)
	}
	if rec := other.send(http.MethodGet, "/api/auth/session", nil); rec.Code != http.StatusOK {
		t.Errorf("session after login status = %d", rec.Code)
	}
}

func TestSessionCookieAttributes(t *testing.T) {
	srv := newTestServer(t)
	h, c := srv.h, srv.clock
	token, err := srv.auth.PrepareSetup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	browser := &session{t: t, h: h, ip: "192.0.2.10"}
	runSetup(t, browser, token, c.now())

	got := browser.cookie
	if got == nil {
		t.Fatal("no session cookie set")
	}
	if !got.Secure || !got.HttpOnly || got.SameSite != http.SameSiteStrictMode || got.Path != "/" || got.Domain != "" {
		t.Errorf("cookie = %+v, want Secure, HttpOnly, SameSite=Strict, Path=/ and no Domain", got)
	}
	if len(got.Value) < 40 {
		t.Errorf("session token is only %d characters", len(got.Value))
	}
}

func TestSessionList(t *testing.T) {
	srv := newTestServer(t)
	h, c := srv.h, srv.clock
	token, err := srv.auth.PrepareSetup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	first := &session{t: t, h: h, ip: "192.0.2.10"}
	result := runSetup(t, first, token, c.now())

	c.t = c.t.Add(30 * time.Second)
	second := &session{t: t, h: h, ip: "192.0.2.20"}
	rec := second.send(http.MethodPost, "/api/auth/login", map[string]string{
		"username": "admin", "password": "correct horse battery", "code": totpCode(t, result.secret, c.now()),
	})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("login status = %d", rec.Code)
	}

	type item struct {
		ID      string `json:"id"`
		IP      string `json:"ip"`
		Current bool   `json:"current"`
	}
	list := decode[[]item](t, second.send(http.MethodGet, "/api/auth/sessions", nil))
	if len(list) != 2 {
		t.Fatalf("got %d sessions, want 2", len(list))
	}
	var firstID string
	for _, s := range list {
		if s.Current != (s.IP == "192.0.2.20") {
			t.Errorf("session from %s has current = %v", s.IP, s.Current)
		}
		if s.IP == "192.0.2.10" {
			firstID = s.ID
		}
	}

	if rec := second.send(http.MethodDelete, "/api/auth/sessions/"+firstID, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke status = %d", rec.Code)
	}
	if rec := first.send(http.MethodGet, "/api/auth/session", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("revoked session status = %d, want 401", rec.Code)
	}
	if rec := second.send(http.MethodDelete, "/api/auth/sessions/"+firstID, nil); rec.Code != http.StatusNotFound {
		t.Errorf("revoking twice status = %d, want 404", rec.Code)
	}
}

func TestProtectedEndpointsNeedSession(t *testing.T) {
	h, _ := newTestHandler(t)
	anonymous := &session{t: t, h: h, ip: "192.0.2.10"}
	for _, ep := range []struct{ method, target string }{
		{http.MethodGet, "/api/auth/session"},
		{http.MethodGet, "/api/auth/sessions"},
		{http.MethodDelete, "/api/auth/sessions/abc"},
	} {
		rec := anonymous.send(ep.method, ep.target, nil)
		if rec.Code != http.StatusUnauthorized || decodeError(t, rec).Error.Code != "unauthenticated" {
			t.Errorf("%s %s status = %d, want 401 unauthenticated", ep.method, ep.target, rec.Code)
		}
	}

	anonymous.cookie = &http.Cookie{Name: sessionCookie, Value: "forged", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode}
	rec := anonymous.send(http.MethodGet, "/api/auth/session", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("forged cookie status = %d, want 401", rec.Code)
	}
}

func TestCrossOriginRequestsAreRejected(t *testing.T) {
	h, _ := newTestHandler(t)
	req := httptest.NewRequest(http.MethodPost, "https://kageos.test/api/auth/login",
		strings.NewReader(`{"username":"admin","password":"x","code":"123456"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.Header.Set("Origin", "https://attacker.example")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden || decodeError(t, rec).Error.Code != "cross_origin" {
		t.Errorf("cross-site POST status = %d, want 403 cross_origin", rec.Code)
	}
}

func TestRequestBodies(t *testing.T) {
	h, _ := newTestHandler(t)
	tests := []struct {
		name        string
		contentType string
		body        string
		wantCode    int
		wantError   string
	}{
		{"form post", "application/x-www-form-urlencoded", "username=admin", http.StatusUnsupportedMediaType, "unsupported_media_type"},
		{"unknown field", "application/json", `{"username":"admin","admin":true}`, http.StatusBadRequest, "invalid_json"},
		{"not json", "application/json", `username=admin`, http.StatusBadRequest, "invalid_json"},
		{"too large", "application/json", `{"username":"` + strings.Repeat("a", maxBodyBytes) + `"}`, http.StatusBadRequest, "invalid_json"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(tt.body))
			req.Header.Set("Content-Type", tt.contentType)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tt.wantCode || decodeError(t, rec).Error.Code != tt.wantError {
				t.Errorf("status = %d, want %d %s", rec.Code, tt.wantCode, tt.wantError)
			}
		})
	}
}

func TestSignInRateLimit(t *testing.T) {
	h, _ := newTestHandler(t)
	attacker := &session{t: t, h: h, ip: "198.51.100.7"}
	attempt := func(s *session) int {
		return s.send(http.MethodPost, "/api/auth/login", map[string]string{
			"username": "admin", "password": "guess", "code": "123456",
		}).Code
	}

	for i := range 10 {
		if code := attempt(attacker); code != http.StatusUnauthorized {
			t.Fatalf("attempt %d status = %d, want 401", i+1, code)
		}
	}
	if code := attempt(attacker); code != http.StatusTooManyRequests {
		t.Errorf("attempt 11 status = %d, want 429", code)
	}
	// Other addresses are not affected.
	if code := attempt(&session{t: t, h: h, ip: "192.0.2.10"}); code != http.StatusUnauthorized {
		t.Errorf("other address status = %d, want 401", code)
	}
}

func TestSessionActivityAndTimeout(t *testing.T) {
	srv := newTestServer(t)
	token, err := srv.auth.PrepareSetup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	browser := &session{t: t, h: srv.h, ip: "192.0.2.10"}
	runSetup(t, browser, token, srv.clock.now())

	// Out of range is refused; in range applies at once.
	if rec := browser.send(http.MethodPut, "/api/auth/session-timeout", map[string]int{"minutes": 2}); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("session-timeout 2 minutes status = %d, want 422", rec.Code)
	}
	if rec := browser.send(http.MethodPut, "/api/auth/session-timeout", map[string]int{"minutes": 10}); rec.Code != http.StatusNoContent {
		t.Fatalf("session-timeout 10 minutes status = %d", rec.Code)
	}

	// Ordinary requests check the session without keeping it alive;
	// reported activity does.
	srv.clock.t = srv.clock.t.Add(9 * time.Minute)
	if rec := browser.send(http.MethodGet, "/api/auth/session", nil); rec.Code != http.StatusOK {
		t.Fatalf("session after 9 minutes status = %d", rec.Code)
	}
	if rec := browser.send(http.MethodPost, "/api/auth/activity", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("activity status = %d", rec.Code)
	}
	srv.clock.t = srv.clock.t.Add(9 * time.Minute)
	if rec := browser.send(http.MethodGet, "/api/auth/session", nil); rec.Code != http.StatusOK {
		t.Fatalf("session 9 minutes after activity status = %d", rec.Code)
	}
	srv.clock.t = srv.clock.t.Add(2 * time.Minute)
	if rec := browser.send(http.MethodGet, "/api/auth/session", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("session 11 minutes after activity status = %d, want 401", rec.Code)
	}
}

func TestAuditLogRecordsActions(t *testing.T) {
	srv := newTestServer(t)
	token, err := srv.auth.PrepareSetup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	browser := &session{t: t, h: srv.h, ip: "192.0.2.10"}
	runSetup(t, browser, token, srv.clock.now())
	browser.send(http.MethodPut, "/api/auth/session-timeout", map[string]int{"minutes": 30})

	// A failed sign-in from elsewhere names what was typed.
	stranger := &session{t: t, h: srv.h, ip: "198.51.100.9"}
	stranger.send(http.MethodPost, "/api/auth/login", map[string]string{"username": "root", "password": "guess", "code": "000000"})

	rec := browser.send(http.MethodGet, "/api/audit", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("audit status = %d", rec.Code)
	}
	got := decode[[]auditEntry](t, rec)
	if len(got) != 3 {
		t.Fatalf("audit = %+v", got)
	}
	want := []struct{ actor, ip, action, target, result string }{
		{"root", "198.51.100.9", "sign-in", "", "denied"},
		{"admin", "192.0.2.10", "set session timeout", "30 minutes", "ok"},
		{"admin", "192.0.2.10", "setup", "linux user alice", "ok"},
	}
	for i, w := range want {
		e := got[i]
		if e.Actor != w.actor || e.IP != w.ip || e.Action != w.action || e.Target != w.target || e.Result != w.result || e.Module != "auth" {
			t.Errorf("entry %d = %+v, want %+v", i, e, w)
		}
	}
	if strings.Contains(rec.Body.String(), "guess") {
		t.Error("the audit log contains a typed password")
	}

	rec = browser.send(http.MethodGet, "/api/audit?module=files", nil)
	if got := decode[[]auditEntry](t, rec); len(got) != 0 {
		t.Errorf("module filter gave %+v", got)
	}
}

func TestDestructiveActionsNeedConfirmation(t *testing.T) {
	srv := newTestServer(t).with(func(o *Options) { o.Packages = &fakePackages{} })
	token, err := srv.auth.PrepareSetup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	browser := &session{t: t, h: srv.h, ip: "192.0.2.10"}
	result := runSetup(t, browser, token, srv.clock.now())
	remove := map[string]any{"names": []string{"nginx"}}

	rec := browser.send(http.MethodPost, "/api/packages/remove", remove)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), confirmationRequired) {
		t.Fatalf("remove unconfirmed = %d %s", rec.Code, rec.Body)
	}

	srv.clock.t = srv.clock.t.Add(30 * time.Second)
	if rec := browser.send(http.MethodPost, "/api/auth/confirm", map[string]string{
		"password": "wrong horse battery", "code": totpCode(t, result.secret, srv.clock.now()),
	}); rec.Code != http.StatusUnauthorized {
		t.Errorf("confirm with a wrong password status = %d, want 401", rec.Code)
	}
	if rec := browser.send(http.MethodPost, "/api/auth/confirm", map[string]string{
		"password": "correct horse battery", "code": totpCode(t, result.secret, srv.clock.now()),
	}); rec.Code != http.StatusNoContent {
		t.Fatalf("confirm status = %d %s", rec.Code, rec.Body)
	}
	if rec := browser.send(http.MethodPost, "/api/packages/remove", remove); rec.Code != http.StatusAccepted {
		t.Errorf("remove after confirming = %d %s", rec.Code, rec.Body)
	}

	// Five minutes later it asks again.
	srv.clock.t = srv.clock.t.Add(5 * time.Minute)
	browser.send(http.MethodPost, "/api/auth/activity", nil)
	if rec := browser.send(http.MethodPost, "/api/packages/remove", remove); rec.Code != http.StatusForbidden {
		t.Errorf("remove after the confirmation expired = %d", rec.Code)
	}

	got := decode[[]auditEntry](t, browser.send(http.MethodGet, "/api/audit", nil))
	var actions []string
	for _, e := range got {
		actions = append(actions, e.Action+" "+e.Result)
	}
	for _, want := range []string{"remove denied", "confirm failed", "confirm ok"} {
		if !slices.Contains(actions, want) {
			t.Errorf("audit has %q, want %q among them", actions, want)
		}
	}
}

// enrol invites someone through the API and completes their enrolment in a
// new browser, returning that browser.
func enrol(t *testing.T, srv testServer, admin *session, username, role string, permissions map[string]string) *session {
	t.Helper()
	rec := admin.send(http.MethodPost, "/api/accounts/invitations", map[string]any{
		"username": username, "linux_user": "alice", "role": role, "permissions": permissions,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("invite status = %d %s", rec.Code, rec.Body)
	}
	token := decode[map[string]string](t, rec)["token"]
	browser := &session{t: t, h: srv.h, ip: "203.0.113.5"}
	rec = browser.send(http.MethodPost, "/api/enrol/start", map[string]string{"token": token})
	if rec.Code != http.StatusOK {
		t.Fatalf("enrol/start status = %d %s", rec.Code, rec.Body)
	}
	start := decode[map[string]any](t, rec)
	if start["username"] != username || start["role"] != role {
		t.Errorf("enrolment = %v", start)
	}
	rec = browser.send(http.MethodPost, "/api/enrol/complete", map[string]any{
		"token": token, "password": "another long password",
		"code": totpCode(t, start["totp_secret"].(string), srv.clock.now()), "session_timeout_minutes": 15,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("enrol/complete status = %d %s", rec.Code, rec.Body)
	}
	return browser
}

func TestRolesAreEnforced(t *testing.T) {
	srv := newTestServer(t).with(func(o *Options) { o.Packages = &fakePackages{} })
	token, err := srv.auth.PrepareSetup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	admin := &session{t: t, h: srv.h, ip: "192.0.2.10"}
	result := runSetup(t, admin, token, srv.clock.now())

	viewer := enrol(t, srv, admin, "vic", "viewer", nil)
	operator := enrol(t, srv, admin, "olga", "operator", map[string]string{"packages": "read"})

	cases := []struct {
		who    *session
		name   string
		method string
		path   string
		body   any
		want   int
	}{
		{viewer, "viewer reads files", http.MethodGet, "/api/files/list?path=/tmp", nil, 0},
		{viewer, "viewer writes files", http.MethodPost, "/api/files/mkdir", map[string]string{"path": "/tmp/x"}, http.StatusForbidden},
		{viewer, "viewer opens a terminal", http.MethodPost, "/api/terminal/sessions", map[string]int{"cols": 80, "rows": 24}, http.StatusForbidden},
		{viewer, "viewer signals a process", http.MethodPost, "/api/processes/1/signal", map[string]string{"signal": "TERM"}, http.StatusForbidden},
		{viewer, "viewer reads the audit log", http.MethodGet, "/api/audit", nil, http.StatusForbidden},
		{viewer, "viewer lists accounts", http.MethodGet, "/api/accounts", nil, http.StatusForbidden},
		{viewer, "viewer reads a package", http.MethodGet, "/api/packages/nginx", nil, http.StatusOK},
		{operator, "operator lists accounts", http.MethodGet, "/api/accounts", nil, http.StatusForbidden},
		{operator, "operator invites", http.MethodPost, "/api/accounts/invitations", map[string]string{"username": "eve", "linux_user": "alice", "role": "admin"}, http.StatusForbidden},
		{operator, "operator reads the audit log", http.MethodGet, "/api/audit", nil, http.StatusOK},
		{operator, "operator with packages read-only installs", http.MethodPost, "/api/packages/install", map[string]any{"names": []string{"tree"}}, http.StatusForbidden},
		{operator, "operator reads a package", http.MethodGet, "/api/packages/tree", nil, http.StatusOK},
	}
	for _, c := range cases {
		rec := c.who.send(c.method, c.path, c.body)
		if c.want == 0 {
			if rec.Code == http.StatusForbidden && strings.Contains(rec.Body.String(), `"forbidden"`) {
				t.Errorf("%s: forbidden", c.name)
			}
		} else if rec.Code != c.want {
			t.Errorf("%s: status %d, want %d (%s)", c.name, rec.Code, c.want, rec.Body)
		}
	}

	// The admin sees everyone; changing an account needs a confirmation,
	// and the last admin cannot be demoted.
	list := decode[map[string]any](t, admin.send(http.MethodGet, "/api/accounts", nil))
	accounts := list["accounts"].([]any)
	if len(accounts) != 3 {
		t.Fatalf("accounts = %v", accounts)
	}
	var adminID, vicID float64
	for _, a := range accounts {
		m := a.(map[string]any)
		switch m["username"] {
		case "admin":
			adminID = m["id"].(float64)
		case "vic":
			vicID = m["id"].(float64)
		}
	}
	path := func(id float64) string { return "/api/accounts/" + strconv.Itoa(int(id)) }
	if rec := admin.send(http.MethodPatch, path(vicID), map[string]any{"disabled": true}); rec.Code != http.StatusForbidden {
		t.Errorf("unconfirmed change status = %d", rec.Code)
	}
	srv.clock.t = srv.clock.t.Add(30 * time.Second)
	admin.send(http.MethodPost, "/api/auth/confirm", map[string]string{"password": "correct horse battery", "code": totpCode(t, result.secret, srv.clock.now())})
	if rec := admin.send(http.MethodPatch, path(adminID), map[string]any{"role": "viewer"}); rec.Code != http.StatusConflict {
		t.Errorf("demoting the last admin status = %d %s", rec.Code, rec.Body)
	}
	if rec := admin.send(http.MethodPatch, path(vicID), map[string]any{"disabled": true}); rec.Code != http.StatusNoContent {
		t.Fatalf("disable status = %d %s", rec.Code, rec.Body)
	}
	if rec := viewer.send(http.MethodGet, "/api/auth/session", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("a disabled account is still signed in: %d", rec.Code)
	}
}
