package httpapi

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/KortzLab/kageos/internal/audit"
	"github.com/KortzLab/kageos/internal/auth"
)

const moduleAccounts = "accounts"

func (a *api) registerAccountRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/accounts", a.need(auth.ModAccounts, auth.Read, a.listAccounts))
	mux.HandleFunc("POST /api/accounts/invitations", a.need(auth.ModAccounts, auth.Write, a.invite))
	mux.HandleFunc("DELETE /api/accounts/invitations/{id}", a.need(auth.ModAccounts, auth.Write, a.cancelInvitation))
	mux.HandleFunc("PATCH /api/accounts/{id}", a.need(auth.ModAccounts, auth.Write, a.updateAccount))
	mux.HandleFunc("DELETE /api/accounts/{id}", a.need(auth.ModAccounts, auth.Write, a.deleteAccount))
	mux.Handle("POST /api/enrol/start", a.signInLimit.wrap(http.HandlerFunc(a.enrolStart)))
	mux.Handle("POST /api/enrol/complete", a.signInLimit.wrap(http.HandlerFunc(a.enrolComplete)))
}

// levels turns per-module levels into what the desktop reads.
func levels(p map[auth.Module]auth.Level) map[string]string {
	out := map[string]string{}
	for m, l := range p {
		out[string(m)] = l.String()
	}
	return out
}

// parseLevels reads per-module changes sent by the desktop.
func parseLevels(in map[string]string) (map[auth.Module]auth.Level, bool) {
	out := map[auth.Module]auth.Level{}
	for m, s := range in {
		l, ok := auth.ParseLevel(s)
		if !ok {
			return nil, false
		}
		out[auth.Module(m)] = l
	}
	return out, true
}

type accountItem struct {
	ID          int64             `json:"id"`
	Username    string            `json:"username"`
	LinuxUser   string            `json:"linux_user"`
	Role        string            `json:"role"`
	Changes     map[string]string `json:"changes"`
	Permissions map[string]string `json:"permissions"`
	Disabled    bool              `json:"disabled"`
	CreatedAt   time.Time         `json:"created_at"`
	LastSeen    *time.Time        `json:"last_seen"`
}

type invitationItem struct {
	ID        int64     `json:"id"`
	Username  string    `json:"username"`
	LinuxUser string    `json:"linux_user"`
	Role      string    `json:"role"`
	ExpiresAt time.Time `json:"expires_at"`
}

// listAccounts returns what the Accounts app shows: accounts, pending
// invitations, the roles' defaults and the Linux users to choose from.
func (a *api) listAccounts(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	accounts, err := a.Auth.Accounts(r.Context())
	if err != nil {
		a.writeServiceError(w, r, err)
		return
	}
	invitations, err := a.Auth.Invitations(r.Context())
	if err != nil {
		a.writeServiceError(w, r, err)
		return
	}
	users, err := a.Auth.LinuxUsers()
	if err != nil {
		a.writeServiceError(w, r, err)
		return
	}
	out := map[string]any{}
	items := make([]accountItem, 0, len(accounts))
	for _, acc := range accounts {
		item := accountItem{
			ID: acc.ID, Username: acc.Username, LinuxUser: acc.LinuxUser, Role: acc.Role,
			Changes: levels(acc.Changes), Permissions: levels(acc.Permissions), Disabled: acc.Disabled, CreatedAt: acc.CreatedAt.UTC(),
		}
		if !acc.LastSeen.IsZero() {
			seen := acc.LastSeen.UTC()
			item.LastSeen = &seen
		}
		items = append(items, item)
	}
	invs := make([]invitationItem, 0, len(invitations))
	for _, i := range invitations {
		invs = append(invs, invitationItem{ID: i.ID, Username: i.Username, LinuxUser: i.LinuxUser, Role: i.Role, ExpiresAt: i.ExpiresAt.UTC()})
	}
	roles := map[string]map[string]string{}
	for _, role := range auth.Roles {
		roles[role] = levels(auth.Defaults(role))
	}
	modules := make([]string, 0, len(auth.Modules))
	for _, m := range auth.Modules {
		modules = append(modules, string(m))
	}
	names := make([]string, 0, len(users))
	for _, u := range users {
		names = append(names, u.Name)
	}
	out["accounts"], out["invitations"], out["roles"], out["modules"], out["linux_users"] = items, invs, roles, modules, names
	writeJSON(w, http.StatusOK, out)
}

func (a *api) invite(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	var req struct {
		Username    string            `json:"username"`
		LinuxUser   string            `json:"linux_user"`
		Role        string            `json:"role"`
		Permissions map[string]string `json:"permissions"`
	}
	if decodeJSON(w, r, &req) != nil {
		return
	}
	changes, ok := parseLevels(req.Permissions)
	if !ok {
		writeInvalid(w, "permissions", "Use none, read or write for each module.")
		return
	}
	token, expires, err := a.Auth.Invite(r.Context(), auth.InviteInput{
		Username: req.Username, LinuxUser: req.LinuxUser, Role: req.Role, Changes: changes, By: sess.AccountID,
	})
	a.record(r, sess, moduleAccounts, "invite", req.Username+" as "+req.Role+", linux user "+req.LinuxUser, err)
	if err != nil {
		a.writeServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"token": token, "expires_at": expires.UTC()})
}

