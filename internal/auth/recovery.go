package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"strings"
)

const recoveryCodeCount = 10

var recoveryEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

// newRecoveryCodes returns codes to show the user once, and the hashes to
// store. Each code carries 80 random bits, so a plain SHA-256 is enough;
// a slow hash only matters for guessable inputs such as passwords.
func newRecoveryCodes() (codes []string, hashes [][]byte) {
	for range recoveryCodeCount {
		raw := make([]byte, 10)
		_, _ = rand.Read(raw) // never fails since Go 1.24
		code := strings.ToLower(recoveryEncoding.EncodeToString(raw))
		codes = append(codes, code[0:4]+"-"+code[4:8]+"-"+code[8:12]+"-"+code[12:16])
		sum := sha256.Sum256([]byte(code))
		hashes = append(hashes, sum[:])
	}
	return codes, hashes
}

// hashRecoveryCode normalises a code as typed, ignoring case, spaces and
// dashes, and returns its hash. ok is false when it cannot be a code.
func hashRecoveryCode(input string) (hash []byte, ok bool) {
	code := strings.ToLower(strings.NewReplacer("-", "", " ", "").Replace(input))
	if len(code) != 16 {
		return nil, false
	}
	if _, err := recoveryEncoding.DecodeString(strings.ToUpper(code)); err != nil {
		return nil, false
	}
	sum := sha256.Sum256([]byte(code))
	return sum[:], true
}
