package httpapi

import (
	"errors"
	"net/http"
	"slices"
	"strconv"

	"github.com/KortzLab/kageos/internal/auth"
	"github.com/KortzLab/kageos/internal/jobs"
)

// need wraps a handler that needs a permission, answering 403 without it.
func (a *api) need(m auth.Module, l auth.Level, next func(http.ResponseWriter, *http.Request, auth.Session)) http.HandlerFunc {
	return a.requireSession(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		if !sess.Permissions.Can(m, l) {
			writeForbidden(w)
			return
		}
		next(w, r, sess)
	})
}

func writeForbidden(w http.ResponseWriter) {
	writeError(w, http.StatusForbidden, "forbidden", "Your account is not allowed to do this. An admin can change its permissions.")
}

// jobModules are the modules whose work runs as jobs. Seeing jobs needs
// read access to one of them; cancelling one needs write access to its own.
var jobModules = []auth.Module{auth.ModPackages, auth.ModServices, auth.ModDocker, auth.ModSites, auth.ModDatabases, auth.ModBackups}

func canSeeJobs(sess auth.Session) bool {
	return slices.ContainsFunc(jobModules, func(m auth.Module) bool { return sess.Permissions.Can(m, auth.Read) })
}

func (a *api) listJobs(w http.ResponseWriter, _ *http.Request, sess auth.Session) {
	if !canSeeJobs(sess) {
		writeForbidden(w)
		return
	}
	writeJSON(w, http.StatusOK, a.Jobs.List())
}

// getJob returns a job and its output from ?from=<offset> on.
func (a *api) getJob(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	if !canSeeJobs(sess) {
		writeForbidden(w)
		return
	}
	from, _ := strconv.ParseInt(r.URL.Query().Get("from"), 10, 64)
	info, output, next, dropped, err := a.Jobs.Get(r.PathValue("id"), from)
	if errors.Is(err, jobs.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "No such job. Old jobs are forgotten after a while.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": info, "output": string(output), "next": next, "dropped": dropped})
}

func (a *api) cancelJob(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	info, _, _, _, err := a.Jobs.Get(r.PathValue("id"), 0)
	if errors.Is(err, jobs.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "No such job.")
		return
	}
	if !sess.Permissions.Can(auth.Module(info.Module), auth.Write) {
		writeForbidden(w)
		return
	}
	err = a.Jobs.Cancel(r.PathValue("id"))
	a.record(r, sess, "jobs", "cancel", "job "+r.PathValue("id"), err)
	if errors.Is(err, jobs.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "No such job.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
