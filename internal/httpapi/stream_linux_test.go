package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"os/exec"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func (f *terminalFixture) openStream() *websocket.Conn {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), wsWait)
	defer cancel()
	url := "ws" + f.server.URL[len("http"):] + "/api/stream"
	conn, resp, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPHeader: http.Header{
		"Cookie": {sessionCookie + "=" + f.token},
		"Origin": {f.server.URL},
	}})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		f.t.Fatalf("open stream: %v", err)
	}
	f.t.Cleanup(func() { _ = conn.CloseNow() })
	return conn
}

func readUpdate(t *testing.T, conn *websocket.Conn) (string, int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), wsWait)
	defer cancel()
	_, data, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read update: %v", err)
	}
	var msg struct {
		Topic string
		Data  int
	}
	if err := json.Unmarshal(data, &msg); err != nil {
		t.Fatal(err)
	}
	return msg.Topic, msg.Data
}

func TestStreamSubscriptions(t *testing.T) {
	f := newTerminalFixture(t)
	conn := f.openStream()

	send(t, conn, websocket.MessageText, `{"type":"subscribe","topic":"ticks"}`)
	topic, first := readUpdate(t, conn)
	if topic != "ticks" {
		t.Fatalf("topic = %q", topic)
	}
	if _, next := readUpdate(t, conn); next <= first {
		t.Errorf("updates did not advance: %d then %d", first, next)
	}

	send(t, conn, websocket.MessageText, `{"type":"unsubscribe","topic":"ticks"}`)
	// Drain what was already queued, then expect silence.
	deadline := time.Now().Add(200 * time.Millisecond)
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		_, _, err := conn.Read(ctx)
		cancel()
		if err != nil {
			return
		}
	}
	t.Error("updates kept arriving after unsubscribe")
}

func TestStreamRejectsUnknownTopics(t *testing.T) {
	f := newTerminalFixture(t)
	conn := f.openStream()
	send(t, conn, websocket.MessageText, `{"type":"subscribe","topic":"secrets"}`)
	if code := closeStatus(t, conn); code != websocket.StatusUnsupportedData {
		t.Errorf("close status = %d, want unsupported data", code)
	}
}

func TestStreamClosesWhenSignedOut(t *testing.T) {
	f := newTerminalFixture(t)
	conn := f.openStream()
	if err := f.srv.auth.Logout(context.Background(), f.token); err != nil {
		t.Fatal(err)
	}
	if code := closeStatus(t, conn); code != closeSignedOut {
		t.Errorf("close status = %d, want %d", code, closeSignedOut)
	}
}

func TestProcessEndpoints(t *testing.T) {
	f := newTerminalFixture(t)
	sleep := exec.Command("sleep", "600")
	if err := sleep.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = sleep.Process.Kill()
		_ = sleep.Wait()
	})
	pid := strconv.Itoa(sleep.Process.Pid)

	tests := []struct {
		name, path, body string
		want             int
	}{
		{"unknown signal", "/api/processes/" + pid + "/signal", `{"signal":"STOP"}`, http.StatusUnprocessableEntity},
		{"niceness out of range", "/api/processes/" + pid + "/nice", `{"nice":40}`, http.StatusUnprocessableEntity},
		{"niceness missing", "/api/processes/" + pid + "/nice", `{}`, http.StatusUnprocessableEntity},
		{"init", "/api/processes/1/signal", `{"signal":"KILL"}`, http.StatusForbidden},
		{"no such process", "/api/processes/4194304/signal", `{"signal":"TERM"}`, http.StatusNotFound},
		{"not a pid", "/api/processes/self/signal", `{"signal":"TERM"}`, http.StatusNotFound},
		{"lower the priority", "/api/processes/" + pid + "/nice", `{"nice":12}`, http.StatusNoContent},
		{"end the process", "/api/processes/" + pid + "/signal", `{"signal":"TERM"}`, http.StatusNoContent},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if status, body := f.request(http.MethodPost, tt.path, tt.body); status != tt.want {
				t.Errorf("status = %d, want %d: %s", status, tt.want, body)
			}
		})
	}

	_ = sleep.Wait()
	if status, ok := sleep.ProcessState.Sys().(syscall.WaitStatus); !ok || status.Signal() != syscall.SIGTERM {
		t.Errorf("sleep ended with %v, want SIGTERM", sleep.ProcessState)
	}
}
