package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os/exec"
	"strings"

	"github.com/KortzLab/kageos/internal/audit"
	"github.com/KortzLab/kageos/internal/auth"
	"github.com/KortzLab/kageos/internal/deploys"
	"github.com/KortzLab/kageos/internal/jobs"
)

const moduleDeploys = "sites"

func (a *api) registerDeployRoutes(mux *http.ServeMux) {
	read := func(h func(http.ResponseWriter, *http.Request, auth.Session)) http.HandlerFunc {
		return a.need(auth.ModSites, auth.Read, h)
	}
	write := func(h func(http.ResponseWriter, *http.Request, auth.Session)) http.HandlerFunc {
		return a.need(auth.ModSites, auth.Write, h)
	}
	mux.HandleFunc("GET /api/apps", read(a.listApps))
	mux.HandleFunc("GET /api/apps/{name}/log", read(a.appLog))
	mux.HandleFunc("POST /api/apps", write(a.saveApp(true)))
	mux.HandleFunc("PUT /api/apps/{name}", write(a.saveApp(false)))
	mux.HandleFunc("DELETE /api/apps/{name}", write(a.deleteApp))
	mux.HandleFunc("POST /api/apps/{name}/deploy", write(a.deployApp))
	mux.HandleFunc("POST /api/apps/{name}/secret", write(a.rotateAppSecret))
	mux.HandleFunc("POST /api/apps/{name}/{action}", write(a.appAction))
	// Called by the Git host; checked by signature, not by session.
	mux.Handle("POST /api/hooks/apps/{name}", a.signInLimit.wrap(http.HandlerFunc(a.appWebhook)))
}

func (a *api) listApps(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	list, err := a.Deploys.List(r.Context())
	if err != nil {
		a.writeServiceError(w, r, err)
		return
	}
	type item struct {
		deploys.App
		// State is the service's state: active, failed, inactive and so on.
		State string `json:"state"`
	}
	items := make([]item, 0, len(list))
	for _, app := range list {
		// The environment can hold secrets; only those who may change apps see it.
		if !sess.Permissions.Can(auth.ModSites, auth.Write) {
			app.Env = ""
		}
		state, _ := exec.CommandContext(r.Context(), "systemctl", "show", "--property=ActiveState", "--value", deploys.Unit(app.Name)).Output() //nolint:gosec // validated name
		items = append(items, item{App: app, State: strings.TrimSpace(string(state))})
	}
	users, err := a.Auth.LinuxUsers()
	if err != nil {
		a.writeServiceError(w, r, err)
		return
	}
	names := make([]string, 0, len(users))
	for _, u := range users {
		names = append(names, u.Name)
	}
	writeJSON(w, http.StatusOK, map[string]any{"apps": items, "linux_users": names})
}

// saveApp creates or changes an app. Its build and start commands run on
// the server, so this also needs terminal access. Creating returns the
// webhook secret, shown once.
func (a *api) saveApp(create bool) func(http.ResponseWriter, *http.Request, auth.Session) {
	return func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		if !sess.Permissions.Can(auth.ModTerminal, auth.Write) {
			writeForbidden(w)
			return
		}
		var req deploys.App
		if decodeJSON(w, r, &req) != nil {
			return
		}
		if !create {
			req.Name = r.PathValue("name")
		}
		secret, err := a.Deploys.Save(r.Context(), req, create)
		a.record(r, sess, moduleDeploys, map[bool]string{true: "create app", false: "change app"}[create], req.Name+" from "+req.Repo, err)
		if a.writeDeployError(w, r, err) {
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"webhook_secret": secret})
	}
}

func (a *api) rotateAppSecret(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	secret, err := a.Deploys.RotateSecret(r.Context(), r.PathValue("name"))
	a.record(r, sess, moduleDeploys, "new webhook secret", r.PathValue("name"), err)
	if a.writeDeployError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"webhook_secret": secret})
}

func (a *api) startDeploy(name string, spec jobs.Spec) string {
	spec.Module, spec.Action, spec.Target, spec.Title, spec.Lock = moduleDeploys, "deploy", name, "Deploy "+name, "app:"+name
	return a.Jobs.Start(spec, func(ctx context.Context, out *jobs.Output) error {
		return a.Deploys.Deploy(ctx, name, out)
	})
}

