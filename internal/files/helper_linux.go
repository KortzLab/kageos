package files

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type (
	pathRequest struct {
		Path string `json:"path"`
	}
	listRequest struct {
		Path   string `json:"path"`
		Hidden bool   `json:"hidden"`
	}
	writeRequest struct {
		Path string `json:"path"`
		// Modified is the time the file had when it was opened; a file
		// changed since then is not overwritten. Zero creates a new file.
		Modified time.Time `json:"modified"`
	}
	renameRequest struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	transferRequest struct {
		Paths []string `json:"paths"`
		Dir   string   `json:"dir"`
	}
	pathsRequest struct {
		Paths []string `json:"paths"`
	}
	chmodRequest struct {
		Path      string `json:"path"`
		Mode      uint32 `json:"mode"`
		Recursive bool   `json:"recursive"`
	}
	chownRequest struct {
		Path      string `json:"path"`
		Owner     string `json:"owner"`
		Group     string `json:"group"`
		Recursive bool   `json:"recursive"`
	}
	archiveRequest struct {
		Paths  []string `json:"paths"`
		Dest   string   `json:"dest"`
		Format string   `json:"format"`
	}
	extractRequest struct {
		Path string `json:"path"`
		Dir  string `json:"dir"`
	}
	searchRequest struct {
		Path    string `json:"path"`
		Query   string `json:"query"`
		Content bool   `json:"content"`
	}
	chunkRequest struct {
		Temp   string `json:"temp"`
		Offset int64  `json:"offset"`
	}
	finishRequest struct {
		Temp string `json:"temp"`
		Path string `json:"path"`
	}
	sizeResponse struct {
		Size int64 `json:"size"`
	}
	spaceResponse struct {
		Available uint64 `json:"available"`
	}
)

type operation func(h *helper) error

var operations = map[string]operation{
	"list":          (*helper).list,
	"stat":          (*helper).stat,
	"read":          (*helper).read,
	"write":         (*helper).write,
	"mkdir":         (*helper).mkdir,
	"rename":        (*helper).rename,
	"copy":          (*helper).copy,
	"move":          (*helper).move,
	"trash":         (*helper).trash,
	"empty-trash":   (*helper).emptyTrash,
	"chmod":         (*helper).chmod,
	"chown":         (*helper).chown,
	"archive":       (*helper).archive,
	"extract":       (*helper).extract,
	"download":      (*helper).download,
	"search":        (*helper).search,
	"space":         (*helper).space,
	"upload-chunk":  (*helper).uploadChunk,
	"upload-finish": (*helper).uploadFinish,
	"upload-abort":  (*helper).uploadAbort,
}

type helper struct {
	in  *bufio.Reader
	out io.Writer
}

// Helper runs one operation in the helper process and returns its exit
// status. It is called by kaged's main when started as HelperCommand.
func Helper(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	syscall.Umask(0o022)
	if len(args) != 1 {
		return fail(stderr, errorf(CodeInvalid, "usage: kaged %s <operation>", HelperCommand))
	}
	op, ok := operations[args[0]]
	if !ok {
		return fail(stderr, errorf(CodeInvalid, "unknown operation %q", args[0]))
	}
	h := &helper{in: bufio.NewReader(stdin), out: stdout}
	if err := op(h); err != nil {
		return fail(stderr, describe(err))
	}
	return 0
}

func fail(stderr io.Writer, e *Error) int {
	_ = json.NewEncoder(stderr).Encode(e)
	return 1
}

// request decodes the request line into v and checks that every path in
// it is absolute and clean.
func (h *helper) request(v any, paths ...*string) error {
	line, err := h.in.ReadBytes('\n')
	if err != nil {
		return errorf(CodeInvalid, "missing request")
	}
	if err := json.Unmarshal(line, v); err != nil {
		return errorf(CodeInvalid, "malformed request: %v", err)
	}
	for _, p := range paths {
		if err := checkPath(*p); err != nil {
			return err
		}
	}
	return nil
}

func checkPath(p string) error {
	if !filepath.IsAbs(p) || strings.ContainsRune(p, 0) || filepath.Clean(p) != p {
		return errorf(CodeInvalid, "%q is not an absolute, clean path", p)
	}
	return nil
}

func (h *helper) reply(v any) error {
	return json.NewEncoder(h.out).Encode(v)
}

