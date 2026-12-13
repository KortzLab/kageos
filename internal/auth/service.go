package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/KortzLab/kageos/internal/secrets"
	"github.com/KortzLab/kageos/internal/sysusers"
)

const (
	setupTokenLifetime = 24 * time.Hour
	totpPurpose        = "totp-secret"

	// After this many failed sign-ins an account is locked for one minute,
	// doubling with every further failure up to maxLockout.
	lockoutThreshold = 5
	maxLockout       = time.Hour
)

var (
	// ErrInvalidCredentials covers every failed sign-in, including a locked
	// account, so the response does not reveal which part was wrong.
	ErrInvalidCredentials = errors.New("invalid username, password or code")
	// ErrSetupToken means the setup token is unknown, replaced or expired.
	ErrSetupToken = errors.New("setup link is invalid or has expired")
	// ErrSetupComplete means the first account already exists.
	ErrSetupComplete = errors.New("setup is already complete")
	// ErrNoSession means the session token is unknown, expired or revoked.
	ErrNoSession = errors.New("no valid session")
)

var usernamePattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{1,31}$`)

// Options configures a Service.
type Options struct {
	DB              *sql.DB
	Box             *secrets.Box
	Log             *slog.Logger
	IdleTimeout     time.Duration
	AbsoluteTimeout time.Duration
	// Hostname labels the authenticator entry so it can be told apart from
	// other servers.
	Hostname string
	// LinuxUsers lists the Linux accounts a panel account may map to.
	LinuxUsers func() ([]sysusers.User, error)
	// Now returns the current time. Tests replace it.
	Now func() time.Time
}

// Service implements setup, sign-in and sessions.
type Service struct {
	Options
}

// New returns a Service. A nil Now means time.Now.
func New(o Options) *Service {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.AbsoluteTimeout <= 0 || o.AbsoluteTimeout > MaxSessionLength {
		o.AbsoluteTimeout = MaxSessionLength
	}
	if o.IdleTimeout < MinIdleTimeout || o.IdleTimeout > o.AbsoluteTimeout {
		o.IdleTimeout = DefaultIdleTimeout
	}
	return &Service{Options: o}
}

// Session lengths. A session ends after its account's idle timeout without
// activity, and in any case MaxSessionLength after sign-in.
const (
	MinIdleTimeout     = 5 * time.Minute
	DefaultIdleTimeout = 15 * time.Minute
	MaxSessionLength   = 24 * time.Hour
)

// validIdleTimeout checks an idle timeout chosen by a person.
func validIdleTimeout(d time.Duration) error {
	if d < MinIdleTimeout || d > MaxSessionLength || d%time.Minute != 0 {
		return &ValidationError{Field: "session_timeout", Message: "Choose between 5 minutes and 24 hours."}
	}
	return nil
}

// Client identifies where a sign-in comes from, for the session list.
type Client struct {
	IP        string
	UserAgent string
}

// SetupComplete reports whether the first account exists.
func (s *Service) SetupComplete(ctx context.Context) (bool, error) {
	var done bool
	err := s.DB.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM accounts)").Scan(&done)
	return done, err
}

// PrepareSetup creates a new single-use setup token while no account
// exists, replacing any earlier one. It returns "" once setup is complete.
func (s *Service) PrepareSetup(ctx context.Context) (string, error) {
	done, err := s.SetupComplete(ctx)
	if err != nil || done {
		return "", err
	}
	token, hash := newToken()
	_, err = s.DB.ExecContext(ctx, `
		INSERT INTO setup_token (id, token_hash, expires_at) VALUES (1, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			token_hash = excluded.token_hash, expires_at = excluded.expires_at, totp_secret = NULL`,
		hash, s.Now().Add(setupTokenLifetime).Unix())
	if err != nil {
		return "", fmt.Errorf("store setup token: %w", err)
	}
	return token, nil
}

// Enrolment is what the setup wizard needs after the token is accepted.
type Enrolment struct {
	TOTPSecret string
	TOTPURL    string
	LinuxUsers []sysusers.User
	// IdleTimeout is the idle timeout preselected for the new account.
	IdleTimeout time.Duration
}

// StartSetup checks the setup token and creates the TOTP secret the first
// account will use.
func (s *Service) StartSetup(ctx context.Context, token string) (Enrolment, error) {
	done, err := s.SetupComplete(ctx)
	if err != nil {
		return Enrolment{}, err
	}
	if done {
		return Enrolment{}, ErrSetupComplete
	}
	hash, _, err := s.setupToken(ctx, token)
	if err != nil {
		return Enrolment{}, err
	}
	key, err := newTOTPKey(s.Hostname)
	if err != nil {
		return Enrolment{}, err
	}
	users, err := s.LinuxUsers()
	if err != nil {
		return Enrolment{}, fmt.Errorf("list linux users: %w", err)
	}
	_, err = s.DB.ExecContext(ctx, "UPDATE setup_token SET totp_secret = ? WHERE id = 1 AND token_hash = ?",
		s.Box.Seal([]byte(key.Secret()), totpPurpose), hash)
	if err != nil {
		return Enrolment{}, err
	}
	return Enrolment{TOTPSecret: key.Secret(), TOTPURL: key.URL(), LinuxUsers: users, IdleTimeout: s.IdleTimeout}, nil
}

// setupToken returns the stored hash of a valid, unexpired setup token and
// the sealed TOTP secret, which is nil before StartSetup.
func (s *Service) setupToken(ctx context.Context, token string) (hash, sealedSecret []byte, err error) {
	var expiresAt int64
	err = s.DB.QueryRowContext(ctx, "SELECT token_hash, expires_at, totp_secret FROM setup_token WHERE id = 1").
		Scan(&hash, &expiresAt, &sealedSecret)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrSetupToken
	}
	if err != nil {
		return nil, nil, err
	}
	given := sha256.Sum256([]byte(token))
	if subtle.ConstantTimeCompare(given[:], hash) != 1 || s.Now().Unix() >= expiresAt {
		return nil, nil, ErrSetupToken
	}
	return hash, sealedSecret, nil
}

// SetupInput is the first account, as entered in the setup wizard.
type SetupInput struct {
	Token     string
	Username  string
	Password  string
	LinuxUser string
	Code      string
	// IdleTimeout is how long the account's sessions may go without
	// activity; zero means the configured default.
	IdleTimeout time.Duration
}

// CompleteSetup creates the first admin account, uses up the setup token
// and signs the account in. It returns the session token and the recovery
// codes, which are shown once and never stored in plain text.
func (s *Service) CompleteSetup(ctx context.Context, in SetupInput, c Client) (session string, recoveryCodes []string, err error) {
	if !usernamePattern.MatchString(in.Username) {
		return "", nil, &ValidationError{Field: "username", Message: "Use 2 to 32 lower-case letters, digits, dashes or underscores, starting with a letter."}
	}
	if err := validatePassword(in.Password); err != nil {
		return "", nil, err
	}
	if in.IdleTimeout == 0 {
		in.IdleTimeout = s.IdleTimeout
	}
	if err := validIdleTimeout(in.IdleTimeout); err != nil {
		return "", nil, err
	}
	users, err := s.LinuxUsers()
	if err != nil {
		return "", nil, fmt.Errorf("list linux users: %w", err)
	}
	if !slices.ContainsFunc(users, func(u sysusers.User) bool { return u.Name == in.LinuxUser }) {
		return "", nil, &ValidationError{Field: "linux_user", Message: "Choose one of the listed Linux users."}
	}

	tokenHash, sealedSecret, err := s.setupToken(ctx, in.Token)
	if err != nil {
		return "", nil, err
	}
	if sealedSecret == nil {
		return "", nil, ErrSetupToken
	}
	secret, err := s.Box.Open(sealedSecret, totpPurpose)
	if err != nil {
		return "", nil, err
	}
	now := s.Now()
	step, ok := verifyTOTP(string(secret), in.Code, now)
	if !ok {
		return "", nil, &ValidationError{Field: "code", Message: "The code is not correct. Check that the time on your phone is set automatically."}
	}

	passwordHash := hashPassword(in.Password)
	codes, codeHashes := newRecoveryCodes()

	err = s.inTx(ctx, func(tx *sql.Tx) error {
		// Deleting the token inside the transaction makes it single use even
		// when two requests race.
		res, err := tx.ExecContext(ctx, "DELETE FROM setup_token WHERE id = 1 AND token_hash = ?", tokenHash)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return errors.Join(err, ErrSetupToken)
		}
		var accountID int64
		err = tx.QueryRowContext(ctx, `
			INSERT INTO accounts (username, password_hash, linux_user, role, totp_secret, totp_last_step, created_at, session_idle_seconds)
			VALUES (?, ?, ?, 'admin', ?, ?, ?, ?) RETURNING id`,
			in.Username, passwordHash, in.LinuxUser, sealedSecret, step, now.Unix(), int64(in.IdleTimeout/time.Second)).Scan(&accountID)
		if err != nil {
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
		return "", nil, err
	}
	s.Log.Info("setup complete", "username", in.Username, "linux_user", in.LinuxUser, "ip", c.IP)
	return session, codes, nil
}

// Credentials are what the sign-in form sends. Code is either the current
// TOTP code or a recovery code.
type Credentials struct {
	Username string
	Password string
	Code     string
}

// Login checks the credentials and returns a new session token.
func (s *Service) Login(ctx context.Context, cr Credentials, c Client) (string, error) {
	var (
		accountID    int64
		passwordHash string
		sealedSecret []byte
		lastStep     int64
		lockedUntil  int64
	)
	var disabled bool
	err := s.DB.QueryRowContext(ctx,
		"SELECT id, password_hash, totp_secret, totp_last_step, locked_until, disabled FROM accounts WHERE username = ?",
		cr.Username).Scan(&accountID, &passwordHash, &sealedSecret, &lastStep, &lockedUntil, &disabled)
	if errors.Is(err, sql.ErrNoRows) {
		_, _ = verifyPassword(dummyHash(), cr.Password)
		s.Log.Warn("sign-in failed: unknown username", "ip", c.IP)
		return "", ErrInvalidCredentials
	}
	if err != nil {
		return "", err
	}

	now := s.Now()
	if now.Unix() < lockedUntil || disabled {
		_, _ = verifyPassword(dummyHash(), cr.Password)
		s.Log.Warn("sign-in refused: account locked or disabled", "account_id", accountID, "ip", c.IP)
		return "", ErrInvalidCredentials
	}

	ok, err := verifyPassword(passwordHash, cr.Password)
	if err != nil {
		return "", err
	}
	if ok {
		ok, err = s.useSecondFactor(ctx, accountID, sealedSecret, cr.Code, now)
		if err != nil {
			return "", err
		}
	}
	if !ok {
		return "", s.recordFailure(ctx, accountID, c, now)
	}

	var session string
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE accounts SET failed_logins = 0, locked_until = 0 WHERE id = ?", accountID); err != nil {
			return err
		}
		session, err = createSession(ctx, tx, accountID, c, now)
		return err
	})
	if err != nil {
		return "", err
	}
	s.Log.Info("signed in", "account_id", accountID, "ip", c.IP)
	return session, nil
}

// useSecondFactor accepts a TOTP code not used before, or an unused
// recovery code, and marks it used.
func (s *Service) useSecondFactor(ctx context.Context, accountID int64, sealedSecret []byte, code string, now time.Time) (bool, error) {
	if len(code) == 6 {
		secret, err := s.Box.Open(sealedSecret, totpPurpose)
		if err != nil {
			return false, err
		}
		step, ok := verifyTOTP(string(secret), code, now)
		if !ok {
			return false, nil
		}
		res, err := s.DB.ExecContext(ctx,
			"UPDATE accounts SET totp_last_step = ? WHERE id = ? AND totp_last_step < ?", step, accountID, step)
		return affectedOne(res, err)
	}

	hash, ok := hashRecoveryCode(code)
	if !ok {
		return false, nil
	}
	res, err := s.DB.ExecContext(ctx,
		"UPDATE recovery_codes SET used_at = ? WHERE account_id = ? AND code_hash = ? AND used_at IS NULL",
		now.Unix(), accountID, hash)
	used, err := affectedOne(res, err)
	if used {
		var left int
		if err := s.DB.QueryRowContext(ctx,
			"SELECT count(*) FROM recovery_codes WHERE account_id = ? AND used_at IS NULL", accountID).Scan(&left); err != nil {
			return false, err
		}
		s.Log.Warn("recovery code used", "account_id", accountID, "codes_left", left)
	}
	return used, err
}

// recordFailure counts a failed sign-in and locks the account once the
// threshold is reached. It always returns ErrInvalidCredentials unless the
// database fails.
func (s *Service) recordFailure(ctx context.Context, accountID int64, c Client, now time.Time) error {
	var failures int
	err := s.DB.QueryRowContext(ctx,
		"UPDATE accounts SET failed_logins = failed_logins + 1 WHERE id = ? RETURNING failed_logins", accountID).Scan(&failures)
	if err != nil {
		return err
	}
	s.Log.Warn("sign-in failed", "account_id", accountID, "failures", failures, "ip", c.IP)
	if failures < lockoutThreshold {
		return ErrInvalidCredentials
	}
	lock := maxLockout
	if n := failures - lockoutThreshold; n < 6 {
		lock = min(time.Minute<<n, maxLockout)
	}
	if _, err := s.DB.ExecContext(ctx, "UPDATE accounts SET locked_until = ? WHERE id = ?", now.Add(lock).Unix(), accountID); err != nil {
		return err
	}
	s.Log.Warn("account locked", "account_id", accountID, "for", lock.String())
	return ErrInvalidCredentials
}

// Session is an authenticated browser session.
type Session struct {
	ID        string
	AccountID int64
	Username  string
	LinuxUser string
	Role      string
	// IdleTimeout ends the session after this long without activity.
	IdleTimeout time.Duration
	// ExpiresAt is when the session ends however active it is.
	ExpiresAt time.Time
	// ConfirmedAt is when the password and code were last confirmed in this
	// session; zero if never.
	ConfirmedAt time.Time
	// Permissions are the account's levels in every module.
	Permissions Permissions
}

// ConfirmFor is how long a confirmation allows destructive actions.
const ConfirmFor = 5 * time.Minute

// Confirmed reports whether the session confirmed the password and code
// recently enough for a destructive action.
func (s *Service) Confirmed(sess Session) bool {
	return !sess.ConfirmedAt.IsZero() && s.Now().Sub(sess.ConfirmedAt) < ConfirmFor
}

// Confirm checks the account's password and second factor again, as a
// guard before destructive actions, and marks the session confirmed. Wrong
// attempts count towards the same lockout as sign-in.
func (s *Service) Confirm(ctx context.Context, sess Session, password, code string, c Client) error {
	var (
		passwordHash string
		sealedSecret []byte
		lockedUntil  int64
	)
	err := s.DB.QueryRowContext(ctx, "SELECT password_hash, totp_secret, locked_until FROM accounts WHERE id = ?", sess.AccountID).
		Scan(&passwordHash, &sealedSecret, &lockedUntil)
	if err != nil {
		return err
	}
	now := s.Now()
	if now.Unix() < lockedUntil {
		_, _ = verifyPassword(dummyHash(), password)
		return ErrInvalidCredentials
	}
	ok, err := verifyPassword(passwordHash, password)
	if err != nil {
		return err
	}
	if ok {
		if ok, err = s.useSecondFactor(ctx, sess.AccountID, sealedSecret, code, now); err != nil {
			return err
		}
	}
	if !ok {
		return s.recordFailure(ctx, sess.AccountID, c, now)
	}
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE accounts SET failed_logins = 0, locked_until = 0 WHERE id = ?", sess.AccountID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "UPDATE sessions SET confirmed_at = ? WHERE id = ?", now.Unix(), sess.ID)
		return err
	})
}

// Authenticate returns the session for a cookie token. Sessions past their
// idle or absolute timeout are deleted. It does not count as activity:
// background requests such as the live streams check a session without
// keeping it alive. Touch records activity.
func (s *Service) Authenticate(ctx context.Context, token string) (Session, error) {
	hash := sha256.Sum256([]byte(token))
	var (
		sess                                 Session
		createdAt, lastSeen, idle, confirmed int64
		disabled                             bool
	)
	err := s.DB.QueryRowContext(ctx, `
		SELECT s.id, s.account_id, a.username, a.linux_user, a.role, s.created_at, s.last_seen_at, a.session_idle_seconds, s.confirmed_at, a.disabled
		FROM sessions s JOIN accounts a ON a.id = s.account_id
		WHERE s.token_hash = ?`, hash[:]).
		Scan(&sess.ID, &sess.AccountID, &sess.Username, &sess.LinuxUser, &sess.Role, &createdAt, &lastSeen, &idle, &confirmed, &disabled)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrNoSession
	}
	if err != nil {
		return Session{}, err
	}

	now := s.Now()
	sess.IdleTimeout = time.Duration(idle) * time.Second
	sess.ExpiresAt = time.Unix(createdAt, 0).Add(s.AbsoluteTimeout)
	if confirmed != 0 {
		sess.ConfirmedAt = time.Unix(confirmed, 0)
	}
	if disabled || now.Sub(time.Unix(lastSeen, 0)) > sess.IdleTimeout || now.After(sess.ExpiresAt) {
		if _, err := s.DB.ExecContext(ctx, "DELETE FROM sessions WHERE id = ?", sess.ID); err != nil {
			return Session{}, err
		}
		return Session{}, ErrNoSession
	}
	changes, err := s.permissionChanges(ctx, sess.AccountID)
	if err != nil {
		return Session{}, err
	}
	sess.Permissions = Effective(sess.Role, changes)
	return sess, nil
}

// Touch records activity in a session, restarting its idle timeout.
func (s *Service) Touch(ctx context.Context, sess Session) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE sessions SET last_seen_at = ? WHERE id = ?", s.Now().Unix(), sess.ID)
	return err
}

// SetIdleTimeout changes how long the account's sessions may go without
// activity. It applies to its current sessions too.
func (s *Service) SetIdleTimeout(ctx context.Context, accountID int64, d time.Duration) error {
	if err := validIdleTimeout(d); err != nil {
		return err
	}
	_, err := s.DB.ExecContext(ctx, "UPDATE accounts SET session_idle_seconds = ? WHERE id = ?", int64(d/time.Second), accountID)
	return err
}

// Logout ends the session with the given cookie token.
func (s *Service) Logout(ctx context.Context, token string) error {
	hash := sha256.Sum256([]byte(token))
	_, err := s.DB.ExecContext(ctx, "DELETE FROM sessions WHERE token_hash = ?", hash[:])
	return err
}

// SessionInfo describes a session in the session list.
type SessionInfo struct {
	ID         string
	CreatedAt  time.Time
	LastSeenAt time.Time
	IP         string
	UserAgent  string
}

// Sessions lists the active sessions of an account, most recent first.
func (s *Service) Sessions(ctx context.Context, accountID int64) ([]SessionInfo, error) {
	now := s.Now()
	rows, err := s.DB.QueryContext(ctx, `
		SELECT s.id, s.created_at, s.last_seen_at, s.ip, s.user_agent
		FROM sessions s JOIN accounts a ON a.id = s.account_id
		WHERE s.account_id = ? AND s.last_seen_at >= ? - a.session_idle_seconds AND s.created_at > ?
		ORDER BY s.last_seen_at DESC`,
		accountID, now.Unix(), now.Add(-s.AbsoluteTimeout).Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // rows.Err is checked below
	var list []SessionInfo
	for rows.Next() {
		var info SessionInfo
		var created, seen int64
		if err := rows.Scan(&info.ID, &created, &seen, &info.IP, &info.UserAgent); err != nil {
			return nil, err
		}
		info.CreatedAt, info.LastSeenAt = time.Unix(created, 0), time.Unix(seen, 0)
		list = append(list, info)
	}
	return list, rows.Err()
}

// RevokeSession ends one of the account's sessions by its public ID.
func (s *Service) RevokeSession(ctx context.Context, accountID int64, id string) error {
	res, err := s.DB.ExecContext(ctx, "DELETE FROM sessions WHERE id = ? AND account_id = ?", id, accountID)
	ok, err := affectedOne(res, err)
	if err == nil && !ok {
		return ErrNoSession
	}
	return err
}

// PruneSessions deletes sessions past either timeout and returns how many.
func (s *Service) PruneSessions(ctx context.Context) (int64, error) {
	now := s.Now()
	res, err := s.DB.ExecContext(ctx, `
		DELETE FROM sessions WHERE created_at <= ?
			OR last_seen_at < ? - (SELECT session_idle_seconds FROM accounts a WHERE a.id = sessions.account_id)`,
		now.Add(-s.AbsoluteTimeout).Unix(), now.Unix())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func createSession(ctx context.Context, tx *sql.Tx, accountID int64, c Client, now time.Time) (string, error) {
	token, hash := newToken()
	id := make([]byte, 16)
	_, _ = rand.Read(id) // never fails since Go 1.24
	_, err := tx.ExecContext(ctx, `
		INSERT INTO sessions (id, token_hash, account_id, created_at, last_seen_at, ip, user_agent)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		base64.RawURLEncoding.EncodeToString(id), hash, accountID, now.Unix(), now.Unix(), c.IP, truncate(c.UserAgent, 256))
	return token, err
}

