package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/KortzLab/kageos/internal/auth"
	"github.com/KortzLab/kageos/internal/backups"
	"github.com/KortzLab/kageos/internal/jobs"
	"github.com/KortzLab/kageos/internal/packages"
)

const moduleBackups = "backups"

func (a *api) registerBackupRoutes(mux *http.ServeMux) {
	if a.Backups == nil {
		return
	}
	read := func(h func(http.ResponseWriter, *http.Request, auth.Session)) http.HandlerFunc {
		return a.need(auth.ModBackups, auth.Read, h)
	}
	write := func(h func(http.ResponseWriter, *http.Request, auth.Session)) http.HandlerFunc {
		return a.need(auth.ModBackups, auth.Write, h)
	}
	mux.HandleFunc("GET /api/backups", read(a.listBackups))
	mux.HandleFunc("POST /api/backups/install", write(a.installRestic))
	mux.HandleFunc("GET /api/backups/ssh-key", write(a.backupKey))
	mux.HandleFunc("POST /api/backups", write(a.saveBackup(true)))
	mux.HandleFunc("PUT /api/backups/{name}", write(a.saveBackup(false)))
	mux.HandleFunc("DELETE /api/backups/{name}", write(a.deleteBackup))
	mux.HandleFunc("POST /api/backups/{name}/run", write(a.runBackup))
	mux.HandleFunc("GET /api/backups/{name}/snapshots", read(a.listSnapshots))
	mux.HandleFunc("POST /api/backups/{name}/restore", write(a.restoreSnapshot))
	mux.HandleFunc("POST /api/backups/{name}/password", write(a.backupPassword))
}

func (a *api) listBackups(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	plans, err := a.Backups.Store.List(r.Context())
	if err != nil {
		a.writeServiceError(w, r, err)
		return
	}
	type item struct {
		backups.Plan
		NextRun *time.Time `json:"next_run"`
	}
	items := make([]item, 0, len(plans))
	now := a.Backups.Store.Now()
	for _, p := range plans {
		after := p.CreatedAt
		if p.LastRunAt.After(after) {
			after = p.LastRunAt
		}
		it := item{Plan: p}
		if next := backups.Next(p, after.In(now.Location())); !next.IsZero() {
			it.NextRun = &next
		}
		items = append(items, it)
	}
	writeJSON(w, http.StatusOK, map[string]any{"restic": a.Backups.Available(r.Context()), "plans": items})
}

func (a *api) installRestic(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	id := a.Jobs.Start(jobs.Spec{
		Module: moduleBackups, Action: "install", Target: "restic", Title: "Install restic", Lock: "packages",
		AccountID: sess.AccountID, Actor: sess.Username, IP: clientIP(r),
	}, func(ctx context.Context, out *jobs.Output) error {
		return a.Backups.Install(ctx, out)
	})
	writeJSON(w, http.StatusAccepted, map[string]string{"job": id})
}

func (a *api) backupKey(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	key, err := a.Backups.PublicKey(r.Context())
	if err != nil {
		a.writeServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"public_key": key})
}

// saveBackup creates or changes a plan. A plan reads any file as root and
// can send it to another server, so this also needs terminal access.
// Creating returns the repository password, shown once.
func (a *api) saveBackup(create bool) func(http.ResponseWriter, *http.Request, auth.Session) {
	return func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		if !sess.Permissions.Can(auth.ModTerminal, auth.Write) {
			writeForbidden(w)
			return
		}
		var p backups.Plan
		if decodeJSON(w, r, &p) != nil {
			return
		}
		if !create {
			p.Name = r.PathValue("name")
		}
		err := a.Backups.Store.Save(r.Context(), p, create)
		a.record(r, sess, moduleBackups, map[bool]string{true: "create plan", false: "change plan"}[create], p.Name, err)
		if writeBackupError(w, err) {
			return
		}
		if !create {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		password, err := a.Backups.Store.Password(r.Context(), p.Name)
		if writeBackupError(w, err) {
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"password": password})
	}
}

