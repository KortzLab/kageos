package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/pquerna/otp/totp"

	"github.com/KortzLab/kageos/internal/auth"
)

const wsWait = 10 * time.Second

// terminalFixture is a running kaged API with one signed-in admin, mapped
// to the user running the tests.
type terminalFixture struct {
	t      *testing.T
	server *httptest.Server
	srv    testServer
	token  string
}

func newTerminalFixture(t *testing.T) *terminalFixture {
	t.Helper()
	srv := newTestServer(t)
	ctx := context.Background()
	setupToken, err := srv.auth.PrepareSetup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	enrolment, err := srv.auth.StartSetup(ctx, setupToken)
	if err != nil {
		t.Fatal(err)
	}
	code, err := totp.GenerateCode(enrolment.TOTPSecret, srv.clock.now())
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := srv.auth.CompleteSetup(ctx, auth.SetupInput{
		Token: setupToken, Username: "admin", Password: "correct horse battery",
		LinuxUser: currentUser(t), Code: code,
	}, auth.Client{IP: "192.0.2.10"})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(srv.h)
	t.Cleanup(server.Close)
	return &terminalFixture{t: t, server: server, srv: srv, token: token}
}

// request sends an authenticated API request and returns the status and body.
func (f *terminalFixture) request(method, path, body string) (int, []byte) {
	f.t.Helper()
	req, err := http.NewRequest(method, f.server.URL+path, strings.NewReader(body))
	if err != nil {
		f.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: f.token}) //nolint:gosec // a request cookie; attributes do not apply
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer resp.Body.Close() //nolint:errcheck // read fully below
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		f.t.Fatal(err)
	}
	return resp.StatusCode, data
}

// start opens a terminal session and returns its ID.
func (f *terminalFixture) start() string {
	f.t.Helper()
	status, data := f.request(http.MethodPost, "/api/terminal/sessions", `{"cols":80,"rows":24}`)
	if status != http.StatusCreated {
		f.t.Fatalf("start status = %d", status)
	}
	var body struct{ ID string }
	if err := json.Unmarshal(data, &body); err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { f.request(http.MethodDelete, "/api/terminal/sessions/"+body.ID, "") })
	return body.ID
}

// dial opens the attach WebSocket. On failure it returns the HTTP status
// the server refused the upgrade with.
func (f *terminalFixture) dial(id string, header http.Header) (*websocket.Conn, int, error) {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), wsWait)
	defer cancel()
	url := "ws" + strings.TrimPrefix(f.server.URL, "http") + "/api/terminal/sessions/" + id + "/attach"
	conn, resp, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPHeader: header})
	status := 0
	if resp != nil {
		status = resp.StatusCode
		if resp.Body != nil {
			_ = resp.Body.Close()
		}
	}
	if conn != nil {
		f.t.Cleanup(func() { _ = conn.CloseNow() })
	}
	return conn, status, err
}

func (f *terminalFixture) attach(id string) *websocket.Conn {
	f.t.Helper()
	conn, _, err := f.dial(id, http.Header{
		"Cookie": {sessionCookie + "=" + f.token},
		"Origin": {f.server.URL},
	})
	if err != nil {
		f.t.Fatalf("attach: %v", err)
	}
	return conn
}

func send(t *testing.T, conn *websocket.Conn, typ websocket.MessageType, data string) {
	t.Helper()
	if err := conn.Write(context.Background(), typ, []byte(data)); err != nil {
		t.Fatal(err)
	}
}

// readUntil reads binary output until it contains want.
func readUntil(t *testing.T, conn *websocket.Conn, want string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), wsWait)
	defer cancel()
	var got strings.Builder
	for !strings.Contains(got.String(), want) {
		typ, data, err := conn.Read(ctx)
		if err != nil || typ != websocket.MessageBinary {
			t.Fatalf("stream ended before %q appeared: %v; output %q", want, err, got.String())
		}
		got.Write(data)
	}
}

// readText skips output and returns the next text message.
func readText(t *testing.T, conn *websocket.Conn) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), wsWait)
	defer cancel()
	for {
		typ, data, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("no text message before the stream ended: %v", err)
		}
		if typ == websocket.MessageText {
			return string(data)
		}
	}
}

