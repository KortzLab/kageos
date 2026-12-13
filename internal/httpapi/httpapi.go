// Package httpapi routes the kaged HTTP API and serves the embedded frontend.
package httpapi

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"time"

	"golang.org/x/time/rate"

	"github.com/KortzLab/kageos/internal/assistant"
	"github.com/KortzLab/kageos/internal/audit"
	"github.com/KortzLab/kageos/internal/auth"
	"github.com/KortzLab/kageos/internal/backups"
	"github.com/KortzLab/kageos/internal/catalogue"
	"github.com/KortzLab/kageos/internal/compose"
	"github.com/KortzLab/kageos/internal/deploys"
	"github.com/KortzLab/kageos/internal/files"
	"github.com/KortzLab/kageos/internal/jobs"
	"github.com/KortzLab/kageos/internal/packages"
	"github.com/KortzLab/kageos/internal/services"
	"github.com/KortzLab/kageos/internal/sites"
	"github.com/KortzLab/kageos/internal/stream"
	"github.com/KortzLab/kageos/internal/terminal"
)

// contentSecurityPolicy allows only same-origin resources, no inline
// scripts and no framing. Inline styles are allowed because the terminal
// emulator writes its theme and cell sizes into <style> elements at run
// time; scripts stay limited to the bundled files.
const contentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
	"base-uri 'none'; object-src 'none'; frame-ancestors 'none'; form-action 'self'"

// maxBodyBytes bounds every JSON request body.
const maxBodyBytes = 64 << 10

// Options holds what the handlers need.
type Options struct {
	DB    *sql.DB
	Auth  *auth.Service
	Audit *audit.Log
	Jobs  *jobs.Manager
	// Packages is nil where no supported package manager exists.
	Packages packages.Manager
	Services services.Manager
	Docker   DockerEngine
	// Compose keeps Compose projects; Catalogue lists ready-made ones.
	Compose   *compose.Store
	Catalogue *catalogue.Catalogue
	// Sites keeps the websites nginx serves; ACME says where certificates
	// come from.
	Sites *sites.Manager
	// Assistant runs conversations with a language model.
	Assistant *assistant.Manager
	// Metrics reads the server's metrics for the assistant.
	Metrics Metrics
	// Backups runs backup plans with restic.
	Backups *backups.Manager
	// Databases manages the database servers; nil where unsupported.
	Databases DatabaseServers
	// Deploys keeps apps deployed from Git.
	Deploys *deploys.Manager
	ACME    sites.ACME
	// InstallDocker installs Docker Engine, writing progress to out.
	InstallDocker func(ctx context.Context, out io.Writer) error
	Terminal      *terminal.Manager
	Snippets      *terminal.Snippets
	Stream        *stream.Hub
	Files         *files.Client
	Uploads       *files.Uploads
	// MaxUpload is the largest file that may be uploaded, in bytes.
	MaxUpload int64
	Static    fs.FS // the built frontend
	Log       *slog.Logger
	// SessionRecheck is how often open terminals re-validate the panel
	// session behind them. Zero means once a minute.
	SessionRecheck time.Duration
}

type api struct {
	Options
	// signInLimit throttles every endpoint that checks a secret: setup tokens,
	// passwords and codes.
	signInLimit    *ipLimiter
	sessionRecheck time.Duration
}

