package deploys

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/KortzLab/kageos/internal/secrets"
	"github.com/KortzLab/kageos/internal/store"
	"github.com/KortzLab/kageos/internal/sysusers"
)

func newManager(t *testing.T, paths Paths, runUser string) *Manager {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	db, err := store.Open(ctx, filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := store.Migrate(ctx, db, store.Schema); err != nil {
		t.Fatal(err)
	}
	box, err := secrets.Load(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	return &Manager{
		DB: db, Box: box, Paths: paths, Now: time.Now, Systemctl: SystemSystemctl,
		LinuxUsers: func() ([]sysusers.User, error) {
			u, err := sysusers.Lookup(runUser)
			if err != nil {
				return nil, err
			}
			return []sysusers.User{u}, nil
		},
	}
}

func app(name string) App {
	return App{
		Name: name, Repo: "https://github.com/KortzLab/kageos-catalogue.git", Branch: "main", Runtime: "python",
		Start: "exec python3 -m http.server $PORT", Port: 18080, Env: "GREETING=hello\n",
	}
}

func TestValidate(t *testing.T) {
	ok := app("site")
	ok.RunUser = "x"
	if err := Validate(ok); err != nil {
		t.Errorf("Validate(good) = %v", err)
	}
	bad := map[string]func(*App){
		"name":    func(a *App) { a.Name = "../x" },
		"ssh":     func(a *App) { a.Repo = "git@github.com:owner/app.git" },
		"creds":   func(a *App) { a.Repo = "https://user:pass@github.com/owner/app.git" },
		"file":    func(a *App) { a.Repo = "file:///etc" },
		"branch":  func(a *App) { a.Branch = "-x" },
		"runtime": func(a *App) { a.Runtime = "cobol" },
		"start":   func(a *App) { a.Start = " " },
		"port":    func(a *App) { a.Port = 0 },
		"env":     func(a *App) { a.Env = "not a pair" },
		"token":   func(a *App) { a.Token = "a b" },
	}
	for name, change := range bad {
		a := ok
		change(&a)
		var inv *InvalidError
		if err := Validate(a); !errors.As(err, &inv) {
			t.Errorf("%s: Validate() = %v", name, err)
		}
	}
}

func TestStoreAndWebhook(t *testing.T) {
	cur, _ := user.Current()
	m := newManager(t, Paths{}, cur.Username)
	ctx := context.Background()
	a := app("site")
	a.RunUser, a.Token = cur.Username, "ghp_secret"
	secret, err := m.Save(ctx, a, true)
	if err != nil || len(secret) != 64 {
		t.Fatalf("Save() = %q, %v", secret, err)
	}
	if _, err := m.Save(ctx, a, true); !errors.Is(err, ErrExists) {
		t.Errorf("creating twice: %v", err)
	}
	list, err := m.List(ctx)
	if err != nil || len(list) != 1 || list[0].Token != "" || !list[0].HasToken || list[0].Env != "GREETING=hello\n" {
		t.Fatalf("List() = %+v, %v", list, err)
	}
	// Saving without a token keeps the stored one.
	a.Token = ""
	if _, err := m.Save(ctx, a, false); err != nil {
		t.Fatal(err)
	}
	if got, _ := m.Get(ctx, "site"); got.Token != "ghp_secret" {
		t.Error("the token was lost on save")
	}
	var raw []byte
	_ = m.DB.QueryRow("SELECT env FROM apps").Scan(&raw)
	if strings.Contains(string(raw), "GREETING") {
		t.Error("the environment is stored in plain text")
	}

	body := []byte(`{"ref":"refs/heads/main"}`)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	good := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	headers := func(h map[string]string) func(string) string { return func(k string) string { return h[k] } }
	if err := m.Verify(ctx, "site", headers(map[string]string{"X-Hub-Signature-256": good}), body); err != nil {
		t.Errorf("GitHub signature: %v", err)
	}
	if err := m.Verify(ctx, "site", headers(map[string]string{"X-KageOS-Signature": good}), body); err != nil {
		t.Errorf("KageOS signature: %v", err)
	}
	if err := m.Verify(ctx, "site", headers(map[string]string{"X-Gitlab-Token": secret}), body); err != nil {
		t.Errorf("GitLab token: %v", err)
	}
	for name, h := range map[string]map[string]string{
		"none":   {},
		"forged": {"X-Hub-Signature-256": "sha256=" + strings.Repeat("0", 64)},
		"other":  {"X-Hub-Signature-256": good + "x"},
		"gitlab": {"X-Gitlab-Token": "guess"},
	} {
		if err := m.Verify(ctx, "site", headers(h), body); err == nil {
			t.Errorf("%s: a bad signature was accepted", name)
		}
	}
	if err := m.Verify(ctx, "site", headers(map[string]string{"X-Hub-Signature-256": good}), []byte("changed")); err == nil {
		t.Error("a signature for another body was accepted")
	}
	rotated, _ := m.RotateSecret(ctx, "site")
	if err := m.Verify(ctx, "site", headers(map[string]string{"X-Gitlab-Token": secret}), body); err == nil || rotated == secret {
		t.Error("the old secret still works after rotating")
	}
}

// TestDeploy deploys a real repository as a systemd service. It runs only
// in a throwaway container started by scripts/test-distros.sh, which sets
// KAGEOS_DEPLOY_TEST to the user to run the app as.
func TestDeploy(t *testing.T) {
	runUser := os.Getenv("KAGEOS_DEPLOY_TEST")
	if runUser == "" {
		t.Skip("installs a service; run through scripts/test-distros.sh")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	m := newManager(t, DefaultPaths, runUser)
	a := app("catalogue")
	a.RunUser, a.Build = runUser, "test -f catalogue.json"
	if _, err := m.Save(ctx, a, true); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := m.Deploy(ctx, "catalogue", &out); err != nil {
		t.Fatalf("Deploy() error = %v\n%s", err, out.String())
	}
	var body string
	for range 50 {
		if resp, err := http.Get("http://127.0.0.1:18080/catalogue.json"); err == nil {
			b, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			body = string(b)
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if !strings.Contains(body, `"wordpress"`) {
		t.Fatalf("the app does not serve the repository: %q\n%s", body, out.String())
	}
	owner, _ := exec.Command("ps", "-o", "user=", "-C", "python3").Output()
	if !strings.Contains(string(owner), runUser) {
		t.Errorf("the app runs as %q, want %s", owner, runUser)
	}
	got, _ := m.Get(ctx, "catalogue")
	t.Logf("deployed commit %s", got.LastCommit)
	if got.LastCommit == "" || got.LastError != "" {
		t.Errorf("app after deploy = %+v", got)
	}

	// A start command that fails is reported, not counted as deployed.
	broken := a
	broken.Start = "exec no-such-program"
	if _, err := m.Save(ctx, broken, false); err != nil {
		t.Fatal(err)
	}
	if err := m.Deploy(ctx, "catalogue", &out); err == nil || !strings.Contains(err.Error(), "stopped right after starting") {
		t.Errorf("deploying a broken start command: %v", err)
	} else {
		t.Logf("broken start reported: %v", err)
	}
	if _, err := m.Save(ctx, a, false); err != nil {
		t.Fatal(err)
	}

	// A second deploy updates in place.
	if err := m.Deploy(ctx, "catalogue", &out); err != nil {
		t.Fatalf("redeploy: %v", err)
	}
	if err := m.Delete(ctx, "catalogue", &out); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(DefaultPaths.Units, Unit("catalogue"))); !os.IsNotExist(err) {
		t.Error("the unit is still there")
	}
}
