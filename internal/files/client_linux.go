package files

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/KortzLab/kageos/internal/sysusers"
)

// operationTimeout bounds operations that do not stream; copying or
// extracting a large tree can take a while, but not forever.
const operationTimeout = 30 * time.Minute

// Client starts helper processes as a mapped user.
type Client struct {
	// Exe is the kaged binary to run as the helper.
	Exe string
}

// NewClient returns a Client that runs the current executable.
func NewClient() (*Client, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	return &Client{Exe: exe}, nil
}

// command prepares the helper for op as user u. As in the terminal, the
// process gets the user's IDs and groups and a fresh environment.
func (c *Client) command(ctx context.Context, u sysusers.User, op string, req any, stdin io.Reader) (*exec.Cmd, *bytes.Buffer, error) {
	line, err := json.Marshal(req)
	if err != nil {
		return nil, nil, err
	}
	cmd := exec.CommandContext(ctx, c.Exe, HelperCommand, op) //nolint:gosec // our own binary, fixed arguments
	cmd.Dir = "/"
	cmd.Env = []string{"HOME=" + u.Home, "USER=" + u.Name, "LOGNAME=" + u.Name, "PATH=/usr/local/bin:/usr/bin:/bin", "LANG=C.UTF-8"}
	if stdin == nil {
		stdin = strings.NewReader("")
	}
	cmd.Stdin = io.MultiReader(bytes.NewReader(append(line, '\n')), stdin)
	stderr := &bytes.Buffer{}
	cmd.Stderr = stderr
	if euid := os.Geteuid(); euid == 0 {
		groups, err := groupIDs(u.Name)
		if err != nil {
			return nil, nil, err
		}
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(u.UID), Gid: uint32(u.GID), Groups: groups}} //nolint:gosec // IDs come from /etc/passwd
	} else if euid != u.UID {
		return nil, nil, fmt.Errorf("kaged runs as uid %d and cannot act as %s", euid, u.Name)
	}
	return cmd, stderr, nil
}

func groupIDs(name string) ([]uint32, error) {
	u, err := user.Lookup(name)
	if err != nil {
		return nil, err
	}
	ids, err := u.GroupIds()
	if err != nil {
		return nil, err
	}
	groups := make([]uint32, 0, len(ids))
	for _, id := range ids {
		gid, err := strconv.ParseUint(id, 10, 32)
		if err != nil {
			return nil, err
		}
		groups = append(groups, uint32(gid))
	}
	return groups, nil
}

// helperError reads the helper's error report after a failed run.
func helperError(err error, stderr *bytes.Buffer) error {
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return err
	}
	var e Error
	if json.Unmarshal(stderr.Bytes(), &e) == nil && e.Code != "" {
		return &e
	}
	return fmt.Errorf("file helper failed: %s", strings.TrimSpace(stderr.String()))
}

// call runs an operation and decodes its JSON answer into resp.
func (c *Client) call(ctx context.Context, u sysusers.User, op string, req, resp any, stdin io.Reader) error {
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	cmd, stderr, err := c.command(ctx, u, op, req, stdin)
	if err != nil {
		return err
	}
	out, err := cmd.Output()
	if err != nil {
		return helperError(err, stderr)
	}
	if resp == nil {
		return nil
	}
	return json.Unmarshal(out, resp)
}

// List returns a directory's entries.
func (c *Client) List(ctx context.Context, u sysusers.User, path string, hidden bool) (Listing, error) {
	var l Listing
	err := c.call(ctx, u, "list", listRequest{Path: path, Hidden: hidden}, &l, nil)
	return l, err
}

// Stat describes one path.
func (c *Client) Stat(ctx context.Context, u sysusers.User, path string) (Entry, error) {
	var e Entry
	err := c.call(ctx, u, "stat", pathRequest{Path: path}, &e, nil)
	return e, err
}

// Write saves data to path. modified is the file's time when it was
// opened, or zero to create a new file.
func (c *Client) Write(ctx context.Context, u sysusers.User, path string, modified time.Time, data io.Reader) (Entry, error) {
	var e Entry
	err := c.call(ctx, u, "write", writeRequest{Path: path, Modified: modified}, &e, data)
	return e, err
}

// Do runs an operation that only reports success or failure: mkdir,
// rename, copy, move, trash, empty-trash, chmod, chown, archive, extract,
// upload-abort.
func (c *Client) Do(ctx context.Context, u sysusers.User, op string, req any) error {
	return c.call(ctx, u, op, req, nil, nil)
}

// Space returns the bytes available to the user on path's filesystem.
func (c *Client) Space(ctx context.Context, u sysusers.User, path string) (uint64, error) {
	var resp spaceResponse
	err := c.call(ctx, u, "space", pathRequest{Path: path}, &resp, nil)
	return resp.Available, err
}

// Search finds files below path by name or content.
func (c *Client) Search(ctx context.Context, u sysusers.User, path, query string, content bool) (Listing, error) {
	var l Listing
	err := c.call(ctx, u, "search", searchRequest{Path: path, Query: query, Content: content}, &l, nil)
	return l, err
}

// UploadChunk appends data at offset to an upload's temporary file and
// returns its new size.
func (c *Client) UploadChunk(ctx context.Context, u sysusers.User, temp string, offset int64, data io.Reader) (int64, error) {
	var resp sizeResponse
	err := c.call(ctx, u, "upload-chunk", chunkRequest{Temp: temp, Offset: offset}, &resp, data)
	return resp.Size, err
}

// FinishUpload moves a complete upload into place.
func (c *Client) FinishUpload(ctx context.Context, u sysusers.User, temp, path string) error {
	return c.call(ctx, u, "upload-finish", finishRequest{Temp: temp, Path: path}, nil, nil)
}

// Requests for Do, exported for the HTTP layer.
type (
	// PathRequest names one path: mkdir, upload-abort.
	PathRequest = pathRequest
	// RenameRequest renames From to To.
	RenameRequest = renameRequest
	// TransferRequest copies or moves Paths into Dir.
	TransferRequest = transferRequest
	// PathsRequest names several paths: trash.
	PathsRequest = pathsRequest
	// ChmodRequest sets permission bits.
	ChmodRequest = chmodRequest
	// ChownRequest sets owner and group.
	ChownRequest = chownRequest
	// ArchiveRequest compresses Paths into Dest.
	ArchiveRequest = archiveRequest
	// ExtractRequest unpacks Path into Dir.
	ExtractRequest = extractRequest
)

// Stream runs a streaming operation, "read" or "download", and calls
// start before any data is copied to w. For "read" start receives the
// file's Entry; for "download" a zero Entry. Errors before start are
// returned as *Error; after it, the stream is cut short.
func (c *Client) Stream(ctx context.Context, u sysusers.User, op string, req any, start func(Entry) error, w io.Writer) error {
	cmd, stderr, err := c.command(ctx, u, op, req, nil)
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	r := bufio.NewReader(out)
	var e Entry
	if op == "read" {
		line, readErr := r.ReadBytes('\n')
		if readErr != nil {
			return helperError(cmd.Wait(), stderr)
		}
		if err := json.Unmarshal(line, &e); err != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			return err
		}
	} else if _, peekErr := r.Peek(1); peekErr != nil {
		// Nothing was written: the helper failed before streaming.
		return helperError(cmd.Wait(), stderr)
	}
	if err := start(e); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return err
	}
	if _, err := io.Copy(w, r); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return err
	}
	return helperError(cmd.Wait(), stderr)
}
