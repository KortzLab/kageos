package files

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// renameNoReplace renames atomically and fails if the target exists. Across
// filesystems it copies and then removes the original.
func renameNoReplace(from, to string) error {
	err := unix.Renameat2(unix.AT_FDCWD, from, unix.AT_FDCWD, to, unix.RENAME_NOREPLACE)
	if errors.Is(err, unix.EXDEV) {
		if _, err := os.Lstat(to); err == nil {
			return &fs.PathError{Op: "rename", Path: to, Err: fs.ErrExist}
		}
		if err := copyTree(from, to); err != nil {
			return err
		}
		return os.RemoveAll(from)
	}
	if err != nil {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
	}
	return nil
}

// copyTree copies a file, link or directory tree without following
// symlinks, keeping permission bits and modification times.
func copyTree(from, to string) error {
	info, err := os.Lstat(from)
	if err != nil {
		return err
	}
	switch {
	case info.Mode()&fs.ModeSymlink != 0:
		target, err := os.Readlink(from)
		if err != nil {
			return err
		}
		return os.Symlink(target, to)
	case info.IsDir():
		if err := os.Mkdir(to, info.Mode().Perm()|0o700); err != nil {
			return err
		}
		dirents, err := os.ReadDir(from)
		if err != nil {
			return err
		}
		for _, d := range dirents {
			if err := copyTree(filepath.Join(from, d.Name()), filepath.Join(to, d.Name())); err != nil {
				return err
			}
		}
		// Applied last, so a read-only folder can still be filled first.
		if err := os.Chmod(to, info.Mode().Perm()); err != nil {
			return err
		}
	case info.Mode().IsRegular():
		if err := copyFile(from, to, info.Mode().Perm()); err != nil {
			return err
		}
	default:
		return errorf(CodeInvalid, "Devices, sockets and pipes cannot be copied: %s", from)
	}
	return os.Chtimes(to, info.ModTime(), info.ModTime())
}

func copyFile(from, to string, perm fs.FileMode) error {
	src, err := os.Open(from)
	if err != nil {
		return err
	}
	defer src.Close() //nolint:errcheck // read-only
	dst, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, src); err != nil {
		_ = dst.Close()
		return err
	}
	return dst.Close()
}

func (h *helper) transfer(move bool) error {
	var req transferRequest
	if err := h.request(&req, &req.Dir); err != nil {
		return err
	}
	for _, p := range req.Paths {
		if err := checkPath(p); err != nil {
			return err
		}
	}
	for _, p := range req.Paths {
		if p == req.Dir || strings.HasPrefix(req.Dir, p+"/") {
			return errorf(CodeInvalid, "A folder cannot be put inside itself: %s", p)
		}
		var err error
		if move {
			err = renameNoReplace(p, filepath.Join(req.Dir, filepath.Base(p)))
		} else {
			err = copyTree(p, uniqueName(req.Dir, filepath.Base(p)))
		}
		if err != nil {
			return err
		}
	}
	return h.reply(struct{}{})
}

func (h *helper) copy() error { return h.transfer(false) }
func (h *helper) move() error { return h.transfer(true) }

// trashDir is the user's trash, as the freedesktop.org specification
// places it, so desktop file managers on the same machine see the same
// files.
func trashDir() (string, error) {
	home := os.Getenv("HOME")
	if home == "" || home == "/" {
		return "", errorf(CodeInvalid, "This Linux user has no home folder to keep a trash in")
	}
	return filepath.Join(home, ".local/share/Trash"), nil
}

