package httpapi

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/KortzLab/kageos/internal/audit"
	"github.com/KortzLab/kageos/internal/auth"
	"github.com/KortzLab/kageos/internal/sysusers"
)

// sessionCookie carries the session token. The __Host- prefix makes the
// browser refuse it unless it is Secure, host-only and scoped to "/".
const sessionCookie = "__Host-kageos_session"

func setSessionCookie(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		Secure:   true,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
}

func clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Path:     "/",
		MaxAge:   -1,
		Secure:   true,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
}

func client(r *http.Request) auth.Client {
	return auth.Client{IP: clientIP(r), UserAgent: r.UserAgent()}
}

type accountResponse struct {
	Username  string `json:"username"`
	LinuxUser string `json:"linux_user"`
	Role      string `json:"role"`
	// Home is the mapped Linux user's home folder, where the file manager
	// opens; empty if the user no longer exists.
	Home string `json:"home"`
	// SessionTimeout is how many minutes without activity end the session,
	// and SessionExpiresAt when it ends regardless.
	SessionTimeout   int       `json:"session_timeout_minutes"`
	SessionExpiresAt time.Time `json:"session_expires_at"`
	// Permissions are the account's level in every module, for the desktop
	// to show only what it can use.
	Permissions map[string]string `json:"permissions"`
}

func (a *api) setupStatus(w http.ResponseWriter, r *http.Request) {
	done, err := a.Auth.SetupComplete(r.Context())
	if err != nil {
		a.writeServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"complete": done})
}

func (a *api) setupStart(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token string `json:"token"`
	}
	if decodeJSON(w, r, &req) != nil {
		return
	}
	enrolment, err := a.Auth.StartSetup(r.Context(), req.Token)
	if err != nil {
		a.writeServiceError(w, r, err)
		return
	}
	type linuxUser struct {
		Name string `json:"name"`
		UID  int    `json:"uid"`
		Home string `json:"home"`
	}
	users := make([]linuxUser, 0, len(enrolment.LinuxUsers))
	for _, u := range enrolment.LinuxUsers {
		users = append(users, linuxUser{Name: u.Name, UID: u.UID, Home: u.Home})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"totp_secret":             enrolment.TOTPSecret,
		"totp_url":                enrolment.TOTPURL,
		"linux_users":             users,
		"hostname":                a.Auth.Hostname,
		"session_timeout_minutes": int(enrolment.IdleTimeout / time.Minute),
		"session_max_hours":       int(a.Auth.AbsoluteTimeout / time.Hour),
	})
}

func (a *api) setupComplete(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token          string `json:"token"`
		Username       string `json:"username"`
		Password       string `json:"password"`
		LinuxUser      string `json:"linux_user"`
		Code           string `json:"code"`
		SessionTimeout int    `json:"session_timeout_minutes"`
	}
	if decodeJSON(w, r, &req) != nil {
		return
	}
	token, codes, err := a.Auth.CompleteSetup(r.Context(), auth.SetupInput{
		Token: req.Token, Username: req.Username, Password: req.Password, LinuxUser: req.LinuxUser, Code: req.Code,
		IdleTimeout: time.Duration(req.SessionTimeout) * time.Minute,
	}, client(r))
	if err != nil {
		a.writeServiceError(w, r, err)
		return
	}
	if sess, err := a.Auth.Authenticate(r.Context(), token); err == nil {
		a.record(r, sess, moduleAuth, "setup", "linux user "+req.LinuxUser, nil)
	}
	setSessionCookie(w, token)
	writeJSON(w, http.StatusOK, map[string][]string{"recovery_codes": codes})
}