// newToken returns a random token for the client and the SHA-256 hash that
// is stored in its place.
func newToken() (token string, hash []byte) {
	raw := make([]byte, 32)
	_, _ = rand.Read(raw) // never fails since Go 1.24
	token = base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256([]byte(token))
	return token, sum[:]
}

func (s *Service) inTx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func affectedOne(res sql.Result, err error) (bool, error) {
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}

// dummyHash is verified against when an account does not exist or is
// locked, so the response time does not reveal either.
var dummyHash = sync.OnceValue(func() string {
	return hashPassword("kageos timing equaliser")
})

// ErrNoAccount means no account has that username.
var ErrNoAccount = errors.New("no such account")

// ResetPassword sets a new password for an account, for recovery from the
// command line. It also lifts any lockout and ends every session, so
// someone who knew the old password is signed out.
func (s *Service) ResetPassword(ctx context.Context, username, password string) error {
	if err := validatePassword(password); err != nil {
		return err
	}
	hash := hashPassword(password)
	return s.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx,
			"UPDATE accounts SET password_hash = ?, failed_logins = 0, locked_until = 0 WHERE username = ?", hash, username)
		if ok, err := affectedOne(res, err); err != nil || !ok {
			return errors.Join(err, ErrNoAccount)
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM sessions WHERE account_id = (SELECT id FROM accounts WHERE username = ?)", username)
		return err
	})
}

