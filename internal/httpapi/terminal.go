package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os/exec"
	"time"

	"github.com/coder/websocket"

	"github.com/KortzLab/kageos/internal/auth"
	"github.com/KortzLab/kageos/internal/docker"
	"github.com/KortzLab/kageos/internal/terminal"
)

const (
	maxTerminalCols = 1000
	maxTerminalRows = 500
	// terminalWriteTimeout bounds how long one write to a browser may take
	// before the connection is dropped; output is kept for reattaching.
	terminalWriteTimeout = 10 * time.Second
	// defaultSessionRecheck is how often an attached terminal confirms that
	// the panel session behind it is still valid, so revoking a session or
	// signing out also cuts off its open terminals.
	defaultSessionRecheck = time.Minute
)

// WebSocket close codes in the private range, telling the browser whether
// reconnecting makes sense.
const (
	// closeReplaced: another browser attached. Reconnecting would take the
	// session back and start a tug of war.
	closeReplaced websocket.StatusCode = 4001
	// closeTooSlow: the browser fell behind. Reconnecting catches up.
	closeTooSlow websocket.StatusCode = 4002
	// closeSignedOut: the panel session ended. Sign in again first.
	closeSignedOut websocket.StatusCode = 4003
)

func validSize(cols, rows int) bool {
	return cols >= 1 && cols <= maxTerminalCols && rows >= 1 && rows <= maxTerminalRows
}

func (a *api) startTerminal(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	var req struct {
		Cols int `json:"cols"`
		Rows int `json:"rows"`
		// Container, if set, opens a shell inside that container instead.
		Container string `json:"container"`
	}
	if decodeJSON(w, r, &req) != nil {
		return
	}
	if !validSize(req.Cols, req.Rows) {
		writeError(w, http.StatusUnprocessableEntity, "invalid_input", "The terminal size is out of range.")
		return
	}
	cols, rows := uint16(req.Cols), uint16(req.Rows) //nolint:gosec // checked by validSize
	var (
		s   *terminal.Session
		err error
	)
	target := "as " + sess.LinuxUser
	if req.Container == "" {
		s, err = a.Terminal.Start(sess.AccountID, sess.LinuxUser, cols, rows)
	} else {
		if !sess.Permissions.Can(auth.ModDocker, auth.Write) {
			writeForbidden(w)
			return
		}
		if !docker.ValidName(req.Container) {
			writeInvalid(w, "container", "Not a valid container name or ID.")
			return
		}
		cli, lookErr := exec.LookPath("docker")
		if lookErr != nil {
			writeError(w, http.StatusServiceUnavailable, "docker_unavailable", "The docker command is not installed on this server.")
			return
		}
		target = "container " + req.Container + " as " + sess.LinuxUser
		// The command is fixed; only the validated container name varies.
		s, err = a.Terminal.StartProgram(sess.AccountID, sess.LinuxUser, cli, []string{
			"exec", "-it", req.Container, "sh", "-c", "if command -v bash >/dev/null 2>&1; then exec bash; else exec sh; fi",
		}, cols, rows)
	}
	if s != nil {
		target = "session " + s.ID + " " + target
	}
	a.record(r, sess, moduleTerminal, "open", target, err)
	if err != nil {
		a.writeTerminalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": s.ID})
}

type terminalResponse struct {
	ID         string    `json:"id"`
	CreatedAt  time.Time `json:"created_at"`
	LastActive time.Time `json:"last_active"`
	Attached   bool      `json:"attached"`
}

func (a *api) listTerminals(w http.ResponseWriter, _ *http.Request, sess auth.Session) {
	list := a.Terminal.List(sess.AccountID)
	out := make([]terminalResponse, 0, len(list))
	for _, s := range list {
		out = append(out, terminalResponse{ID: s.ID, CreatedAt: s.CreatedAt.UTC(), LastActive: s.LastActive.UTC(), Attached: s.Attached})
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *api) closeTerminal(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	err := a.Terminal.Close(sess.AccountID, r.PathValue("id"))
	a.record(r, sess, moduleTerminal, "close", "session "+r.PathValue("id"), err)
	if err != nil {
		a.writeTerminalError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) writeTerminalError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, terminal.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "No such terminal session. It may have exited.")
	case errors.Is(err, terminal.ErrLimit):
		writeError(w, http.StatusConflict, "too_many_sessions", "This account already has the maximum number of terminal sessions. Close one first.")
	default:
		a.writeServiceError(w, r, err)
	}
}

