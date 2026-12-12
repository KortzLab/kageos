// Package files carries out file operations for the file manager.
//
// kaged runs as root but never touches a user's files itself. Each
// operation runs in a short-lived helper process, the kaged binary started
// as `kaged files-helper <op>` with the mapped Linux user's identity, so the
// kernel applies that user's permissions and a symlink cannot trick root
// into reading or writing anything.
//
// The helper reads a one-line JSON request from stdin, followed by any
// file data. It answers with JSON or raw data on stdout, and on failure
// with a JSON Error on stderr and exit status 1.
package files

import (
	"errors"
	"fmt"
	"time"
)

// HelperCommand is the first argument that makes kaged run as the helper.
const HelperCommand = "files-helper"

// Error codes reported by the helper.
const (
	CodeNotFound     = "not_found"
	CodePermission   = "permission_denied"
	CodeExists       = "exists"
	CodeNotEmpty     = "not_empty"
	CodeNoSpace      = "no_space"
	CodeNotDirectory = "not_directory"
	CodeIsDirectory  = "is_directory"
	CodeConflict     = "conflict"
	CodeOffset       = "offset_mismatch"
	CodeTooLarge     = "too_large"
	CodeInvalid      = "invalid"
	CodeFailed       = "failed"
)

// Error is a failed operation, with a message written for the user.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Message }

// IsCode reports whether err is an *Error with the given code.
func IsCode(err error, code string) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == code
}

func errorf(code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// Entry describes one file, directory or link.
type Entry struct {
	Name string `json:"name"`
	Path string `json:"path"`
	// Type is "file", "dir", "symlink" or "other".
	Type string `json:"type"`
	// TargetType is the type of what a symlink points to, "" if broken.
	TargetType string    `json:"target_type,omitempty"`
	Target     string    `json:"target,omitempty"`
	Size       int64     `json:"size"`
	Mode       uint32    `json:"mode"` // permission bits, with setuid, setgid and sticky
	Owner      string    `json:"owner"`
	Group      string    `json:"group"`
	Modified   time.Time `json:"modified"`
}

// Listing is the content of a directory.
type Listing struct {
	Path    string  `json:"path"`
	Entries []Entry `json:"entries"`
	// Truncated is set when the directory has more than MaxEntries entries.
	Truncated bool `json:"truncated"`
}

// Limits on what one request may produce.
const (
	MaxEntries       = 10_000
	MaxSearchResults = 500
	// MaxEditSize bounds files opened in the editor and saved from it.
	MaxEditSize = 10 << 20
)

// Archive formats for compressing and downloading.
const (
	FormatZip   = "zip"
	FormatTar   = "tar"
	FormatTarGz = "tar.gz"
	FormatTarXz = "tar.xz"
)
