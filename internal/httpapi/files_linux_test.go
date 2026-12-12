package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/KortzLab/kageos/internal/files"
)

// The test binary doubles as kaged's file helper.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == files.HelperCommand {
		os.Exit(files.Helper(os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}

type rawResponse struct {
	StatusCode int
	Header     http.Header
}

// raw sends a request and returns its status, headers and body.
func (f *terminalFixture) raw(method, target, contentType string, body io.Reader) (rawResponse, []byte) {
	f.t.Helper()
	req, err := http.NewRequest(method, f.server.URL+target, body)
	if err != nil {
		f.t.Fatal(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: f.token}) //nolint:gosec // a request cookie; attributes do not apply
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer resp.Body.Close() //nolint:errcheck // read fully below
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		f.t.Fatal(err)
	}
	return rawResponse{StatusCode: resp.StatusCode, Header: resp.Header}, data
}

func q(p string) string { return url.QueryEscape(p) }

func TestFileBrowsingAndRawContent(t *testing.T) {
	f := newTerminalFixture(t)
	dir := t.TempDir()
	for name, content := range map[string]string{"page.html": "<script>alert(1)</script>", "logo.png": "\x89PNG", "notes.txt": "hello"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	status, body := f.request(http.MethodGet, "/api/files/list?path="+q(dir), "")
	var l files.Listing
	if err := json.Unmarshal(body, &l); status != http.StatusOK || err != nil || len(l.Entries) != 3 {
		t.Fatalf("list = %d %s", status, body)
	}

	tests := []struct {
		name, query, wantType, wantPolicy, wantDisposition string
	}{
		{"image shown sandboxed", "path=" + q(filepath.Join(dir, "logo.png")), "image/png", "sandbox", ""},
		{"HTML shown as text", "path=" + q(filepath.Join(dir, "page.html")), "text/plain; charset=utf-8", "sandbox", ""},
		{"download", "path=" + q(filepath.Join(dir, "notes.txt")) + "&download=1", "application/octet-stream", "", `attachment; filename=notes.txt`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, _ := f.raw(http.MethodGet, "/api/files/raw?"+tt.query, "", nil)
			h := resp.Header
			if resp.StatusCode != http.StatusOK || h.Get("Content-Type") != tt.wantType || h.Get("X-Content-Type-Options") != "nosniff" {
				t.Errorf("status %d, type %q", resp.StatusCode, h.Get("Content-Type"))
			}
			if !strings.HasPrefix(h.Get("Content-Security-Policy"), tt.wantPolicy) || h.Get("Content-Disposition") != tt.wantDisposition {
				t.Errorf("policy %q, disposition %q", h.Get("Content-Security-Policy"), h.Get("Content-Disposition"))
			}
		})
	}

	resp, zip := f.raw(http.MethodGet, "/api/files/download?format=zip&path="+q(dir), "", nil)
	if resp.StatusCode != http.StatusOK || !bytes.HasPrefix(zip, []byte("PK")) {
		t.Errorf("download = %d, %q", resp.StatusCode, zip[:min(len(zip), 4)])
	}

	for _, target := range []string{"/api/files/list?path=relative", "/api/files/list?path=" + q(dir+"/../etc")} {
		if status, _ := f.request(http.MethodGet, target, ""); status != http.StatusUnprocessableEntity {
			t.Errorf("%s status = %d, want 422", target, status)
		}
	}
	if status, _ := f.request(http.MethodGet, "/api/files/list?path="+q(filepath.Join(dir, "gone")), ""); status != http.StatusNotFound {
		t.Errorf("missing folder status = %d, want 404", status)
	}
}

