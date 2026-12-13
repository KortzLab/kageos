package httpapi

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/KortzLab/kageos/internal/auth"
	"github.com/KortzLab/kageos/internal/catalogue"
	"github.com/KortzLab/kageos/internal/compose"
	"github.com/KortzLab/kageos/internal/docker"
	"github.com/KortzLab/kageos/internal/jobs"
)

func (a *api) registerComposeRoutes(mux *http.ServeMux) {
	read := func(h func(http.ResponseWriter, *http.Request, auth.Session)) http.HandlerFunc {
		return a.need(auth.ModDocker, auth.Read, h)
	}
	write := func(h func(http.ResponseWriter, *http.Request, auth.Session)) http.HandlerFunc {
		return a.need(auth.ModDocker, auth.Write, h)
	}
	mux.HandleFunc("GET /api/compose/projects", read(a.listProjects))
	mux.HandleFunc("POST /api/compose/projects", write(a.saveProject(true)))
	mux.HandleFunc("GET /api/compose/projects/{name}", read(a.getProject))
	mux.HandleFunc("PUT /api/compose/projects/{name}", write(a.saveProject(false)))
	mux.HandleFunc("DELETE /api/compose/projects/{name}", write(a.deleteProject))
	mux.HandleFunc("POST /api/compose/projects/{name}/{command}", write(a.runProject))
	mux.HandleFunc("GET /api/catalogue", read(a.listCatalogue))
	mux.HandleFunc("GET /api/catalogue/{id}", read(a.getCatalogueApp))
	mux.HandleFunc("POST /api/catalogue/{id}/install", write(a.installApp))
}

type projectItem struct {
	Name string `json:"name"`
	// Managed projects are kept by KageOS; others were started elsewhere
	// and are only shown.
	Managed    bool               `json:"managed"`
	Containers []docker.Container `json:"containers"`
}

// listProjects returns KageOS's projects and any other Compose projects
// Docker runs, with their containers.
func (a *api) listProjects(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	names, err := a.Compose.Names()
	if err != nil {
		a.writeServiceError(w, r, err)
		return
	}
	byName := map[string]*projectItem{}
	for _, n := range names {
		byName[n] = &projectItem{Name: n, Managed: true, Containers: []docker.Container{}}
	}
	// Without Docker the stored projects are still listed, with no containers.
	if containers, err := a.Docker.Containers(r.Context()); err == nil {
		for _, c := range containers {
			if c.Project == "" {
				continue
			}
			p := byName[c.Project]
			if p == nil {
				p = &projectItem{Name: c.Project, Containers: []docker.Container{}}
				byName[c.Project] = p
			}
			p.Containers = append(p.Containers, c)
		}
	}
	list := make([]projectItem, 0, len(byName))
	for _, p := range byName {
		list = append(list, *p)
	}
	slices.SortFunc(list, func(x, y projectItem) int {
		if x.Name < y.Name {
			return -1
		}
		return 1
	})
	writeJSON(w, http.StatusOK, list)
}

// getProject returns a project's Compose file, and its .env file, which
// holds passwords, only to accounts that may change Docker.
func (a *api) getProject(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	p, err := a.Compose.Get(r.PathValue("name"))
	if a.writeComposeError(w, r, err) {
		return
	}
	if !sess.Permissions.Can(auth.ModDocker, auth.Write) {
		p.Env = ""
	}
	warnings, _ := compose.Check(r.Context(), p)
	if warnings == nil {
		warnings = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"name": p.Name, "yaml": p.YAML, "env": p.Env, "warnings": warnings})
}

func (a *api) saveProject(create bool) func(http.ResponseWriter, *http.Request, auth.Session) {
	return func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		var req compose.Project
		if decodeJSON(w, r, &req) != nil {
			return
		}
		if !create {
			req.Name = r.PathValue("name")
		}
		warnings, err := a.Compose.Save(r.Context(), req, create)
		action := map[bool]string{true: "create project", false: "edit project"}[create]
		a.record(r, sess, moduleDocker, action, req.Name, err)
		if a.writeComposeError(w, r, err) {
			return
		}
		if warnings == nil {
			warnings = []string{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"warnings": warnings})
	}
}