// describe turns a system error into a message for the person using the
// file manager.
func describe(err error) *Error {
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	var pathErr *fs.PathError
	where := ""
	if errors.As(err, &pathErr) {
		where = ": " + pathErr.Path
	}
	var linkErr *os.LinkError
	if errors.As(err, &linkErr) {
		where = ": " + linkErr.New
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return errorf(CodeNotFound, "No such file or folder%s", where)
	case errors.Is(err, fs.ErrPermission), errors.Is(err, syscall.EPERM):
		return errorf(CodePermission, "Permission denied%s", where)
	case errors.Is(err, fs.ErrExist):
		return errorf(CodeExists, "Something with that name already exists%s", where)
	case errors.Is(err, syscall.ENOTEMPTY):
		return errorf(CodeNotEmpty, "The folder is not empty%s", where)
	case errors.Is(err, syscall.ENOSPC), errors.Is(err, syscall.EDQUOT):
		return errorf(CodeNoSpace, "Not enough disk space%s", where)
	case errors.Is(err, syscall.ENOTDIR):
		return errorf(CodeNotDirectory, "Not a folder%s", where)
	case errors.Is(err, syscall.EISDIR):
		return errorf(CodeIsDirectory, "That is a folder%s", where)
	}
	return errorf(CodeFailed, "%v", err)
}

// names resolves user and group IDs, caching the answers for one request.
type names struct {
	users, groups map[uint32]string
}

func newNames() *names {
	return &names{users: map[uint32]string{}, groups: map[uint32]string{}}
}

func (n *names) user(uid uint32) string {
	if name, ok := n.users[uid]; ok {
		return name
	}
	name := strconv.FormatUint(uint64(uid), 10)
	if u, err := user.LookupId(name); err == nil {
		name = u.Username
	}
	n.users[uid] = name
	return name
}

func (n *names) group(gid uint32) string {
	if name, ok := n.groups[gid]; ok {
		return name
	}
	name := strconv.FormatUint(uint64(gid), 10)
	if g, err := user.LookupGroupId(name); err == nil {
		name = g.Name
	}
	n.groups[gid] = name
	return name
}

func fileType(mode fs.FileMode) string {
	switch {
	case mode.IsDir():
		return "dir"
	case mode.IsRegular():
		return "file"
	case mode&fs.ModeSymlink != 0:
		return "symlink"
	}
	return "other"
}

// entry describes the file at path without following a final symlink.
func entry(path string, n *names) (Entry, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return Entry{}, err
	}
	e := Entry{
		Name:     filepath.Base(path),
		Path:     path,
		Type:     fileType(info.Mode()),
		Size:     info.Size(),
		Mode:     uint32(info.Mode().Perm()),
		Modified: info.ModTime().UTC(),
	}
	if info.Mode()&fs.ModeSetuid != 0 {
		e.Mode |= 0o4000
	}
	if info.Mode()&fs.ModeSetgid != 0 {
		e.Mode |= 0o2000
	}
	if info.Mode()&fs.ModeSticky != 0 {
		e.Mode |= 0o1000
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		e.Owner, e.Group = n.user(st.Uid), n.group(st.Gid)
	}
	if e.Type == "symlink" {
		e.Target, _ = os.Readlink(path)
		if target, err := os.Stat(path); err == nil {
			e.TargetType = fileType(target.Mode())
		}
	}
	return e, nil
}

func (h *helper) list() error {
	var req listRequest
	if err := h.request(&req, &req.Path); err != nil {
		return err
	}
	dir, err := os.Open(req.Path)
	if err != nil {
		return err
	}
	defer dir.Close() //nolint:errcheck // read-only
	dirents, err := dir.ReadDir(-1)
	if err != nil {
		return err
	}
	n := newNames()
	listing := Listing{Path: req.Path, Entries: []Entry{}}
	for _, d := range dirents {
		if !req.Hidden && strings.HasPrefix(d.Name(), ".") {
			continue
		}
		if len(listing.Entries) == MaxEntries {
			listing.Truncated = true
			break
		}
		e, err := entry(filepath.Join(req.Path, d.Name()), n)
		if err != nil {
			continue // removed while listing
		}
		listing.Entries = append(listing.Entries, e)
	}
	slices.SortFunc(listing.Entries, func(a, b Entry) int { return strings.Compare(a.Name, b.Name) })
	return h.reply(listing)
}

func (h *helper) stat() error {
	var req pathRequest
	if err := h.request(&req, &req.Path); err != nil {
		return err
	}
	e, err := entry(req.Path, newNames())
	if err != nil {
		return err
	}
	return h.reply(e)
}

