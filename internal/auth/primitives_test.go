package auth

import (
	"bytes"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
)

func TestPasswordHash(t *testing.T) {
	hash := hashPassword("correct horse battery")

	if !strings.HasPrefix(hash, "$argon2id$v=19$m=65536,t=3,p=4$") {
		t.Errorf("hash = %q, want argon2id PHC string with the RFC 9106 parameters", hash)
	}
	if hash == hashPassword("correct horse battery") {
		t.Error("two hashes of the same password are equal; salt is not random")
	}

	ok, err := verifyPassword(hash, "correct horse battery")
	if err != nil || !ok {
		t.Errorf("verifyPassword(right password) = %v, %v; want true", ok, err)
	}
	ok, err = verifyPassword(hash, "correct horse batterY")
	if err != nil || ok {
		t.Errorf("verifyPassword(wrong password) = %v, %v; want false", ok, err)
	}
}

func b64(b []byte) string { return base64.RawStdEncoding.EncodeToString(b) }

func TestVerifyPasswordUsesStoredParameters(t *testing.T) {
	// A hash made with different parameters, as an older or newer release
	// might store, still verifies.
	salt := []byte("0123456789abcdef")
	key := argonKey([]byte("old parameters"), salt, 2, 19*1024, 1, keyLen)
	hash := "$argon2id$v=19$m=19456,t=2,p=1$" + b64(salt) + "$" + b64(key)

	ok, err := verifyPassword(hash, "old parameters")
	if err != nil || !ok {
		t.Fatalf("verifyPassword() = %v, %v; want true", ok, err)
	}
}

func TestVerifyPasswordRejectsMalformed(t *testing.T) {
	valid := hashPassword("correct horse battery")
	parts := strings.Split(valid, "$")
	tests := map[string]string{
		"empty":            "",
		"other algorithm":  strings.Replace(valid, "argon2id", "argon2i", 1),
		"other version":    strings.Replace(valid, "v=19", "v=16", 1),
		"huge memory":      strings.Replace(valid, "m=65536", "m=4194304", 1),
		"zero time":        strings.Replace(valid, "t=3", "t=0", 1),
		"bad salt":         strings.Replace(valid, parts[4], "!!!", 1),
		"truncated hash":   strings.Replace(valid, parts[5], parts[5][:10], 1),
		"missing sections": "$argon2id$v=19$m=65536,t=3,p=4",
	}
	for name, hash := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := verifyPassword(hash, "correct horse battery"); !errors.Is(err, errMalformedHash) {
				t.Errorf("verifyPassword() error = %v, want errMalformedHash", err)
			}
		})
	}
}

func TestValidatePassword(t *testing.T) {
	tests := []struct {
		password string
		ok       bool
	}{
		{"short", false},
		{"elevenchars", false},
		{"twelve chars", true},
		{"ääääääääääää", true}, // twelve characters, 24 bytes
		{strings.Repeat("a", maxPasswordBytes), true},
		{strings.Repeat("a", maxPasswordBytes+1), false},
	}
	for _, tt := range tests {
		err := validatePassword(tt.password)
		if (err == nil) != tt.ok {
			t.Errorf("validatePassword(%d bytes) error = %v, want ok = %v", len(tt.password), err, tt.ok)
		}
	}
}

func TestVerifyTOTP(t *testing.T) {
	key, err := newTOTPKey("KageOS", "admin")
	if err != nil {
		t.Fatal(err)
	}
	secret := key.Secret()
	now := time.Date(2026, 12, 11, 10, 0, 15, 0, time.UTC)
	step := now.Unix() / totpPeriod
	codeAt := func(offset time.Duration) string {
		code, err := totp.GenerateCodeCustom(secret, now.Add(offset), totpOpts)
		if err != nil {
			t.Fatal(err)
		}
		return code
	}

	tests := []struct {
		name     string
		code     string
		wantStep int64
		wantOK   bool
	}{
		{"current step", codeAt(0), step, true},
		{"previous step", codeAt(-30 * time.Second), step - 1, true},
		{"next step", codeAt(30 * time.Second), step + 1, true},
		{"two steps old", codeAt(-60 * time.Second), 0, false},
		{"two steps ahead", codeAt(60 * time.Second), 0, false},
		{"too short", "12345", 0, false},
		{"not digits", "abcdef", 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotStep, ok := verifyTOTP(secret, tt.code, now)
			if ok != tt.wantOK || gotStep != tt.wantStep {
				t.Errorf("verifyTOTP() = %d, %v; want %d, %v", gotStep, ok, tt.wantStep, tt.wantOK)
			}
		})
	}
}

func TestRecoveryCodes(t *testing.T) {
	codes, hashes := newRecoveryCodes()
	if len(codes) != recoveryCodeCount || len(hashes) != recoveryCodeCount {
		t.Fatalf("got %d codes and %d hashes, want %d", len(codes), len(hashes), recoveryCodeCount)
	}
	seen := map[string]bool{}
	for i, code := range codes {
		if len(code) != 19 || strings.Count(code, "-") != 3 {
			t.Errorf("code %q is not formatted as xxxx-xxxx-xxxx-xxxx", code)
		}
		if seen[code] {
			t.Errorf("duplicate code %q", code)
		}
		seen[code] = true

		for _, typed := range []string{code, strings.ToUpper(code), strings.ReplaceAll(code, "-", " "), strings.ReplaceAll(code, "-", "")} {
			hash, ok := hashRecoveryCode(typed)
			if !ok || !bytes.Equal(hash, hashes[i]) {
				t.Errorf("hashRecoveryCode(%q) does not match the stored hash", typed)
			}
		}
	}

	for _, typed := range []string{"", "123456", "abcd-efgh-ijkl", "abcd-efgh-ijkl-mno1"} {
		if _, ok := hashRecoveryCode(typed); ok {
			t.Errorf("hashRecoveryCode(%q) accepted an invalid code", typed)
		}
	}
}
