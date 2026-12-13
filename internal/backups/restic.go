package backups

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
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/KortzLab/kageos/internal/packages"
)

// Paths are where backups keep their own files.
type Paths struct {
	// Staging holds database dumps while a backup runs.
	Staging string
	// Restore is where snapshots are restored, one folder each.
	Restore string
	// Cache is restic's cache.
	Cache string
	// SSHKey is the private key for SFTP targets; its public half goes on
	// the SFTP server.
	SSHKey string
}

// DefaultPaths are outside KageOS's own folders, so restored files and the
// SSH key survive an uninstall.
var DefaultPaths = Paths{
	Staging: "/var/backups/kageos/staging",
	Restore: "/var/lib/kageos-restore",
	Cache:   "/var/cache/kageos-restic",
	SSHKey:  "/root/.ssh/kageos_backup",
}

// Dumper writes dumps of every MariaDB and PostgreSQL database into dir.
type Dumper func(ctx context.Context, dir string, out io.Writer) error

// Manager runs backups with restic.
type Manager struct {
	Store    *Store
	Paths    Paths
	Packages packages.Manager
	// Dump is nil where databases cannot be dumped.
	Dump Dumper
	// Restic is the program; "restic" unless a test changes it.
	Restic string
}

func say(out io.Writer, line string) { _, _ = fmt.Fprintln(out, "==> "+line) }

// Available reports restic's version, or an empty string without it.
func (m *Manager) Available(ctx context.Context) string {
	out, err := exec.CommandContext(ctx, m.restic(), "version").Output() //nolint:gosec // fixed program
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func (m *Manager) restic() string {
	if m.Restic != "" {
		return m.Restic
	}
	return "restic"
}

// Install installs restic from the distribution's packages.
func (m *Manager) Install(ctx context.Context, out io.Writer) error {
	if m.Packages == nil {
		return packages.ErrUnsupported
	}
	return m.Packages.Install(ctx, []string{"restic"}, out)
}

// PublicKey returns the public SSH key SFTP targets must accept, making
// the key pair the first time.
func (m *Manager) PublicKey(ctx context.Context) (string, error) {
	if _, err := os.Stat(m.Paths.SSHKey); errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(m.Paths.SSHKey), 0o700); err != nil {
			return "", err
		}
		host, _ := os.Hostname()
		cmd := exec.CommandContext(ctx, "ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "kageos-backup@"+host, "-f", m.Paths.SSHKey) //nolint:gosec // fixed program and path
		if out, err := cmd.CombinedOutput(); err != nil {
			return "", fmt.Errorf("ssh-keygen: %w: %s", err, bytes.TrimSpace(out))
		}
	}
	key, err := os.ReadFile(m.Paths.SSHKey + ".pub")
	return strings.TrimSpace(string(key)), err
}

// command builds a restic command for a plan's repository. Secrets go in
// the environment, never in the arguments, where other users could see
// them.
func (m *Manager) command(ctx context.Context, p Plan, args ...string) (*exec.Cmd, error) {
	password, err := m.Store.Password(ctx, p.Name)
	if err != nil {
		return nil, err
	}
	env := []string{
		"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
		"HOME=/root",
		"RESTIC_PASSWORD=" + password,
		"RESTIC_CACHE_DIR=" + m.Paths.Cache,
	}
	var options []string
	t := p.Target
	switch t.Kind {
	case Local:
		env = append(env, "RESTIC_REPOSITORY="+t.Path)
	case S3:
		secret, err := m.Store.targetSecret(ctx, p.Name)
		if err != nil {
			return nil, err
		}
		env = append(env, "RESTIC_REPOSITORY=s3:https://"+t.Endpoint+"/"+t.Bucket, "AWS_ACCESS_KEY_ID="+t.AccessKey, "AWS_SECRET_ACCESS_KEY="+secret)
	case SFTP:
		env = append(env, "RESTIC_REPOSITORY=sftp:"+t.User+"@"+t.Host+":"+t.Path)
		// Validation keeps spaces out of every part, as restic splits this
		// command on them.
		options = append(options, "-o", fmt.Sprintf("sftp.command=ssh -i %s -p %d -o BatchMode=yes -o StrictHostKeyChecking=accept-new -o UserKnownHostsFile=%s.known_hosts %s@%s -s sftp",
			m.Paths.SSHKey, t.Port, m.Paths.SSHKey, t.User, t.Host))
	}
	cmd := exec.CommandContext(ctx, m.restic(), append(options, args...)...) //nolint:gosec // fixed program; validated arguments
	cmd.Env = env
	cmd.Dir = "/"
	return cmd, nil
}

// run runs restic, sending its output to out, and returns its error
// output's last lines with a failure.
func (m *Manager) run(ctx context.Context, p Plan, out io.Writer, args ...string) error {
	cmd, err := m.command(ctx, p, args...)
	if err != nil {
		return err
	}
	var stderr tail
	cmd.Stdout, cmd.Stderr = out, io.MultiWriter(out, &stderr)
	if err := cmd.Run(); err != nil {
		return resticError(err, stderr.String())
	}
	return nil
}