// runProject starts a job running docker compose for a project. Down
// stops what the project serves, so it needs a confirmation.
func (a *api) runProject(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	name, cmd := r.PathValue("name"), compose.Command(r.PathValue("command"))
	if !slices.Contains([]compose.Command{compose.Up, compose.Down, compose.Pull, compose.Restart}, cmd) {
		writeInvalid(w, "command", "Use up, down, pull or restart.")
		return
	}
	if _, err := a.Compose.Get(name); a.writeComposeError(w, r, err) {
		return
	}
	if cmd == compose.Down && !a.requireConfirmed(w, r, sess, moduleDocker, "project down", name) {
		return
	}
	titles := map[compose.Command]string{compose.Up: "Start", compose.Down: "Stop", compose.Pull: "Update images of", compose.Restart: "Restart"}
	id := a.Jobs.Start(jobs.Spec{
		Module: moduleDocker, Action: "project " + string(cmd), Target: name, Title: titles[cmd] + " " + name,
		Lock: "compose:" + name, AccountID: sess.AccountID, Actor: sess.Username, IP: clientIP(r),
	}, func(ctx context.Context, out *jobs.Output) error {
		return a.Compose.Run(ctx, name, cmd, out)
	})
	writeJSON(w, http.StatusAccepted, map[string]string{"job": id})
}

// deleteProject stops a project and removes its files. Named volumes,
// which hold its data, stay until removed in the Volumes tab.
func (a *api) deleteProject(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	name := r.PathValue("name")
	if _, err := a.Compose.Get(name); a.writeComposeError(w, r, err) {
		return
	}
	if !a.requireConfirmed(w, r, sess, moduleDocker, "delete project", name) {
		return
	}
	id := a.Jobs.Start(jobs.Spec{
		Module: moduleDocker, Action: "delete project", Target: name, Title: "Delete " + name,
		Lock: "compose:" + name, AccountID: sess.AccountID, Actor: sess.Username, IP: clientIP(r),
	}, func(ctx context.Context, out *jobs.Output) error {
		// A project whose containers are already gone has nothing to stop.
		if err := a.Compose.Run(ctx, name, compose.Down, out); err != nil {
			out.Line("Stopping failed; removing the project files anyway: " + err.Error())
		}
		if err := a.Compose.Delete(name); err != nil {
			return err
		}
		out.Line("Removed the project. Its named volumes stay; remove them in the Volumes tab.")
		return nil
	})
	writeJSON(w, http.StatusAccepted, map[string]string{"job": id})
}

func (a *api) listCatalogue(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	apps, err := a.Catalogue.Apps(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, "catalogue_unavailable", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, apps)
}

func (a *api) getCatalogueApp(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	app, yaml, err := a.Catalogue.App(r.Context(), r.PathValue("id"))
	if errors.Is(err, catalogue.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "The catalogue has no such app.")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, "catalogue_unavailable", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"app": app, "yaml": yaml})
}

// installApp saves a catalogue app as a project, with its settings and
// generated passwords in the project's .env, and starts it as a job.
func (a *api) installApp(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	var req struct {
		Name   string            `json:"name"`
		Port   int               `json:"port"`
		Values map[string]string `json:"values"`
	}
	if decodeJSON(w, r, &req) != nil {
		return
	}
	app, yaml, err := a.Catalogue.App(r.Context(), r.PathValue("id"))
	if errors.Is(err, catalogue.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "The catalogue has no such app.")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, "catalogue_unavailable", err.Error())
		return
	}
	env, err := catalogue.Env(app, req.Port, req.Values)
	if err != nil {
		writeInvalid(w, "values", err.Error())
		return
	}
	project := compose.Project{Name: req.Name, YAML: yaml, Env: env}
	_, err = a.Compose.Save(r.Context(), project, true)
	a.record(r, sess, moduleDocker, "install app", app.Name+" as "+req.Name, err)
	if a.writeComposeError(w, r, err) {
		return
	}
	id := a.Jobs.Start(jobs.Spec{
		Module: moduleDocker, Action: "project up", Target: req.Name, Title: "Install " + app.Name,
		Lock: "compose:" + req.Name, AccountID: sess.AccountID, Actor: sess.Username, IP: clientIP(r),
	}, func(ctx context.Context, out *jobs.Output) error {
		if err := a.Compose.Run(ctx, req.Name, compose.Up, out); err != nil {
			return err
		}
		out.Line(app.Notes)
		return nil
	})
	writeJSON(w, http.StatusAccepted, map[string]string{"job": id})
}

// writeComposeError answers for err, if there is one, and reports whether it did.
func (a *api) writeComposeError(w http.ResponseWriter, r *http.Request, err error) bool {
	var verr *compose.ValidationError
	switch {
	case err == nil:
		return false
	case errors.Is(err, compose.ErrInvalidName):
		writeInvalid(w, "name", "Use 1 to 63 lower-case letters, digits, dashes or underscores, starting with a letter or digit.")
	case errors.Is(err, compose.ErrExists):
		writeError(w, http.StatusConflict, "exists", "A project with this name already exists.")
	case errors.Is(err, compose.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "No such project.")
	case errors.As(err, &verr):
		writeInvalid(w, "yaml", verr.Message)
	default:
		a.writeServiceError(w, r, err)
	}
	return true
}
