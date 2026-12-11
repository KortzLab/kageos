package certs

import (
	"bytes"
	"crypto/x509"
	"os"
	"path/filepath"
	"testing"
	"time"
)

var now = time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)

func TestSelfSignedCreatesCertificate(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "tls")

	cert, err := SelfSigned(dir, now)
	if err != nil {
		t.Fatalf("SelfSigned() error = %v", err)
	}

	leaf := cert.Leaf
	if !leaf.NotAfter.Equal(now.Add(validity)) {
		t.Errorf("NotAfter = %v, want %v", leaf.NotAfter, now.Add(validity))
	}
	if err := leaf.VerifyHostname("localhost"); err != nil {
		t.Errorf("certificate is not valid for localhost: %v", err)
	}
	if err := leaf.VerifyHostname("127.0.0.1"); err != nil {
		t.Errorf("certificate is not valid for 127.0.0.1: %v", err)
	}
	if len(leaf.ExtKeyUsage) != 1 || leaf.ExtKeyUsage[0] != x509.ExtKeyUsageServerAuth {
		t.Errorf("ExtKeyUsage = %v, want server auth only", leaf.ExtKeyUsage)
	}

	for path, want := range map[string]os.FileMode{
		dir:                            0o700 | os.ModeDir,
		filepath.Join(dir, "key.pem"):  0o600,
		filepath.Join(dir, "cert.pem"): 0o600,
	} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode() != want {
			t.Errorf("mode of %s = %v, want %v", path, info.Mode(), want)
		}
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Errorf("directory has %d entries, want only cert.pem and key.pem", len(entries))
	}
}

func TestSelfSignedReuseAndRenewal(t *testing.T) {
	tests := []struct {
		name      string
		later     time.Duration
		wantReuse bool
	}{
		{"next start reuses the certificate", time.Hour, true},
		{"still valid for more than 30 days", validity - renewBefore - time.Hour, true},
		{"expires within 30 days", validity - renewBefore + time.Hour, false},
		{"already expired", validity + time.Hour, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			first, err := SelfSigned(dir, now)
			if err != nil {
				t.Fatal(err)
			}

			second, err := SelfSigned(dir, now.Add(tt.later))
			if err != nil {
				t.Fatalf("SelfSigned() error = %v", err)
			}

			reused := bytes.Equal(first.Certificate[0], second.Certificate[0])
			if reused != tt.wantReuse {
				t.Errorf("reused = %v, want %v", reused, tt.wantReuse)
			}
		})
	}
}

func TestSelfSignedCorruptKey(t *testing.T) {
	dir := t.TempDir()
	if _, err := SelfSigned(dir, now); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "key.pem"), []byte("not a key"), 0o600); err != nil {
		t.Fatal(err)
	}

	// A damaged pair is reported, never silently replaced.
	if _, err := SelfSigned(dir, now); err == nil {
		t.Fatal("SelfSigned() succeeded with a corrupt key")
	}
}

func TestSelfSignedMissingCertificateIsRegenerated(t *testing.T) {
	dir := t.TempDir()
	if _, err := SelfSigned(dir, now); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "cert.pem")); err != nil {
		t.Fatal(err)
	}

	if _, err := SelfSigned(dir, now); err != nil {
		t.Fatalf("SelfSigned() error = %v", err)
	}
}
