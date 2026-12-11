// Package secrets encrypts values that KageOS stores at rest, such as TOTP
// seeds and provider API keys, with a key that never leaves the data
// directory.
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
)

const keySize = 32 // AES-256

// ErrDecrypt means a value could not be decrypted: it was damaged, sealed
// with another key, or sealed for another purpose.
var ErrDecrypt = errors.New("secret cannot be decrypted")

// Box seals and opens values with AES-256-GCM.
type Box struct {
	aead cipher.AEAD
}

// Load reads the key at path, creating a new random key with mode 0600 if
// the file does not exist. It refuses a key file that other users can read.
func Load(path string) (*Box, error) {
	key, err := readKey(path)
	if errors.Is(err, fs.ErrNotExist) {
		key, err = createKey(path)
	}
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead}, nil
}

func readKey(path string) ([]byte, error) {
	f, err := os.Open(path) //nolint:gosec // path is the key file in the operator's data_dir
	if err != nil {
		return nil, err
	}
	defer f.Close() //nolint:errcheck // read-only
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("secret key %s is accessible by other users (mode %v); run chmod 600 on it", path, info.Mode().Perm())
	}
	key := make([]byte, keySize+1)
	n, err := io.ReadFull(f, key)
	if n != keySize || !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, fmt.Errorf("secret key %s must be exactly %d bytes", path, keySize)
	}
	return key[:keySize], nil
}

func createKey(path string) ([]byte, error) {
	key := make([]byte, keySize)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	// O_EXCL: never replace a key another process created in the meantime;
	// values sealed with it would become unreadable.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // see readKey
	if err != nil {
		return nil, fmt.Errorf("create secret key: %w", err)
	}
	if _, err := f.Write(key); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("write secret key: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("write secret key: %w", err)
	}
	return key, f.Close()
}

// Seal encrypts plaintext. purpose names what the value is for, such as
// "totp"; Open must be given the same purpose, so a value cannot be moved
// from one column to another and still decrypt.
func (b *Box) Seal(plaintext []byte, purpose string) []byte {
	nonce := make([]byte, b.aead.NonceSize(), b.aead.NonceSize()+len(plaintext)+b.aead.Overhead())
	// Since Go 1.24, crypto/rand.Read never returns an error.
	_, _ = rand.Read(nonce)
	return b.aead.Seal(nonce, nonce, plaintext, []byte(purpose))
}

// Open decrypts a value returned by Seal for the same purpose.
func (b *Box) Open(sealed []byte, purpose string) ([]byte, error) {
	n := b.aead.NonceSize()
	if len(sealed) < n+b.aead.Overhead() {
		return nil, ErrDecrypt
	}
	plaintext, err := b.aead.Open(nil, sealed[:n], sealed[n:], []byte(purpose))
	if err != nil {
		return nil, ErrDecrypt
	}
	return plaintext, nil
}
