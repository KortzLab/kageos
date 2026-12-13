package httpapi

import (
	"errors"
	"fmt"
	"mime"
	"net/http"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/KortzLab/kageos/internal/auth"
	"github.com/KortzLab/kageos/internal/files"
	"github.com/KortzLab/kageos/internal/sysusers"
)

// maxChunk bounds one upload chunk; the browser sends 8 MiB.
const maxChunk = 16 << 20

// inlineTypes are the content types file previews may show in the browser.
// Anything else is sent as plain text or as a download, so a user's HTML
// can never run as a page of the panel.
var inlineTypes = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif",
	".webp": "image/webp", ".avif": "image/avif", ".bmp": "image/bmp", ".ico": "image/x-icon",
	".svg": "image/svg+xml", ".mp4": "video/mp4", ".webm": "video/webm", ".ogv": "video/ogg",
	".mp3": "audio/mpeg", ".ogg": "audio/ogg", ".oga": "audio/ogg", ".wav": "audio/wav",
	".flac": "audio/flac", ".m4a": "audio/mp4", ".pdf": "application/pdf",
}

// rawPolicy applies to file content shown inline. "sandbox" turns an SVG
// or anything else opened directly into a document without scripts, forms
// or same-origin access. PDFs are not sandboxed, because browsers refuse
// to run their PDF viewer in a sandbox, and the viewer does not run in the
// panel's origin.
const rawPolicy = "sandbox; default-src 'none'; img-src 'self'; media-src 'self'; style-src 'unsafe-inline'; frame-ancestors 'self'"

func (a *api) fileUser(sess auth.Session) (sysusers.User, error) {
	u, err := sysusers.Lookup(sess.LinuxUser)
	if err != nil {
		return sysusers.User{}, fmt.Errorf("mapped linux user: %w", err)
	}
	return u, nil
}

// withFileUser runs next with the Linux user the account is mapped to.
func (a *api) withFileUser(next func(http.ResponseWriter, *http.Request, auth.Session, sysusers.User)) http.HandlerFunc {
	return a.requireSession(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		level := auth.Write
		if r.Method == http.MethodGet {
			level = auth.Read
		}
		if !sess.Permissions.Can(auth.ModFiles, level) {
			writeForbidden(w)
			return
		}
		u, err := a.fileUser(sess)
		if err != nil {
			a.writeServiceError(w, r, err)
			return
		}
		next(w, r, sess, u)
	})
}

var fileErrorStatus = map[string]int{
	files.CodeNotFound:     http.StatusNotFound,
	files.CodePermission:   http.StatusForbidden,
	files.CodeExists:       http.StatusConflict,
	files.CodeNotEmpty:     http.StatusConflict,
	files.CodeConflict:     http.StatusConflict,
	files.CodeOffset:       http.StatusConflict,
	files.CodeNoSpace:      http.StatusInsufficientStorage,
	files.CodeTooLarge:     http.StatusRequestEntityTooLarge,
	files.CodeNotDirectory: http.StatusUnprocessableEntity,
	files.CodeIsDirectory:  http.StatusUnprocessableEntity,
	files.CodeInvalid:      http.StatusUnprocessableEntity,
}

func (a *api) writeFileError(w http.ResponseWriter, r *http.Request, err error) {
	var fe *files.Error
	if !errors.As(err, &fe) {
		a.writeServiceError(w, r, err)
		return
	}
	status, ok := fileErrorStatus[fe.Code]
	if !ok {
		status = http.StatusInternalServerError
		a.Log.Error("file operation failed", "path", r.URL.Path, "err", fe.Message)
	}
	writeError(w, status, fe.Code, fe.Message)
}

// cleanPath accepts only absolute, clean paths, as the helper does; the
// check here gives the browser a clear answer without starting it.
func cleanPath(p string) (string, bool) {
	return p, p != "" && path.IsAbs(p) && path.Clean(p) == p && !strings.ContainsRune(p, 0)
}

func queryPath(w http.ResponseWriter, r *http.Request) (string, bool) {
	p, ok := cleanPath(r.URL.Query().Get("path"))
	if !ok {
		writeInvalid(w, "path", "Give an absolute path.")
	}
	return p, ok
}

func (a *api) listFiles(w http.ResponseWriter, r *http.Request, _ auth.Session, u sysusers.User) {
	p, ok := queryPath(w, r)
	if !ok {
		return
	}
	l, err := a.Files.List(r.Context(), u, p, r.URL.Query().Get("hidden") == "1")
	if err != nil {
		a.writeFileError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, l)
}

