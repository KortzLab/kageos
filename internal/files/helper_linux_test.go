package files

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// run calls the helper in-process, as the user running the tests.
func run(t *testing.T, op string, req any, data string) (string, *Error) {
	t.Helper()
	line, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	stdin := strings.NewReader(string(line) + "\n" + data)
	if Helper([]string{op}, stdin, &stdout, &stderr) == 0 {
		return stdout.String(), nil
	}
	var e Error
	if err := json.Unmarshal(stderr.Bytes(), &e); err != nil {
		t.Fatalf("%s: unreadable error %q", op, stderr.String())
	}
	return stdout.String(), &e
}

func ok(t *testing.T, op string, req any, data string) string {
	t.Helper()
	out, e := run(t, op, req, data)
	if e != nil {
		t.Fatalf("%s failed: %s (%s)", op, e.Message, e.Code)
	}
	return out
}

func wantCode(t *testing.T, op string, req any, data, code string) {
	t.Helper()
	if _, e := run(t, op, req, data); e == nil || e.Code != code {
		t.Fatalf("%s error = %+v, want code %s", op, e, code)
	}
}

func writeFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func TestRejectsUncleanPaths(t *testing.T) {
	for _, p := range []string{"relative", "/tmp/../etc", "/tmp/", "/tmp/a\x00b"} {
		wantCode(t, "stat", pathRequest{Path: p}, "", CodeInvalid)
	}
	wantCode(t, "nonsense", pathRequest{Path: "/"}, "", CodeInvalid)
}

func TestList(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "b.txt"), "bb", 0o640)
	writeFile(t, filepath.Join(dir, ".hidden"), "", 0o600)
	if err := os.Mkdir(filepath.Join(dir, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("a", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}

	var l Listing
	if err := json.Unmarshal([]byte(ok(t, "list", listRequest{Path: dir}, "")), &l); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range l.Entries {
		names = append(names, e.Name+":"+e.Type)
	}
	if got := strings.Join(names, " "); got != "a:dir b.txt:file link:symlink" {
		t.Errorf("entries = %s", got)
	}
	if e := l.Entries[1]; e.Size != 2 || e.Mode != 0o640 || e.Owner == "" || e.Path != filepath.Join(dir, "b.txt") {
		t.Errorf("b.txt = %+v", e)
	}
	if e := l.Entries[2]; e.Target != "a" || e.TargetType != "dir" {
		t.Errorf("link = %+v", e)
	}

	if err := json.Unmarshal([]byte(ok(t, "list", listRequest{Path: dir, Hidden: true}, "")), &l); err != nil {
		t.Fatal(err)
	}
	if l.Entries[0].Name != ".hidden" {
		t.Errorf("hidden files not listed: %+v", l.Entries)
	}
	wantCode(t, "list", listRequest{Path: filepath.Join(dir, "missing")}, "", CodeNotFound)
}

func TestReadAndWrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "notes.txt")

	// A new file is created only when no modification time is given.
	ok(t, "write", writeRequest{Path: path}, "first")
	wantCode(t, "write", writeRequest{Path: path}, "again", CodeExists)

	out := ok(t, "read", pathRequest{Path: path}, "")
	header, body, _ := strings.Cut(out, "\n")
	var e Entry
	if err := json.Unmarshal([]byte(header), &e); err != nil || e.Size != 5 || body != "first" {
		t.Fatalf("read = %q, %q", header, body)
	}

	// An existing file is rewritten in place: same inode and mode.
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	before, _ := os.Stat(path)
	wantCode(t, "write", writeRequest{Path: path, Modified: e.Modified.Add(-time.Second)}, "stale", CodeConflict)
	ok(t, "write", writeRequest{Path: path, Modified: before.ModTime()}, "second")
	after, _ := os.Stat(path)
	if readFile(t, path) != "second" || after.Mode().Perm() != 0o600 ||
		before.Sys().(*syscall.Stat_t).Ino != after.Sys().(*syscall.Stat_t).Ino {
		t.Errorf("save did not rewrite in place: mode %v", after.Mode())
	}

	wantCode(t, "read", pathRequest{Path: dir}, "", CodeIsDirectory)
	wantCode(t, "write", writeRequest{Path: filepath.Join(dir, "big")}, strings.Repeat("x", MaxEditSize+1), CodeTooLarge)
}

func TestMkdirAndRename(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	ok(t, "mkdir", pathRequest{Path: a}, "")
	wantCode(t, "mkdir", pathRequest{Path: a}, "", CodeExists)
	ok(t, "mkdir", pathRequest{Path: b}, "")
	// Renaming never replaces what is already there.
	wantCode(t, "rename", renameRequest{From: a, To: b}, "", CodeExists)
	ok(t, "rename", renameRequest{From: a, To: filepath.Join(dir, "c")}, "")
	if exists(a) || !exists(filepath.Join(dir, "c")) {
		t.Error("rename did not move the folder")
	}
}

