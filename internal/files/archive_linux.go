package files

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"

	"github.com/ulikunitz/xz"
)

// writeArchive writes the given files and trees to w. Names inside the
// archive start at each path's base name. Symlinks are stored as links,
// never followed.
func writeArchive(w io.Writer, format string, paths []string) error {
	switch format {
	case FormatZip:
		zw := zip.NewWriter(w)
		if err := addAll(paths, func(name string, info fs.FileInfo, full, link string) error {
			return addZip(zw, name, info, full, link)
		}); err != nil {
			return err
		}
		return zw.Close()
	case FormatTar, FormatTarGz, FormatTarXz:
		out, closeOut, err := compressor(w, format)
		if err != nil {
			return err
		}
		tw := tar.NewWriter(out)
		if err := addAll(paths, func(name string, info fs.FileInfo, full, link string) error {
			return addTar(tw, name, info, full, link)
		}); err != nil {
			return err
		}
		if err := tw.Close(); err != nil {
			return err
		}
		return closeOut()
	}
	return errorf(CodeInvalid, "Unknown archive format %q", format)
}

func compressor(w io.Writer, format string) (io.Writer, func() error, error) {
	switch format {
	case FormatTarGz:
		gz := gzip.NewWriter(w)
		return gz, gz.Close, nil
	case FormatTarXz:
		xw, err := xz.NewWriter(w)
		if err != nil {
			return nil, nil, err
		}
		return xw, xw.Close, nil
	}
	return w, func() error { return nil }, nil
}

type addFunc func(name string, info fs.FileInfo, full, link string) error

