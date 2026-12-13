package databases

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/KortzLab/kageos/internal/packages"
	"github.com/KortzLab/kageos/internal/sysusers"
)

// Manager manages the database servers of this machine.
type Manager struct {
	// Packages installs servers; nil where no package manager is supported.
	Packages packages.Manager
	// DumpDir keeps dumps, readable by root only.
	DumpDir string

	readerMu sync.Mutex
}

func distro() map[string]string {
	out := map[string]string{}
	data, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return out
	}
	s := bufio.NewScanner(bytes.NewReader(data))
	for s.Scan() {
		if k, v, ok := strings.Cut(s.Text(), "="); ok {
			out[k] = strings.Trim(v, `"'`)
		}
	}
	return out
}

func family() string {
	switch distro()["ID"] {
	case "debian", "ubuntu":
		return "apt"
	case "fedora", "rocky", "almalinux", "rhel":
		return "dnf"
	case "arch":
		return "arch"
	}
	return ""
}

func has(program string) bool {
	_, err := exec.LookPath(program)
	return err == nil
}

// service returns the systemd unit of a kind on this distribution.
func service(kind string) string {
	switch kind {
	case MariaDB:
		return "mariadb.service"
	case PostgreSQL:
		return "postgresql.service"
	case MongoDB:
		return "mongod.service"
	case Redis:
		switch {
		case has("redis-server") && family() == "apt":
			return "redis-server.service"
		case has("valkey-server"):
			return "valkey.service"
		}
		return "redis.service"
	}
	return ""
}

func active(ctx context.Context, unit string) bool {
	return exec.CommandContext(ctx, "systemctl", "is-active", "--quiet", unit).Run() == nil //nolint:gosec // fixed units
}

