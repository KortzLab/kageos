package procs

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"
)

var boot = time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)

func TestParseStat(t *testing.T) {
	// The command name contains a space and a closing parenthesis.
	stat := "4242 (my (odd) name) S 1 4242 4242 0 -1 4194560 100 0 0 0 250 150 0 0 20 5 1 0 12000 1000000 300 18446744073709551615\n"
	p, ticks, err := parseStat([]byte(stat), boot)
	if err != nil {
		t.Fatal(err)
	}
	if p.PID != 4242 || p.PPID != 1 || p.Name != "my (odd) name" || p.State != "S" || p.Nice != 5 {
		t.Errorf("parseStat() = %+v", p)
	}
	if ticks != 400 {
		t.Errorf("ticks = %d, want 400", ticks)
	}
	if want := boot.Add(120 * time.Second); !p.Started.Equal(want) {
		t.Errorf("Started = %v, want %v", p.Started, want)
	}
	if want := 300 * uint64(os.Getpagesize()); p.RSS != want { //nolint:gosec // page size is positive
		t.Errorf("RSS = %d, want %d", p.RSS, want)
	}
}

func TestParseStatRejectsMalformed(t *testing.T) {
	for _, stat := range []string{"", "1 no parens S 1", "1 (x) S 1 2 3", "x (sh) S 1 1 1 0 -1 0 0 0 0 0 1 1 0 0 20 0 1 0 1 1 1"} {
		if _, _, err := parseStat([]byte(stat), boot); err == nil {
			t.Errorf("parseStat(%q) succeeded", stat)
		}
	}
}

func TestParseUIDs(t *testing.T) {
	uids, err := parseUIDs([]byte("Name:\tsh\nUid:\t1000\t1001\t1002\t1003\nGid:\t1000\t1000\t1000\t1000\n"))
	if err != nil || uids != [4]int{1000, 1001, 1002, 1003} {
		t.Errorf("parseUIDs() = %v, %v", uids, err)
	}
	if _, err := parseUIDs([]byte("Name:\tsh\n")); err == nil {
		t.Error("parseUIDs() without a Uid line succeeded")
	}
}

func TestPermitted(t *testing.T) {
	tests := []struct {
		actor  int
		owners []int
		want   bool
	}{
		{0, []int{1000, 1000}, true},
		{1000, []int{1000, 1000}, true},
		{1000, []int{0, 1000}, true}, // saved UID, as after setuid
		{1000, []int{1001, 1001}, false},
		{1000, []int{0, 0}, false},
	}
	for _, tt := range tests {
		if got := permitted(tt.actor, tt.owners...); got != tt.want {
			t.Errorf("permitted(%d, %v) = %v, want %v", tt.actor, tt.owners, got, tt.want)
		}
	}
}

func TestList(t *testing.T) {
	l := NewLister()
	if _, err := l.List(); err != nil {
		t.Fatal(err)
	}
	list, err := l.List()
	if err != nil {
		t.Fatal(err)
	}
	var self *Process
	for i := range list {
		if list[i].PID == os.Getpid() {
			self = &list[i]
		}
	}
	if self == nil {
		t.Fatal("the test process is not in the list")
	}
	if self.UID != os.Getuid() || self.User == "" || self.Command == "" || self.RSS == 0 || self.Memory <= 0 {
		t.Errorf("own entry = %+v", self)
	}
	if time.Since(self.Started) < 0 || time.Since(self.Started) > time.Hour {
		t.Errorf("Started = %v, not within the last hour", self.Started)
	}
}

func startSleep(t *testing.T, cred *syscall.Credential) *exec.Cmd {
	t.Helper()
	cmd := exec.Command("sleep", "600")
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: cred}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	return cmd
}

func exitedBy(t *testing.T, cmd *exec.Cmd, sig syscall.Signal) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			t.Fatalf("process ended with %v, want it killed by a signal", err)
		}
		if status, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); !ok || status.Signal() != sig {
			t.Errorf("process ended with %v, want signal %v", cmd.ProcessState, sig)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("process did not exit")
	}
}

func TestSignalOwnProcess(t *testing.T) {
	cmd := startSleep(t, nil)
	if err := Signal(cmd.Process.Pid, "TERM", os.Getuid()); err != nil {
		t.Fatalf("Signal() error = %v", err)
	}
	exitedBy(t, cmd, syscall.SIGTERM)
}

func TestSignalRefusals(t *testing.T) {
	tests := []struct {
		name string
		pid  int
		sig  string
		want error
	}{
		{"init", 1, "KILL", ErrProtected},
		{"kaged itself", os.Getpid(), "TERM", ErrProtected},
		{"no such process", 1 << 22, "TERM", ErrNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := Signal(tt.pid, tt.sig, 0); !errors.Is(err, tt.want) {
				t.Errorf("Signal() error = %v, want %v", err, tt.want)
			}
		})
	}
	if err := Signal(os.Getppid(), "STOP", 0); err == nil {
		t.Error("Signal() accepted a signal that is not allowed")
	}
}

func TestOtherUsersProcessesAreRefused(t *testing.T) {
	if os.Getuid() != 0 {
		t.Skip("needs root to start a process as another user; runs in the dev container")
	}
	// A process of nobody, signalled on behalf of a different user.
	cmd := startSleep(t, &syscall.Credential{Uid: 65534, Gid: 65534})
	if err := Signal(cmd.Process.Pid, "KILL", 1000); !errors.Is(err, ErrNotPermitted) {
		t.Errorf("Signal() as another user error = %v, want ErrNotPermitted", err)
	}
	if err := SetNice(cmd.Process.Pid, 10, 1000); !errors.Is(err, ErrNotPermitted) {
		t.Errorf("SetNice() as another user error = %v, want ErrNotPermitted", err)
	}
	// Its owner may lower its priority but not raise it.
	if err := SetNice(cmd.Process.Pid, 10, 65534); err != nil {
		t.Errorf("SetNice(10) as owner error = %v", err)
	}
	if err := SetNice(cmd.Process.Pid, 5, 65534); !errors.Is(err, ErrNotPermitted) {
		t.Errorf("SetNice(5) as owner after 10 error = %v, want ErrNotPermitted", err)
	}
	if err := SetNice(cmd.Process.Pid, -5, 0); err != nil {
		t.Errorf("SetNice(-5) as root error = %v", err)
	}
	if nice := niceOf(t, cmd.Process.Pid); nice != -5 {
		t.Errorf("niceness = %d, want -5", nice)
	}
	if err := Signal(cmd.Process.Pid, "KILL", 65534); err != nil {
		t.Errorf("Signal() as owner error = %v", err)
	}
	exitedBy(t, cmd, syscall.SIGKILL)
}

func niceOf(t *testing.T, pid int) int {
	t.Helper()
	stat, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		t.Fatal(err)
	}
	p, _, err := parseStat(stat, boot)
	if err != nil {
		t.Fatal(err)
	}
	return p.Nice
}

func TestSetNiceRange(t *testing.T) {
	for _, n := range []int{-21, 20} {
		if err := SetNice(os.Getppid(), n, 0); err == nil {
			t.Errorf("SetNice(%d) succeeded", n)
		}
	}
}
