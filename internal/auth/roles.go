package auth

import (
	"context"
	"errors"
	"slices"
)

// Level is what an account may do in a module.
type Level int

// Levels, in increasing order.
const (
	None  Level = iota
	Read        // see, but change nothing
	Write       // see and change
)

// String is how a level is stored and sent.
func (l Level) String() string {
	return [...]string{"none", "read", "write"}[l]
}

// ParseLevel reads a stored or sent level.
func ParseLevel(s string) (Level, bool) {
	switch s {
	case "none":
		return None, true
	case "read":
		return Read, true
	case "write":
		return Write, true
	}
	return None, false
}

// Module is one area of the panel that permissions apply to.
type Module string

// Modules. The desktop's monitor, settings for one's own account and the
// session list need no permission.
const (
	ModFiles     Module = "files"
	ModTerminal  Module = "terminal"
	ModProcesses Module = "processes"
	ModPackages  Module = "packages"
	ModServices  Module = "services"
	ModDocker    Module = "docker"
	ModSites     Module = "sites"
	ModDatabases Module = "databases"
	ModBackups   Module = "backups"
	ModAssistant Module = "assistant"
	ModAudit     Module = "audit"
	ModAccounts  Module = "accounts"
)

// Modules lists every module, in the order the desktop shows them.
var Modules = []Module{
	ModFiles, ModTerminal, ModProcesses, ModPackages, ModServices, ModDocker,
	ModSites, ModDatabases, ModBackups, ModAssistant, ModAudit, ModAccounts,
}

// writeOnly modules have no read-only use: a terminal or the assistant
// either is usable or is not.
var writeOnly = []Module{ModTerminal, ModAssistant}

// Roles.
const (
	RoleAdmin    = "admin"
	RoleOperator = "operator"
	RoleViewer   = "viewer"
)

// Roles lists them from most to least powerful.
var Roles = []string{RoleAdmin, RoleOperator, RoleViewer}

// ValidRole reports whether r is a role.
func ValidRole(r string) bool { return slices.Contains(Roles, r) }

// roleDefaults are each role's levels before per-account changes.
// Operators run the server but do not manage accounts; viewers see how it
// runs but change nothing and see no secrets, such as database contents.
var roleDefaults = map[string]map[Module]Level{
	RoleAdmin: {
		ModFiles: Write, ModTerminal: Write, ModProcesses: Write, ModPackages: Write, ModServices: Write,
		ModDocker: Write, ModSites: Write, ModDatabases: Write, ModBackups: Write, ModAssistant: Write,
		ModAudit: Read, ModAccounts: Write,
	},
	RoleOperator: {
		ModFiles: Write, ModTerminal: Write, ModProcesses: Write, ModPackages: Write, ModServices: Write,
		ModDocker: Write, ModSites: Write, ModDatabases: Write, ModBackups: Write, ModAssistant: Write,
		ModAudit: Read,
	},
	RoleViewer: {
		ModFiles: Read, ModProcesses: Read, ModPackages: Read, ModServices: Read,
		ModDocker: Read, ModSites: Read, ModBackups: Read,
	},
}

// Permissions are an account's level in every module.
type Permissions map[Module]Level

// Can reports whether p allows at least level in module.
func (p Permissions) Can(m Module, l Level) bool { return p[m] >= l }

// Effective returns a role's levels with an account's own changes applied.
// Admins always manage accounts, so the panel cannot lock everyone out.
func Effective(role string, changes map[Module]Level) Permissions {
	p := Permissions{}
	for m, l := range roleDefaults[role] {
		p[m] = l
	}
	for m, l := range changes {
		if slices.Contains(Modules, m) {
			p[m] = l
		}
	}
	if role == RoleAdmin {
		p[ModAccounts], p[ModAudit] = Write, Read
	}
	return p
}

// Defaults returns a role's levels, for the desktop to show.
func Defaults(role string) Permissions { return Effective(role, nil) }

// ErrLastAdmin refuses changes that would leave no admin who can sign in.
var ErrLastAdmin = errors.New("this is the only admin; make another account an admin first")

// validChanges checks per-account changes.
func validChanges(changes map[Module]Level) error {
	for m, l := range changes {
		if !slices.Contains(Modules, m) {
			return &ValidationError{Field: "permissions", Message: "Unknown module " + string(m) + "."}
		}
		if l == Read && slices.Contains(writeOnly, m) {
			return &ValidationError{Field: "permissions", Message: string(m) + " has no read-only level; choose none or write."}
		}
	}
	return nil
}

// permissionChanges reads an account's per-module changes.
func (s *Service) permissionChanges(ctx context.Context, accountID int64) (map[Module]Level, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT module, level FROM account_permissions WHERE account_id = ?", accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // rows.Err is checked below
	changes := map[Module]Level{}
	for rows.Next() {
		var m, l string
		if err := rows.Scan(&m, &l); err != nil {
			return nil, err
		}
		if level, ok := ParseLevel(l); ok {
			changes[Module(m)] = level
		}
	}
	return changes, rows.Err()
}
