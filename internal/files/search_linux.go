package files

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	searchTimeout = 30 * time.Second
	// maxScanSize skips large files in the content scan used without
	// ripgrep; they are rarely what a text search is after.
	maxScanSize = 10 << 20
)

var errEnough = errors.New("enough results")

// search finds files by name, or by content when Content is set, below a
// folder. Content search uses ripgrep when it is installed. Folders the
// user cannot read are skipped silently, as find does with 2>/dev/null.
func (h *helper) search() error {
	var req searchRequest
	if err := h.request(&req, &req.Path); err != nil {
		return err
	}
	query := strings.TrimSpace(req.Query)
	if query == "" {
		return errorf(CodeInvalid, "Enter something to search for")
	}
	ctx, cancel := context.WithTimeout(context.Background(), searchTimeout)
	defer cancel()

	var paths []string
	var err error
	switch {
	case !req.Content:
		paths, err = searchNames(ctx, req.Path, strings.ToLower(query))
	case ripgrep() != "":
		paths, err = searchRipgrep(ctx, req.Path, query)
	default:
		paths, err = searchContent(ctx, req.Path, []byte(strings.ToLower(query)))
	}
	if err != nil {
		return err
	}
	n := newNames()
	listing := Listing{Path: req.Path, Entries: []Entry{}, Truncated: len(paths) >= MaxSearchResults}
	for _, p := range paths {
		if e, err := entry(p, n); err == nil {
			listing.Entries = append(listing.Entries, e)
		}
	}
	return h.reply(listing)
}

func walkFiles(ctx context.Context, root string, visit func(path string, d fs.DirEntry) (bool, error)) ([]string, error) {
	var found []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if d != nil && d.IsDir() && p != root {
				return fs.SkipDir
			}
			return nil
		}
		if ctx.Err() != nil {
			return errEnough
		}
		match, err := visit(p, d)
		if err != nil {
			return err
		}
		if match && p != root {
			found = append(found, p)
			if len(found) >= MaxSearchResults {
				return errEnough
			}
		}
		return nil
	})
	if err != nil && !errors.Is(err, errEnough) {
		return nil, err
	}
	return found, nil
}

func searchNames(ctx context.Context, root, query string) ([]string, error) {
	return walkFiles(ctx, root, func(_ string, d fs.DirEntry) (bool, error) {
		return strings.Contains(strings.ToLower(d.Name()), query), nil
	})
}

func searchContent(ctx context.Context, root string, query []byte) ([]string, error) {
	return walkFiles(ctx, root, func(p string, d fs.DirEntry) (bool, error) {
		if !d.Type().IsRegular() {
			return false, nil
		}
		info, err := d.Info()
		if err != nil || info.Size() > maxScanSize {
			return false, nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return false, nil
		}
		return bytes.Contains(bytes.ToLower(data), query), nil
	})
}

func ripgrep() string {
	path, _ := exec.LookPath("rg")
	return path
}

func searchRipgrep(ctx context.Context, root, query string) ([]string, error) {
	cmd := exec.CommandContext(ctx, ripgrep(), "--files-with-matches", "--fixed-strings", "--ignore-case", //nolint:gosec // fixed program and flags
		"--hidden", "--no-messages", "--", query, root)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	var found []string
	sc := bufio.NewScanner(out)
	for sc.Scan() && len(found) < MaxSearchResults {
		found = append(found, sc.Text())
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait() // exits 1 when nothing matched, or killed when enough did
	return found, nil
}