func (a *api) statFile(w http.ResponseWriter, r *http.Request, _ auth.Session, u sysusers.User) {
	p, ok := queryPath(w, r)
	if !ok {
		return
	}
	e, err := a.Files.Stat(r.Context(), u, p)
	if err != nil {
		a.writeFileError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, e)
}

func attachment(name string) string {
	return mime.FormatMediaType("attachment", map[string]string{"filename": name})
}

// rawFile sends a file's content: inline for previews of known media
// types, as plain text for everything else, or as a download.
func (a *api) rawFile(w http.ResponseWriter, r *http.Request, _ auth.Session, u sysusers.User) {
	p, ok := queryPath(w, r)
	if !ok {
		return
	}
	download := r.URL.Query().Get("download") == "1"
	start := func(e files.Entry) error {
		h := w.Header()
		h.Set("Content-Length", strconv.FormatInt(e.Size, 10))
		h.Set("Last-Modified", e.Modified.UTC().Format(http.TimeFormat))
		h.Set("Cache-Control", "no-store")
		contentType, inline := inlineTypes[strings.ToLower(filepath.Ext(e.Name))]
		switch {
		case download:
			h.Set("Content-Type", "application/octet-stream")
			h.Set("Content-Disposition", attachment(e.Name))
		case inline && contentType == "application/pdf":
			h.Set("Content-Type", contentType)
			h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'self'")
		case inline:
			h.Set("Content-Type", contentType)
			h.Set("Content-Security-Policy", rawPolicy)
		default:
			h.Set("Content-Type", "text/plain; charset=utf-8")
			h.Set("Content-Security-Policy", rawPolicy)
		}
		w.WriteHeader(http.StatusOK)
		return nil
	}
	if err := a.Files.Stream(r.Context(), u, "read", files.PathRequest{Path: p}, start, w); err != nil && w.Header().Get("Content-Length") == "" {
		a.writeFileError(w, r, err)
	}
}

// downloadFiles streams several files or folders as one archive.
func (a *api) downloadFiles(w http.ResponseWriter, r *http.Request, _ auth.Session, u sysusers.User) {
	paths := r.URL.Query()["path"]
	if len(paths) == 0 {
		writeInvalid(w, "path", "Choose what to download.")
		return
	}
	for _, p := range paths {
		if _, ok := cleanPath(p); !ok {
			writeInvalid(w, "path", "Give absolute paths.")
			return
		}
	}
	format := r.URL.Query().Get("format")
	contentType := map[string]string{files.FormatZip: "application/zip", files.FormatTarGz: "application/gzip"}[format]
	if contentType == "" {
		writeInvalid(w, "format", "Download as zip or tar.gz.")
		return
	}
	name := "files"
	if len(paths) == 1 {
		name = path.Base(paths[0])
	}
	started := false
	start := func(files.Entry) error {
		started = true
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Content-Disposition", attachment(name+"."+format))
		w.WriteHeader(http.StatusOK)
		return nil
	}
	err := a.Files.Stream(r.Context(), u, "download", files.ArchiveRequest{Paths: paths, Format: format}, start, w)
	if err != nil && !started {
		a.writeFileError(w, r, err)
	}
}

// saveFile stores the editor's content. The modified query parameter is
// the file's modification time when it was opened; the save is refused if
// the file has changed since. Without it, a new file is created.
func (a *api) saveFile(w http.ResponseWriter, r *http.Request, sess auth.Session, u sysusers.User) {
	p, ok := queryPath(w, r)
	if !ok {
		return
	}
	var modified time.Time
	if v := r.URL.Query().Get("modified"); v != "" {
		var err error
		if modified, err = time.Parse(time.RFC3339Nano, v); err != nil {
			writeInvalid(w, "modified", "Give the modification time as RFC 3339.")
			return
		}
	}
	e, err := a.Files.Write(r.Context(), u, p, modified, http.MaxBytesReader(w, r.Body, files.MaxEditSize+1))
	a.record(r, sess, moduleFiles, "save", p, err)
	if err != nil {
		a.writeFileError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, e)
}