// Status reports whether a server is installed and running, and its version.
func (m *Manager) Status(ctx context.Context, kind string) Status {
	st := Status{Kind: kind, Service: service(kind)}
	var version []byte
	switch kind {
	case MariaDB:
		st.Installed = has("mariadbd") || has("mysqld") || fileExists("/usr/sbin/mariadbd")
		version, _ = exec.CommandContext(ctx, "mariadb", "--version").Output()
	case PostgreSQL:
		st.Installed = has("psql") && (has("postgres") || len(glob("/usr/lib/postgresql/*/bin/postgres")) > 0 || fileExists("/usr/bin/postgres"))
		version, _ = exec.CommandContext(ctx, "psql", "--version").Output()
	case Redis:
		st.Installed = has("redis-server") || has("valkey-server")
		cli := "redis-cli"
		if !has(cli) {
			cli = "valkey-cli"
		}
		version, _ = exec.CommandContext(ctx, cli, "--version").Output()
	case MongoDB:
		st.Installed = has("mongod")
		version, _ = exec.CommandContext(ctx, "mongod", "--version").Output()
		if !mongoSupported() {
			st.Note = "MongoDB publishes packages for Debian, Ubuntu, Rocky Linux and AlmaLinux only; on this system, run it as a Docker app."
		}
	}
	st.Version = firstLine(string(version))
	st.Running = st.Installed && active(ctx, st.Service)
	return st
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func glob(p string) []string {
	m, _ := filepath.Glob(p)
	return m
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return s
}

func mongoSupported() bool {
	switch distro()["ID"] {
	case "debian", "ubuntu", "rocky", "almalinux", "rhel":
		return true
	}
	return false
}

// Install installs a server with the package manager, sets it up where
// the distribution leaves that to the administrator, and starts it.
// MongoDB comes from MongoDB's own repository, added with its signing key.
func (m *Manager) Install(ctx context.Context, kind string, out io.Writer) error {
	if m.Packages == nil {
		return packages.ErrUnsupported
	}
	fam := family()
	pkgs := map[string]map[string][]string{
		MariaDB:    {"apt": {"mariadb-server", "mariadb-client"}, "dnf": {"mariadb-server"}, "arch": {"mariadb"}},
		PostgreSQL: {"apt": {"postgresql"}, "dnf": {"postgresql-server"}, "arch": {"postgresql"}},
		Redis:      {"apt": {"redis-server"}, "dnf": {"redis"}, "arch": {"valkey"}},
		MongoDB:    {"apt": {"mongodb-org"}, "dnf": {"mongodb-org"}},
	}[kind][fam]
	if len(pkgs) == 0 || (kind == MongoDB && !mongoSupported()) {
		return fmt.Errorf("%w on this distribution", ErrUnsupported)
	}
	if kind == MongoDB {
		if err := addMongoRepository(ctx, out); err != nil {
			return err
		}
	}
	err := m.Packages.Install(ctx, pkgs, out)
	// Fedora ships Valkey in place of Redis.
	if err != nil && kind == Redis && fam == "dnf" {
		say(out, "redis is not available; installing valkey, its compatible successor")
		err = m.Packages.Install(ctx, []string{"valkey"}, out)
	}
	if err != nil {
		return err
	}
	switch {
	case kind == MariaDB && fam == "arch":
		say(out, "Creating MariaDB's data directory")
		if err := run(ctx, out, nil, "mariadb-install-db", "--user=mysql", "--basedir=/usr", "--datadir=/var/lib/mysql"); err != nil {
			return err
		}
	case kind == PostgreSQL && fam == "dnf" && !fileExists("/var/lib/pgsql/data/PG_VERSION"):
		say(out, "Creating PostgreSQL's data directory")
		if err := run(ctx, out, nil, "postgresql-setup", "--initdb"); err != nil {
			return err
		}
	case kind == PostgreSQL && fam == "arch" && !fileExists("/var/lib/postgres/data/PG_VERSION"):
		say(out, "Creating PostgreSQL's data directory")
		u, err := sysusers.Lookup("postgres")
		if err != nil {
			return err
		}
		if err := run(ctx, out, &u, "initdb", "--locale=C.UTF-8", "--encoding=UTF8", "-D", "/var/lib/postgres/data"); err != nil {
			return err
		}
	}
	say(out, "Starting "+service(kind))
	return run(ctx, out, nil, "systemctl", "enable", "--now", service(kind))
}

func addMongoRepository(ctx context.Context, out io.Writer) error {
	const version = "8.0"
	rel := distro()
	key := "https://pgp.mongodb.com/server-" + version + ".asc"
	say(out, "Adding MongoDB's package repository and signing key")
	if family() == "apt" {
		if err := os.MkdirAll("/etc/apt/keyrings", 0o755); err != nil { //nolint:gosec // apt's keyring folder
			return err
		}
		keyPath := "/etc/apt/keyrings/mongodb-server-" + version + ".asc"
		if err := download(ctx, key, keyPath); err != nil {
			return err
		}
		component := "main"
		if rel["ID"] == "ubuntu" {
			component = "multiverse"
		}
		line := fmt.Sprintf("deb [signed-by=%s] https://repo.mongodb.org/apt/%s %s/mongodb-org/%s %s\n",
			keyPath, rel["ID"], rel["VERSION_CODENAME"], version, component)
		if err := os.WriteFile("/etc/apt/sources.list.d/mongodb-org-"+version+".list", []byte(line), 0o644); err != nil { //nolint:gosec // apt sources are world-readable
			return err
		}
		return run(ctx, out, nil, "apt-get", "update", "-q")
	}
	major, _, _ := strings.Cut(rel["VERSION_ID"], ".")
	repo := fmt.Sprintf("[mongodb-org-%[1]s]\nname=MongoDB %[1]s\nbaseurl=https://repo.mongodb.org/yum/redhat/%[2]s/mongodb-org/%[1]s/$basearch/\ngpgcheck=1\nenabled=1\ngpgkey=%[3]s\n",
		version, major, key)
	return os.WriteFile("/etc/yum.repos.d/mongodb-org-"+version+".repo", []byte(repo), 0o644) //nolint:gosec // repository files are world-readable
}

func download(ctx context.Context, url, path string) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close() //nolint:errcheck // read fully below
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: %s", url, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644) //nolint:gosec // keys are world-readable
}

func say(out io.Writer, line string) { _, _ = fmt.Fprintln(out, "==> "+line) }

