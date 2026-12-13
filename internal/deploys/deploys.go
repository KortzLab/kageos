// Package deploys runs apps from Git repositories as systemd services:
// it clones or updates the repository and runs the build as the app's
// Linux user, then writes a unit that runs the start command as that user
// and restarts it. A signed webhook deploys on push.
package deploys

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/KortzLab/kageos/internal/secrets"
	"github.com/KortzLab/kageos/internal/sysusers"
)

// Runtimes are the kinds of app the desktop suggests commands for; the
// commands decide what runs.
var Runtimes = []string{"node", "python", "php", "other"}

// Errors.
var (
	ErrNotFound = errors.New("no such app")
	ErrExists   = errors.New("an app with this name already exists")
)

// InvalidError is an app setting that cannot be used.
type InvalidError struct{ Field, Message string }

func (e *InvalidError) Error() string { return e.Message }

// App is one deployed app.
type App struct {
	Name    string `json:"name"`
	Repo    string `json:"repo"`
	Branch  string `json:"branch"`
	Runtime string `json:"runtime"`
	Build   string `json:"build"`
	Start   string `json:"start"`
	Port    int    `json:"port"`
	RunUser string `json:"run_user"`
	// Env holds KEY=value lines; PORT is set from Port.
	Env string `json:"env"`
	// Token is an access token for a private repository; never sent back.
	Token string `json:"token,omitempty"`
	// HasToken reports whether a token is stored.
	HasToken     bool      `json:"has_token"`
	LastDeployAt time.Time `json:"last_deploy_at"`
	LastCommit   string    `json:"last_commit"`
	LastError    string    `json:"last_error"`
}

var (
	namePattern   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,40}$`)
	branchPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,100}$`)
	envKeyPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)
)

// Validate checks an app's settings.
func Validate(a App) error {
	if !namePattern.MatchString(a.Name) {
		return &InvalidError{"name", "Use 1 to 41 lower-case letters, digits or dashes, starting with a letter or digit."}
	}
	u, err := url.Parse(a.Repo)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return &InvalidError{"repo", "Give the repository's HTTPS address, such as https://github.com/owner/app.git. For a private one, add an access token."}
	}
	if !branchPattern.MatchString(a.Branch) || strings.Contains(a.Branch, "..") {
		return &InvalidError{"branch", "Give a branch name such as main."}
	}
	found := false
	for _, r := range Runtimes {
		found = found || r == a.Runtime
	}
	if !found {
		return &InvalidError{"runtime", "Choose node, python, php or other."}
	}
	if strings.TrimSpace(a.Start) == "" || strings.ContainsAny(a.Start+a.Build, "\x00") {
		return &InvalidError{"start", "Give the command that starts the app."}
	}
	if a.Port < 1 || a.Port > 65535 {
		return &InvalidError{"port", "Give a port from 1 to 65535."}
	}
	if strings.ContainsAny(a.Token, " \r\n\t") {
		return &InvalidError{"token", "The access token cannot contain spaces or line breaks."}
	}
	for i, line := range strings.Split(a.Env, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, _, ok := strings.Cut(line, "=")
		if !ok || !envKeyPattern.MatchString(key) {
			return &InvalidError{"env", fmt.Sprintf("Line %d: use KEY=value.", i+1)}
		}
	}
	return nil
}

// Paths are where apps live; outside KageOS's own folders, so apps keep
// running if KageOS is uninstalled.
type Paths struct {
	// Source holds each app's checkout, owned by its user.
	Source string
	// Config holds each app's environment and start command, readable by root only.
	Config string
	// Units is systemd's folder for the apps' units.
	Units string
}

// DefaultPaths are the paths on a server.
var DefaultPaths = Paths{Source: "/srv/kageos-apps", Config: "/etc/kageos-apps", Units: "/etc/systemd/system"}