func (h *helper) trash() error {
	var req pathsRequest
	if err := h.request(&req); err != nil {
		return err
	}
	dir, err := trashDir()
	if err != nil {
		return err
	}
	for _, sub := range []string{"files", "info"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o700); err != nil {
			return err
		}
	}
	for _, p := range req.Paths {
		if err := checkPath(p); err != nil {
			return err
		}
		if p == dir || strings.HasPrefix(p, dir+"/") {
			return errorf(CodeInvalid, "Use Empty trash to remove files from the trash")
		}
		target := uniqueName(filepath.Join(dir, "files"), filepath.Base(p))
		name := filepath.Base(target)
		info := fmt.Sprintf("[Trash Info]\nPath=%s\nDeletionDate=%s\n",
			(&url.URL{Path: p}).EscapedPath(), time.Now().Format("2006-01-02T15:04:05"))
		infoPath := filepath.Join(dir, "info", name+".trashinfo")
		if err := os.WriteFile(infoPath, []byte(info), 0o600); err != nil {
			return err
		}
		if err := renameNoReplace(p, target); err != nil {
			_ = os.Remove(infoPath)
			return err
		}
	}
	return h.reply(struct{}{})
}

func (h *helper) emptyTrash() error {
	var req struct{}
	if err := h.request(&req); err != nil {
		return err
	}
	dir, err := trashDir()
	if err != nil {
		return err
	}
	for _, sub := range []string{"files", "info"} {
		dirents, err := os.ReadDir(filepath.Join(dir, sub))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		for _, d := range dirents {
			if err := os.RemoveAll(filepath.Join(dir, sub, d.Name())); err != nil {
				return err
			}
		}
	}
	return h.reply(struct{}{})
}

// chmod sets permission bits. Applied to a tree, folders also get execute
// permission for every class that can read them, as `chmod -R u=rw,go=r`
// users expect: without it the folders could no longer be opened.
func (h *helper) chmod() error {
	var req chmodRequest
	if err := h.request(&req, &req.Path); err != nil {
		return err
	}
	if req.Mode > 0o7777 {
		return errorf(CodeInvalid, "Invalid mode %o", req.Mode)
	}
	apply := func(path string, d fs.DirEntry) error {
		if d.Type()&fs.ModeSymlink != 0 {
			return nil // links have no permissions of their own
		}
		mode := req.Mode
		if d.IsDir() && req.Recursive {
			mode |= (mode & 0o444) >> 2
		}
		return os.Chmod(path, unixMode(mode))
	}
	if err := walk(req.Path, req.Recursive, apply); err != nil {
		return err
	}
	return h.reply(struct{}{})
}

// unixMode converts permission bits, including setuid, setgid and sticky,
// to an fs.FileMode.
func unixMode(m uint32) fs.FileMode {
	mode := fs.FileMode(m & 0o777)
	if m&0o4000 != 0 {
		mode |= fs.ModeSetuid
	}
	if m&0o2000 != 0 {
		mode |= fs.ModeSetgid
	}
	if m&0o1000 != 0 {
		mode |= fs.ModeSticky
	}
	return mode
}

// chown changes owner and group. The kernel decides who may: root may
// change both, other users only the group, to one of their own groups.
func (h *helper) chown() error {
	var req chownRequest
	if err := h.request(&req, &req.Path); err != nil {
		return err
	}
	uid, gid := -1, -1
	if req.Owner != "" {
		u, err := user.Lookup(req.Owner)
		if err != nil {
			return errorf(CodeInvalid, "No user named %q", req.Owner)
		}
		uid, _ = strconv.Atoi(u.Uid)
	}
	if req.Group != "" {
		g, err := user.LookupGroup(req.Group)
		if err != nil {
			return errorf(CodeInvalid, "No group named %q", req.Group)
		}
		gid, _ = strconv.Atoi(g.Gid)
	}
	if err := walk(req.Path, req.Recursive, func(path string, _ fs.DirEntry) error {
		return os.Lchown(path, uid, gid)
	}); err != nil {
		return err
	}
	return h.reply(struct{}{})
}

// walk calls fn for path, and for everything below it when recursive. It
// never follows symlinks.
func walk(path string, recursive bool, fn func(string, fs.DirEntry) error) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !recursive || !info.IsDir() {
		return fn(path, fs.FileInfoToDirEntry(info))
	}
	return filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return fn(p, d)
	})
}
