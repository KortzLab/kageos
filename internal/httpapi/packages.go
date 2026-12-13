package httpapi

import (
	"context"
	"net/http"
	"strings"

	"github.com/KortzLab/kageos/internal/auth"
	"github.com/KortzLab/kageos/internal/jobs"
	"github.com/KortzLab/kageos/internal/packages"
)

const modulePackages = "packages"

// packageManager answers 501 where no supported package manager exists.
func (a *api) packageManager(w http.ResponseWriter) (packages.Manager, bool) {
	if a.Packages == nil {
		writeError(w, http.StatusNotImplemented, "unsupported", packages.ErrUnsupported.Error()+".")
		return nil, false
	}
	return a.Packages, true
}

// packageInfo reports whether a package is installed, and which version.
func (a *api) packageInfo(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	m, ok := a.packageManager(w)
	if !ok || !requireAdmin(w, sess) {
		return
	}
	name := r.PathValue("name")
	if !packages.ValidName(name) {
		writeInvalid(w, "name", "Not a valid package name.")
		return
	}
	version, err := m.Installed(r.Context(), name)
	if err != nil {
		a.writeServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"name": name, "manager": m.Name(), "installed": version != "", "version": version})
}

// changePackages starts a job that installs or removes packages. Removing
// can break what depends on them, so it needs a recent confirmation.
func (a *api) changePackages(remove bool) func(http.ResponseWriter, *http.Request, auth.Session) {
	return func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		m, ok := a.packageManager(w)
		if !ok || !requireAdmin(w, sess) {
			return
		}
		var req struct {
			Names []string `json:"names"`
		}
		if decodeJSON(w, r, &req) != nil {
			return
		}
		if len(req.Names) == 0 || len(req.Names) > 50 {
			writeInvalid(w, "names", "Name 1 to 50 packages.")
			return
		}
		for _, n := range req.Names {
			if !packages.ValidName(n) {
				writeInvalid(w, "names", n+" is not a valid package name.")
				return
			}
		}
		action, verb, run := "install", "Install", m.Install
		if remove {
			action, verb, run = "remove", "Remove", m.Remove
		}
		target := strings.Join(req.Names, " ")
		if remove && !a.requireConfirmed(w, r, sess, modulePackages, action, target) {
			return
		}
		names := req.Names
		id := a.Jobs.Start(jobs.Spec{
			Module: modulePackages, Action: action, Target: target, Title: verb + " " + target,
			Lock: modulePackages, AccountID: sess.AccountID, Actor: sess.Username, IP: clientIP(r),
		}, func(ctx context.Context, out *jobs.Output) error {
			return run(ctx, names, out)
		})
		writeJSON(w, http.StatusAccepted, map[string]string{"job": id})
	}
}