func (a *api) deleteBackup(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	name := r.PathValue("name")
	if _, err := a.Backups.Store.Get(r.Context(), name); writeBackupError(w, err) {
		return
	}
	if !a.requireConfirmed(w, r, sess, moduleBackups, "delete plan", name) {
		return
	}
	err := a.Backups.Store.Delete(r.Context(), name)
	a.record(r, sess, moduleBackups, "delete plan", name, err)
	if writeBackupError(w, err) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// StartBackup starts a plan's run as a job; the scheduler uses it too.
func StartBackup(m *jobs.Manager, b *backups.Manager, name string, spec jobs.Spec) string {
	spec.Module, spec.Action, spec.Target, spec.Title, spec.Lock = moduleBackups, "back up", name, "Back up "+name, "backup:"+name
	return m.Start(spec, func(ctx context.Context, out *jobs.Output) error {
		return b.Run(ctx, name, out)
	})
}

func (a *api) runBackup(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	name := r.PathValue("name")
	if _, err := a.Backups.Store.Get(r.Context(), name); writeBackupError(w, err) {
		return
	}
	id := StartBackup(a.Jobs, a.Backups, name, jobs.Spec{AccountID: sess.AccountID, Actor: sess.Username, IP: clientIP(r)})
	writeJSON(w, http.StatusAccepted, map[string]string{"job": id})
}

func (a *api) listSnapshots(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	list, err := a.Backups.Snapshots(r.Context(), r.PathValue("name"))
	if writeBackupError(w, err) {
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// restoreSnapshot restores a snapshot, or one path in it, into a new
// folder; nothing on the server is overwritten.
func (a *api) restoreSnapshot(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	name := r.PathValue("name")
	var req struct {
		Snapshot string `json:"snapshot"`
		Path     string `json:"path"`
	}
	if decodeJSON(w, r, &req) != nil {
		return
	}
	if err := backups.CheckSnapshot(req.Snapshot); writeBackupError(w, err) {
		return
	}
	if _, err := a.Backups.Store.Get(r.Context(), name); writeBackupError(w, err) {
		return
	}
	target := req.Snapshot
	if req.Path != "" {
		target += " " + req.Path
	}
	id := a.Jobs.Start(jobs.Spec{
		Module: moduleBackups, Action: "restore", Target: name + " " + target, Title: "Restore from " + name, Lock: "backup:" + name,
		AccountID: sess.AccountID, Actor: sess.Username, IP: clientIP(r),
	}, func(ctx context.Context, out *jobs.Output) error {
		_, err := a.Backups.Restore(ctx, name, req.Snapshot, req.Path, out)
		return err
	})
	writeJSON(w, http.StatusAccepted, map[string]string{"job": id})
}

// backupPassword returns a plan's repository password, which opens its
// snapshots without KageOS, after a confirmation.
func (a *api) backupPassword(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	name := r.PathValue("name")
	if _, err := a.Backups.Store.Get(r.Context(), name); writeBackupError(w, err) {
		return
	}
	if !a.requireConfirmed(w, r, sess, moduleBackups, "show password", name) {
		return
	}
	password, err := a.Backups.Store.Password(r.Context(), name)
	a.record(r, sess, moduleBackups, "show password", name, err)
	if writeBackupError(w, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"password": password})
}

func writeBackupError(w http.ResponseWriter, err error) bool {
	var inv *backups.InvalidError
	switch {
	case err == nil:
		return false
	case errors.As(err, &inv):
		writeInvalid(w, inv.Field, inv.Message)
	case errors.Is(err, backups.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "No such backup plan.")
	case errors.Is(err, backups.ErrExists):
		writeError(w, http.StatusConflict, "exists", "A backup plan with this name already exists.")
	case errors.Is(err, packages.ErrUnsupported):
		writeError(w, http.StatusConflict, "unsupported", err.Error())
	default:
		writeError(w, http.StatusBadGateway, "restic", err.Error())
	}
	return true
}