func TestFileOperations(t *testing.T) {
	f := newTerminalFixture(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "a.txt")

	resp, body := f.raw(http.MethodPut, "/api/files/content?path="+q(path), "text/plain", strings.NewReader("one"))
	var saved files.Entry
	if err := json.Unmarshal(body, &saved); resp.StatusCode != http.StatusOK || err != nil {
		t.Fatalf("save = %d %s", resp.StatusCode, body)
	}
	stale := saved.Modified.Add(-1).Format("2006-01-02T15:04:05.999999999Z07:00")
	if resp, _ := f.raw(http.MethodPut, "/api/files/content?path="+q(path)+"&modified="+url.QueryEscape(stale), "text/plain", strings.NewReader("two")); resp.StatusCode != http.StatusConflict {
		t.Errorf("save over a changed file status = %d, want 409", resp.StatusCode)
	}

	steps := []struct {
		path, body string
		want       int
	}{
		{"/api/files/mkdir", `{"path":"` + filepath.Join(dir, "sub") + `"}`, http.StatusNoContent},
		{"/api/files/mkdir", `{"path":"` + filepath.Join(dir, "sub") + `"}`, http.StatusConflict},
		{"/api/files/copy", `{"paths":["` + path + `"],"dir":"` + filepath.Join(dir, "sub") + `"}`, http.StatusNoContent},
		{"/api/files/rename", `{"from":"` + path + `","to":"` + filepath.Join(dir, "b.txt") + `"}`, http.StatusNoContent},
		{"/api/files/chmod", `{"path":"` + filepath.Join(dir, "b.txt") + `","mode":384}`, http.StatusNoContent},
		{"/api/files/archive", `{"paths":["` + filepath.Join(dir, "sub") + `"],"dest":"` + filepath.Join(dir, "sub.tar.gz") + `","format":"tar.gz"}`, http.StatusNoContent},
		{"/api/files/mkdir", `{"path":"relative"}`, http.StatusUnprocessableEntity},
	}
	for _, s := range steps {
		if status, body := f.request(http.MethodPost, s.path, s.body); status != s.want {
			t.Errorf("%s %s = %d, want %d: %s", s.path, s.body, status, s.want, body)
		}
	}
	if info, err := os.Stat(filepath.Join(dir, "b.txt")); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("after rename and chmod: %v %v", info, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "sub/a.txt")); err != nil {
		t.Errorf("copy missing: %v", err)
	}
}

func TestResumableUpload(t *testing.T) {
	f := newTerminalFixture(t)
	dir := t.TempDir()
	target := filepath.Join(dir, "data.bin")

	if status, _ := f.request(http.MethodPost, "/api/files/uploads", `{"path":"`+target+`","size":4194304}`); status != http.StatusRequestEntityTooLarge {
		t.Errorf("upload over the limit status = %d, want 413", status)
	}
	status, body := f.request(http.MethodPost, "/api/files/uploads", `{"path":"`+target+`","size":11}`)
	var up uploadResponse
	if err := json.Unmarshal(body, &up); status != http.StatusCreated || err != nil {
		t.Fatalf("start = %d %s", status, body)
	}
	chunk := func(offset int, data string) (rawResponse, []byte) {
		return f.raw(http.MethodPut, "/api/files/uploads/"+up.ID+"?offset="+strconv.Itoa(offset), "application/octet-stream", strings.NewReader(data))
	}

	if resp, _ := chunk(0, "hello "); resp.StatusCode != http.StatusOK {
		t.Fatalf("first chunk status = %d", resp.StatusCode)
	}
	// The response to the first chunk was "lost" and it is sent again.
	resp, body := chunk(0, "hello ")
	var mismatch struct{ Offset int64 }
	if err := json.Unmarshal(body, &mismatch); resp.StatusCode != http.StatusConflict || err != nil || mismatch.Offset != 6 {
		t.Fatalf("repeated chunk = %d %s", resp.StatusCode, body)
	}
	if status, _ := f.request(http.MethodPost, "/api/files/uploads/"+up.ID+"/complete", ""); status != http.StatusConflict {
		t.Errorf("completing early status = %d, want 409", status)
	}
	if resp, _ := chunk(6, "world"); resp.StatusCode != http.StatusOK {
		t.Fatalf("second chunk status = %d", resp.StatusCode)
	}
	if resp, _ := chunk(11, "x"); resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("chunk past the end status = %d, want 413", resp.StatusCode)
	}
	if status, body := f.request(http.MethodPost, "/api/files/uploads/"+up.ID+"/complete", ""); status != http.StatusNoContent {
		t.Fatalf("complete = %d %s", status, body)
	}
	data, err := os.ReadFile(target) //nolint:gosec // the test's own temporary file
	if err != nil || string(data) != "hello world" {
		t.Errorf("uploaded file = %q, %v", data, err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("temporary file left behind: %v", entries)
	}
	if status, _ := f.request(http.MethodPost, "/api/files/uploads", `{"path":"`+target+`","size":1}`); status != http.StatusConflict {
		t.Errorf("upload over an existing file status = %d, want 409", status)
	}
}