// Manager keeps apps.
type Manager struct {
	DB    *sql.DB
	Box   *secrets.Box
	Paths Paths
	Now   func() time.Time
	// LinuxUsers checks run users; Systemctl runs systemctl; tests replace them.
	LinuxUsers func() ([]sysusers.User, error)
	Systemctl  func(ctx context.Context, args ...string) error
	// Settle is how long a started app must stay up; three seconds unless set.
	Settle time.Duration
}

const (
	envPurpose     = "app env"
	tokenPurpose   = "app token"
	webhookPurpose = "app webhook"
)

// Unit is the systemd unit of an app.
func Unit(name string) string { return "kageos-app-" + name + ".service" }

func (m *Manager) checkUser(name string) (sysusers.User, error) {
	users, err := m.LinuxUsers()
	if err != nil {
		return sysusers.User{}, err
	}
	for _, u := range users {
		if u.Name == name {
			return u, nil
		}
	}
	return sysusers.User{}, &InvalidError{"run_user", "Choose one of the listed Linux users."}
}

// List returns every app, by name, without tokens.
func (m *Manager) List(ctx context.Context) ([]App, error) {
	rows, err := m.DB.QueryContext(ctx, "SELECT name FROM apps ORDER BY name")
	if err != nil {
		return nil, err
	}
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			_ = rows.Close()
			return nil, err
		}
		names = append(names, n)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	list := make([]App, 0, len(names))
	for _, n := range names {
		a, err := m.Get(ctx, n)
		if err != nil {
			return nil, err
		}
		a.Token = ""
		list = append(list, a)
	}
	return list, nil
}

// Get returns an app, with its token for KageOS's own use.
func (m *Manager) Get(ctx context.Context, name string) (App, error) {
	var a App
	var env, token []byte
	var deployed int64
	err := m.DB.QueryRowContext(ctx, `
		SELECT name, repo, branch, runtime, build, start, port, run_user, env, token, last_deploy_at, last_commit, last_error
		FROM apps WHERE name = ?`, name).
		Scan(&a.Name, &a.Repo, &a.Branch, &a.Runtime, &a.Build, &a.Start, &a.Port, &a.RunUser, &env, &token, &deployed, &a.LastCommit, &a.LastError)
	if errors.Is(err, sql.ErrNoRows) {
		return App{}, ErrNotFound
	}
	if err != nil {
		return App{}, err
	}
	plain, err := m.Box.Open(env, envPurpose)
	if err != nil {
		return App{}, err
	}
	a.Env = string(plain)
	if token != nil {
		t, err := m.Box.Open(token, tokenPurpose)
		if err != nil {
			return App{}, err
		}
		a.Token, a.HasToken = string(t), true
	}
	if deployed > 0 {
		a.LastDeployAt = time.Unix(deployed, 0)
	}
	return a, nil
}