func addAll(paths []string, add addFunc) error {
	for _, root := range paths {
		if err := checkPath(root); err != nil {
			return err
		}
		parent := filepath.Dir(root)
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(parent, p)
			if err != nil {
				return err
			}
			link := ""
			if info.Mode()&fs.ModeSymlink != 0 {
				if link, err = os.Readlink(p); err != nil {
					return err
				}
			} else if !info.IsDir() && !info.Mode().IsRegular() {
				return nil // devices, sockets and pipes have no content to archive
			}
			return add(filepath.ToSlash(rel), info, p, link)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func addZip(zw *zip.Writer, name string, info fs.FileInfo, full, link string) error {
	hdr, err := zip.FileInfoHeader(info)
	if err != nil {
		return err
	}
	hdr.Name = name
	if info.IsDir() {
		hdr.Name += "/"
	} else if link == "" {
		hdr.Method = zip.Deflate
	}
	w, err := zw.CreateHeader(hdr)
	if err != nil || info.IsDir() {
		return err
	}
	if link != "" {
		_, err = io.WriteString(w, link)
		return err
	}
	return copyFrom(w, full)
}

func addTar(tw *tar.Writer, name string, info fs.FileInfo, full, link string) error {
	hdr, err := tar.FileInfoHeader(info, link)
	if err != nil {
		return err
	}
	hdr.Name = name
	if info.IsDir() {
		hdr.Name += "/"
	}
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	if info.Mode().IsRegular() {
		return copyFrom(tw, full)
	}
	return nil
}

func copyFrom(w io.Writer, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close() //nolint:errcheck // read-only
	_, err = io.Copy(w, f)
	return err
}

func (h *helper) archive() error {
	var req archiveRequest
	if err := h.request(&req, &req.Dest); err != nil {
		return err
	}
	f, err := os.OpenFile(req.Dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
	if err != nil {
		return err
	}
	if err := writeArchive(f, req.Format, req.Paths); err != nil {
		_ = f.Close()
		_ = os.Remove(req.Dest)
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return h.reply(struct{}{})
}

// download streams an archive of the paths to stdout.
func (h *helper) download() error {
	var req archiveRequest
	if err := h.request(&req); err != nil {
		return err
	}
	if req.Format != FormatZip && req.Format != FormatTarGz {
		return errorf(CodeInvalid, "Downloads are zip or tar.gz")
	}
	return writeArchive(h.out, req.Format, req.Paths)
}

func (h *helper) extract() error {
	var req extractRequest
	if err := h.request(&req, &req.Path, &req.Dir); err != nil {
		return err
	}
	if err := extractArchive(req.Path, req.Dir); err != nil {
		return err
	}
	return h.reply(struct{}{})
}

// extractArchive unpacks into dir through an os.Root, which refuses every
// path that would leave dir, including through symlinks the archive itself
// creates. Existing files are never overwritten, and setuid, setgid and
// sticky bits are dropped.
func extractArchive(archive, dir string) error {
	lower := strings.ToLower(archive)
	if strings.HasSuffix(lower, ".7z") {
		return extract7z(archive, dir)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close() //nolint:errcheck // nothing buffered
	switch {
	case strings.HasSuffix(lower, ".zip"):
		return extractZip(archive, root)
	case strings.HasSuffix(lower, ".tar"):
		return extractTar(archive, root, func(r io.Reader) (io.Reader, error) { return r, nil })
	case strings.HasSuffix(lower, ".tar.gz"), strings.HasSuffix(lower, ".tgz"):
		return extractTar(archive, root, func(r io.Reader) (io.Reader, error) { return gzip.NewReader(r) })
	case strings.HasSuffix(lower, ".tar.xz"), strings.HasSuffix(lower, ".txz"):
		return extractTar(archive, root, func(r io.Reader) (io.Reader, error) { return xz.NewReader(r) })
	}
	return errorf(CodeInvalid, "Only zip, tar, tar.gz, tar.xz and 7z archives can be extracted")
}

// memberName cleans a name stored in an archive; "" means skip it.
func memberName(name string) (string, error) {
	clean := path.Clean(strings.TrimPrefix(name, "/"))
	if clean == "." {
		return "", nil
	}
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return "", errorf(CodeInvalid, "The archive contains a path outside its folder: %s", name)
	}
	return clean, nil
}

func writeMember(root *os.Root, name string, mode fs.FileMode, r io.Reader) error {
	if err := root.MkdirAll(path.Dir(name), 0o777); err != nil {
		return err
	}
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode.Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, r); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func extractZip(archive string, root *os.Root) error {
	zr, err := zip.OpenReader(archive)
	if err != nil {
		return errorf(CodeInvalid, "Not a readable zip archive: %v", err)
	}
	defer zr.Close() //nolint:errcheck // read-only
	for _, f := range zr.File {
		name, err := memberName(f.Name)
		if err != nil || name == "" {
			if err != nil {
				return err
			}
			continue
		}
		mode := f.Mode()
		switch {
		case mode.IsDir():
			err = root.MkdirAll(name, 0o777)
		case mode&fs.ModeSymlink != 0:
			err = extractZipLink(root, name, f)
		case mode.IsRegular():
			var rc io.ReadCloser
			if rc, err = f.Open(); err == nil {
				err = writeMember(root, name, mode, rc)
				_ = rc.Close()
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func extractZipLink(root *os.Root, name string, f *zip.File) error {
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close() //nolint:errcheck // read-only
	target, err := io.ReadAll(io.LimitReader(rc, 4096))
	if err != nil {
		return err
	}
	if err := root.MkdirAll(path.Dir(name), 0o777); err != nil {
		return err
	}
	return root.Symlink(string(target), name)
}

func extractTar(archive string, root *os.Root, decompress func(io.Reader) (io.Reader, error)) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close() //nolint:errcheck // read-only
	r, err := decompress(f)
	if err != nil {
		return errorf(CodeInvalid, "Not a readable archive: %v", err)
	}
	tr := tar.NewReader(r)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return errorf(CodeInvalid, "Not a readable tar archive: %v", err)
		}
		name, err := memberName(hdr.Name)
		if err != nil {
			return err
		}
		if name == "" {
			continue
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			err = root.MkdirAll(name, 0o777)
		case tar.TypeReg:
			err = writeMember(root, name, fs.FileMode(hdr.Mode).Perm(), tr) //nolint:gosec // only the permission bits are kept
		case tar.TypeSymlink:
			if err = root.MkdirAll(path.Dir(name), 0o777); err == nil {
				err = root.Symlink(hdr.Linkname, name)
			}
		case tar.TypeLink:
			var target string
			if target, err = memberName(hdr.Linkname); err == nil {
				err = root.Link(target, name)
			}
		}
		if err != nil {
			return err
		}
	}
}

// extract7z uses the 7z program, running as the user like everything
// else here, and skips files that already exist. Newer distributions ship
// 7-Zip's own build as 7zz, which takes the same arguments.
func extract7z(archive, dir string) error {
	bin, err := exec.LookPath("7z")
	if err != nil {
		bin, err = exec.LookPath("7zz")
	}
	if err != nil {
		return errorf(CodeInvalid, "Extracting .7z needs the 7z program; install p7zip or 7zip on the server")
	}
	out, err := exec.Command(bin, "x", "-aos", "-o"+dir, "--", archive).CombinedOutput() //nolint:gosec // fixed program and flags; paths are arguments
	if err != nil {
		return errorf(CodeFailed, "7z could not extract the archive: %s", strings.TrimSpace(lastLine(string(out))))
	}
	return nil
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return lines[len(lines)-1]
}