// New returns the handler for every request kaged serves.
func New(o Options) http.Handler {
	a := &api{
		Options: o,
		// 5 attempts a minute, with a burst of 10 for typing mistakes.
		signInLimit:    newIPLimiter(rate.Every(12*time.Second), 10),
		sessionRecheck: cmp.Or(o.SessionRecheck, defaultSessionRecheck),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", a.health)

	mux.HandleFunc("GET /api/setup", a.setupStatus)
	mux.Handle("POST /api/setup/start", a.signInLimit.wrap(http.HandlerFunc(a.setupStart)))
	mux.Handle("POST /api/setup/complete", a.signInLimit.wrap(http.HandlerFunc(a.setupComplete)))

	mux.Handle("POST /api/auth/login", a.signInLimit.wrap(http.HandlerFunc(a.login)))
	mux.HandleFunc("POST /api/auth/logout", a.logout)
	mux.HandleFunc("GET /api/auth/session", a.requireSession(a.session))
	mux.HandleFunc("GET /api/auth/sessions", a.requireSession(a.sessions))
	mux.HandleFunc("POST /api/auth/activity", a.requireSession(a.activity))
	mux.Handle("POST /api/auth/confirm", a.signInLimit.wrap(a.requireSession(a.confirm)))
	// Every route below needs a permission in a module; need answers 403
	// without it. The desktop hides what an account cannot use, but this
	// is what enforces it.
	mux.HandleFunc("GET /api/audit", a.need(auth.ModAudit, auth.Read, a.listAudit))
	mux.HandleFunc("GET /api/jobs", a.requireSession(a.listJobs))
	mux.HandleFunc("GET /api/jobs/{id}", a.requireSession(a.getJob))
	mux.HandleFunc("POST /api/jobs/{id}/cancel", a.requireSession(a.cancelJob))
	mux.HandleFunc("GET /api/packages/{name}", a.need(auth.ModPackages, auth.Read, a.packageInfo))
	mux.HandleFunc("POST /api/packages/install", a.need(auth.ModPackages, auth.Write, a.changePackages(false)))
	mux.HandleFunc("POST /api/packages/remove", a.need(auth.ModPackages, auth.Write, a.changePackages(true)))
	mux.HandleFunc("GET /api/services", a.need(auth.ModServices, auth.Read, a.listServices))
	mux.HandleFunc("GET /api/services/{name}", a.need(auth.ModServices, auth.Read, a.getService))
	mux.HandleFunc("POST /api/services/{name}/{action}", a.need(auth.ModServices, auth.Write, a.serviceAction))
	mux.HandleFunc("PUT /api/auth/session-timeout", a.requireSession(a.setSessionTimeout))
	mux.HandleFunc("DELETE /api/auth/sessions/{id}", a.requireSession(a.revokeSession))

	mux.HandleFunc("POST /api/terminal/sessions", a.need(auth.ModTerminal, auth.Write, a.startTerminal))
	mux.HandleFunc("GET /api/terminal/sessions", a.need(auth.ModTerminal, auth.Write, a.listTerminals))
	mux.HandleFunc("DELETE /api/terminal/sessions/{id}", a.need(auth.ModTerminal, auth.Write, a.closeTerminal))
	mux.HandleFunc("GET /api/terminal/sessions/{id}/attach", a.need(auth.ModTerminal, auth.Write, a.attachTerminal))
	mux.HandleFunc("GET /api/terminal/snippets", a.need(auth.ModTerminal, auth.Write, a.listSnippets))
	mux.HandleFunc("POST /api/terminal/snippets", a.need(auth.ModTerminal, auth.Write, a.addSnippet))
	mux.HandleFunc("DELETE /api/terminal/snippets/{id}", a.need(auth.ModTerminal, auth.Write, a.deleteSnippet))
	// Topics are checked as they are subscribed to.
	mux.HandleFunc("GET /api/stream", a.requireSession(a.streamUpdates))
	mux.HandleFunc("POST /api/processes/{pid}/signal", a.need(auth.ModProcesses, auth.Write, a.signalProcess))
	mux.HandleFunc("POST /api/processes/{pid}/nice", a.need(auth.ModProcesses, auth.Write, a.reniceProcess))
	a.registerFileRoutes(mux)
	a.registerAccountRoutes(mux)
	a.registerDockerRoutes(mux)
	a.registerComposeRoutes(mux)
	a.registerSiteRoutes(mux)
	a.registerDeployRoutes(mux)
	a.registerDatabaseRoutes(mux)
	a.registerBackupRoutes(mux)
	a.registerAssistantRoutes(mux)

	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "No such endpoint.")
	})
	mux.Handle("/", frontend(o.Static))

	// Rejects state-changing requests from other origins, using the
	// Sec-Fetch-Site and Origin headers every current browser sends.
	csrf := http.NewCrossOriginProtection()
	csrf.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusForbidden, "cross_origin", "Cross-origin requests are not allowed.")
	}))
	return securityHeaders(csrf.Handler(mux))
}

func (a *api) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := a.DB.PingContext(ctx); err != nil {
		a.Log.Error("health check failed", "err", err)
		writeError(w, http.StatusServiceUnavailable, "unavailable", "The database is not reachable.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

// errBadRequest has already been answered; the handler only has to return.
var errBadRequest = errors.New("bad request")

// decodeJSON reads a JSON request body into v. Requiring the JSON content
// type means a plain HTML form can never reach a state-changing endpoint.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any) error {
	if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "Send the request body as application/json.")
		return errBadRequest
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", fmt.Sprintf("The request body is not valid: %v.", err))
		return errBadRequest
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	// The status line is already sent; an encoding error here means the
	// client went away.
	_ = json.NewEncoder(w).Encode(body)
}

type errorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	// Field names the form field at fault, for validation errors.
	Field string `json:"field,omitempty"`
}

// writeError sends the error shape every API endpoint uses:
// {"error": {"code": "...", "message": "..."}}.
func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]errorDetail{"error": {Code: code, Message: message}})
}

func writeInvalid(w http.ResponseWriter, field, message string) {
	writeJSON(w, http.StatusUnprocessableEntity, map[string]errorDetail{
		"error": {Code: "invalid_input", Message: message, Field: field},
	})
}

// writeServiceError maps errors from the service layer to responses, and
// logs the ones the client cannot act on.
func (a *api) writeServiceError(w http.ResponseWriter, r *http.Request, err error) {
	var (
		verr *auth.ValidationError
		serr *terminal.SnippetError
	)
	switch {
	case errors.As(err, &verr):
		writeInvalid(w, verr.Field, verr.Message)
	case errors.As(err, &serr):
		writeInvalid(w, serr.Field, serr.Message)
	case errors.Is(err, auth.ErrInvalidCredentials):
		writeError(w, http.StatusUnauthorized, "invalid_credentials",
			"The username, password or code is not correct. After repeated failures, sign-in is paused for a while.")
	case errors.Is(err, auth.ErrNoSession):
		writeError(w, http.StatusUnauthorized, "unauthenticated", "Sign in to continue.")
	case errors.Is(err, auth.ErrSetupToken):
		writeError(w, http.StatusForbidden, "invalid_setup_token",
			"This setup link is invalid or has expired. Restart kaged to print a new one.")
	case errors.Is(err, auth.ErrSetupComplete):
		writeError(w, http.StatusConflict, "setup_complete", "Setup is already complete. Sign in instead.")
	default:
		a.Log.Error("request failed", "method", r.Method, "path", r.URL.Path, "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "The server could not complete the request. The kaged log has details.")
	}
}
