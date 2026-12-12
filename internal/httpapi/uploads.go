package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"path"
	"strconv"
	"time"

	"github.com/KortzLab/kageos/internal/auth"
	"github.com/KortzLab/kageos/internal/files"
	"github.com/KortzLab/kageos/internal/sysusers"
)

type uploadResponse struct {
	ID     string `json:"id"`
	Offset int64  `json:"offset"`
	Size   int64  `json:"size"`
}

func toUploadResponse(u *files.Upload) uploadResponse {
	return uploadResponse{ID: u.ID, Offset: u.Offset(), Size: u.Size}
}

// startUpload checks the destination and free space before any data is
// sent, so a large upload is not refused only at the end.
func (a *api) startUpload(w http.ResponseWriter, r *http.Request, sess auth.Session, u sysusers.User) {
	var req struct {
		Path string `json:"path"`
		Size int64  `json:"size"`
	}
	if decodeJSON(w, r, &req) != nil {
		return
	}
	if _, ok := cleanPath(req.Path); !ok || req.Path == "/" {
		writeInvalid(w, "path", "Give the absolute path to upload to.")
		return
	}
	if req.Size < 0 || req.Size > a.MaxUpload {
		writeError(w, http.StatusRequestEntityTooLarge, files.CodeTooLarge,
			"The file is larger than the upload limit of "+strconv.FormatInt(a.MaxUpload>>20, 10)+" MB.")
		return
	}
	if _, err := a.Files.Stat(r.Context(), u, req.Path); err == nil {
		writeError(w, http.StatusConflict, files.CodeExists, "A file named "+path.Base(req.Path)+" already exists here.")
		return
	} else if !files.IsCode(err, files.CodeNotFound) {
		a.writeFileError(w, r, err)
		return
	}
	free, err := a.Files.Space(r.Context(), u, path.Dir(req.Path))
	if err != nil {
		a.writeFileError(w, r, err)
		return
	}
	if uint64(req.Size) > free {
		writeError(w, http.StatusInsufficientStorage, files.CodeNoSpace, "Not enough disk space for this file.")
		return
	}
	up := a.Uploads.Start(sess.AccountID, u, req.Path, req.Size, time.Now())
	writeJSON(w, http.StatusCreated, toUploadResponse(up))
}

func (a *api) upload(w http.ResponseWriter, r *http.Request, sess auth.Session) (*files.Upload, bool) {
	up, err := a.Uploads.Get(sess.AccountID, r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "No such upload. It may have expired; start it again.")
		return nil, false
	}
	return up, true
}

func (a *api) uploadStatus(w http.ResponseWriter, r *http.Request, sess auth.Session, _ sysusers.User) {
	if up, ok := a.upload(w, r, sess); ok {
		writeJSON(w, http.StatusOK, toUploadResponse(up))
	}
}

// uploadChunk appends the request body at the offset given in the query.
func (a *api) uploadChunk(w http.ResponseWriter, r *http.Request, sess auth.Session, u sysusers.User) {
	up, ok := a.upload(w, r, sess)
	if !ok {
		return
	}
	offset, err := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	if err != nil || offset < 0 {
		writeInvalid(w, "offset", "Give the offset the chunk starts at.")
		return
	}
	if r.ContentLength > maxChunk || offset+max(r.ContentLength, 0) > up.Size {
		writeError(w, http.StatusRequestEntityTooLarge, files.CodeTooLarge, "The chunk is too large or runs past the end of the file.")
		return
	}
	body := http.MaxBytesReader(w, r.Body, min(maxChunk, up.Size-offset))
	next, err := up.Append(offset, time.Now(), func() (int64, error) {
		return a.Files.UploadChunk(r.Context(), u, up.Temp, offset, body)
	})
	switch {
	case errors.Is(err, files.ErrOffset):
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":  errorDetail{Code: files.CodeOffset, Message: "The upload continues from byte " + strconv.FormatInt(next, 10) + "."},
			"offset": next,
		})
	case err != nil:
		a.writeFileError(w, r, err)
	default:
		writeJSON(w, http.StatusOK, uploadResponse{ID: up.ID, Offset: next, Size: up.Size})
	}
}

func (a *api) completeUpload(w http.ResponseWriter, r *http.Request, sess auth.Session, u sysusers.User) {
	up, ok := a.upload(w, r, sess)
	if !ok {
		return
	}
	if up.Offset() != up.Size {
		writeError(w, http.StatusConflict, files.CodeOffset, "The upload is not complete yet.")
		return
	}
	if err := a.Files.FinishUpload(r.Context(), u, up.Temp, up.Path); err != nil {
		a.writeFileError(w, r, err)
		return
	}
	a.Uploads.Remove(up.ID)
	a.Log.Info("file uploaded", "account_id", sess.AccountID, "linux_user", u.Name, "path", up.Path, "bytes", up.Size)
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) abortUpload(w http.ResponseWriter, r *http.Request, sess auth.Session, u sysusers.User) {
	up, ok := a.upload(w, r, sess)
	if !ok {
		return
	}
	a.Uploads.Remove(up.ID)
	if err := a.Files.Do(r.Context(), u, "upload-abort", files.PathRequest{Path: up.Temp}); err != nil {
		a.writeFileError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// PruneUploads abandons uploads that have been idle for files.UploadIdle,
// removing their temporary files as the user who started them.
func PruneUploads(ctx context.Context, uploads *files.Uploads, client *files.Client, log *slog.Logger) {
	for _, up := range uploads.Idle(time.Now().Add(-files.UploadIdle)) {
		if err := client.Do(ctx, up.User, "upload-abort", files.PathRequest{Path: up.Temp}); err != nil {
			log.Warn("remove abandoned upload", "path", up.Temp, "err", err)
		}
	}
}