func resticError(err error, stderr string) error {
	if msg := strings.TrimSpace(stderr); msg != "" {
		return fmt.Errorf("restic: %s", msg)
	}
	return fmt.Errorf("restic: %w", err)
}

// tail keeps the last few lines written to it.
type tail struct{ lines []string }

func (t *tail) Write(p []byte) (int, error) {
	for _, line := range strings.Split(strings.TrimRight(string(p), "\n"), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			t.lines = append(t.lines, line)
		}
	}
	if len(t.lines) > 3 {
		t.lines = t.lines[len(t.lines)-3:]
	}
	return len(p), nil
}

func (t *tail) String() string { return strings.Join(t.lines, "; ") }

// ensureRepository creates the repository unless it already exists.
func (m *Manager) ensureRepository(ctx context.Context, p Plan, out io.Writer) error {
	cmd, err := m.command(ctx, p, "cat", "config")
	if err != nil {
		return err
	}
	if cmd.Run() == nil {
		return nil
	}
	if p.Target.Kind == Local {
		if err := os.MkdirAll(p.Target.Path, 0o700); err != nil {
			return err
		}
	}
	say(out, "Creating the restic repository")
	return m.run(ctx, p, out, "init")
}

// Run backs a plan up: it dumps the databases if the plan asks, makes a
// snapshot and forgets the snapshots the plan does not keep.
func (m *Manager) Run(ctx context.Context, name string, out io.Writer) error {
	p, err := m.Store.Get(ctx, name)
	if err != nil {
		return err
	}
	started := m.Store.Now()
	snapshot, err := m.backup(ctx, p, out)
	if recErr := m.Store.recordRun(context.WithoutCancel(ctx), name, started, snapshot, err); recErr != nil && err == nil {
		err = recErr
	}
	return err
}