func (a *api) login(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if decodeJSON(w, r, &req) != nil {
		return
	}
	token, err := a.Auth.Login(r.Context(), auth.Credentials(req), client(r))
	if err != nil {
		// Failed sign-ins name what was typed, not an account, and say why
		// only as far as the sign-in screen does.
		if errors.Is(err, auth.ErrInvalidCredentials) {
			a.Audit.Record(r.Context(), audit.Entry{
				Actor: clip(req.Username, 64), IP: clientIP(r), Module: moduleAuth, Action: "sign-in",
				Result: audit.Denied, Detail: err.Error(),
			})
		}
		a.writeServiceError(w, r, err)
		return
	}
	if sess, err := a.Auth.Authenticate(r.Context(), token); err == nil {
		a.record(r, sess, moduleAuth, "sign-in", "", nil)
	}
	setSessionCookie(w, token)
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		sess, authErr := a.Auth.Authenticate(r.Context(), c.Value)
		if err := a.Auth.Logout(r.Context(), c.Value); err != nil {
			a.writeServiceError(w, r, err)
			return
		}
		if authErr == nil {
			a.record(r, sess, moduleAuth, "sign-out", "", nil)
		}
	}
	clearSessionCookie(w)
	w.WriteHeader(http.StatusNoContent)
}

// requireSession runs next only for a request with a valid session.
func (a *api) requireSession(next func(http.ResponseWriter, *http.Request, auth.Session)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookie)
		if err != nil {
			a.writeServiceError(w, r, auth.ErrNoSession)
			return
		}
		sess, err := a.Auth.Authenticate(r.Context(), c.Value)
		if err != nil {
			if errors.Is(err, auth.ErrNoSession) {
				clearSessionCookie(w)
			}
			a.writeServiceError(w, r, err)
			return
		}
		next(w, r, sess)
	}
}

func (a *api) session(w http.ResponseWriter, _ *http.Request, sess auth.Session) {
	resp := accountResponse{
		Username: sess.Username, LinuxUser: sess.LinuxUser, Role: sess.Role,
		SessionTimeout: int(sess.IdleTimeout / time.Minute), SessionExpiresAt: sess.ExpiresAt.UTC(),
		Permissions: levels(sess.Permissions),
	}
	if u, err := sysusers.Lookup(sess.LinuxUser); err == nil {
		resp.Home = u.Home
	}
	writeJSON(w, http.StatusOK, resp)
}

// activity records that the person is using the desktop. The browser
// calls it at most once a minute while there are keys, clicks or scrolling;
// other requests do not keep a session alive.
func (a *api) activity(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	if err := a.Auth.Touch(r.Context(), sess); err != nil {
		a.writeServiceError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) setSessionTimeout(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	var req struct {
		Minutes int `json:"minutes"`
	}
	if decodeJSON(w, r, &req) != nil {
		return
	}
	err := a.Auth.SetIdleTimeout(r.Context(), sess.AccountID, time.Duration(req.Minutes)*time.Minute)
	a.record(r, sess, moduleAuth, "set session timeout", strconv.Itoa(req.Minutes)+" minutes", err)
	if err != nil {
		a.writeServiceError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) sessions(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	list, err := a.Auth.Sessions(r.Context(), sess.AccountID)
	if err != nil {
		a.writeServiceError(w, r, err)
		return
	}
	type sessionResponse struct {
		ID         string    `json:"id"`
		CreatedAt  time.Time `json:"created_at"`
		LastSeenAt time.Time `json:"last_seen_at"`
		IP         string    `json:"ip"`
		UserAgent  string    `json:"user_agent"`
		Current    bool      `json:"current"`
	}
	out := make([]sessionResponse, 0, len(list))
	for _, s := range list {
		out = append(out, sessionResponse{
			ID: s.ID, CreatedAt: s.CreatedAt.UTC(), LastSeenAt: s.LastSeenAt.UTC(),
			IP: s.IP, UserAgent: s.UserAgent, Current: s.ID == sess.ID,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *api) revokeSession(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	err := a.Auth.RevokeSession(r.Context(), sess.AccountID, r.PathValue("id"))
	a.record(r, sess, moduleAuth, "revoke session", "session "+r.PathValue("id"), err)
	if err != nil {
		if errors.Is(err, auth.ErrNoSession) {
			writeError(w, http.StatusNotFound, "not_found", "No such session.")
			return
		}
		a.writeServiceError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// clip shortens what someone typed before it goes into the audit log.
func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