func TestCopyAndMove(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	writeFile(t, filepath.Join(src, "sub/file.txt"), "content", 0o640)
	if err := os.Symlink("/etc/passwd", filepath.Join(src, "link")); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "dest")
	ok(t, "mkdir", pathRequest{Path: dest}, "")

	ok(t, "copy", transferRequest{Paths: []string{src}, Dir: dest}, "")
	ok(t, "copy", transferRequest{Paths: []string{src}, Dir: dest}, "")
	if readFile(t, filepath.Join(dest, "src/sub/file.txt")) != "content" || !exists(filepath.Join(dest, "src (copy)/sub/file.txt")) {
		t.Error("copy did not copy the tree, or overwrote the first copy")
	}
	// Links are copied as links, not followed.
	if target, err := os.Readlink(filepath.Join(dest, "src/link")); err != nil || target != "/etc/passwd" {
		t.Errorf("link copied as %q, %v", target, err)
	}

	wantCode(t, "move", transferRequest{Paths: []string{src}, Dir: filepath.Join(src, "sub")}, "", CodeInvalid)
	wantCode(t, "move", transferRequest{Paths: []string{src}, Dir: dest}, "", CodeExists)
	ok(t, "mkdir", pathRequest{Path: filepath.Join(dir, "other")}, "")
	ok(t, "move", transferRequest{Paths: []string{src}, Dir: filepath.Join(dir, "other")}, "")
	if exists(src) || !exists(filepath.Join(dir, "other/src/sub/file.txt")) {
		t.Error("move did not move the tree")
	}
}

func TestTrash(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	path := filepath.Join(home, "doomed.txt")
	writeFile(t, path, "x", 0o644)

	ok(t, "trash", pathsRequest{Paths: []string{path}}, "")
	trashed := filepath.Join(home, ".local/share/Trash/files/doomed.txt")
	info := readFile(t, filepath.Join(home, ".local/share/Trash/info/doomed.txt.trashinfo"))
	if exists(path) || !exists(trashed) || !strings.Contains(info, "Path="+path) {
		t.Fatalf("trash: info %q", info)
	}
	wantCode(t, "trash", pathsRequest{Paths: []string{trashed}}, "", CodeInvalid)

	ok(t, "empty-trash", struct{}{}, "")
	if exists(trashed) {
		t.Error("empty-trash left the file")
	}
}

func TestChmod(t *testing.T) {
	dir := t.TempDir()
	tree := filepath.Join(dir, "tree")
	writeFile(t, filepath.Join(tree, "sub/f"), "", 0o600)

	ok(t, "chmod", chmodRequest{Path: tree, Mode: 0o644, Recursive: true}, "")
	for path, want := range map[string]os.FileMode{tree: 0o755, filepath.Join(tree, "sub"): 0o755, filepath.Join(tree, "sub/f"): 0o644} {
		info, _ := os.Stat(path)
		if info.Mode().Perm() != want {
			t.Errorf("mode of %s = %v, want %v", path, info.Mode().Perm(), want)
		}
	}
	wantCode(t, "chmod", chmodRequest{Path: tree, Mode: 0o17777}, "", CodeInvalid)
}

func TestArchiveRoundTrip(t *testing.T) {
	for _, format := range []string{FormatZip, FormatTar, FormatTarGz, FormatTarXz} {
		t.Run(format, func(t *testing.T) {
			dir := t.TempDir()
			src := filepath.Join(dir, "site")
			writeFile(t, filepath.Join(src, "index.html"), "<h1>hi</h1>", 0o644)
			writeFile(t, filepath.Join(src, "bin/run.sh"), "#!/bin/sh", 0o755)
			if err := os.Symlink("index.html", filepath.Join(src, "home.html")); err != nil {
				t.Fatal(err)
			}
			archive := filepath.Join(dir, "site."+format)
			ok(t, "archive", archiveRequest{Paths: []string{src}, Dest: archive, Format: format}, "")
			wantCode(t, "archive", archiveRequest{Paths: []string{src}, Dest: archive, Format: format}, "", CodeExists)

			out := filepath.Join(dir, "out")
			ok(t, "mkdir", pathRequest{Path: out}, "")
			ok(t, "extract", extractRequest{Path: archive, Dir: out}, "")
			if readFile(t, filepath.Join(out, "site/index.html")) != "<h1>hi</h1>" {
				t.Error("content differs after extracting")
			}
			if info, _ := os.Stat(filepath.Join(out, "site/bin/run.sh")); info == nil || info.Mode().Perm() != 0o755 {
				t.Errorf("mode not kept: %v", info)
			}
			if target, _ := os.Readlink(filepath.Join(out, "site/home.html")); target != "index.html" {
				t.Errorf("link target = %q", target)
			}
			// Extracting again never overwrites.
			wantCode(t, "extract", extractRequest{Path: archive, Dir: out}, "", CodeExists)
		})
	}
}

