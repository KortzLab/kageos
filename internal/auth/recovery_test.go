package auth

import (
	"errors"
	"testing"
	"time"
)

func TestResetPassword(t *testing.T) {
	f := newFixture(t)
	secret, _ := f.setUp(t)
	session, err := f.svc.Login(f.ctx, Credentials{"admin", "correct horse battery", f.code(t, secret)}, f.client)
	if err != nil {
		t.Fatal(err)
	}
	for range lockoutThreshold {
		_, _ = f.svc.Login(f.ctx, Credentials{"admin", "wrong", "000000"}, f.client)
	}

	var verr *ValidationError
	if err := f.svc.ResetPassword(f.ctx, "admin", "short"); !errors.As(err, &verr) {
		t.Errorf("ResetPassword(short) error = %v", err)
	}
	if err := f.svc.ResetPassword(f.ctx, "nobody", "a long new password"); !errors.Is(err, ErrNoAccount) {
		t.Errorf("ResetPassword(unknown) error = %v", err)
	}
	if err := f.svc.ResetPassword(f.ctx, "admin", "a long new password"); err != nil {
		t.Fatal(err)
	}

	if _, err := f.svc.Authenticate(f.ctx, session); !errors.Is(err, ErrNoSession) {
		t.Error("a session survived the password reset")
	}
	// The lockout is lifted and the new password works.
	f.clock.advance(totpPeriod * time.Second)
	if _, err := f.svc.Login(f.ctx, Credentials{"admin", "a long new password", f.code(t, secret)}, f.client); err != nil {
		t.Errorf("Login() with the new password error = %v", err)
	}
}

func TestResetSecondFactor(t *testing.T) {
	f := newFixture(t)
	oldSecret, oldCodes := f.setUp(t)

	if _, err := f.svc.ResetSecondFactor(f.ctx, "nobody"); !errors.Is(err, ErrNoAccount) {
		t.Errorf("ResetSecondFactor(unknown) error = %v", err)
	}
	r, err := f.svc.ResetSecondFactor(f.ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if r.TOTPSecret == oldSecret || len(r.RecoveryCodes) != recoveryCodeCount {
		t.Fatalf("reenrolment = %+v", r)
	}

	f.clock.advance(totpPeriod * time.Second)
	for name, code := range map[string]string{"old TOTP secret": f.code(t, oldSecret), "old recovery code": oldCodes[0]} {
		if _, err := f.svc.Login(f.ctx, Credentials{"admin", "correct horse battery", code}, f.client); !errors.Is(err, ErrInvalidCredentials) {
			t.Errorf("%s still works: %v", name, err)
		}
	}
	if _, err := f.svc.Login(f.ctx, Credentials{"admin", "correct horse battery", f.code(t, r.TOTPSecret)}, f.client); err != nil {
		t.Errorf("Login() with the new secret error = %v", err)
	}
	if _, err := f.svc.Login(f.ctx, Credentials{"admin", "correct horse battery", r.RecoveryCodes[0]}, f.client); err != nil {
		t.Errorf("Login() with a new recovery code error = %v", err)
	}
}