// read sends the file's Entry as one JSON line, then its content.
func (h *helper) read() error {
	var req pathRequest
	if err := h.request(&req, &req.Path); err != nil {
		return err
	}
	f, err := os.Open(req.Path)
	if err != nil {
		return err
	}
	defer f.Close() //nolint:errcheck // read-only
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errorf(CodeIsDirectory, "Only files can be opened or downloaded: %s", req.Path)
	}
	e, err := entry(req.Path, newNames())
	if err != nil {
		return err
	}
	if err := h.reply(e); err != nil {
		return err
	}
	_, err = io.Copy(h.out, f)
	return err
}

// write saves the data after the request to a file. An existing file is
// rewritten in place, as a text editor does, so its owner, mode, hard
// links and ACLs stay as they were.
func (h *helper) write() error {
	var req writeRequest
	if err := h.request(&req, &req.Path); err != nil {
		return err
	}
	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if !req.Modified.IsZero() {
		info, err := os.Stat(req.Path)
		if err != nil {
			return err
		}
		if !info.ModTime().Equal(req.Modified) {
			return errorf(CodeConflict, "The file changed on disk after it was opened: %s", req.Path)
		}
		flags = os.O_WRONLY | os.O_TRUNC
	}
	f, err := os.OpenFile(req.Path, flags, 0o666)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, io.LimitReader(h.in, MaxEditSize+1)); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	e, err := entry(req.Path, newNames())
	if err != nil {
		return err
	}
	if e.Size > MaxEditSize {
		return errorf(CodeTooLarge, "Files saved from the editor are limited to %d MB", MaxEditSize>>20)
	}
	return h.reply(e)
}

func (h *helper) mkdir() error {
	var req pathRequest
	if err := h.request(&req, &req.Path); err != nil {
		return err
	}
	if err := os.Mkdir(req.Path, 0o777); err != nil {
		return err
	}
	return h.reply(struct{}{})
}

func (h *helper) rename() error {
	var req renameRequest
	if err := h.request(&req, &req.From, &req.To); err != nil {
		return err
	}
	if err := renameNoReplace(req.From, req.To); err != nil {
		return err
	}
	return h.reply(struct{}{})
}

func (h *helper) space() error {
	var req pathRequest
	if err := h.request(&req, &req.Path); err != nil {
		return err
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(req.Path, &st); err != nil {
		return err
	}
	return h.reply(spaceResponse{Available: st.Bavail * uint64(st.Bsize)}) //nolint:gosec // block size is positive
}

// uploadChunk appends data at offset to an upload's temporary file. The
// offset must equal the file's current size, so a chunk resent after a
// lost response is refused rather than written twice.
func (h *helper) uploadChunk() error {
	var req chunkRequest
	if err := h.request(&req, &req.Temp); err != nil {
		return err
	}
	f, err := os.OpenFile(req.Temp, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close() //nolint:errcheck // closed explicitly below on success
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.Size() != req.Offset {
		return errorf(CodeOffset, "The upload continues from byte %d", info.Size())
	}
	if _, err := io.Copy(f, h.in); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	info, err = os.Stat(req.Temp)
	if err != nil {
		return err
	}
	return h.reply(sizeResponse{Size: info.Size()})
}

// uploadFinish moves a completed upload into place, never over an
// existing file, with the mode a new file normally gets.
func (h *helper) uploadFinish() error {
	var req finishRequest
	if err := h.request(&req, &req.Temp, &req.Path); err != nil {
		return err
	}
	if err := os.Chmod(req.Temp, 0o644); err != nil {
		return err
	}
	if err := renameNoReplace(req.Temp, req.Path); err != nil {
		return err
	}
	return h.reply(struct{}{})
}

func (h *helper) uploadAbort() error {
	var req pathRequest
	if err := h.request(&req, &req.Path); err != nil {
		return err
	}
	if err := os.Remove(req.Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return h.reply(struct{}{})
}

// uniqueName returns dir/name, or dir/"name (copy N)" if that exists.
func uniqueName(dir, name string) string {
	candidate := filepath.Join(dir, name)
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := 1; ; i++ {
		if _, err := os.Lstat(candidate); errors.Is(err, fs.ErrNotExist) {
			return candidate
		}
		suffix := " (copy)"
		if i > 1 {
			suffix = fmt.Sprintf(" (copy %d)", i)
		}
		candidate = filepath.Join(dir, stem+suffix+ext)
	}
}