// run runs a program, as user u if given, sending its output to out.
func run(ctx context.Context, out io.Writer, u *sysusers.User, program string, args ...string) error {
	cmd := exec.CommandContext(ctx, program, args...) //nolint:gosec // fixed programs; arguments are validated or quoted
	cmd.Stdout, cmd.Stderr = out, out
	if u != nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(u.UID), Gid: uint32(u.GID)}} //nolint:gosec // IDs from /etc/passwd
		cmd.Dir = "/"
	}
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s failed: %w", program, err)
	}
	return nil
}

// sqlClient runs statements through a server's client as its
// administrator and returns the rows of the last one, header first.
// Neither client may interpret its own commands, such as \! which runs a
// shell: MariaDB's runs in binary mode, and psql gets each statement with
// -c and a leading space, as psql reads a -c string that starts with a
// backslash as a meta-command.
func sqlClient(ctx context.Context, kind, database string, statements ...string) ([][]string, error) {
	var cmd *exec.Cmd
	switch kind {
	case MariaDB:
		args := []string{"--protocol=socket", "--batch", "--binary-mode"}
		if database != "" {
			args = append(args, "--database="+database)
		}
		cmd = exec.CommandContext(ctx, "mariadb", args...)
		cmd.Stdin = strings.NewReader(strings.Join(statements, ";\n") + ";\n")
	case PostgreSQL:
		args := []string{"-X", "-q", "-v", "ON_ERROR_STOP=1", "--csv"}
		if database != "" {
			args = append(args, "--dbname="+database)
		}
		for _, st := range statements {
			args = append(args, "-c", " "+st)
		}
		cmd = exec.CommandContext(ctx, "psql", args...)
		if err := asPostgres(cmd); err != nil {
			return nil, err
		}
	default:
		return nil, ErrUnsupported
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, errors.New(msg)
		}
		return nil, err
	}
	return parse(kind, stdout.String())
}

// asPostgres runs cmd as the postgres account, which PostgreSQL trusts
// over its socket.
func asPostgres(cmd *exec.Cmd) error { return asUser(cmd, "postgres") }

// asUser runs cmd as a system account.
func asUser(cmd *exec.Cmd, name string) error {
	u, err := sysusers.Lookup(name)
	if err != nil {
		return err
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(u.UID), Gid: uint32(u.GID)}} //nolint:gosec // IDs from /etc/passwd
	cmd.Dir = "/"
	return nil
}