func (a *api) cancelInvitation(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	err := a.Auth.CancelInvitation(r.Context(), id)
	a.record(r, sess, moduleAccounts, "cancel invitation", "invitation "+r.PathValue("id"), err)
	if errors.Is(err, auth.ErrNoInvitation) {
		writeError(w, http.StatusNotFound, "not_found", "No such invitation.")
		return
	}
	if err != nil {
		a.writeServiceError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// updateAccount changes another account's role, permissions, Linux user or
// whether it is disabled. Every change needs a recent confirmation.
func (a *api) updateAccount(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var req struct {
		Role        *string            `json:"role"`
		LinuxUser   *string            `json:"linux_user"`
		Permissions *map[string]string `json:"permissions"`
		Disabled    *bool              `json:"disabled"`
	}
	if decodeJSON(w, r, &req) != nil {
		return
	}
	change := auth.AccountChange{Role: req.Role, LinuxUser: req.LinuxUser, Disabled: req.Disabled}
	if req.Permissions != nil {
		changes, ok := parseLevels(*req.Permissions)
		if !ok {
			writeInvalid(w, "permissions", "Use none, read or write for each module.")
			return
		}
		change.Changes = &changes
	}
	target := "account " + r.PathValue("id")
	if !a.requireConfirmed(w, r, sess, moduleAccounts, "change", target) {
		return
	}
	err := a.Auth.UpdateAccount(r.Context(), id, change)
	a.record(r, sess, moduleAccounts, "change", target+describeChange(req.Role, req.LinuxUser, req.Disabled, req.Permissions != nil), err)
	a.writeAccountResult(w, r, err)
}

func describeChange(role, linuxUser *string, disabled *bool, permissions bool) string {
	var s string
	if role != nil {
		s += ", role " + *role
	}
	if linuxUser != nil {
		s += ", linux user " + *linuxUser
	}
	if disabled != nil {
		s += map[bool]string{true: ", disabled", false: ", enabled"}[*disabled]
	}
	if permissions {
		s += ", permissions"
	}
	return s
}

func (a *api) deleteAccount(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	target := "account " + r.PathValue("id")
	if !a.requireConfirmed(w, r, sess, moduleAccounts, "delete", target) {
		return
	}
	err := a.Auth.DeleteAccount(r.Context(), id)
	a.record(r, sess, moduleAccounts, "delete", target, err)
	a.writeAccountResult(w, r, err)
}

func (a *api) writeAccountResult(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, auth.ErrNoAccount):
		writeError(w, http.StatusNotFound, "not_found", "No such account.")
	case errors.Is(err, auth.ErrLastAdmin):
		writeError(w, http.StatusConflict, "last_admin", "This is the only admin. Make another account an admin first.")
	default:
		a.writeServiceError(w, r, err)
	}
}

func (a *api) enrolStart(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token string `json:"token"`
	}
	if decodeJSON(w, r, &req) != nil {
		return
	}
	e, err := a.Auth.StartEnrolment(r.Context(), req.Token)
	if errors.Is(err, auth.ErrNoInvitation) {
		writeError(w, http.StatusForbidden, "invalid_invitation", "This invitation link is not valid. It may have expired or been used; ask an admin for a new one.")
		return
	}
	if err != nil {
		a.writeServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"username": e.Username, "linux_user": e.LinuxUser, "role": e.Role,
		"totp_secret": e.TOTPSecret, "totp_url": e.TOTPURL, "hostname": a.Auth.Hostname,
		"session_timeout_minutes": int(e.IdleTimeout / time.Minute),
		"session_max_hours":       int(a.Auth.AbsoluteTimeout / time.Hour),
	})
}

func (a *api) enrolComplete(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token          string `json:"token"`
		Password       string `json:"password"`
		Code           string `json:"code"`
		SessionTimeout int    `json:"session_timeout_minutes"`
	}
	if decodeJSON(w, r, &req) != nil {
		return
	}
	token, codes, username, err := a.Auth.CompleteEnrolment(r.Context(), auth.EnrolInput{
		Token: req.Token, Password: req.Password, Code: req.Code,
		IdleTimeout: time.Duration(req.SessionTimeout) * time.Minute,
	}, client(r))
	if errors.Is(err, auth.ErrNoInvitation) {
		writeError(w, http.StatusForbidden, "invalid_invitation", "This invitation link is not valid. It may have expired or been used; ask an admin for a new one.")
		return
	}
	if err != nil {
		a.writeServiceError(w, r, err)
		return
	}
	if sess, err := a.Auth.Authenticate(r.Context(), token); err == nil {
		a.record(r, sess, moduleAccounts, "accept invitation", username, nil)
	} else {
		a.Audit.Record(r.Context(), audit.Entry{Actor: username, IP: clientIP(r), Module: moduleAccounts, Action: "accept invitation"})
	}
	setSessionCookie(w, token)
	writeJSON(w, http.StatusOK, map[string][]string{"recovery_codes": codes})
}
