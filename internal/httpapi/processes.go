package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"

	"github.com/KortzLab/kageos/internal/auth"
	"github.com/KortzLab/kageos/internal/procs"
	"github.com/KortzLab/kageos/internal/sysusers"
)

// processActor returns the UID that process actions are checked against:
// the Linux user the panel account is mapped to.
func processActor(sess auth.Session) (int, error) {
	u, err := sysusers.Lookup(sess.LinuxUser)
	if err != nil {
		return 0, fmt.Errorf("mapped linux user: %w", err)
	}
	return u.UID, nil
}

func (a *api) signalProcess(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	pid, err := strconv.Atoi(r.PathValue("pid"))
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "No such process.")
		return
	}
	var req struct {
		Signal string `json:"signal"`
	}
	if decodeJSON(w, r, &req) != nil {
		return
	}
	if !slices.Contains(procs.Signals, req.Signal) {
		writeInvalid(w, "signal", "Use TERM, KILL or HUP.")
		return
	}
	actor, err := processActor(sess)
	if err != nil {
		a.writeServiceError(w, r, err)
		return
	}
	err = procs.Signal(pid, req.Signal, actor)
	a.Log.Info("process signal", "account_id", sess.AccountID, "linux_user", sess.LinuxUser, "pid", pid, "signal", req.Signal, "err", err)
	a.writeProcessResult(w, r, sess, err)
}

func (a *api) reniceProcess(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	pid, err := strconv.Atoi(r.PathValue("pid"))
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "No such process.")
		return
	}
	var req struct {
		Nice *int `json:"nice"`
	}
	if decodeJSON(w, r, &req) != nil {
		return
	}
	if req.Nice == nil || *req.Nice < -20 || *req.Nice > 19 {
		writeInvalid(w, "nice", "Use a niceness from -20 (highest priority) to 19 (lowest).")
		return
	}
	actor, err := processActor(sess)
	if err != nil {
		a.writeServiceError(w, r, err)
		return
	}
	err = procs.SetNice(pid, *req.Nice, actor)
	a.Log.Info("process niceness", "account_id", sess.AccountID, "linux_user", sess.LinuxUser, "pid", pid, "nice", *req.Nice, "err", err)
	a.writeProcessResult(w, r, sess, err)
}

func (a *api) writeProcessResult(w http.ResponseWriter, r *http.Request, sess auth.Session, err error) {
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, procs.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "The process has already exited.")
	case errors.Is(err, procs.ErrProtected):
		writeError(w, http.StatusForbidden, "protected", "This process cannot be changed from the panel: it is init or KageOS itself.")
	case errors.Is(err, procs.ErrNotPermitted):
		writeError(w, http.StatusForbidden, "permission_denied",
			fmt.Sprintf("Your Linux user %s may not change this process. Only its owner or root can, and only root can raise a priority.", sess.LinuxUser))
	default:
		a.writeServiceError(w, r, err)
	}
}
