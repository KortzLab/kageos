package httpapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/KortzLab/kageos/internal/auth"
	"github.com/KortzLab/kageos/internal/docker"
	"github.com/KortzLab/kageos/internal/jobs"
)

const moduleDocker = "docker"

// DockerEngine is what the API needs from Docker; tests replace it.
type DockerEngine interface {
	Version(ctx context.Context) (string, error)
	Containers(ctx context.Context) ([]docker.Container, error)
	Do(ctx context.Context, id string, action docker.Action) error
	Logs(ctx context.Context, id string, tail int, w io.Writer) error
	Stats(ctx context.Context, id string) (docker.Stats, error)
	Images(ctx context.Context) ([]docker.Image, error)
	Pull(ctx context.Context, ref string, out io.Writer) error
	RemoveImage(ctx context.Context, id string) error
	PruneImages(ctx context.Context) (uint64, error)
	Volumes(ctx context.Context) ([]docker.Volume, error)
	RemoveVolume(ctx context.Context, name string) error
	Networks(ctx context.Context) ([]docker.Network, error)
	RemoveNetwork(ctx context.Context, id string) error
}

func (a *api) registerDockerRoutes(mux *http.ServeMux) {
	read := func(h func(http.ResponseWriter, *http.Request, auth.Session)) http.HandlerFunc {
		return a.need(auth.ModDocker, auth.Read, h)
	}
	write := func(h func(http.ResponseWriter, *http.Request, auth.Session)) http.HandlerFunc {
		return a.need(auth.ModDocker, auth.Write, h)
	}
	mux.HandleFunc("GET /api/docker", read(a.dockerStatus))
	// Installing Docker changes the system and adds a package repository,
	// so it needs package and Docker write access and a confirmation.
	mux.HandleFunc("POST /api/docker/install", write(a.dockerInstall))
	mux.HandleFunc("GET /api/docker/containers", read(a.dockerList(func(ctx context.Context) (any, error) { return a.Docker.Containers(ctx) })))
	mux.HandleFunc("GET /api/docker/containers/{id}/logs", read(a.dockerLogs))
	mux.HandleFunc("GET /api/docker/containers/{id}/stats", read(a.dockerStats))
	mux.HandleFunc("POST /api/docker/containers/{id}/{action}", write(a.dockerContainerAction))
	mux.HandleFunc("GET /api/docker/images", read(a.dockerList(func(ctx context.Context) (any, error) { return a.Docker.Images(ctx) })))
	mux.HandleFunc("POST /api/docker/images/pull", write(a.dockerPull))
	mux.HandleFunc("POST /api/docker/images/prune", write(a.dockerPrune))
	mux.HandleFunc("DELETE /api/docker/images/{id}", write(a.dockerRemove("remove image", func(ctx context.Context, id string) error { return a.Docker.RemoveImage(ctx, id) })))
	mux.HandleFunc("GET /api/docker/volumes", read(a.dockerList(func(ctx context.Context) (any, error) { return a.Docker.Volumes(ctx) })))
	mux.HandleFunc("DELETE /api/docker/volumes/{id}", write(a.dockerRemove("remove volume", func(ctx context.Context, id string) error { return a.Docker.RemoveVolume(ctx, id) })))
	mux.HandleFunc("GET /api/docker/networks", read(a.dockerList(func(ctx context.Context) (any, error) { return a.Docker.Networks(ctx) })))
	mux.HandleFunc("DELETE /api/docker/networks/{id}", write(a.dockerRemove("remove network", func(ctx context.Context, id string) error { return a.Docker.RemoveNetwork(ctx, id) })))
}

// dockerStatus reports whether Docker runs, and which version.
func (a *api) dockerStatus(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	version, err := a.Docker.Version(r.Context())
	if errors.Is(err, docker.ErrUnavailable) {
		writeJSON(w, http.StatusOK, map[string]any{"available": false, "version": ""})
		return
	}
	if err != nil {
		a.writeServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"available": true, "version": version})
}

func (a *api) dockerList(list func(context.Context) (any, error)) func(http.ResponseWriter, *http.Request, auth.Session) {
	return func(w http.ResponseWriter, r *http.Request, _ auth.Session) {
		v, err := list(r.Context())
		if a.writeDockerError(w, r, err) {
			return
		}
		writeJSON(w, http.StatusOK, v)
	}
}

// dockerLogs returns the last ?tail= lines (200 unless given, at most
// 5000) of a container's output as text.
func (a *api) dockerLogs(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	tail, err := strconv.Atoi(r.URL.Query().Get("tail"))
	if err != nil || tail <= 0 {
		tail = 200
	}
	var b strings.Builder
	err = a.Docker.Logs(r.Context(), r.PathValue("id"), min(tail, 5000), &b)
	if a.writeDockerError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"logs": b.String()})
}