func (a *api) deployApp(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	name := r.PathValue("name")
	if _, err := a.Deploys.Get(r.Context(), name); a.writeDeployError(w, r, err) {
		return
	}
	id := a.startDeploy(name, jobs.Spec{AccountID: sess.AccountID, Actor: sess.Username, IP: clientIP(r)})
	writeJSON(w, http.StatusAccepted, map[string]string{"job": id})
}

// appAction starts, stops or restarts an app's service. Stopping takes the
// app offline, so it needs a confirmation.
func (a *api) appAction(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	name, action := r.PathValue("name"), r.PathValue("action")
	if action != "start" && action != "stop" && action != "restart" {
		writeInvalid(w, "action", "Use start, stop or restart.")
		return
	}
	if _, err := a.Deploys.Get(r.Context(), name); a.writeDeployError(w, r, err) {
		return
	}
	if action == "stop" && !a.requireConfirmed(w, r, sess, moduleDeploys, "stop app", name) {
		return
	}
	err := deploys.SystemSystemctl(r.Context(), action, deploys.Unit(name))
	a.record(r, sess, moduleDeploys, action+" app", name, err)
	if err != nil {
		writeError(w, http.StatusConflict, "systemd", err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// appLog returns the last lines the app's service wrote.
func (a *api) appLog(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	name := r.PathValue("name")
	if _, err := a.Deploys.Get(r.Context(), name); a.writeDeployError(w, r, err) {
		return
	}
	out, _ := exec.CommandContext(r.Context(), "journalctl", "--unit", deploys.Unit(name), "--lines", "300", "--no-pager", "--output", "short-iso").Output() //nolint:gosec // validated name
	writeJSON(w, http.StatusOK, map[string]string{"log": string(out)})
}

func (a *api) deleteApp(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	name := r.PathValue("name")
	if _, err := a.Deploys.Get(r.Context(), name); a.writeDeployError(w, r, err) {
		return
	}
	if !a.requireConfirmed(w, r, sess, moduleDeploys, "delete app", name) {
		return
	}
	id := a.Jobs.Start(jobs.Spec{
		Module: moduleDeploys, Action: "delete app", Target: name, Title: "Delete " + name, Lock: "app:" + name,
		AccountID: sess.AccountID, Actor: sess.Username, IP: clientIP(r),
	}, func(ctx context.Context, out *jobs.Output) error {
		return a.Deploys.Delete(ctx, name, out)
	})
	writeJSON(w, http.StatusAccepted, map[string]string{"job": id})
}

// appWebhook deploys an app when its Git host reports a push to its
// branch. The request is checked against the app's secret; a ping, or a
// push to another branch, is answered without deploying.
func (a *api) appWebhook(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "The request is too large.")
		return
	}
	if err := a.Deploys.Verify(r.Context(), name, r.Header.Get, body); err != nil {
		if !errors.Is(err, deploys.ErrNotFound) {
			a.Audit.Record(r.Context(), audit.Entry{Actor: "webhook", IP: clientIP(r), Module: moduleDeploys, Action: "deploy", Target: name, Result: audit.Denied, Detail: err.Error()})
		}
		// Unknown apps and bad signatures look the same from outside.
		writeError(w, http.StatusUnauthorized, "invalid_signature", "The webhook signature is not valid.")
		return
	}
	if r.Header.Get("X-GitHub-Event") == "ping" {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
		return
	}
	app, err := a.Deploys.Get(r.Context(), name)
	if a.writeDeployError(w, r, err) {
		return
	}
	var push struct {
		Ref string `json:"ref"`
	}
	if json.Unmarshal(body, &push) == nil && push.Ref != "" && strings.TrimPrefix(push.Ref, "refs/heads/") != app.Branch {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ignored", "reason": "a push to another branch"})
		return
	}
	id := a.startDeploy(name, jobs.Spec{Actor: "webhook", IP: clientIP(r)})
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "deploying", "job": id})
}

func (a *api) writeDeployError(w http.ResponseWriter, r *http.Request, err error) bool {
	var inv *deploys.InvalidError
	switch {
	case err == nil:
		return false
	case errors.As(err, &inv):
		writeInvalid(w, inv.Field, inv.Message)
	case errors.Is(err, deploys.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "No such app.")
	case errors.Is(err, deploys.ErrExists):
		writeError(w, http.StatusConflict, "exists", "An app with this name already exists.")
	default:
		a.writeServiceError(w, r, err)
	}
	return true
}
