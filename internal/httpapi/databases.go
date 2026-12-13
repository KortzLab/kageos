package httpapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"

	"github.com/KortzLab/kageos/internal/auth"
	"github.com/KortzLab/kageos/internal/databases"
	"github.com/KortzLab/kageos/internal/jobs"
	"github.com/KortzLab/kageos/internal/packages"
)

const moduleDatabases = "databases"

// DatabaseServers manages the machine's database servers.
type DatabaseServers interface {
	Status(ctx context.Context, kind string) databases.Status
	Install(ctx context.Context, kind string, out io.Writer) error
	Databases(ctx context.Context, kind string) ([]databases.Database, error)
	CreateDatabase(ctx context.Context, kind, name string) error
	DropDatabase(ctx context.Context, kind, name string) error
	Users(ctx context.Context, kind string) ([]databases.User, error)
	CreateUser(ctx context.Context, kind, name, password string, dbs []string) error
	SetPassword(ctx context.Context, kind, name, password string) error
	DropUser(ctx context.Context, kind, name string) error
	Query(ctx context.Context, kind, database, statement string, readOnly bool) (databases.QueryResult, error)
	Dump(ctx context.Context, kind, database string, out io.Writer) (string, error)
	Dumps() ([]string, error)
	DumpPath(name string) (string, error)
	Restore(ctx context.Context, name string, out io.Writer) error
}

func (a *api) registerDatabaseRoutes(mux *http.ServeMux) {
	if a.Databases == nil {
		return
	}
	read := func(h func(http.ResponseWriter, *http.Request, auth.Session)) http.HandlerFunc {
		return a.need(auth.ModDatabases, auth.Read, h)
	}
	write := func(h func(http.ResponseWriter, *http.Request, auth.Session)) http.HandlerFunc {
		return a.need(auth.ModDatabases, auth.Write, h)
	}
	mux.HandleFunc("GET /api/databases", read(a.databaseServers))
	mux.HandleFunc("POST /api/databases/{kind}/install", write(a.installDatabaseServer))
	mux.HandleFunc("GET /api/databases/{kind}/databases", read(a.listDatabases))
	mux.HandleFunc("POST /api/databases/{kind}/databases", write(a.createDatabase))
	mux.HandleFunc("DELETE /api/databases/{kind}/databases/{name}", write(a.dropDatabase))
	mux.HandleFunc("POST /api/databases/{kind}/databases/{name}/dump", write(a.dumpDatabase))
	mux.HandleFunc("GET /api/databases/{kind}/users", read(a.listDatabaseUsers))
	mux.HandleFunc("POST /api/databases/{kind}/users", write(a.createDatabaseUser))
	mux.HandleFunc("PUT /api/databases/{kind}/users/{name}/password", write(a.setDatabasePassword))
	mux.HandleFunc("DELETE /api/databases/{kind}/users/{name}", write(a.dropDatabaseUser))
	mux.HandleFunc("POST /api/databases/{kind}/query", read(a.queryDatabase))
	mux.HandleFunc("GET /api/database-dumps/{file}", write(a.downloadDump))
	mux.HandleFunc("POST /api/database-dumps/{file}/restore", write(a.restoreDump))
}

// databaseKind reads and checks the {kind} path value.
func databaseKind(w http.ResponseWriter, r *http.Request) (string, bool) {
	kind := r.PathValue("kind")
	if !slices.Contains(databases.Kinds, kind) {
		writeError(w, http.StatusNotFound, "not_found", "No such database server.")
		return "", false
	}
	return kind, true
}