// Reenrolment is a new second factor for an account.
type Reenrolment struct {
	TOTPSecret    string
	TOTPURL       string
	RecoveryCodes []string
}

// ResetSecondFactor replaces an account's TOTP secret and recovery codes,
// for when the authenticator is lost, and ends every session.
func (s *Service) ResetSecondFactor(ctx context.Context, username string) (Reenrolment, error) {
	key, err := newTOTPKey(s.Hostname)
	if err != nil {
		return Reenrolment{}, err
	}
	codes, hashes := newRecoveryCodes()
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		var id int64
		err := tx.QueryRowContext(ctx, "SELECT id FROM accounts WHERE username = ?", username).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNoAccount
		}
		if err != nil {
			return err
		}
		statements := []struct {
			query string
			args  []any
		}{
			{"UPDATE accounts SET totp_secret = ?, totp_last_step = 0, failed_logins = 0, locked_until = 0 WHERE id = ?",
				[]any{s.Box.Seal([]byte(key.Secret()), totpPurpose), id}},
			{"DELETE FROM recovery_codes WHERE account_id = ?", []any{id}},
			{"DELETE FROM sessions WHERE account_id = ?", []any{id}},
		}
		for _, st := range statements {
			if _, err := tx.ExecContext(ctx, st.query, st.args...); err != nil {
				return err
			}
		}
		for _, h := range hashes {
			if _, err := tx.ExecContext(ctx, "INSERT INTO recovery_codes (account_id, code_hash) VALUES (?, ?)", id, h); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return Reenrolment{}, err
	}
	s.Log.Warn("second factor reset from the command line", "username", username)
	return Reenrolment{TOTPSecret: key.Secret(), TOTPURL: key.URL(), RecoveryCodes: codes}, nil
}
