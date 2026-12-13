package services

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

// TestSystemd drives the real systemd: it installs a throwaway unit and
// starts, stops, enables and disables it. It changes the system, so it
// runs only where KAGEOS_DISTRO_TEST is set: in a container started by
// scripts/test-distros.sh.
func TestSystemd(t *testing.T) {
	if os.Getenv("KAGEOS_DISTRO_TEST") == "" {
		t.Skip("changes the system; run through scripts/test-distros.sh")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	const name = "kageos-test.service"
	unit := "[Unit]\nDescription=KageOS test unit\n[Service]\nExecStart=/bin/sleep infinity\n[Install]\nWantedBy=multi-user.target\n"
	if err := os.WriteFile("/etc/systemd/system/"+name, []byte(unit), 0o644); err != nil { //nolint:gosec // a unit file is world-readable
		t.Fatal(err)
	}
	s := NewSystemd()
	conn, err := s.connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.ReloadContext(ctx); err != nil {
		t.Fatal(err)
	}

	step := func(action Action, active, file string) {
		t.Helper()
		if err := s.Do(ctx, name, action); err != nil {
			t.Fatalf("%s: %v", action, err)
		}
		u, err := s.Get(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		if (active != "" && u.ActiveState != active) || (file != "" && u.FileState != file) {
			t.Errorf("after %s: %+v, want %s and %s", action, u, active, file)
		}
		t.Logf("%s: %s (%s), %s, pid %d", action, u.ActiveState, u.SubState, u.FileState, u.MainPID)
	}
	step(Start, "active", "disabled")
	if u, _ := s.Get(ctx, name); u.MainPID == 0 || u.Since.IsZero() || u.Description != "KageOS test unit" {
		t.Errorf("running unit = %+v", u)
	}
	step(Restart, "active", "")
	step(Stop, "inactive", "")
	step(Enable, "", "enabled")
	step(Disable, "", "disabled")

	list, err := s.List(ctx)
	if err != nil || len(list) == 0 {
		t.Fatalf("List() = %d units, %v", len(list), err)
	}
	if _, err := s.Get(ctx, "kageos-missing.service"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get(missing) error = %v", err)
	}

	// A unit that fails to start reports it.
	broken := "[Service]\nExecStart=/bin/false\n"
	if err := os.WriteFile("/etc/systemd/system/kageos-broken.service", []byte(broken), 0o644); err != nil { //nolint:gosec // as above
		t.Fatal(err)
	}
	_ = conn.ReloadContext(ctx)
	if err := s.Do(ctx, "kageos-broken.service", Start); err != nil {
		t.Logf("broken unit: %v", err)
	}
}
