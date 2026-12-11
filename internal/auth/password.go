package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

// argon2id parameters: the second recommended option of RFC 9106.
// They are stored with every hash, so changing them later only affects new
// hashes.
const (
	argonTime    = 3
	argonMemory  = 64 * 1024 // KiB
	argonThreads = 4
	saltLen      = 16
	keyLen       = 32

	minPasswordRunes = 12
	maxPasswordBytes = 1024
)

// Each argon2id run holds 64 MiB. Capping concurrent runs keeps a burst of
// sign-in attempts from exhausting memory on a small server.
var hashSlots = make(chan struct{}, 2)

func argonKey(password, salt []byte, time, memory uint32, threads uint8, length uint32) []byte {
	hashSlots <- struct{}{}
	defer func() { <-hashSlots }()
	return argon2.IDKey(password, salt, time, memory, threads, length)
}

func validatePassword(password string) error {
	if utf8.RuneCountInString(password) < minPasswordRunes {
		return &ValidationError{Field: "password", Message: fmt.Sprintf("Use at least %d characters.", minPasswordRunes)}
	}
	if len(password) > maxPasswordBytes {
		return &ValidationError{Field: "password", Message: fmt.Sprintf("Use at most %d bytes.", maxPasswordBytes)}
	}
	return nil
}

// hashPassword returns an argon2id hash in PHC string format:
// $argon2id$v=19$m=65536,t=3,p=4$<salt>$<hash>.
func hashPassword(password string) string {
	salt := make([]byte, saltLen)
	_, _ = rand.Read(salt) // never fails since Go 1.24
	key := argonKey([]byte(password), salt, argonTime, argonMemory, argonThreads, keyLen)
	enc := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonTime, argonThreads, enc.EncodeToString(salt), enc.EncodeToString(key))
}

var errMalformedHash = errors.New("malformed password hash")

// verifyPassword reports whether password matches a hash from hashPassword.
func verifyPassword(encoded, password string) (bool, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, errMalformedHash
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false, errMalformedHash
	}
	var memory, time uint32
	var threads uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &time, &threads); err != nil {
		return false, errMalformedHash
	}
	// Bound the cost so a tampered row cannot make a sign-in attempt
	// allocate gigabytes or run for minutes.
	if memory < 8*1024 || memory > 1024*1024 || time < 1 || time > 16 || threads < 1 {
		return false, errMalformedHash
	}
	enc := base64.RawStdEncoding
	salt, err := enc.DecodeString(parts[4])
	if err != nil || len(salt) < saltLen {
		return false, errMalformedHash
	}
	want, err := enc.DecodeString(parts[5])
	if err != nil || len(want) < keyLen {
		return false, errMalformedHash
	}
	got := argonKey([]byte(password), salt, time, memory, threads, uint32(len(want))) //nolint:gosec // len(want) is small; decoded from a 32-byte hash
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}