// hostileTar writes a tar archive with the given entries.
func hostileTar(t *testing.T, path string, entries []tar.Header) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	tw := tar.NewWriter(f)
	for _, h := range entries {
		h.Size = int64(len(h.Linkname))
		if h.Typeflag != tar.TypeReg {
			h.Size = 0
		}
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			if _, err := tw.Write([]byte(h.Linkname)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestExtractStaysInside(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(dir, "outside")
	ok(t, "mkdir", pathRequest{Path: outside}, "")
	tests := []struct {
		name    string
		entries []tar.Header
	}{
		{"parent path", []tar.Header{{Name: "../outside/evil", Typeflag: tar.TypeReg, Mode: 0o644, Linkname: "x"}}},
		{"through a symlink", []tar.Header{
			{Name: "link", Typeflag: tar.TypeSymlink, Linkname: outside},
			{Name: "link/evil", Typeflag: tar.TypeReg, Mode: 0o644, Linkname: "x"},
		}},
		{"hard link outside", []tar.Header{{Name: "hard", Typeflag: tar.TypeLink, Linkname: "../outside/target"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			archive := filepath.Join(dir, strings.ReplaceAll(tt.name, " ", "-")+".tar")
			hostileTar(t, archive, tt.entries)
			dest := filepath.Join(dir, "dest-"+strings.ReplaceAll(tt.name, " ", "-"))
			ok(t, "mkdir", pathRequest{Path: dest}, "")
			if _, e := run(t, "extract", extractRequest{Path: archive, Dir: dest}, ""); e == nil {
				t.Error("extract succeeded")
			}
			if exists(filepath.Join(outside, "evil")) {
				t.Error("a file was written outside the target folder")
			}
		})
	}
}

func TestExtractDropsSpecialBits(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "suid.tar")
	hostileTar(t, archive, []tar.Header{{Name: "run", Typeflag: tar.TypeReg, Mode: 0o4755, Linkname: "x"}})
	ok(t, "extract", extractRequest{Path: archive, Dir: dir}, "")
	info, err := os.Stat(filepath.Join(dir, "run"))
	if err != nil || info.Mode()&fs.ModeSetuid != 0 || info.Mode().Perm() != 0o755 {
		t.Errorf("extracted mode = %v, %v", info.Mode(), err)
	}
}

func TestSearch(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "config/nginx.conf"), "server_name example.org;", 0o644)
	writeFile(t, filepath.Join(dir, "notes.md"), "Nothing here", 0o644)

	var l Listing
	if err := json.Unmarshal([]byte(ok(t, "search", searchRequest{Path: dir, Query: "NGINX"}, "")), &l); err != nil {
		t.Fatal(err)
	}
	if len(l.Entries) != 1 || l.Entries[0].Name != "nginx.conf" {
		t.Errorf("name search = %+v", l.Entries)
	}
	if err := json.Unmarshal([]byte(ok(t, "search", searchRequest{Path: dir, Query: "EXAMPLE.org", Content: true}, "")), &l); err != nil {
		t.Fatal(err)
	}
	if len(l.Entries) != 1 || l.Entries[0].Name != "nginx.conf" {
		t.Errorf("content search = %+v", l.Entries)
	}
	wantCode(t, "search", searchRequest{Path: dir, Query: "  "}, "", CodeInvalid)
}

func TestUpload(t *testing.T) {
	dir := t.TempDir()
	temp := filepath.Join(dir, ".upload.part")
	final := filepath.Join(dir, "upload.bin")

	ok(t, "upload-chunk", chunkRequest{Temp: temp, Offset: 0}, "hello ")
	// A chunk sent again after a lost response is refused, not appended.
	wantCode(t, "upload-chunk", chunkRequest{Temp: temp, Offset: 0}, "hello ", CodeOffset)
	out := ok(t, "upload-chunk", chunkRequest{Temp: temp, Offset: 6}, "world")
	if !strings.Contains(out, `"size":11`) {
		t.Errorf("chunk reply = %s", out)
	}

	writeFile(t, final, "existing", 0o644)
	wantCode(t, "upload-finish", finishRequest{Temp: temp, Path: final}, "", CodeExists)
	if err := os.Remove(final); err != nil {
		t.Fatal(err)
	}
	ok(t, "upload-finish", finishRequest{Temp: temp, Path: final}, "")
	if readFile(t, final) != "hello world" || exists(temp) {
		t.Error("upload not moved into place")
	}
	ok(t, "upload-abort", pathRequest{Path: temp}, "")
}

func TestDescribe(t *testing.T) {
	if e := describe(&os.PathError{Op: "open", Path: "/x", Err: syscall.EACCES}); e.Code != CodePermission || e.Message != "Permission denied: /x" {
		t.Errorf("describe(EACCES) = %+v", e)
	}
	if e := describe(errors.New("odd")); e.Code != CodeFailed {
		t.Errorf("describe(other) = %+v", e)
	}
}
