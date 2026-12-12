package files

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/KortzLab/kageos/internal/sysusers"
)

// The test binary doubles as the helper, the way kaged does.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == HelperCommand {
		os.Exit(Helper(os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}

func TestClientRunsAsTheMappedUser(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root to act as another user; runs in the dev container")
	}
	nobody, err := sysusers.Lookup("nobody")
	if err != nil {
		t.Skip("no nobody user")
	}
	// The helper must be executable by the mapped user, as /usr/local/bin/kaged
	// is; Go keeps test binaries in a folder only root can enter.
	c := &Client{Exe: worldExecutableCopy(t)}
	ctx := context.Background()

	private := t.TempDir() // 0700, owned by root
	writeFile(t, filepath.Join(private, "secret"), "root only", 0o600)
	if _, err := c.List(ctx, nobody, private, false); !IsCode(err, CodePermission) {
		t.Errorf("List(root's folder) as nobody error = %v, want permission denied", err)
	}
	err = c.Stream(ctx, nobody, "read", pathRequest{Path: filepath.Join(private, "secret")}, func(Entry) error { return nil }, &strings.Builder{})
	if !IsCode(err, CodePermission) {
		t.Errorf("read(root's file) as nobody error = %v, want permission denied", err)
	}

	// Directly under /tmp: t.TempDir's parent is closed to other users.
	shared, err := os.MkdirTemp("", "kageos-shared-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(shared) })
	if err := os.Chmod(shared, 0o777); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(shared, "made-by-nobody.txt")
	if _, err := c.Write(ctx, nobody, path, time.Time{}, strings.NewReader("hello")); err != nil {
		t.Fatalf("Write() as nobody error = %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st := info.Sys().(*syscall.Stat_t); st.Uid != 65534 {
		t.Errorf("file owned by uid %d, want 65534", st.Uid)
	}
	// The kernel, not kaged, refuses to give the file away.
	if err := c.Do(ctx, nobody, "chown", ChownRequest{Path: path, Owner: "root"}); !IsCode(err, CodePermission) {
		t.Errorf("chown to root as nobody error = %v, want permission denied", err)
	}
}

func worldExecutableCopy(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "kageos-helper-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(os.Args[0]) //nolint:gosec // the test binary itself
	if err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "kaged")
	if err := os.WriteFile(exe, data, 0o755); err != nil { //nolint:gosec // must be executable by another user
		t.Fatal(err)
	}
	return exe
}

func TestClientStreamsAndReportsErrors(t *testing.T) {
	cur, err := sysusers.Lookup(currentUserName(t))
	if err != nil {
		t.Fatal(err)
	}
	c := &Client{Exe: os.Args[0]}
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "a.txt"), "content", 0o644)

	var got strings.Builder
	var started Entry
	if err := c.Stream(context.Background(), cur, "read", pathRequest{Path: filepath.Join(dir, "a.txt")}, func(e Entry) error {
		started = e
		return nil
	}, &got); err != nil {
		t.Fatal(err)
	}
	if got.String() != "content" || started.Size != 7 {
		t.Errorf("read = %q, entry %+v", got.String(), started)
	}

	var zip strings.Builder
	if err := c.Stream(context.Background(), cur, "download", ArchiveRequest{Paths: []string{dir}, Format: FormatZip}, func(Entry) error { return nil }, &zip); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(zip.String(), "PK") {
		t.Error("download did not produce a zip archive")
	}

	if _, err := c.Stat(context.Background(), cur, filepath.Join(dir, "missing")); !IsCode(err, CodeNotFound) {
		t.Errorf("Stat(missing) error = %v", err)
	}
}

func currentUserName(t *testing.T) string {
	t.Helper()
	users, err := sysusers.All()
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range users {
		if u.UID == os.Getuid() {
			return u.Name
		}
	}
	t.Fatal("current user not in /etc/passwd")
	return ""
}