func closeStatus(t *testing.T, conn *websocket.Conn) websocket.StatusCode {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), wsWait)
	defer cancel()
	for {
		if _, _, err := conn.Read(ctx); err != nil {
			return websocket.CloseStatus(err)
		}
	}
}

func TestTerminalSessionsEndpoints(t *testing.T) {
	f := newTerminalFixture(t)

	if status, _ := f.request(http.MethodPost, "/api/terminal/sessions", `{"cols":0,"rows":24}`); status != http.StatusUnprocessableEntity {
		t.Errorf("start with zero columns status = %d, want 422", status)
	}
	id := f.start()

	var list []struct {
		ID       string
		Attached bool
	}
	_, data := f.request(http.MethodGet, "/api/terminal/sessions", "")
	if err := json.Unmarshal(data, &list); err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != id || list[0].Attached {
		t.Errorf("list = %+v", list)
	}

	if status, _ := f.request(http.MethodDelete, "/api/terminal/sessions/"+id, ""); status != http.StatusNoContent {
		t.Errorf("close status = %d", status)
	}
	if status, _ := f.request(http.MethodDelete, "/api/terminal/sessions/"+id, ""); status != http.StatusNotFound {
		t.Errorf("closing twice status = %d, want 404", status)
	}
}

func TestTerminalInputOutputAndResize(t *testing.T) {
	f := newTerminalFixture(t)
	conn := f.attach(f.start())

	// Arithmetic, so the expected text differs from the echoed command.
	send(t, conn, websocket.MessageBinary, "echo $((40+2))\n")
	readUntil(t, conn, "42")

	send(t, conn, websocket.MessageText, `{"type":"resize","cols":120,"rows":40}`)
	send(t, conn, websocket.MessageBinary, "stty size\n")
	readUntil(t, conn, "40 120")
}

func TestTerminalReattachReplaysOutput(t *testing.T) {
	f := newTerminalFixture(t)
	id := f.start()
	first := f.attach(id)
	send(t, first, websocket.MessageBinary, "echo $((6*7))\n")
	readUntil(t, first, "42")

	second := f.attach(id)
	readUntil(t, second, "42")
	if code := closeStatus(t, first); code != closeReplaced {
		t.Errorf("replaced browser closed with %d, want %d", code, closeReplaced)
	}
}

func TestTerminalExitMessage(t *testing.T) {
	f := newTerminalFixture(t)
	conn := f.attach(f.start())

	send(t, conn, websocket.MessageBinary, "exit 7\n")
	msg := readText(t, conn)
	if msg != `{"code":7,"type":"exit"}` {
		t.Errorf("exit message = %q", msg)
	}
	if code := closeStatus(t, conn); code != websocket.StatusNormalClosure {
		t.Errorf("close status = %d, want normal closure", code)
	}
}

func TestTerminalRejectsUnknownControl(t *testing.T) {
	f := newTerminalFixture(t)
	conn := f.attach(f.start())

	send(t, conn, websocket.MessageText, `{"type":"run","command":"id"}`)
	if code := closeStatus(t, conn); code != websocket.StatusUnsupportedData {
		t.Errorf("close status = %d, want unsupported data", code)
	}
}

func TestTerminalAttachChecks(t *testing.T) {
	f := newTerminalFixture(t)
	id := f.start()

	tests := []struct {
		name     string
		id       string
		header   http.Header
		wantCode int
	}{
		{"no session cookie", id, http.Header{"Origin": {f.server.URL}}, http.StatusUnauthorized},
		{"another site", id, http.Header{"Cookie": {sessionCookie + "=" + f.token}, "Origin": {"https://attacker.example"}}, http.StatusForbidden},
		{"unknown session", "nope", http.Header{"Cookie": {sessionCookie + "=" + f.token}, "Origin": {f.server.URL}}, http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, status, err := f.dial(tt.id, tt.header)
			if err == nil {
				t.Fatal("attach succeeded")
			}
			if status != tt.wantCode {
				t.Errorf("status = %d, want %d", status, tt.wantCode)
			}
		})
	}
}

func TestTerminalClosesWhenSignedOut(t *testing.T) {
	f := newTerminalFixture(t)
	conn := f.attach(f.start())

	if err := f.srv.auth.Logout(context.Background(), f.token); err != nil {
		t.Fatal(err)
	}
	if code := closeStatus(t, conn); code != closeSignedOut {
		t.Errorf("close status = %d, want %d", code, closeSignedOut)
	}
}