func (a *api) searchFiles(w http.ResponseWriter, r *http.Request, _ auth.Session, u sysusers.User) {
	p, ok := queryPath(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	l, err := a.Files.Search(r.Context(), u, p, q.Get("query"), q.Get("content") == "1")
	if err != nil {
		a.writeFileError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, l)
}

// destructiveFileOps cannot be undone, so they need a recent confirmation
// of the password and code. Moving to the trash can be undone.
var destructiveFileOps = map[string]bool{"empty-trash": true}

// fileOperation handles the POST endpoints that run one helper operation
// with a JSON request and report only success.
func (a *api) fileOperation(op string, newRequest func() any, paths func(any) []string) http.HandlerFunc {
	return a.withFileUser(func(w http.ResponseWriter, r *http.Request, sess auth.Session, u sysusers.User) {
		req := newRequest()
		if decodeJSON(w, r, req) != nil {
			return
		}
		for _, p := range paths(req) {
			if _, ok := cleanPath(p); !ok {
				writeInvalid(w, "path", "Give absolute paths.")
				return
			}
		}
		if destructiveFileOps[op] && !a.requireConfirmed(w, r, sess, moduleFiles, op, strings.Join(paths(req), ", ")) {
			return
		}
		err := a.Files.Do(r.Context(), u, op, req)
		a.record(r, sess, moduleFiles, op, strings.Join(paths(req), ", "), err)
		if err != nil {
			a.writeFileError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func (a *api) registerFileRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/files/list", a.withFileUser(a.listFiles))
	mux.HandleFunc("GET /api/files/stat", a.withFileUser(a.statFile))
	mux.HandleFunc("GET /api/files/raw", a.withFileUser(a.rawFile))
	mux.HandleFunc("GET /api/files/download", a.withFileUser(a.downloadFiles))
	mux.HandleFunc("GET /api/files/search", a.withFileUser(a.searchFiles))
	mux.HandleFunc("PUT /api/files/content", a.withFileUser(a.saveFile))

	mux.HandleFunc("POST /api/files/mkdir", a.fileOperation("mkdir",
		func() any { return &files.PathRequest{} },
		func(v any) []string { return []string{v.(*files.PathRequest).Path} }))
	mux.HandleFunc("POST /api/files/rename", a.fileOperation("rename",
		func() any { return &files.RenameRequest{} },
		func(v any) []string { req := v.(*files.RenameRequest); return []string{req.From, req.To} }))
	for _, op := range []string{"copy", "move"} {
		mux.HandleFunc("POST /api/files/"+op, a.fileOperation(op,
			func() any { return &files.TransferRequest{} },
			func(v any) []string {
				req := v.(*files.TransferRequest)
				return append([]string{req.Dir}, req.Paths...)
			}))
	}
	mux.HandleFunc("POST /api/files/trash", a.fileOperation("trash",
		func() any { return &files.PathsRequest{} },
		func(v any) []string { return v.(*files.PathsRequest).Paths }))
	mux.HandleFunc("POST /api/files/empty-trash", a.fileOperation("empty-trash",
		func() any { return &struct{}{} },
		func(any) []string { return nil }))
	mux.HandleFunc("POST /api/files/chmod", a.fileOperation("chmod",
		func() any { return &files.ChmodRequest{} },
		func(v any) []string { return []string{v.(*files.ChmodRequest).Path} }))
	mux.HandleFunc("POST /api/files/chown", a.fileOperation("chown",
		func() any { return &files.ChownRequest{} },
		func(v any) []string { return []string{v.(*files.ChownRequest).Path} }))
	mux.HandleFunc("POST /api/files/archive", a.fileOperation("archive",
		func() any { return &files.ArchiveRequest{} },
		func(v any) []string {
			req := v.(*files.ArchiveRequest)
			return append([]string{req.Dest}, req.Paths...)
		}))
	mux.HandleFunc("POST /api/files/extract", a.fileOperation("extract",
		func() any { return &files.ExtractRequest{} },
		func(v any) []string { req := v.(*files.ExtractRequest); return []string{req.Path, req.Dir} }))

	mux.HandleFunc("POST /api/files/uploads", a.withFileUser(a.startUpload))
	mux.HandleFunc("GET /api/files/uploads/{id}", a.withFileUser(a.uploadStatus))
	mux.HandleFunc("PUT /api/files/uploads/{id}", a.withFileUser(a.uploadChunk))
	mux.HandleFunc("POST /api/files/uploads/{id}/complete", a.withFileUser(a.completeUpload))
	mux.HandleFunc("DELETE /api/files/uploads/{id}", a.withFileUser(a.abortUpload))
}
