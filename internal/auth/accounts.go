package auth

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/KortzLab/kageos/internal/sysusers"
)

// InvitationLifetime is how long an invitation link works.
const InvitationLifetime = 24 * time.Hour

// Errors about accounts and invitations.
var (
	ErrNoInvitation = errors.New("this invitation link is not valid; it may have expired or been used")
	ErrTaken        = &ValidationError{Field: "username", Message: "An account or invitation already uses this username."}
)

// AccountInfo describes an account in the account list.
type AccountInfo struct {
	ID        int64
	Username  string
	LinuxUser string
	Role      string
	// Changes are the account's own changes to its role's permissions.
	Changes     map[Module]Level
	Permissions Permissions
	Disabled    bool
	CreatedAt   time.Time
	// LastSeen is the latest activity of any of its sessions; zero if none.
	LastSeen time.Time
}

// Accounts lists every account, by username.
func (s *Service) Accounts(ctx context.Context) ([]AccountInfo, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT a.id, a.username, a.linux_user, a.role, a.disabled, a.created_at,
			COALESCE((SELECT MAX(last_seen_at) FROM sessions WHERE account_id = a.id), 0)
		FROM accounts a ORDER BY a.username`)
	if err != nil {
		return nil, err
	}
	var list []AccountInfo
	for rows.Next() {
		var a AccountInfo
		var created, seen int64
		if err := rows.Scan(&a.ID, &a.Username, &a.LinuxUser, &a.Role, &a.Disabled, &created, &seen); err != nil {
			_ = rows.Close()
			return nil, err
		}
		a.CreatedAt = time.Unix(created, 0)
		if seen > 0 {
			a.LastSeen = time.Unix(seen, 0)
		}
		list = append(list, a)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	for i := range list {
		changes, err := s.permissionChanges(ctx, list[i].ID)
		if err != nil {
			return nil, err
		}
		list[i].Changes = changes
		list[i].Permissions = Effective(list[i].Role, changes)
	}
	return list, nil
}

// InviteInput is a new account an admin invites someone to.
type InviteInput struct {
	Username  string
	LinuxUser string
	Role      string
	Changes   map[Module]Level
	// By is the account that invites.
	By int64
}

// Invitation is a pending invitation.
type Invitation struct {
	ID        int64
	Username  string
	LinuxUser string
	Role      string
	ExpiresAt time.Time
}

func (s *Service) checkAccountFields(linuxUser, role string, changes map[Module]Level) error {
	if !ValidRole(role) {
		return &ValidationError{Field: "role", Message: "Choose admin, operator or viewer."}
	}
	if err := validChanges(changes); err != nil {
		return err
	}
	users, err := s.LinuxUsers()
	if err != nil {
		return fmt.Errorf("list linux users: %w", err)
	}
	if !slices.ContainsFunc(users, func(u sysusers.User) bool { return u.Name == linuxUser }) {
		return &ValidationError{Field: "linux_user", Message: "Choose one of the listed Linux users."}
	}
	return nil
}

// Invite creates an invitation and returns its one-time token.
func (s *Service) Invite(ctx context.Context, in InviteInput) (token string, expires time.Time, err error) {
	if !usernamePattern.MatchString(in.Username) {
		return "", time.Time{}, &ValidationError{Field: "username", Message: "Use 2 to 32 lower-case letters, digits, dashes or underscores, starting with a letter."}
	}
	if err := s.checkAccountFields(in.LinuxUser, in.Role, in.Changes); err != nil {
		return "", time.Time{}, err
	}
	changes, err := json.Marshal(levelsToStrings(in.Changes))
	if err != nil {
		return "", time.Time{}, err
	}
	now := s.Now()
	expires = now.Add(InvitationLifetime)
	token, hash := newToken()
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		// Expired invitations no longer hold their username.
		if _, err := tx.ExecContext(ctx, "DELETE FROM invitations WHERE expires_at <= ?", now.Unix()); err != nil {
			return err
		}
		var taken int
		if err := tx.QueryRowContext(ctx,
			"SELECT (SELECT COUNT(*) FROM accounts WHERE username = ?) + (SELECT COUNT(*) FROM invitations WHERE username = ?)",
			in.Username, in.Username).Scan(&taken); err != nil {
			return err
		}
		if taken > 0 {
			return ErrTaken
		}
		_, err := tx.ExecContext(ctx, `
			INSERT INTO invitations (token_hash, username, linux_user, role, permissions, created_by, created_at, expires_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			hash, in.Username, in.LinuxUser, in.Role, string(changes), in.By, now.Unix(), expires.Unix())
		return err
	})
	if err != nil {
		return "", time.Time{}, err
	}
	return token, expires, nil
}

