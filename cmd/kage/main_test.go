package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

type result struct {
	code     int
	out, err string
}

// runKage runs a command against a fresh data directory.
func runKage(t *testing.T, dataDir, stdin string, args ...string) result {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("kage's account commands need root; runs in the dev container")
	}
	t.Setenv("KAGEOS_DATA_DIR", dataDir)
	var out, errOut bytes.Buffer
	c := cli{in: strings.NewReader(stdin), out: &out, err: &errOut}
	config := filepath.Join(dataDir, "missing.toml")
	code := c.run(context.Background(), append([]string{"-config", config}, args...))
	return result{code, out.String(), errOut.String()}
}

func TestUsage(t *testing.T) {
	var out, errOut bytes.Buffer
	c := cli{out: &out, err: &errOut}
	if code := c.run(context.Background(), nil); code != 2 || !strings.Contains(errOut.String(), "usage: kage") {
		t.Errorf("no command: code %d, %q", code, errOut.String())
	}
	if code := c.run(context.Background(), []string{"reboot"}); code != 2 {
		t.Errorf("unknown command: code %d", code)
	}
	if code := c.run(context.Background(), []string{"version"}); code != 0 || !strings.HasPrefix(out.String(), "kage ") {
		t.Errorf("version: code %d, %q", code, out.String())
	}
}

func TestSetupLink(t *testing.T) {
	dir := t.TempDir()
	r := runKage(t, dir, "", "setup-link", "-host", "vps.example.org")
	if r.code != 0 || !regexp.MustCompile(`^https://vps\.example\.org:7443/setup#[A-Za-z0-9_-]{43}\n$`).MatchString(r.out) {
		t.Fatalf("setup-link = %d %q %q", r.code, r.out, r.err)
	}
	again := runKage(t, dir, "", "setup-link", "-host", "vps.example.org")
	if again.out == r.out {
		t.Error("a second setup link reused the first token")
	}
}

func TestResetCommands(t *testing.T) {
	dir := t.TempDir()
	if r := runKage(t, dir, "a long new password\n", "reset-password", "admin"); r.code != 1 || !strings.Contains(r.err, `no panel account is called "admin"`) {
		t.Errorf("reset-password for a missing account = %+v", r)
	}
	if r := runKage(t, dir, "", "reset-2fa", "admin"); r.code != 1 {
		t.Errorf("reset-2fa for a missing account = %+v", r)
	}
	if r := runKage(t, dir, "", "reset-password"); r.code != 2 {
		t.Errorf("reset-password without a user = %+v", r)
	}
}

func TestUninstallAsksFirst(t *testing.T) {
	r := runKage(t, t.TempDir(), "no\n", "uninstall")
	if r.code != 1 || !strings.Contains(r.out, "Everything set up through KageOS") || !strings.Contains(r.err, "nothing was removed") {
		t.Errorf("uninstall without confirmation = %+v", r)
	}
}

func TestGroupKey(t *testing.T) {
	if got := groupKey("ABCDEFGHIJ"); got != "ABCD EFGH IJ" {
		t.Errorf("groupKey() = %q", got)
	}
}