// Save creates or changes an app. An empty token keeps the stored one.
// Creating makes the webhook secret, returned once.
func (m *Manager) Save(ctx context.Context, a App, create bool) (secret string, err error) {
	if err := Validate(a); err != nil {
		return "", err
	}
	if _, err := m.checkUser(a.RunUser); err != nil {
		return "", err
	}
	var token any
	if a.Token != "" {
		token = m.Box.Seal([]byte(a.Token), tokenPurpose)
	}
	env := m.Box.Seal([]byte(a.Env), envPurpose)
	if create {
		secret = newSecret()
		_, err = m.DB.ExecContext(ctx, `
			INSERT INTO apps (name, repo, branch, runtime, build, start, port, run_user, env, token, webhook_secret, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			a.Name, a.Repo, a.Branch, a.Runtime, a.Build, a.Start, a.Port, a.RunUser, env, token,
			m.Box.Seal([]byte(secret), webhookPurpose), m.Now().Unix())
		if err != nil && strings.Contains(err.Error(), "UNIQUE") {
			return "", ErrExists
		}
		return secret, err
	}
	res, err := m.DB.ExecContext(ctx, `
		UPDATE apps SET repo = ?, branch = ?, runtime = ?, build = ?, start = ?, port = ?, run_user = ?, env = ?,
			token = COALESCE(?, token) WHERE name = ?`,
		a.Repo, a.Branch, a.Runtime, a.Build, a.Start, a.Port, a.RunUser, env, token, a.Name)
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", ErrNotFound
	}
	return "", nil
}

// RotateSecret replaces an app's webhook secret and returns the new one.
func (m *Manager) RotateSecret(ctx context.Context, name string) (string, error) {
	secret := newSecret()
	res, err := m.DB.ExecContext(ctx, "UPDATE apps SET webhook_secret = ? WHERE name = ?", m.Box.Seal([]byte(secret), webhookPurpose), name)
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", ErrNotFound
	}
	return secret, nil
}

func newSecret() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Verify checks a webhook request for an app: GitHub's X-Hub-Signature-256,
// GitLab's X-Gitlab-Token, or KageOS's own X-KageOS-Signature, which is
// "sha256=" and the hex HMAC of the body like GitHub's.
func (m *Manager) Verify(ctx context.Context, name string, header func(string) string, body []byte) error {
	var sealed []byte
	err := m.DB.QueryRowContext(ctx, "SELECT webhook_secret FROM apps WHERE name = ?", name).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	secret, err := m.Box.Open(sealed, webhookPurpose)
	if err != nil {
		return err
	}
	if token := header("X-Gitlab-Token"); token != "" {
		if subtle.ConstantTimeCompare([]byte(token), secret) == 1 {
			return nil
		}
		return errors.New("wrong webhook token")
	}
	sig := header("X-Hub-Signature-256")
	if sig == "" {
		sig = header("X-KageOS-Signature")
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write(body)
	want := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if sig == "" || !hmac.Equal([]byte(sig), []byte(want)) {
		return errors.New("wrong webhook signature")
	}
	return nil
}

// Deploy fetches the app's branch, builds it as its user, and (re)starts
// its service, writing progress to out. The result is kept on the app.
func (m *Manager) Deploy(ctx context.Context, name string, out io.Writer) error {
	a, err := m.Get(ctx, name)
	if err != nil {
		return err
	}
	commit, err := m.deploy(ctx, a, out)
	message := ""
	if err != nil {
		message = err.Error()
	}
	if _, dbErr := m.DB.ExecContext(ctx, "UPDATE apps SET last_deploy_at = ?, last_commit = COALESCE(NULLIF(?, ''), last_commit), last_error = ? WHERE name = ?",
		m.Now().Unix(), commit, message, name); dbErr != nil && err == nil {
		err = dbErr
	}
	return err
}

func (m *Manager) deploy(ctx context.Context, a App, out io.Writer) (string, error) {
	user, err := m.checkUser(a.RunUser)
	if err != nil {
		return "", err
	}
	if _, err := exec.LookPath("git"); err != nil {
		return "", errors.New("git is not installed; install it from the package manager first")
	}
	dir := filepath.Join(m.Paths.Source, a.Name)
	if err := os.MkdirAll(m.Paths.Source, 0o755); err != nil { //nolint:gosec // each app's folder is its user's own
		return "", err
	}
	// Git runs as the app's user, with the token, if any, as a header that
	// never lands in the checkout's configuration.
	git := func(args ...string) error {
		if a.Token != "" {
			auth := base64.StdEncoding.EncodeToString([]byte("kageos:" + a.Token))
			args = append([]string{"-c", "http.extraHeader=Authorization: Basic " + auth}, args...)
		}
		return m.runAs(ctx, user, dir, nil, out, "git", args...)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
		say(out, "==> Fetching %s from %s\n", a.Branch, a.Repo)
		if err := git("fetch", "--depth", "1", "origin", a.Branch); err != nil {
			return "", err
		}
		if err := git("reset", "--hard", "FETCH_HEAD"); err != nil {
			return "", err
		}
	} else {
		say(out, "==> Cloning %s (%s)\n", a.Repo, a.Branch)
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return "", err
		}
		if err := os.Chown(dir, user.UID, user.GID); err != nil {
			return "", err
		}
		if err := git("clone", "--depth", "1", "--branch", a.Branch, "--", a.Repo, "."); err != nil {
			return "", err
		}
	}
	var commitOut strings.Builder
	_ = m.runAs(ctx, user, dir, nil, &commitOut, "git", "rev-parse", "--short", "HEAD")
	commit := strings.TrimSpace(commitOut.String())

	env := envLines(a)
	if strings.TrimSpace(a.Build) != "" {
		say(out, "==> Building: %s\n", a.Build)
		if err := m.runAs(ctx, user, dir, env, out, "/bin/sh", "-c", a.Build); err != nil {
			return commit, fmt.Errorf("the build failed: %w", err)
		}
	}

	say(out, "==> Starting %s as %s\n", Unit(a.Name), a.RunUser)
	if err := m.writeService(a, user, env); err != nil {
		return commit, err
	}
	if err := m.Systemctl(ctx, "daemon-reload"); err != nil {
		return commit, err
	}
	if err := m.Systemctl(ctx, "enable", Unit(a.Name)); err != nil {
		return commit, err
	}
	if err := m.Systemctl(ctx, "restart", Unit(a.Name)); err != nil {
		return commit, fmt.Errorf("the app did not start; see its log: %w", err)
	}
	// A start command that fails at once still "starts", and systemd keeps
	// restarting it; an app that is not running, or was restarted while
	// settling, did not stay up.
	before := unitState(ctx, Unit(a.Name))
	select {
	case <-time.After(m.settle()):
	case <-ctx.Done():
		return commit, ctx.Err()
	}
	after := unitState(ctx, Unit(a.Name))
	if after.sub != "running" || after.restarts != before.restarts {
		return commit, fmt.Errorf("the app stopped right after starting: %s", lastLog(ctx, Unit(a.Name)))
	}
	say(out, "==> Deployed %s at %s, listening on port %d\n", a.Name, commit, a.Port)
	return commit, nil
}

// settle is how long a started app must stay up to count as running.
func (m *Manager) settle() time.Duration {
	if m.Settle > 0 {
		return m.Settle
	}
	return 3 * time.Second
}

type state struct {
	sub      string
	restarts string
}

// unitState reads a unit's sub-state and how often systemd restarted it.
func unitState(ctx context.Context, unit string) state {
	out, _ := exec.CommandContext(ctx, "systemctl", "show", "--property=SubState,NRestarts", unit).Output() //nolint:gosec // unit names come from validated app names
	var st state
	for _, line := range strings.Split(string(out), "\n") {
		if v, ok := strings.CutPrefix(line, "SubState="); ok {
			st.sub = v
		} else if v, ok := strings.CutPrefix(line, "NRestarts="); ok {
			st.restarts = v
		}
	}
	return st
}

// lastLog returns the last lines of a unit's journal, for an error message.
func lastLog(ctx context.Context, unit string) string {
	out, err := exec.CommandContext(ctx, "journalctl", "--unit", unit, "--lines", "5", "--no-pager", "--output", "cat").Output() //nolint:gosec // as above
	if err != nil || len(out) == 0 {
		return "see its log"
	}
	return strings.Join(strings.Fields(strings.ReplaceAll(string(out), "\n", " ")), " ")
}

// envLines is the app's environment with PORT set.
func envLines(a App) []string {
	env := []string{"PORT=" + strconv.Itoa(a.Port)}
	for _, line := range strings.Split(a.Env, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "#") && !strings.HasPrefix(line, "PORT=") {
			env = append(env, line)
		}
	}
	return env
}

// writeService writes the app's environment, start script and unit. The
// start command goes in a file of its own, so systemd's own expansion of %
// and $ never changes it.
func (m *Manager) writeService(a App, user sysusers.User, env []string) error {
	// The folder is readable, as the start script must be by the app's
	// user; the environment, which holds secrets, is root's alone and is
	// read by systemd itself.
	if err := os.MkdirAll(m.Paths.Config, 0o755); err != nil { //nolint:gosec // see above
		return err
	}
	envFile := filepath.Join(m.Paths.Config, a.Name+".env")
	if err := os.WriteFile(envFile, []byte(strings.Join(env, "\n")+"\n"), 0o600); err != nil {
		return err
	}
	startFile := filepath.Join(m.Paths.Config, a.Name+".start")
	if err := os.WriteFile(startFile, []byte(a.Start+"\n"), 0o644); err != nil { //nolint:gosec // read by systemd's shell as the app's user
		return err
	}
	unit := fmt.Sprintf(`# Managed by KageOS for the app %[1]s; change the app in the KageOS Deploys app.
[Unit]
Description=KageOS app %[1]s
After=network-online.target
Wants=network-online.target

[Service]
User=%[2]s
WorkingDirectory=%[3]s
EnvironmentFile=%[4]s
ExecStart=/bin/sh %[5]s
Restart=on-failure
RestartSec=3s

[Install]
WantedBy=multi-user.target
`, a.Name, user.Name, filepath.Join(m.Paths.Source, a.Name), envFile, startFile)
	return os.WriteFile(filepath.Join(m.Paths.Units, Unit(a.Name)), []byte(unit), 0o644) //nolint:gosec // units are world-readable
}

// runAs runs a program as user in dir, with a clean environment plus env.
func (m *Manager) runAs(ctx context.Context, user sysusers.User, dir string, env []string, out io.Writer, program string, args ...string) error {
	cmd := exec.CommandContext(ctx, program, args...) //nolint:gosec // the app's own commands, run as its user
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = out, out
	cmd.Env = append([]string{
		"HOME=" + user.Home, "USER=" + user.Name, "LOGNAME=" + user.Name,
		"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
		"GIT_TERMINAL_PROMPT=0",
	}, env...)
	if os.Geteuid() == 0 {
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(user.UID), Gid: uint32(user.GID)}} //nolint:gosec // IDs from /etc/passwd
	}
	return cmd.Run()
}

// Delete stops and removes an app's service, configuration and checkout.
func (m *Manager) Delete(ctx context.Context, name string, out io.Writer) error {
	if _, err := m.Get(ctx, name); err != nil {
		return err
	}
	say(out, "==> Stopping %s\n", Unit(name))
	_ = m.Systemctl(ctx, "disable", "--now", Unit(name))
	for _, p := range []string{
		filepath.Join(m.Paths.Units, Unit(name)),
		filepath.Join(m.Paths.Config, name+".env"),
		filepath.Join(m.Paths.Config, name+".start"),
	} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	_ = m.Systemctl(ctx, "daemon-reload")
	say(out, "==> Removing %s\n", filepath.Join(m.Paths.Source, name))
	if err := os.RemoveAll(filepath.Join(m.Paths.Source, name)); err != nil {
		return err
	}
	_, err := m.DB.ExecContext(ctx, "DELETE FROM apps WHERE name = ?", name)
	return err
}

// SystemSystemctl runs the system's systemctl.
func SystemSystemctl(ctx context.Context, args ...string) error {
	out, err := exec.CommandContext(ctx, "systemctl", args...).CombinedOutput() //nolint:gosec // fixed program; arguments are actions and validated unit names
	if err != nil {
		return fmt.Errorf("systemctl %s: %s", strings.Join(args, " "), strings.TrimSpace(string(out)))
	}
	return nil
}

// say writes a progress line; a lost line does not stop a deploy.
func say(out io.Writer, format string, args ...any) {
	_, _ = fmt.Fprintf(out, format, args...)
}
