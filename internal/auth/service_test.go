package auth

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"

	"github.com/KortzLab/kageos/internal/secrets"
	"github.com/KortzLab/kageos/internal/store"
	"github.com/KortzLab/kageos/internal/sysusers"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }

type fixture struct {
	svc    *Service
	clock  *clock
	ctx    context.Context
	client Client
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(context.Background(), filepath.Join(dir, "kageos.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := store.Migrate(context.Background(), db, store.Schema); err != nil {
		t.Fatal(err)
	}
	box, err := secrets.Load(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	c := &clock{t: time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)}
	svc := New(Options{
		DB:              db,
		Box:             box,
		Log:             slog.New(slog.DiscardHandler),
		IdleTimeout:     2 * time.Hour,
		AbsoluteTimeout: 24 * time.Hour,
		Hostname:        "vps-1",
		LinuxUsers: func() ([]sysusers.User, error) {
			return []sysusers.User{{Name: "root"}, {Name: "alice", UID: 1000}}, nil
		},
		Now: c.now,
	})
	return &fixture{svc: svc, clock: c, ctx: context.Background(), client: Client{IP: "192.0.2.10", UserAgent: "test"}}
}

func (f *fixture) code(t *testing.T, secret string) string {
	t.Helper()
	code, err := totp.GenerateCodeCustom(secret, f.clock.now(), totpOpts)
	if err != nil {
		t.Fatal(err)
	}
	return code
}

// setUp runs the whole setup wizard and returns the TOTP secret and the
// recovery codes of the new account "admin".
func (f *fixture) setUp(t *testing.T) (secret string, codes []string) {
	t.Helper()
	token, err := f.svc.PrepareSetup(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	enrolment, err := f.svc.StartSetup(f.ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	_, codes, err = f.svc.CompleteSetup(f.ctx, SetupInput{
		Token: token, Username: "admin", Password: "correct horse battery",
		LinuxUser: "alice", Code: f.code(t, enrolment.TOTPSecret),
	}, f.client)
	if err != nil {
		t.Fatalf("CompleteSetup() error = %v", err)
	}
	// Move past the step used during setup, so the next code is fresh.
	f.clock.advance(totpPeriod * time.Second)
	return enrolment.TOTPSecret, codes
}

func TestSetup(t *testing.T) {
	f := newFixture(t)

	first, err := f.svc.PrepareSetup(f.ctx)
	if err != nil || first == "" {
		t.Fatalf("PrepareSetup() = %q, %v", first, err)
	}
	token, err := f.svc.PrepareSetup(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.StartSetup(f.ctx, first); !errors.Is(err, ErrSetupToken) {
		t.Errorf("StartSetup(replaced token) error = %v, want ErrSetupToken", err)
	}

	enrolment, err := f.svc.StartSetup(f.ctx, token)
	if err != nil {
		t.Fatalf("StartSetup() error = %v", err)
	}
	if !strings.HasPrefix(enrolment.TOTPURL, "otpauth://totp/KageOS:vps-1?") {
		t.Errorf("TOTPURL = %q", enrolment.TOTPURL)
	}
	if len(enrolment.LinuxUsers) != 2 {
		t.Errorf("LinuxUsers = %v", enrolment.LinuxUsers)
	}

	valid := SetupInput{
		Token: token, Username: "admin", Password: "correct horse battery",
		LinuxUser: "alice", Code: f.code(t, enrolment.TOTPSecret),
	}
	invalid := []struct {
		name  string
		edit  func(*SetupInput)
		field string
	}{
		{"username with capitals", func(in *SetupInput) { in.Username = "Admin" }, "username"},
		{"short password", func(in *SetupInput) { in.Password = "short" }, "password"},
		{"unlisted linux user", func(in *SetupInput) { in.LinuxUser = "www-data" }, "linux_user"},
		{"wrong code", func(in *SetupInput) { in.Code = "000000" }, "code"},
	}
	for _, tt := range invalid {
		in := valid
		tt.edit(&in)
		_, _, err := f.svc.CompleteSetup(f.ctx, in, f.client)
		var verr *ValidationError
		if !errors.As(err, &verr) || verr.Field != tt.field {
			t.Errorf("%s: error = %v, want a validation error for %s", tt.name, err, tt.field)
		}
	}

	session, codes, err := f.svc.CompleteSetup(f.ctx, valid, f.client)
	if err != nil {
		t.Fatalf("CompleteSetup() error = %v", err)
	}
	if len(codes) != recoveryCodeCount {
		t.Errorf("got %d recovery codes, want %d", len(codes), recoveryCodeCount)
	}
	sess, err := f.svc.Authenticate(f.ctx, session)
	if err != nil || sess.Username != "admin" || sess.LinuxUser != "alice" || sess.Role != "admin" {
		t.Errorf("Authenticate() = %+v, %v", sess, err)
	}

	// The token is used up and no new one is issued.
	if _, _, err := f.svc.CompleteSetup(f.ctx, valid, f.client); !errors.Is(err, ErrSetupToken) {
		t.Errorf("second CompleteSetup() error = %v, want ErrSetupToken", err)
	}
	if _, err := f.svc.StartSetup(f.ctx, token); !errors.Is(err, ErrSetupComplete) {
		t.Errorf("StartSetup() after setup error = %v, want ErrSetupComplete", err)
	}
	if again, err := f.svc.PrepareSetup(f.ctx); err != nil || again != "" {
		t.Errorf("PrepareSetup() after setup = %q, %v; want no token", again, err)
	}
}

func TestSetupTokenExpires(t *testing.T) {
	f := newFixture(t)
	token, err := f.svc.PrepareSetup(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	f.clock.advance(setupTokenLifetime)
	if _, err := f.svc.StartSetup(f.ctx, token); !errors.Is(err, ErrSetupToken) {
		t.Errorf("StartSetup(expired) error = %v, want ErrSetupToken", err)
	}
}

func TestCompleteSetupNeedsStart(t *testing.T) {
	f := newFixture(t)
	token, err := f.svc.PrepareSetup(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = f.svc.CompleteSetup(f.ctx, SetupInput{
		Token: token, Username: "admin", Password: "correct horse battery", LinuxUser: "alice", Code: "123456",
	}, f.client)
	if !errors.Is(err, ErrSetupToken) {
		t.Errorf("CompleteSetup() before StartSetup error = %v, want ErrSetupToken", err)
	}
}

func TestLogin(t *testing.T) {
	f := newFixture(t)
	secret, _ := f.setUp(t)

	code := f.code(t, secret)
	session, err := f.svc.Login(f.ctx, Credentials{"admin", "correct horse battery", code}, f.client)
	if err != nil {
		t.Fatalf("Login() error = %v", err)
	}
	if _, err := f.svc.Authenticate(f.ctx, session); err != nil {
		t.Errorf("Authenticate() error = %v", err)
	}

	tests := []struct {
		name string
		cr   Credentials
	}{
		{"replayed totp code", Credentials{"admin", "correct horse battery", code}},
		{"wrong password", Credentials{"admin", "wrong horse battery", f.code(t, secret)}},
		{"wrong code", Credentials{"admin", "correct horse battery", "000000"}},
		{"unknown username", Credentials{"nobody", "correct horse battery", f.code(t, secret)}},
		{"missing code", Credentials{"admin", "correct horse battery", ""}},
	}
	for _, tt := range tests {
		if _, err := f.svc.Login(f.ctx, tt.cr, f.client); !errors.Is(err, ErrInvalidCredentials) {
			t.Errorf("%s: error = %v, want ErrInvalidCredentials", tt.name, err)
		}
	}

	// Usernames are case-insensitive.
	f.clock.advance(totpPeriod * time.Second)
	if _, err := f.svc.Login(f.ctx, Credentials{"ADMIN", "correct horse battery", f.code(t, secret)}, f.client); err != nil {
		t.Errorf("Login(upper-case username) error = %v", err)
	}
}

func TestLoginWithRecoveryCode(t *testing.T) {
	f := newFixture(t)
	_, codes := f.setUp(t)

	typed := strings.ToUpper(strings.ReplaceAll(codes[3], "-", " "))
	if _, err := f.svc.Login(f.ctx, Credentials{"admin", "correct horse battery", typed}, f.client); err != nil {
		t.Fatalf("Login(recovery code) error = %v", err)
	}
	if _, err := f.svc.Login(f.ctx, Credentials{"admin", "correct horse battery", codes[3]}, f.client); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("reused recovery code: error = %v, want ErrInvalidCredentials", err)
	}
	if _, err := f.svc.Login(f.ctx, Credentials{"admin", "correct horse battery", codes[4]}, f.client); err != nil {
		t.Errorf("another recovery code: error = %v", err)
	}
}

func TestLockout(t *testing.T) {
	f := newFixture(t)
	secret, _ := f.setUp(t)
	fail := func() {
		t.Helper()
		if _, err := f.svc.Login(f.ctx, Credentials{"admin", "wrong horse battery", "000000"}, f.client); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("Login() error = %v", err)
		}
	}
	login := func() error {
		f.clock.advance(totpPeriod * time.Second)
		_, err := f.svc.Login(f.ctx, Credentials{"admin", "correct horse battery", f.code(t, secret)}, f.client)
		return err
	}

	for range lockoutThreshold {
		fail()
	}
	// Locked for one minute: even the right credentials are refused.
	if err := login(); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("Login() while locked error = %v, want ErrInvalidCredentials", err)
	}
	f.clock.advance(time.Minute)

	// One more failure doubles the lock to two minutes.
	fail()
	f.clock.advance(time.Minute)
	if err := login(); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("Login() one minute into a two-minute lock error = %v", err)
	}
	f.clock.advance(time.Minute)
	if err := login(); err != nil {
		t.Fatalf("Login() after the lock expired error = %v", err)
	}

	// Success resets the count: four failures do not lock again.
	for range lockoutThreshold - 1 {
		fail()
	}
	if err := login(); err != nil {
		t.Errorf("Login() after reset error = %v", err)
	}
}

func TestLockoutIsCapped(t *testing.T) {
	f := newFixture(t)
	f.setUp(t)
	for range lockoutThreshold + 20 {
		if err := f.svc.recordFailure(f.ctx, 1, f.client, f.clock.now()); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatal(err)
		}
	}
	var lockedUntil int64
	if err := f.svc.DB.QueryRow("SELECT locked_until FROM accounts WHERE id = 1").Scan(&lockedUntil); err != nil {
		t.Fatal(err)
	}
	if got := time.Unix(lockedUntil, 0).Sub(f.clock.now()); got != maxLockout {
		t.Errorf("lock = %v, want %v", got, maxLockout)
	}
}

func TestSessionTimeouts(t *testing.T) {
	f := newFixture(t)
	secret, _ := f.setUp(t)
	login := func() string {
		t.Helper()
		f.clock.advance(totpPeriod * time.Second)
		token, err := f.svc.Login(f.ctx, Credentials{"admin", "correct horse battery", f.code(t, secret)}, f.client)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}

	t.Run("checking is not activity", func(t *testing.T) {
		token := login()
		f.clock.advance(2*time.Hour - time.Minute)
		if _, err := f.svc.Authenticate(f.ctx, token); err != nil {
			t.Fatalf("Authenticate() within idle timeout error = %v", err)
		}
		// Background requests check the session but do not keep it alive.
		f.clock.advance(2 * time.Minute)
		if _, err := f.svc.Authenticate(f.ctx, token); !errors.Is(err, ErrNoSession) {
			t.Errorf("Authenticate() after idle timeout error = %v, want ErrNoSession", err)
		}
	})

	t.Run("activity", func(t *testing.T) {
		token := login()
		f.clock.advance(2*time.Hour - time.Minute)
		sess, err := f.svc.Authenticate(f.ctx, token)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.svc.Touch(f.ctx, sess); err != nil {
			t.Fatal(err)
		}
		f.clock.advance(2*time.Hour - time.Minute)
		if _, err := f.svc.Authenticate(f.ctx, token); err != nil {
			t.Fatalf("Authenticate() after activity error = %v", err)
		}
		f.clock.advance(2 * time.Minute)
		if _, err := f.svc.Authenticate(f.ctx, token); !errors.Is(err, ErrNoSession) {
			t.Errorf("Authenticate() after idle timeout error = %v, want ErrNoSession", err)
		}
	})

	t.Run("absolute", func(t *testing.T) {
		token := login()
		for range 24 {
			f.clock.advance(time.Hour)
			sess, err := f.svc.Authenticate(f.ctx, token)
			if err != nil {
				t.Fatalf("Authenticate() error = %v", err)
			}
			if err := f.svc.Touch(f.ctx, sess); err != nil {
				t.Fatal(err)
			}
		}
		f.clock.advance(time.Second)
		if _, err := f.svc.Authenticate(f.ctx, token); !errors.Is(err, ErrNoSession) {
			t.Errorf("Authenticate() after absolute timeout error = %v, want ErrNoSession", err)
		}
	})
}

func TestSessionList(t *testing.T) {
	f := newFixture(t)
	secret, _ := f.setUp(t)
	var tokens []string
	for range 2 {
		f.clock.advance(totpPeriod * time.Second)
		token, err := f.svc.Login(f.ctx, Credentials{"admin", "correct horse battery", f.code(t, secret)}, f.client)
		if err != nil {
			t.Fatal(err)
		}
		tokens = append(tokens, token)
	}

	// The database holds only hashes of the tokens.
	var n int
	if err := f.svc.DB.QueryRow("SELECT count(*) FROM sessions WHERE token_hash = ? OR id = ?", tokens[0], tokens[0]).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Error("a raw session token is stored in the database")
	}

	current, err := f.svc.Authenticate(f.ctx, tokens[1])
	if err != nil {
		t.Fatal(err)
	}
	list, err := f.svc.Sessions(f.ctx, current.AccountID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 { // setup, plus two sign-ins
		t.Fatalf("Sessions() returned %d sessions, want 3", len(list))
	}

	first, err := f.svc.Authenticate(f.ctx, tokens[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := f.svc.RevokeSession(f.ctx, current.AccountID+1, first.ID); !errors.Is(err, ErrNoSession) {
		t.Errorf("RevokeSession(other account) error = %v, want ErrNoSession", err)
	}
	if err := f.svc.RevokeSession(f.ctx, current.AccountID, first.ID); err != nil {
		t.Fatalf("RevokeSession() error = %v", err)
	}
	if _, err := f.svc.Authenticate(f.ctx, tokens[0]); !errors.Is(err, ErrNoSession) {
		t.Errorf("revoked session still authenticates: %v", err)
	}

	if err := f.svc.Logout(f.ctx, tokens[1]); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Authenticate(f.ctx, tokens[1]); !errors.Is(err, ErrNoSession) {
		t.Errorf("session still authenticates after logout: %v", err)
	}
}

func TestPruneSessions(t *testing.T) {
	f := newFixture(t)
	f.setUp(t) // leaves the setup session behind

	if n, err := f.svc.PruneSessions(f.ctx); err != nil || n != 0 {
		t.Fatalf("PruneSessions() = %d, %v; want nothing pruned yet", n, err)
	}
	f.clock.advance(2*time.Hour + time.Minute)
	if n, err := f.svc.PruneSessions(f.ctx); err != nil || n != 1 {
		t.Errorf("PruneSessions() = %d, %v; want 1", n, err)
	}
}

func TestIdleTimeoutChoice(t *testing.T) {
	f := newFixture(t)
	token, err := f.svc.PrepareSetup(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	enrolment, err := f.svc.StartSetup(f.ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	if enrolment.IdleTimeout != 2*time.Hour {
		t.Errorf("Enrolment.IdleTimeout = %v, want the configured 2h", enrolment.IdleTimeout)
	}
	in := SetupInput{
		Token: token, Username: "admin", Password: "correct horse battery",
		LinuxUser: "alice", Code: f.code(t, enrolment.TOTPSecret),
	}
	var verr *ValidationError
	for _, bad := range []time.Duration{4 * time.Minute, 25 * time.Hour, 90 * time.Second} {
		in.IdleTimeout = bad
		if _, _, err := f.svc.CompleteSetup(f.ctx, in, f.client); !errors.As(err, &verr) || verr.Field != "session_timeout" {
			t.Errorf("CompleteSetup(idle %v) error = %v, want a session_timeout error", bad, err)
		}
	}
	in.IdleTimeout = 15 * time.Minute
	session, _, err := f.svc.CompleteSetup(f.ctx, in, f.client)
	if err != nil {
		t.Fatal(err)
	}
	sess, err := f.svc.Authenticate(f.ctx, session)
	if err != nil || sess.IdleTimeout != 15*time.Minute || !sess.ExpiresAt.Equal(f.clock.now().Add(24*time.Hour)) {
		t.Fatalf("Authenticate() = %+v, %v", sess, err)
	}

	// Changing it applies to the current session.
	if err := f.svc.SetIdleTimeout(f.ctx, sess.AccountID, time.Minute); !errors.As(err, &verr) {
		t.Errorf("SetIdleTimeout(1m) error = %v", err)
	}
	if err := f.svc.SetIdleTimeout(f.ctx, sess.AccountID, 5*time.Minute); err != nil {
		t.Fatal(err)
	}
	f.clock.advance(5*time.Minute + time.Second)
	if _, err := f.svc.Authenticate(f.ctx, session); !errors.Is(err, ErrNoSession) {
		t.Errorf("Authenticate() after the new idle timeout error = %v, want ErrNoSession", err)
	}
	if n, err := f.svc.PruneSessions(f.ctx); err != nil || n != 0 {
		t.Errorf("PruneSessions() = %d, %v; the expired session was already removed", n, err)
	}
}

func TestSessionLengthIsCapped(t *testing.T) {
	svc := New(Options{AbsoluteTimeout: 72 * time.Hour, IdleTimeout: time.Minute})
	if svc.AbsoluteTimeout != MaxSessionLength || svc.IdleTimeout != DefaultIdleTimeout {
		t.Errorf("New() timeouts = %v, %v; want %v, %v", svc.AbsoluteTimeout, svc.IdleTimeout, MaxSessionLength, DefaultIdleTimeout)
	}
}

func TestConfirm(t *testing.T) {
	f := newFixture(t)
	secret, _ := f.setUp(t)
	token, err := f.svc.Login(f.ctx, Credentials{"admin", "correct horse battery", f.code(t, secret)}, f.client)
	if err != nil {
		t.Fatal(err)
	}
	sess, err := f.svc.Authenticate(f.ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	if f.svc.Confirmed(sess) {
		t.Fatal("a new session counts as confirmed")
	}

	f.clock.advance(totpPeriod * time.Second)
	if err := f.svc.Confirm(f.ctx, sess, "wrong password", f.code(t, secret), f.client); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("Confirm(wrong password) error = %v", err)
	}
	if err := f.svc.Confirm(f.ctx, sess, "correct horse battery", "000000", f.client); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("Confirm(wrong code) error = %v", err)
	}
	if err := f.svc.Confirm(f.ctx, sess, "correct horse battery", f.code(t, secret), f.client); err != nil {
		t.Fatal(err)
	}
	sess, _ = f.svc.Authenticate(f.ctx, token)
	if !f.svc.Confirmed(sess) {
		t.Error("the session is not confirmed after Confirm")
	}
	f.clock.advance(ConfirmFor)
	if f.svc.Confirmed(sess) {
		t.Error("the confirmation outlasted ConfirmFor")
	}

	// Failures count towards the sign-in lockout.
	f.clock.advance(totpPeriod * time.Second)
	for range lockoutThreshold {
		_ = f.svc.Confirm(f.ctx, sess, "wrong password", "000000", f.client)
	}
	if err := f.svc.Confirm(f.ctx, sess, "correct horse battery", f.code(t, secret), f.client); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("Confirm() while locked error = %v", err)
	}
}