// Invitations lists pending invitations.
func (s *Service) Invitations(ctx context.Context) ([]Invitation, error) {
	rows, err := s.DB.QueryContext(ctx,
		"SELECT id, username, linux_user, role, expires_at FROM invitations WHERE expires_at > ? ORDER BY username", s.Now().Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // rows.Err is checked below
	var list []Invitation
	for rows.Next() {
		var i Invitation
		var expires int64
		if err := rows.Scan(&i.ID, &i.Username, &i.LinuxUser, &i.Role, &expires); err != nil {
			return nil, err
		}
		i.ExpiresAt = time.Unix(expires, 0)
		list = append(list, i)
	}
	return list, rows.Err()
}

// CancelInvitation withdraws a pending invitation.
func (s *Service) CancelInvitation(ctx context.Context, id int64) error {
	res, err := s.DB.ExecContext(ctx, "DELETE FROM invitations WHERE id = ?", id)
	if ok, err := affectedOne(res, err); err != nil || !ok {
		return errors.Join(err, ErrNoInvitation)
	}
	return nil
}

type invitation struct {
	id                        int64
	hash                      []byte
	username, linuxUser, role string
	changes                   map[Module]Level
	sealedSecret              []byte
}

func (s *Service) invitation(ctx context.Context, token string) (invitation, error) {
	given := sha256.Sum256([]byte(token))
	var inv invitation
	var expires int64
	var changes string
	err := s.DB.QueryRowContext(ctx, `
		SELECT id, token_hash, username, linux_user, role, permissions, expires_at, totp_secret
		FROM invitations WHERE token_hash = ?`, given[:]).
		Scan(&inv.id, &inv.hash, &inv.username, &inv.linuxUser, &inv.role, &changes, &expires, &inv.sealedSecret)
	if errors.Is(err, sql.ErrNoRows) {
		return invitation{}, ErrNoInvitation
	}
	if err != nil {
		return invitation{}, err
	}
	if subtle.ConstantTimeCompare(given[:], inv.hash) != 1 || s.Now().Unix() >= expires {
		return invitation{}, ErrNoInvitation
	}
	var raw map[Module]string
	if err := json.Unmarshal([]byte(changes), &raw); err != nil {
		return invitation{}, err
	}
	inv.changes = stringsToLevels(raw)
	return inv, nil
}

// InvitationEnrolment is what the invited person sees.
type InvitationEnrolment struct {
	Username    string
	LinuxUser   string
	Role        string
	TOTPSecret  string
	TOTPURL     string
	IdleTimeout time.Duration
}

// StartEnrolment checks an invitation token and creates the TOTP secret
// the new account will use.
func (s *Service) StartEnrolment(ctx context.Context, token string) (InvitationEnrolment, error) {
	inv, err := s.invitation(ctx, token)
	if err != nil {
		return InvitationEnrolment{}, err
	}
	key, err := newTOTPKey(inv.username + "@" + s.Hostname)
	if err != nil {
		return InvitationEnrolment{}, err
	}
	if _, err := s.DB.ExecContext(ctx, "UPDATE invitations SET totp_secret = ? WHERE id = ?",
		s.Box.Seal([]byte(key.Secret()), totpPurpose), inv.id); err != nil {
		return InvitationEnrolment{}, err
	}
	return InvitationEnrolment{
		Username: inv.username, LinuxUser: inv.linuxUser, Role: inv.role,
		TOTPSecret: key.Secret(), TOTPURL: key.URL(), IdleTimeout: s.IdleTimeout,
	}, nil
}

// EnrolInput is what the invited person enters.
type EnrolInput struct {
	Token       string
	Password    string
	Code        string
	IdleTimeout time.Duration
}

// CompleteEnrolment creates the invited account, uses up the invitation
// and signs the new account in. It returns the session token and the
// recovery codes.
func (s *Service) CompleteEnrolment(ctx context.Context, in EnrolInput, c Client) (session string, codes []string, username string, err error) {
	if err := validatePassword(in.Password); err != nil {
		return "", nil, "", err
	}
	if in.IdleTimeout == 0 {
		in.IdleTimeout = s.IdleTimeout
	}
	if err := validIdleTimeout(in.IdleTimeout); err != nil {
		return "", nil, "", err
	}
	inv, err := s.invitation(ctx, in.Token)
	if err != nil {
		return "", nil, "", err
	}
	if inv.sealedSecret == nil {
		return "", nil, "", ErrNoInvitation
	}
	secret, err := s.Box.Open(inv.sealedSecret, totpPurpose)
	if err != nil {
		return "", nil, "", err
	}
	now := s.Now()
	step, ok := verifyTOTP(string(secret), in.Code, now)
	if !ok {
		return "", nil, "", &ValidationError{Field: "code", Message: "The code is not correct. Check that the time on your phone is set automatically."}
	}
	passwordHash := hashPassword(in.Password)
	codes, codeHashes := newRecoveryCodes()
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, "DELETE FROM invitations WHERE id = ? AND token_hash = ?", inv.id, inv.hash)
		if ok, err := affectedOne(res, err); err != nil || !ok {
			return errors.Join(err, ErrNoInvitation)
		}
		var accountID int64
		err = tx.QueryRowContext(ctx, `
			INSERT INTO accounts (username, password_hash, linux_user, role, totp_secret, totp_last_step, created_at, session_idle_seconds)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`,
			inv.username, passwordHash, inv.linuxUser, inv.role, inv.sealedSecret, step, now.Unix(), int64(in.IdleTimeout/time.Second)).Scan(&accountID)
		if err != nil {
			return err
		}
		if err := setChanges(ctx, tx, accountID, inv.changes); err != nil {
			return err
		}
		for _, h := range codeHashes {
			if _, err := tx.ExecContext(ctx, "INSERT INTO recovery_codes (account_id, code_hash) VALUES (?, ?)", accountID, h); err != nil {
				return err
			}
		}
		session, err = createSession(ctx, tx, accountID, c, now)
		return err
	})
	if err != nil {
		return "", nil, "", err
	}
	return session, codes, inv.username, nil
}