func (a *api) dockerStats(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	s, err := a.Docker.Stats(r.Context(), r.PathValue("id"))
	if a.writeDockerError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, s)
}

func (a *api) dockerContainerAction(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	id, action := r.PathValue("id"), docker.Action(r.PathValue("action"))
	switch action {
	case docker.Start, docker.Stop, docker.Restart, docker.Remove:
	default:
		writeInvalid(w, "action", "Use start, stop, restart or remove.")
		return
	}
	if !docker.ValidName(id) {
		writeInvalid(w, "id", "Not a valid container name or ID.")
		return
	}
	if action.Destructive() && !a.requireConfirmed(w, r, sess, moduleDocker, string(action), "container "+id) {
		return
	}
	jobID := a.Jobs.Start(jobs.Spec{
		Module: moduleDocker, Action: string(action), Target: "container " + id,
		Title: capitalize(string(action)) + " container " + id, Lock: "docker:" + id,
		AccountID: sess.AccountID, Actor: sess.Username, IP: clientIP(r),
	}, func(ctx context.Context, out *jobs.Output) error {
		out.Line(capitalize(string(action)) + " " + id)
		if err := a.Docker.Do(ctx, id, action); err != nil {
			return err
		}
		out.Line("Done")
		return nil
	})
	writeJSON(w, http.StatusAccepted, map[string]string{"job": jobID})
}

func (a *api) dockerPull(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	var req struct {
		Image string `json:"image"`
	}
	if decodeJSON(w, r, &req) != nil {
		return
	}
	ref := strings.TrimSpace(req.Image)
	if !docker.ValidImage(ref) {
		writeInvalid(w, "image", "Give an image such as nginx:1.27 or ghcr.io/owner/app:tag.")
		return
	}
	jobID := a.Jobs.Start(jobs.Spec{
		Module: moduleDocker, Action: "pull", Target: ref, Title: "Pull " + ref,
		Lock: "docker-pull:" + ref, AccountID: sess.AccountID, Actor: sess.Username, IP: clientIP(r),
	}, func(ctx context.Context, out *jobs.Output) error {
		return a.Docker.Pull(ctx, ref, out)
	})
	writeJSON(w, http.StatusAccepted, map[string]string{"job": jobID})
}

func (a *api) dockerPrune(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	if !a.requireConfirmed(w, r, sess, moduleDocker, "prune images", "unused images") {
		return
	}
	freed, err := a.Docker.PruneImages(r.Context())
	a.record(r, sess, moduleDocker, "prune images", fmt.Sprintf("%d bytes freed", freed), err)
	if a.writeDockerError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]uint64{"freed": freed})
}

// dockerRemove removes an image, volume or network. Each can hold data or
// be in use, so it needs a recent confirmation.
func (a *api) dockerRemove(action string, remove func(context.Context, string) error) func(http.ResponseWriter, *http.Request, auth.Session) {
	return func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		id := r.PathValue("id")
		if !a.requireConfirmed(w, r, sess, moduleDocker, action, id) {
			return
		}
		err := remove(r.Context(), id)
		a.record(r, sess, moduleDocker, action, id, err)
		if a.writeDockerError(w, r, err) {
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// writeDockerError answers for err, if there is one, and reports whether it did.
func (a *api) writeDockerError(w http.ResponseWriter, r *http.Request, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, docker.ErrUnavailable):
		writeError(w, http.StatusServiceUnavailable, "docker_unavailable", "Docker is not running on this server.")
	case errors.Is(err, docker.ErrInvalid):
		writeInvalid(w, "id", "Not a valid name or ID.")
	case errors.Is(err, docker.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "No such container, image, volume or network.")
	default:
		// Docker's own message says what is in the way, such as an image
		// a container still uses.
		writeError(w, http.StatusConflict, "docker", err.Error())
		a.Log.Info("docker request failed", "path", r.URL.Path, "err", err)
	}
	return true
}

func (a *api) dockerInstall(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	if !sess.Permissions.Can(auth.ModPackages, auth.Write) {
		writeForbidden(w)
		return
	}
	if !a.requireConfirmed(w, r, sess, moduleDocker, "install", "Docker Engine") {
		return
	}
	jobID := a.Jobs.Start(jobs.Spec{
		Module: moduleDocker, Action: "install", Target: "Docker Engine", Title: "Install Docker Engine",
		Lock: modulePackages, AccountID: sess.AccountID, Actor: sess.Username, IP: clientIP(r),
	}, func(ctx context.Context, out *jobs.Output) error {
		return a.InstallDocker(ctx, out)
	})
	writeJSON(w, http.StatusAccepted, map[string]string{"job": jobID})
}