// terminalControl is a JSON text message from the browser. Keyboard input
// travels separately, as binary messages.
type terminalControl struct {
	Type string `json:"type"`
	Cols int    `json:"cols"`
	Rows int    `json:"rows"`
}

// attachTerminal connects a browser to a session over a WebSocket. Output
// and input are binary messages carrying raw terminal bytes. The browser
// sends {"type":"resize","cols":..,"rows":..} as text; the server sends
// {"type":"exit","code":..} as text when the shell exits.
func (a *api) attachTerminal(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	s, err := a.Terminal.Get(sess.AccountID, r.PathValue("id"))
	if err != nil {
		a.writeTerminalError(w, r, err)
		return
	}
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		a.writeServiceError(w, r, auth.ErrNoSession)
		return
	}
	// Accept rejects an Origin whose host differs from the request's, which
	// stops other sites from opening a terminal with the user's cookie.
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer conn.CloseNow() //nolint:errcheck // closing an already closed connection is fine
	conn.SetReadLimit(maxBodyBytes)

	// The request context ends with the handler, not with the connection,
	// so a context of its own stops the reader and the session check.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	replay, att := s.Attach()
	defer s.Detach(att)
	write := func(typ websocket.MessageType, p []byte) error {
		writeCtx, cancelWrite := context.WithTimeout(ctx, terminalWriteTimeout)
		defer cancelWrite()
		return conn.Write(writeCtx, typ, p)
	}
	if len(replay) > 0 {
		if err := write(websocket.MessageBinary, replay); err != nil {
			return
		}
	}

	go a.readTerminalInput(ctx, cancel, conn, s)
	go a.watchSession(ctx, cancel, conn, cookie.Value)

	for {
		select {
		case chunk, ok := <-att.Output():
			if !ok {
				a.endAttachment(conn, s, att, write)
				return
			}
			if err := write(websocket.MessageBinary, chunk); err != nil {
				return
			}
		case <-ctx.Done():
			return
		}
	}
}

func (a *api) endAttachment(conn *websocket.Conn, s *terminal.Session, att *terminal.Attachment, write func(websocket.MessageType, []byte) error) {
	switch att.Reason() {
	case terminal.Exited:
		msg, _ := json.Marshal(map[string]any{"type": "exit", "code": s.ExitCode()})
		if write(websocket.MessageText, msg) == nil {
			_ = conn.Close(websocket.StatusNormalClosure, "shell exited")
		}
	case terminal.Replaced:
		_ = conn.Close(closeReplaced, "attached in another window")
	case terminal.TooSlow:
		_ = conn.Close(closeTooSlow, "connection too slow")
	case terminal.Detached:
	}
}

func (a *api) readTerminalInput(ctx context.Context, cancel context.CancelFunc, conn *websocket.Conn, s *terminal.Session) {
	defer cancel()
	for {
		typ, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		if typ == websocket.MessageBinary {
			if err := s.Write(data); err != nil {
				return
			}
			continue
		}
		var msg terminalControl
		if json.Unmarshal(data, &msg) != nil || msg.Type != "resize" || !validSize(msg.Cols, msg.Rows) {
			_ = conn.Close(websocket.StatusUnsupportedData, "unknown control message")
			return
		}
		if err := s.Resize(uint16(msg.Cols), uint16(msg.Rows)); err != nil { //nolint:gosec // checked by validSize
			return
		}
	}
}

func (a *api) watchSession(ctx context.Context, cancel context.CancelFunc, conn *websocket.Conn, token string) {
	ticker := time.NewTicker(a.sessionRecheck)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := a.Auth.Authenticate(ctx, token); err != nil {
				_ = conn.Close(closeSignedOut, "signed out")
				cancel()
				return
			}
		}
	}
}