func (a *api) databaseServers(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	servers := make([]databases.Status, 0, len(databases.Kinds))
	for _, kind := range databases.Kinds {
		servers = append(servers, a.Databases.Status(r.Context(), kind))
	}
	dumps := []string{}
	if sess.Permissions.Can(auth.ModDatabases, auth.Write) {
		var err error
		if dumps, err = a.Databases.Dumps(); err != nil {
			a.writeServiceError(w, r, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"servers": servers, "dumps": dumps})
}

func (a *api) installDatabaseServer(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	kind, ok := databaseKind(w, r)
	if !ok {
		return
	}
	id := a.Jobs.Start(jobs.Spec{
		Module: moduleDatabases, Action: "install", Target: kind, Title: "Install " + kind, Lock: "packages",
		AccountID: sess.AccountID, Actor: sess.Username, IP: clientIP(r),
	}, func(ctx context.Context, out *jobs.Output) error {
		return a.Databases.Install(ctx, kind, out)
	})
	writeJSON(w, http.StatusAccepted, map[string]string{"job": id})
}

func (a *api) listDatabases(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	kind, ok := databaseKind(w, r)
	if !ok {
		return
	}
	list, err := a.Databases.Databases(r.Context(), kind)
	if a.writeDatabaseError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (a *api) createDatabase(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	kind, ok := databaseKind(w, r)
	if !ok {
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if decodeJSON(w, r, &req) != nil {
		return
	}
	err := a.Databases.CreateDatabase(r.Context(), kind, req.Name)
	a.record(r, sess, moduleDatabases, "create database", kind+" "+req.Name, err)
	if a.writeDatabaseError(w, r, err) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) dropDatabase(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	kind, ok := databaseKind(w, r)
	if !ok {
		return
	}
	name := r.PathValue("name")
	if !a.requireConfirmed(w, r, sess, moduleDatabases, "delete database", kind+" "+name) {
		return
	}
	err := a.Databases.DropDatabase(r.Context(), kind, name)
	a.record(r, sess, moduleDatabases, "delete database", kind+" "+name, err)
	if a.writeDatabaseError(w, r, err) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) listDatabaseUsers(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	kind, ok := databaseKind(w, r)
	if !ok {
		return
	}
	list, err := a.Databases.Users(r.Context(), kind)
	if a.writeDatabaseError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (a *api) createDatabaseUser(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	kind, ok := databaseKind(w, r)
	if !ok {
		return
	}
	var req struct {
		Name      string   `json:"name"`
		Password  string   `json:"password"`
		Databases []string `json:"databases"`
	}
	if decodeJSON(w, r, &req) != nil {
		return
	}
	err := a.Databases.CreateUser(r.Context(), kind, req.Name, req.Password, req.Databases)
	a.record(r, sess, moduleDatabases, "create user", kind+" "+req.Name, err)
	if a.writeDatabaseError(w, r, err) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) setDatabasePassword(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	kind, ok := databaseKind(w, r)
	if !ok {
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if decodeJSON(w, r, &req) != nil {
		return
	}
	name := r.PathValue("name")
	err := a.Databases.SetPassword(r.Context(), kind, name, req.Password)
	a.record(r, sess, moduleDatabases, "change password", kind+" "+name, err)
	if a.writeDatabaseError(w, r, err) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) dropDatabaseUser(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	kind, ok := databaseKind(w, r)
	if !ok {
		return
	}
	name := r.PathValue("name")
	if !a.requireConfirmed(w, r, sess, moduleDatabases, "delete user", kind+" "+name) {
		return
	}
	err := a.Databases.DropUser(r.Context(), kind, name)
	a.record(r, sess, moduleDatabases, "delete user", kind+" "+name, err)
	if a.writeDatabaseError(w, r, err) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// queryDatabase runs a statement. Read-only statements need read access;
// others run as the server's administrator, which can reach the system
// (PostgreSQL's COPY TO PROGRAM runs commands), so they also need
// terminal access and a recent confirmation.
func (a *api) queryDatabase(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	kind, ok := databaseKind(w, r)
	if !ok {
		return
	}
	var req struct {
		Database string `json:"database"`
		SQL      string `json:"sql"`
		ReadOnly bool   `json:"read_only"`
	}
	if decodeJSON(w, r, &req) != nil {
		return
	}
	target := kind + " " + req.Database + ": " + truncate(req.SQL, 200)
	action := "query"
	if !req.ReadOnly {
		action = "run statement"
		if !sess.Permissions.Can(auth.ModDatabases, auth.Write) || !sess.Permissions.Can(auth.ModTerminal, auth.Write) {
			writeForbidden(w)
			return
		}
		if !a.requireConfirmed(w, r, sess, moduleDatabases, action, target) {
			return
		}
	}
	res, err := a.Databases.Query(r.Context(), kind, req.Database, req.SQL, req.ReadOnly)
	a.record(r, sess, moduleDatabases, action, target, err)
	if a.writeDatabaseError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func (a *api) dumpDatabase(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	kind, ok := databaseKind(w, r)
	if !ok {
		return
	}
	name := r.PathValue("name")
	if err := databases.CheckName("name", name); a.writeDatabaseError(w, r, err) {
		return
	}
	id := a.Jobs.Start(jobs.Spec{
		Module: moduleDatabases, Action: "dump", Target: kind + " " + name, Title: "Dump " + name, Lock: "database:" + kind + ":" + name,
		AccountID: sess.AccountID, Actor: sess.Username, IP: clientIP(r),
	}, func(ctx context.Context, out *jobs.Output) error {
		_, err := a.Databases.Dump(ctx, kind, name, out)
		return err
	})
	writeJSON(w, http.StatusAccepted, map[string]string{"job": id})
}

func (a *api) downloadDump(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	path, err := a.Databases.DumpPath(r.PathValue("file"))
	if a.writeDatabaseError(w, r, err) {
		return
	}
	f, err := os.Open(path) //nolint:gosec // a validated name in the dump folder
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "No such dump.")
		return
	}
	defer f.Close() //nolint:errcheck // read-only
	a.record(r, sess, moduleDatabases, "download dump", filepath.Base(path), nil)
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filepath.Base(path)+`"`)
	info, err := f.Stat()
	if err != nil {
		return
	}
	http.ServeContent(w, r, "", info.ModTime(), f)
}

func (a *api) restoreDump(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	file := r.PathValue("file")
	if _, err := a.Databases.DumpPath(file); a.writeDatabaseError(w, r, err) {
		return
	}
	if !a.requireConfirmed(w, r, sess, moduleDatabases, "restore", file) {
		return
	}
	id := a.Jobs.Start(jobs.Spec{
		Module: moduleDatabases, Action: "restore", Target: file, Title: "Restore " + file, Lock: "restore",
		AccountID: sess.AccountID, Actor: sess.Username, IP: clientIP(r),
	}, func(ctx context.Context, out *jobs.Output) error {
		return a.Databases.Restore(ctx, file, out)
	})
	writeJSON(w, http.StatusAccepted, map[string]string{"job": id})
}

func (a *api) writeDatabaseError(w http.ResponseWriter, r *http.Request, err error) bool {
	var inv *databases.InvalidError
	switch {
	case err == nil:
		return false
	case errors.As(err, &inv):
		writeInvalid(w, inv.Field, inv.Message)
	case errors.Is(err, databases.ErrSystem):
		writeInvalid(w, "name", "This belongs to the database server itself and cannot be changed here.")
	case errors.Is(err, databases.ErrNotInstalled):
		writeError(w, http.StatusConflict, "not_running", "This database server is not installed or not running.")
	case errors.Is(err, databases.ErrUnsupported), errors.Is(err, packages.ErrUnsupported):
		writeError(w, http.StatusConflict, "unsupported", err.Error())
	default:
		a.writeServiceError(w, r, err)
	}
	return true
}
