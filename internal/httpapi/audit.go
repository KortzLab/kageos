package httpapi

import (
	"net/http"
	"strconv"
	"time"

	"github.com/KortzLab/kageos/internal/audit"
	"github.com/KortzLab/kageos/internal/auth"
)

// Audit modules, as shown in the audit log.
const (
	moduleAuth      = "auth"
	moduleFiles     = "files"
	moduleProcesses = "processes"
	moduleTerminal  = "terminal"
)

// record writes an audit entry for an action by a signed-in account.
func (a *api) record(r *http.Request, sess auth.Session, module, action, target string, err error) {
	result, detail := audit.ResultOf(err)
	a.Audit.Record(r.Context(), audit.Entry{
		AccountID: sess.AccountID, Actor: sess.Username, IP: clientIP(r),
		Module: module, Action: action, Target: target, Result: result, Detail: detail,
	})
}

type auditEntry struct {
	ID     int64     `json:"id"`
	Time   time.Time `json:"time"`
	Actor  string    `json:"actor"`
	IP     string    `json:"ip"`
	Module string    `json:"module"`
	Action string    `json:"action"`
	Target string    `json:"target"`
	Result string    `json:"result"`
	Detail string    `json:"detail"`
	Via    string    `json:"via"`
}

// listAudit returns audit entries, newest first: ?module= filters,
// ?before=<id> pages back. Admins only.
func (a *api) listAudit(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	if !requireAdmin(w, sess) {
		return
	}
	q := r.URL.Query()
	before, _ := strconv.ParseInt(q.Get("before"), 10, 64)
	limit, _ := strconv.Atoi(q.Get("limit"))
	list, err := a.Audit.List(r.Context(), audit.Query{Before: before, Module: q.Get("module"), Limit: limit})
	if err != nil {
		a.writeServiceError(w, r, err)
		return
	}
	out := make([]auditEntry, 0, len(list))
	for _, e := range list {
		out = append(out, auditEntry{
			ID: e.ID, Time: e.Time.UTC(), Actor: e.Actor, IP: e.IP, Module: e.Module, Action: e.Action,
			Target: e.Target, Result: string(e.Result), Detail: e.Detail, Via: e.Via,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

// confirmationRequired is the error code of a destructive action asked for
// without a recent confirmation; the desktop then asks for the password and
// code and tries again.
const confirmationRequired = "confirmation_required"

// requireConfirmed refuses a destructive action unless the session
// confirmed the password and code in the last auth.ConfirmFor.
func (a *api) requireConfirmed(w http.ResponseWriter, r *http.Request, sess auth.Session, module, action, target string) bool {
	if a.Auth.Confirmed(sess) {
		return true
	}
	a.Audit.Record(r.Context(), audit.Entry{
		AccountID: sess.AccountID, Actor: sess.Username, IP: clientIP(r), Module: module, Action: action,
		Target: target, Result: audit.Denied, Detail: "not confirmed",
	})
	writeError(w, http.StatusForbidden, confirmationRequired, "Confirm with your password and code to continue.")
	return false
}

func (a *api) confirm(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	var req struct {
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if decodeJSON(w, r, &req) != nil {
		return
	}
	err := a.Auth.Confirm(r.Context(), sess, req.Password, req.Code, client(r))
	a.record(r, sess, moduleAuth, "confirm", "", err)
	if err != nil {
		a.writeServiceError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