func (m *Manager) backup(ctx context.Context, p Plan, out io.Writer) (string, error) {
	if err := m.ensureRepository(ctx, p, out); err != nil {
		return "", err
	}
	paths := p.Paths
	if p.Databases {
		if m.Dump == nil {
			return "", errors.New("databases cannot be dumped on this server")
		}
		dir := filepath.Join(m.Paths.Staging, p.Name)
		if err := os.RemoveAll(dir); err != nil {
			return "", err
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return "", err
		}
		defer os.RemoveAll(dir) //nolint:errcheck // staging files; removed again before the next run
		say(out, "Dumping the databases")
		if err := m.Dump(ctx, dir, out); err != nil {
			return "", err
		}
		paths = append(append([]string{}, paths...), dir)
	}
	say(out, "Backing up "+strings.Join(paths, ", "))
	cmd, err := m.command(ctx, p, append([]string{"backup", "--json", "--tag", "kageos", "--tag", "plan:" + p.Name}, paths...)...)
	if err != nil {
		return "", err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	var stderr tail
	cmd.Stderr = io.MultiWriter(out, &stderr)
	if err := cmd.Start(); err != nil {
		return "", err
	}
	snapshot := readProgress(stdout, out)
	waitErr := cmd.Wait()
	// Exit code 3: the snapshot was made, but some files could not be read.
	var exit *exec.ExitError
	if errors.As(waitErr, &exit) && exit.ExitCode() == 3 && snapshot != "" {
		say(out, "Some files could not be read; the snapshot has the rest")
	} else if waitErr != nil {
		return "", resticError(waitErr, stderr.String())
	}
	if snapshot == "" {
		return "", errors.New("restic made no snapshot")
	}
	if keep := p.keepArgs(); len(keep) > 0 {
		say(out, "Removing snapshots the plan does not keep")
		if err := m.run(ctx, p, out, append([]string{"forget", "--prune", "--tag", "plan:" + p.Name, "--group-by", "tags"}, keep...)...); err != nil {
			return snapshot, err
		}
	}
	return snapshot, nil
}

func (p Plan) keepArgs() []string {
	var args []string
	for flag, n := range map[string]int{"--keep-daily": p.KeepDaily, "--keep-weekly": p.KeepWeekly, "--keep-monthly": p.KeepMonthly} {
		if n > 0 {
			args = append(args, flag, strconv.Itoa(n))
		}
	}
	// The newest snapshot always stays, whatever the plan keeps.
	if len(args) > 0 {
		args = append(args, "--keep-last", "1")
	}
	return args
}

// readProgress turns restic's JSON messages into lines a person can read
// and returns the snapshot's ID.
func readProgress(r io.Reader, out io.Writer) string {
	var snapshot string
	lastPercent := -10
	s := bufio.NewScanner(r)
	s.Buffer(make([]byte, 64*1024), 1<<20)
	for s.Scan() {
		var msg struct {
			Type        string  `json:"message_type"`
			Percent     float64 `json:"percent_done"`
			Snapshot    string  `json:"snapshot_id"`
			FilesNew    int     `json:"files_new"`
			FilesChange int     `json:"files_changed"`
			DataAdded   int64   `json:"data_added"`
			Processed   int64   `json:"total_bytes_processed"`
			Error       struct {
				Message string `json:"message"`
			} `json:"error"`
			Item string `json:"item"`
		}
		if json.Unmarshal(s.Bytes(), &msg) != nil {
			_, _ = fmt.Fprintln(out, s.Text())
			continue
		}
		switch msg.Type {
		case "status":
			if p := int(msg.Percent * 100); p >= lastPercent+10 {
				lastPercent = p
				_, _ = fmt.Fprintf(out, "%d%%\n", p)
			}
		case "error":
			_, _ = fmt.Fprintf(out, "cannot read %s: %s\n", msg.Item, msg.Error.Message)
		case "summary":
			snapshot = msg.Snapshot
			_, _ = fmt.Fprintf(out, "Snapshot %.8s: %d new and %d changed files, %s added of %s\n",
				msg.Snapshot, msg.FilesNew, msg.FilesChange, bytesText(msg.DataAdded), bytesText(msg.Processed))
		}
	}
	return snapshot
}

func bytesText(n int64) string {
	units := []string{"B", "KB", "MB", "GB", "TB"}
	f := float64(n)
	i := 0
	for f >= 1024 && i < len(units)-1 {
		f /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.1f %s", f, units[i])
}

// Snapshot is one restic snapshot.
type Snapshot struct {
	ID    string    `json:"id"`
	Time  time.Time `json:"time"`
	Paths []string  `json:"paths"`
	// Size is the data the snapshot added, where restic reports it.
	Size int64 `json:"size"`
}

// Snapshots lists a plan's snapshots, newest first.
func (m *Manager) Snapshots(ctx context.Context, name string) ([]Snapshot, error) {
	p, err := m.Store.Get(ctx, name)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cmd, err := m.command(ctx, p, "snapshots", "--json", "--no-lock", "--tag", "plan:"+p.Name)
	if err != nil {
		return nil, err
	}
	var stdout bytes.Buffer
	var stderr tail
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if strings.Contains(stderr.String(), "does not exist") || strings.Contains(stderr.String(), "unable to open config") {
			return []Snapshot{}, nil
		}
		return nil, resticError(err, stderr.String())
	}
	var raw []struct {
		ID      string    `json:"id"`
		Time    time.Time `json:"time"`
		Paths   []string  `json:"paths"`
		Summary *struct {
			DataAdded int64 `json:"data_added"`
		} `json:"summary"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &raw); err != nil {
		return nil, fmt.Errorf("reading restic's snapshots: %w", err)
	}
	list := make([]Snapshot, 0, len(raw))
	for i := len(raw) - 1; i >= 0; i-- {
		s := Snapshot{ID: raw[i].ID, Time: raw[i].Time, Paths: raw[i].Paths}
		if raw[i].Summary != nil {
			s.Size = raw[i].Summary.DataAdded
		}
		list = append(list, s)
	}
	return list, nil
}

var snapshotPattern = regexp.MustCompile(`^[0-9a-f]{8,64}$`)

// CheckSnapshot validates a snapshot ID.
func CheckSnapshot(id string) error {
	if !snapshotPattern.MatchString(id) {
		return &InvalidError{"snapshot", "Choose one of the listed snapshots."}
	}
	return nil
}

// RestoreTarget is the new folder a snapshot is restored into.
func (m *Manager) RestoreTarget(name, snapshot string, at time.Time) string {
	return filepath.Join(m.Paths.Restore, fmt.Sprintf("%s-%.8s-%s", name, snapshot, at.Format("20060102-150405")))
}

// Restore restores a snapshot, or one path in it, into a new folder and
// returns the folder. Nothing on the server is overwritten: files are
// moved back by hand, or with the Files app.
func (m *Manager) Restore(ctx context.Context, name, snapshot, include string, out io.Writer) (string, error) {
	if err := CheckSnapshot(snapshot); err != nil {
		return "", err
	}
	args := []string{"restore", snapshot}
	if include != "" {
		clean, err := cleanPath("include", include)
		if err != nil {
			return "", err
		}
		args = append(args, "--include", clean)
	}
	p, err := m.Store.Get(ctx, name)
	if err != nil {
		return "", err
	}
	target := m.RestoreTarget(name, snapshot, m.Store.Now())
	if err := os.MkdirAll(target, 0o700); err != nil {
		return "", err
	}
	say(out, "Restoring into "+target)
	if err := m.run(ctx, p, out, append(args, "--target", target)...); err != nil {
		return "", err
	}
	say(out, "Restored into "+target)
	return target, nil
}
