// Package databases installs and manages database servers: MariaDB (also
// for MySQL users) and PostgreSQL fully, Redis and MongoDB for installing,
// status and access. Statements run through each server's own command-line
// client as its administrator, over the local socket; names are validated
// and every value is quoted, so nothing typed can change a statement.
package databases

import (
	"errors"
	"regexp"
	"strings"
)

// Kinds of database server.
const (
	MariaDB    = "mariadb"
	PostgreSQL = "postgresql"
	Redis      = "redis"
	MongoDB    = "mongodb"
)

// Kinds lists them in the order the desktop shows them.
var Kinds = []string{MariaDB, PostgreSQL, Redis, MongoDB}

// Errors.
var (
	ErrNotInstalled = errors.New("this database server is not installed")
	ErrUnsupported  = errors.New("not available for this database server")
	ErrSystem       = errors.New("system databases and users cannot be changed here")
)

// InvalidError is a name or value that cannot be used.
type InvalidError struct{ Field, Message string }

func (e *InvalidError) Error() string { return e.Message }

// Status describes a database server on this machine.
type Status struct {
	Kind      string `json:"kind"`
	Installed bool   `json:"installed"`
	Running   bool   `json:"running"`
	Version   string `json:"version"`
	// Service is the systemd unit, which differs by distribution.
	Service string `json:"service"`
	// Note explains a limit, such as MongoDB not being available here.
	Note string `json:"note"`
}

// Database is one database with its size in bytes.
type Database struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// User is one login with the databases it may use.
type User struct {
	Name      string   `json:"name"`
	Databases []string `json:"databases"`
}

// QueryResult is what a statement returned, as text columns.
type QueryResult struct {
	Columns []string   `json:"columns"`
	Rows    [][]string `json:"rows"`
	// Truncated is set when more rows came back than are kept.
	Truncated bool   `json:"truncated"`
	Message   string `json:"message"`
}

// DefaultDumpDir keeps dumps outside KageOS's own folders, so they
// survive an uninstall.
const DefaultDumpDir = "/var/backups/kageos"

// MaxRows is how many rows a query keeps.
const MaxRows = 1000

var namePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,62}$`)

// systemNames are the servers' own databases and accounts.
var systemNames = map[string]bool{
	"mysql": true, "information_schema": true, "performance_schema": true, "sys": true,
	"postgres": true, "template0": true, "template1": true, "root": true, "mariadb.sys": true,
	"kageos_reader": true, "admin": true, "local": true, "config": true,
}

// CheckName validates a database or user name the person chose.
func CheckName(field, name string) error {
	if !namePattern.MatchString(name) {
		return &InvalidError{field, "Use letters, digits and underscores, starting with a letter or underscore, up to 63 characters."}
	}
	if systemNames[strings.ToLower(name)] || strings.HasPrefix(strings.ToLower(name), "pg_") {
		return ErrSystem
	}
	return nil
}

// CheckPassword validates a password for a database user.
func CheckPassword(p string) error {
	if len(p) < 12 || len(p) > 128 {
		return &InvalidError{"password", "Use 12 to 128 characters."}
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return &InvalidError{"password", "The password cannot contain control characters."}
		}
	}
	return nil
}

// sqlString quotes s as a MariaDB string literal, where backslashes are
// escapes too.
func sqlString(s string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `''`).Replace(s) + "'"
}

// mariaIdent quotes a validated identifier for MariaDB.
func mariaIdent(s string) string { return "`" + s + "`" }

// pgString quotes s as a PostgreSQL string literal; with standard
// strings, only the quote needs doubling.
func pgString(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// pgIdent quotes a validated identifier for PostgreSQL.
func pgIdent(s string) string { return `"` + s + `"` }
