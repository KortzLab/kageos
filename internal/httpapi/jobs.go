package httpapi

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/KortzLab/kageos/internal/auth"
	"github.com/KortzLab/kageos/internal/jobs"
)

// Jobs are privileged; until roles exist (v1.0), only admins see them.
func requireAdmin(w http.ResponseWriter, sess auth.Session) bool {
	if sess.Role != "admin" {
		writeError(w, http.StatusForbidden, "forbidden", "Only admins can do this.")
		return false
	}
	return true
}

func (a *api) listJobs(w http.ResponseWriter, _ *http.Request, sess auth.Session) {
	if !requireAdmin(w, sess) {
		return
	}
	writeJSON(w, http.StatusOK, a.Jobs.List())
}

// getJob returns a job and its output from ?from=<offset> on.
func (a *api) getJob(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	if !requireAdmin(w, sess) {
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
	if !requireAdmin(w, sess) {
		return
	}
	err := a.Jobs.Cancel(r.PathValue("id"))
	a.record(r, sess, "jobs", "cancel", "job "+r.PathValue("id"), err)
	if errors.Is(err, jobs.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "No such job.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
