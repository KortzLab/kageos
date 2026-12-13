package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/KortzLab/kageos/internal/auth"
	"github.com/KortzLab/kageos/internal/jobs"
	"github.com/KortzLab/kageos/internal/services"
)

const moduleServices = "services"

func (a *api) listServices(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	if !requireAdmin(w, sess) {
		return
	}
	list, err := a.Services.List(r.Context())
	if err != nil {
		a.writeServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (a *api) getService(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	if !requireAdmin(w, sess) {
		return
	}
	u, err := a.Services.Get(r.Context(), r.PathValue("name"))
	if writeUnitError(w, err) {
		return
	}
	writeJSON(w, http.StatusOK, u)
}

// serviceAction starts a job that starts, stops, restarts, enables or
// disables a unit. Stopping and disabling need a recent confirmation.
func (a *api) serviceAction(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	if !requireAdmin(w, sess) {
		return
	}
	name, action := r.PathValue("name"), services.Action(r.PathValue("action"))
	if writeUnitError(w, services.Check(name, action)) {
		return
	}
	if action.Destructive() && !a.requireConfirmed(w, r, sess, moduleServices, string(action), name) {
		return
	}
	id := a.Jobs.Start(jobs.Spec{
		Module: moduleServices, Action: string(action), Target: name,
		Title: capitalize(string(action)) + " " + name, Lock: "unit:" + name,
		AccountID: sess.AccountID, Actor: sess.Username, IP: clientIP(r),
	}, func(ctx context.Context, out *jobs.Output) error {
		out.Line(capitalize(string(action)) + " " + name)
		if err := a.Services.Do(ctx, name, action); err != nil {
			return err
		}
		if u, err := a.Services.Get(ctx, name); err == nil {
			out.Line("Now " + u.ActiveState + " (" + u.SubState + "), " + u.FileState)
		}
		return nil
	})
	writeJSON(w, http.StatusAccepted, map[string]string{"job": id})
}

// writeUnitError answers for err, if there is one, and reports whether it did.
func writeUnitError(w http.ResponseWriter, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, services.ErrInvalid):
		writeInvalid(w, "name", "Not a valid unit name; name a .service, .socket or .timer unit.")
	case errors.Is(err, services.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "No such unit.")
	case errors.Is(err, services.ErrSelf):
		writeError(w, http.StatusConflict, "self", "KageOS cannot stop, restart or disable itself from the panel. Use kage on the server.")
	default:
		writeInvalid(w, "action", err.Error())
	}
	return true
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return string(s[0]-'a'+'A') + s[1:]
}
