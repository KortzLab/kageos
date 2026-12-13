package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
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
	out.Reset()
	if code := c.run(context.Background(), []string{"help"}); code != 0 || !strings.Contains(out.String(), "setup-link") {
		t.Errorf("help: code %d, %q", code, out.String())
	}
	out.Reset()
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

func TestCommandFlags(t *testing.T) {
	tests := map[string][]string{
		"--update":                 {"update"},
		"-update":                  {"update"},
		"--help":                   {"help"},
		"-h":                       {"help"},
		"--version":                {"version"},
		"-config /x --update":      {"-config", "/x", "update"},
		"setup-link -host 1.2.3.4": {"setup-link", "-host", "1.2.3.4"},
		"uninstall -yes":           {"uninstall", "-yes"},
		"--reboot":                 {"--reboot"},
	}
	for in, want := range tests {
		if got := commandFlags(strings.Fields(in)); !slices.Equal(got, want) {
			t.Errorf("commandFlags(%q) = %q, want %q", in, got, want)
		}
	}

	var out, errOut bytes.Buffer
	c := cli{out: &out, err: &errOut}
	if code := c.run(context.Background(), []string{"--help"}); code != 0 || !strings.Contains(out.String(), "update") {
		t.Errorf("--help: code %d, %q", code, out.String())
	}
}

func TestFirewallRecord(t *testing.T) {
	r, ok := parseFirewallRecord([]byte("ufw 7443/tcp\n"))
	if !ok || !slices.Equal(r.closeCommands()[0], []string{"ufw", "delete", "allow", "7443/tcp"}) {
		t.Errorf("ufw record = %+v, %v", r, ok)
	}
	r, ok = parseFirewallRecord([]byte("firewalld 8443/tcp"))
	if !ok || len(r.closeCommands()) != 2 || r.closeCommands()[0][2] != "--remove-port=8443/tcp" {
		t.Errorf("firewalld record = %+v, %v", r, ok)
	}
	for _, bad := range []string{"", "ufw", "iptables 7443/tcp", "ufw 7443", "ufw 7443/tcp; rm -rf /", "ufw ../x/tcp"} {
		if _, ok := parseFirewallRecord([]byte(bad)); ok {
			t.Errorf("parseFirewallRecord(%q) accepted", bad)
		}
	}
}

func TestGroupKey(t *testing.T) {
	if got := groupKey("ABCDEFGHIJ"); got != "ABCD EFGH IJ" {
		t.Errorf("groupKey() = %q", got)
	}
}

func TestAccountCommands(t *testing.T) {
	dir := t.TempDir()
	if r := runKage(t, dir, "", "accounts"); r.code != 0 || !strings.Contains(r.out, "ACCOUNT") {
		t.Errorf("accounts = %+v", r)
	}
	if r := runKage(t, dir, "", "set-role", "nobody", "viewer"); r.code != 1 || !strings.Contains(r.err, `no panel account is called "nobody"`) {
		t.Errorf("set-role for a missing account = %+v", r)
	}
	if r := runKage(t, dir, "", "set-linux-user", "nobody"); r.code != 2 {
		t.Errorf("set-linux-user without a user = %+v", r)
	}
}