// parse reads MariaDB's tab-separated batch output or psql's CSV.
func parse(kind, out string) ([][]string, error) {
	if strings.TrimSpace(out) == "" {
		return nil, nil
	}
	if kind == PostgreSQL {
		r := csv.NewReader(strings.NewReader(out))
		r.FieldsPerRecord = -1
		return r.ReadAll()
	}
	var rows [][]string
	for _, line := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		fields := strings.Split(line, "\t")
		for i, f := range fields {
			fields[i] = strings.NewReplacer(`\t`, "\t", `\n`, "\n", `\\`, `\`).Replace(f)
		}
		rows = append(rows, fields)
	}
	return rows, nil
}

func (m *Manager) needSQL(ctx context.Context, kind string) error {
	if kind != MariaDB && kind != PostgreSQL {
		return ErrUnsupported
	}
	if st := m.Status(ctx, kind); !st.Running {
		return ErrNotInstalled
	}
	return nil
}

// Databases lists the databases other than the server's own, with sizes.
func (m *Manager) Databases(ctx context.Context, kind string) ([]Database, error) {
	if err := m.needSQL(ctx, kind); err != nil {
		return nil, err
	}
	sql := map[string]string{
		MariaDB: `SELECT s.schema_name, COALESCE(SUM(t.data_length + t.index_length), 0) FROM information_schema.schemata s
			LEFT JOIN information_schema.tables t ON t.table_schema = s.schema_name GROUP BY s.schema_name ORDER BY s.schema_name`,
		PostgreSQL: `SELECT datname, pg_database_size(datname) FROM pg_database WHERE NOT datistemplate ORDER BY datname`,
	}[kind]
	rows, err := sqlClient(ctx, kind, "", sql)
	if err != nil {
		return nil, err
	}
	list := []Database{}
	for _, r := range body(rows) {
		if len(r) < 2 || systemNames[r[0]] {
			continue
		}
		size, _ := strconv.ParseInt(r[1], 10, 64)
		list = append(list, Database{Name: r[0], Size: size})
	}
	return list, nil
}

func body(rows [][]string) [][]string {
	if len(rows) == 0 {
		return nil
	}
	return rows[1:]
}

// CreateDatabase creates an empty database.
func (m *Manager) CreateDatabase(ctx context.Context, kind, name string) error {
	if err := CheckName("name", name); err != nil {
		return err
	}
	if err := m.needSQL(ctx, kind); err != nil {
		return err
	}
	sql := map[string]string{
		MariaDB:    "CREATE DATABASE " + mariaIdent(name) + " CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci",
		PostgreSQL: "CREATE DATABASE " + pgIdent(name) + " ENCODING 'UTF8'",
	}[kind]
	_, err := sqlClient(ctx, kind, "", sql)
	return err
}

// DropDatabase deletes a database and everything in it.
func (m *Manager) DropDatabase(ctx context.Context, kind, name string) error {
	if err := CheckName("name", name); err != nil {
		return err
	}
	if err := m.needSQL(ctx, kind); err != nil {
		return err
	}
	sql := map[string]string{
		MariaDB:    "DROP DATABASE " + mariaIdent(name),
		PostgreSQL: "DROP DATABASE " + pgIdent(name) + " WITH (FORCE)",
	}[kind]
	_, err := sqlClient(ctx, kind, "", sql)
	return err
}

// Users lists the logins other than the server's own, with their databases.
func (m *Manager) Users(ctx context.Context, kind string) ([]User, error) {
	if err := m.needSQL(ctx, kind); err != nil {
		return nil, err
	}
	sql := map[string]string{
		MariaDB: `SELECT u.User, COALESCE(GROUP_CONCAT(DISTINCT d.Db ORDER BY d.Db), '') FROM mysql.user u
			LEFT JOIN mysql.db d ON d.User = u.User AND d.Host = u.Host WHERE u.Host = 'localhost' GROUP BY u.User ORDER BY u.User`,
		PostgreSQL: `SELECT r.rolname, COALESCE(string_agg(d.datname, ',' ORDER BY d.datname), '') FROM pg_roles r
			LEFT JOIN pg_database d ON d.datdba = r.oid AND NOT d.datistemplate
			WHERE r.rolcanlogin GROUP BY r.rolname ORDER BY r.rolname`,
	}[kind]
	rows, err := sqlClient(ctx, kind, "", sql)
	if err != nil {
		return nil, err
	}
	list := []User{}
	for _, r := range body(rows) {
		if len(r) < 2 || systemNames[strings.ToLower(r[0])] || r[0] == "" || strings.HasPrefix(r[0], "pg_") {
			continue
		}
		dbs := []string{}
		if r[1] != "" {
			dbs = strings.Split(r[1], ",")
		}
		list = append(list, User{Name: r[0], Databases: dbs})
	}
	return list, nil
}

// CreateUser creates a login that connects from this server, with full
// rights on the given databases (for PostgreSQL, it owns them).
func (m *Manager) CreateUser(ctx context.Context, kind, name, password string, databases []string) error {
	if err := CheckName("name", name); err != nil {
		return err
	}
	if err := CheckPassword(password); err != nil {
		return err
	}
	for _, db := range databases {
		if err := CheckName("databases", db); err != nil {
			return err
		}
	}
	if err := m.needSQL(ctx, kind); err != nil {
		return err
	}
	var statements []string
	switch kind {
	case MariaDB:
		user := sqlString(name) + "@'localhost'"
		statements = append(statements, "CREATE USER "+user+" IDENTIFIED BY "+sqlString(password))
		for _, db := range databases {
			statements = append(statements, "GRANT ALL PRIVILEGES ON "+mariaIdent(db)+".* TO "+user)
		}
	case PostgreSQL:
		statements = append(statements, "CREATE ROLE "+pgIdent(name)+" LOGIN PASSWORD "+pgString(password))
		for _, db := range databases {
			statements = append(statements, "ALTER DATABASE "+pgIdent(db)+" OWNER TO "+pgIdent(name))
		}
	}
	_, err := sqlClient(ctx, kind, "", statements...)
	return err
}

// SetPassword changes a login's password.
func (m *Manager) SetPassword(ctx context.Context, kind, name, password string) error {
	if err := CheckName("name", name); err != nil {
		return err
	}
	if err := CheckPassword(password); err != nil {
		return err
	}
	if err := m.needSQL(ctx, kind); err != nil {
		return err
	}
	sql := map[string]string{
		MariaDB:    "ALTER USER " + sqlString(name) + "@'localhost' IDENTIFIED BY " + sqlString(password),
		PostgreSQL: "ALTER ROLE " + pgIdent(name) + " PASSWORD " + pgString(password),
	}[kind]
	_, err := sqlClient(ctx, kind, "", sql)
	return err
}

// DropUser deletes a login. In PostgreSQL its databases go to postgres.
func (m *Manager) DropUser(ctx context.Context, kind, name string) error {
	if err := CheckName("name", name); err != nil {
		return err
	}
	if err := m.needSQL(ctx, kind); err != nil {
		return err
	}
	sql := map[string]string{
		MariaDB: "DROP USER " + sqlString(name) + "@'localhost'",
	}[kind]
	if kind == PostgreSQL {
		// Its databases go to postgres first; DROP OWNED works per database.
		dbs, err := m.Databases(ctx, kind)
		if err != nil {
			return err
		}
		for _, db := range append([]Database{{Name: "postgres"}}, dbs...) {
			if _, err := sqlClient(ctx, kind, db.Name, "REASSIGN OWNED BY "+pgIdent(name)+" TO postgres", "DROP OWNED BY "+pgIdent(name)); err != nil {
				return err
			}
		}
		sql = "DROP ROLE " + pgIdent(name)
	}
	_, err := sqlClient(ctx, kind, "", sql)
	return err
}

// Query runs a statement in a database. Other statements run as the
// server's administrator. A read-only query logs in as kageos_reader, an
// account that is not an administrator and may only read the database,
// so nothing it runs can switch back; in PostgreSQL it also runs in a
// read-only transaction. It cannot hold a semicolon before its end, so it
// is one statement however the server splits it.
func (m *Manager) Query(ctx context.Context, kind, database, statement string, readOnly bool) (QueryResult, error) {
	if err := CheckName("database", database); err != nil {
		return QueryResult{}, err
	}
	statement = strings.TrimRight(strings.TrimSpace(statement), "; \t\r\n")
	if statement == "" {
		return QueryResult{}, &InvalidError{"sql", "Type a statement."}
	}
	if strings.HasPrefix(statement, `\`) {
		return QueryResult{}, &InvalidError{"sql", "Client commands, which start with a backslash, are not available here."}
	}
	if readOnly && strings.Contains(statement, ";") {
		return QueryResult{}, &InvalidError{"sql", "Read-only mode runs one statement, with no semicolon before its end."}
	}
	if err := m.needSQL(ctx, kind); err != nil {
		return QueryResult{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var rows [][]string
	var err error
	switch {
	case kind == MariaDB && readOnly:
		rows, err = m.mariaReadOnly(ctx, database, statement)
	case kind == PostgreSQL && readOnly:
		rows, err = m.pgReadOnly(ctx, database, statement)
	default:
		rows, err = sqlClient(ctx, kind, database, statement)
	}
	if err != nil {
		return QueryResult{}, &InvalidError{"sql", err.Error()}
	}
	res := QueryResult{Columns: []string{}, Rows: [][]string{}}
	if len(rows) == 0 {
		res.Message = "Done. The statement returned no rows."
		return res, nil
	}
	res.Columns = rows[0]
	res.Rows = rows[1:]
	if len(res.Rows) > MaxRows {
		res.Rows, res.Truncated = res.Rows[:MaxRows], true
	}
	return res, nil
}

// reader is the account read-only queries log in as, in the database
// servers and, for PostgreSQL's peer authentication, in the system.
const reader = "kageos_reader"

// pgReadOnly runs a statement as kageos_reader, after giving it read
// access to the tables of the database. PostgreSQL lets a system account
// log in over the socket as the role of the same name.
func (m *Manager) pgReadOnly(ctx context.Context, database, statement string) ([][]string, error) {
	m.readerMu.Lock()
	defer m.readerMu.Unlock()
	if _, err := sysusers.Lookup(reader); err != nil {
		if err := run(ctx, io.Discard, nil, "useradd", "--system", "--no-create-home", "--home-dir", "/nonexistent", "--shell", "/bin/false", reader); err != nil {
			return nil, err
		}
	}
	if _, err := sqlClient(ctx, PostgreSQL, "", `DO $$ BEGIN
		IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = '`+reader+`') THEN CREATE ROLE `+reader+` LOGIN; END IF;
		END $$`, "GRANT CONNECT ON DATABASE "+pgIdent(database)+" TO "+reader); err != nil {
		return nil, err
	}
	if _, err := sqlClient(ctx, PostgreSQL, database, `DO $$ DECLARE s name; BEGIN
		FOR s IN SELECT nspname FROM pg_namespace WHERE nspname NOT LIKE 'pg\_%' AND nspname <> 'information_schema' LOOP
			EXECUTE format('GRANT USAGE ON SCHEMA %I TO `+reader+`', s);
			EXECUTE format('GRANT SELECT ON ALL TABLES IN SCHEMA %I TO `+reader+`', s);
			EXECUTE format('GRANT SELECT ON ALL SEQUENCES IN SCHEMA %I TO `+reader+`', s);
		END LOOP; END $$`); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "psql", "-X", "-q", "-v", "ON_ERROR_STOP=1", "--csv", "--username="+reader, "--dbname="+database, //nolint:gosec // fixed program; validated name
		"-c", "BEGIN TRANSACTION READ ONLY", "-c", " "+statement, "-c", "ROLLBACK")
	if err := asUser(cmd, reader); err != nil {
		return nil, err
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, errors.New(msg)
		}
		return nil, err
	}
	return parse(PostgreSQL, stdout.String())
}

// mariaReadOnly runs a statement as kageos_reader, given read access to
// the one database just before. Its password is replaced with a random
// one each time, so none is stored.
func (m *Manager) mariaReadOnly(ctx context.Context, database, statement string) ([][]string, error) {
	m.readerMu.Lock()
	defer m.readerMu.Unlock()
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	password := hex.EncodeToString(b)
	account := sqlString(reader) + "@'localhost'"
	if _, err := sqlClient(ctx, MariaDB, "",
		"CREATE USER IF NOT EXISTS "+account,
		"ALTER USER "+account+" IDENTIFIED BY "+sqlString(password),
		"REVOKE ALL PRIVILEGES, GRANT OPTION FROM "+account,
		"GRANT SELECT, SHOW VIEW ON "+mariaIdent(database)+".* TO "+account,
	); err != nil {
		return nil, err
	}
	f, err := os.CreateTemp("", "kageos-reader-*.cnf")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name()) //nolint:errcheck // a temporary file
	_, err = fmt.Fprintf(f, "[client]\nuser=kageos_reader\npassword=%s\n", password)
	if err := errors.Join(err, f.Close()); err != nil {
		return nil, err
	}
	// The options file must come first among the client's arguments.
	cmd := exec.CommandContext(ctx, "mariadb", "--defaults-extra-file="+f.Name(), "--protocol=socket", "--batch", "--binary-mode", "--database="+database) //nolint:gosec // fixed program; validated name
	cmd.Stdin = strings.NewReader(statement + ";\n")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, errors.New(msg)
		}
		return nil, err
	}
	return parse(MariaDB, stdout.String())
}

// Dump writes a compressed dump of a database to DumpDir and returns its
// path.
func (m *Manager) Dump(ctx context.Context, kind, database string, out io.Writer) (string, error) {
	if err := CheckName("database", database); err != nil {
		return "", err
	}
	if err := m.needSQL(ctx, kind); err != nil {
		return "", err
	}
	if err := os.MkdirAll(m.DumpDir, 0o700); err != nil {
		return "", err
	}
	stamp := time.Now().UTC().Format("20060102-150405")
	path := filepath.Join(m.DumpDir, fmt.Sprintf("%s-%s-%s.sql.gz", kind, database, stamp))
	return path, dumpTo(ctx, kind, database, path, out)
}

// DumpAll dumps every database of the MariaDB and PostgreSQL servers that
// run into dir, as <kind>-<database>.sql.gz, for backups.
func (m *Manager) DumpAll(ctx context.Context, dir string, out io.Writer) error {
	for _, kind := range []string{MariaDB, PostgreSQL} {
		if !m.Status(ctx, kind).Running {
			continue
		}
		dbs, err := m.Databases(ctx, kind)
		if err != nil {
			return err
		}
		for _, db := range dbs {
			if err := dumpTo(ctx, kind, db.Name, filepath.Join(dir, kind+"-"+db.Name+".sql.gz"), out); err != nil {
				return fmt.Errorf("dumping %s: %w", db.Name, err)
			}
		}
	}
	return nil
}

// dumpTo writes a compressed dump of a database to a new file at path.
func dumpTo(ctx context.Context, kind, database, path string, out io.Writer) error {
	var cmd *exec.Cmd
	switch kind {
	case MariaDB:
		cmd = exec.CommandContext(ctx, "mariadb-dump", "--protocol=socket", "--single-transaction", "--routines", "--triggers", "--databases", database) //nolint:gosec // validated name
	case PostgreSQL:
		cmd = exec.CommandContext(ctx, "pg_dump", "--clean", "--if-exists", "--create", "--dbname="+database) //nolint:gosec // validated name
		if err := asPostgres(cmd); err != nil {
			return err
		}
	default:
		return ErrUnsupported
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) //nolint:gosec // a path KageOS names
	if err != nil {
		return err
	}
	zw := gzip.NewWriter(f)
	cmd.Stdout = zw
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	say(out, "Dumping "+database+" to "+path)
	runErr := cmd.Run()
	if err := errors.Join(runErr, zw.Close(), f.Close()); err != nil {
		_ = os.Remove(path)
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return errors.New(msg)
		}
		return err
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	say(out, fmt.Sprintf("Done: %d bytes", info.Size()))
	return nil
}

// Dumps lists the dumps in DumpDir, newest first.
func (m *Manager) Dumps() ([]string, error) {
	entries, err := os.ReadDir(m.DumpDir)
	if errors.Is(err, os.ErrNotExist) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	names := []string{}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql.gz") {
			names = append(names, e.Name())
		}
	}
	slices.Sort(names)
	slices.Reverse(names)
	return names, nil
}

var dumpName = regexp.MustCompile(`^(mariadb|postgresql)-([A-Za-z_][A-Za-z0-9_]{0,62})-\d{8}-\d{6}\.sql\.gz$`)

// DumpPath returns the path of one of the listed dumps.
func (m *Manager) DumpPath(name string) (string, error) {
	if !dumpName.MatchString(name) {
		return "", &InvalidError{"dump", "Choose one of the listed dumps."}
	}
	return filepath.Join(m.DumpDir, name), nil
}

// Restore loads a dump made by Dump back into its server, replacing the
// database it came from.
func (m *Manager) Restore(ctx context.Context, name string, out io.Writer) error {
	match := dumpName.FindStringSubmatch(name)
	if match == nil {
		return &InvalidError{"dump", "Choose one of the listed dumps."}
	}
	kind, database := match[1], match[2]
	if err := m.needSQL(ctx, kind); err != nil {
		return err
	}
	f, err := os.Open(filepath.Join(m.DumpDir, name)) //nolint:gosec // a validated name in KageOS's dump folder
	if err != nil {
		return err
	}
	defer f.Close() //nolint:errcheck // read-only
	zr, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	say(out, "Restoring "+database+" from "+name)
	var cmd *exec.Cmd
	switch kind {
	case MariaDB:
		cmd = exec.CommandContext(ctx, "mariadb", "--protocol=socket", "--binary-mode")
	case PostgreSQL:
		// The dump is trusted: KageOS made it, in a folder only root reads.
		cmd = exec.CommandContext(ctx, "psql", "-X", "-q", "-v", "ON_ERROR_STOP=1", "--dbname=postgres")
		if err := asPostgres(cmd); err != nil {
			return err
		}
	}
	cmd.Stdin = zr
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("the restore failed: %w", err)
	}
	say(out, "Restored "+database)
	return nil
}