// AccountChange changes an account; nil fields stay as they are.
type AccountChange struct {
	Role      *string
	LinuxUser *string
	// Changes replaces the account's per-module changes.
	Changes  *map[Module]Level
	Disabled *bool
}

// UpdateAccount changes an account and ends its sessions, so the new role,
// permissions or Linux user apply at once. The last admin who can sign in
// cannot be demoted or disabled.
func (s *Service) UpdateAccount(ctx context.Context, id int64, ch AccountChange) error {
	var role, linuxUser string
	var disabled bool
	err := s.DB.QueryRowContext(ctx, "SELECT role, linux_user, disabled FROM accounts WHERE id = ?", id).Scan(&role, &linuxUser, &disabled)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNoAccount
	}
	if err != nil {
		return err
	}
	newRole, newLinux, newDisabled := role, linuxUser, disabled
	if ch.Role != nil {
		newRole = *ch.Role
	}
	if ch.LinuxUser != nil {
		newLinux = *ch.LinuxUser
	}
	if ch.Disabled != nil {
		newDisabled = *ch.Disabled
	}
	var changes map[Module]Level
	if ch.Changes != nil {
		changes = *ch.Changes
	}
	if err := s.checkAccountFields(newLinux, newRole, changes); err != nil {
		return err
	}
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if role == RoleAdmin && !disabled && (newRole != RoleAdmin || newDisabled) {
			if err := lastAdminCheck(ctx, tx, id); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE accounts SET role = ?, linux_user = ?, disabled = ? WHERE id = ?",
			newRole, newLinux, newDisabled, id); err != nil {
			return err
		}
		if ch.Changes != nil {
			if err := setChanges(ctx, tx, id, changes); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE account_id = ?", id)
		return err
	})
}

// DeleteAccount removes an account with its sessions and recovery codes.
// Its entries in the audit log stay.
func (s *Service) DeleteAccount(ctx context.Context, id int64) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		var role string
		var disabled bool
		err := tx.QueryRowContext(ctx, "SELECT role, disabled FROM accounts WHERE id = ?", id).Scan(&role, &disabled)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNoAccount
		}
		if err != nil {
			return err
		}
		if role == RoleAdmin && !disabled {
			if err := lastAdminCheck(ctx, tx, id); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM accounts WHERE id = ?", id)
		return err
	})
}

// AccountID returns the ID of the account with a username.
func (s *Service) AccountID(ctx context.Context, username string) (int64, error) {
	var id int64
	err := s.DB.QueryRowContext(ctx, "SELECT id FROM accounts WHERE username = ?", username).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNoAccount
	}
	return id, err
}

// lastAdminCheck fails unless another enabled admin than id exists.
func lastAdminCheck(ctx context.Context, tx *sql.Tx, id int64) error {
	var others int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM accounts WHERE role = 'admin' AND disabled = 0 AND id != ?", id).Scan(&others); err != nil {
		return err
	}
	if others == 0 {
		return ErrLastAdmin
	}
	return nil
}

func setChanges(ctx context.Context, tx *sql.Tx, accountID int64, changes map[Module]Level) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM account_permissions WHERE account_id = ?", accountID); err != nil {
		return err
	}
	for m, l := range changes {
		if _, err := tx.ExecContext(ctx, "INSERT INTO account_permissions (account_id, module, level) VALUES (?, ?, ?)",
			accountID, string(m), l.String()); err != nil {
			return err
		}
	}
	return nil
}

func levelsToStrings(changes map[Module]Level) map[Module]string {
	out := map[Module]string{}
	for m, l := range changes {
		out[m] = l.String()
	}
	return out
}

func stringsToLevels(raw map[Module]string) map[Module]Level {
	out := map[Module]Level{}
	for m, s := range raw {
		if l, ok := ParseLevel(strings.TrimSpace(s)); ok {
			out[m] = l
		}
	}
	return out
}
