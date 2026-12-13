package packages

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// TestDistro installs and removes a real package with this system's
// package manager. It changes the system, so it runs only where
// KAGEOS_DISTRO_TEST is set: in throwaway containers started by
// scripts/test-distros.sh.
func TestDistro(t *testing.T) {
	if os.Getenv("KAGEOS_DISTRO_TEST") == "" {
		t.Skip("changes the system; run through scripts/test-distros.sh")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	m, err := Detect()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("package manager: %s", m.Name())
	if v, err := m.Installed(ctx, "tree"); err != nil || v != "" {
		t.Fatalf("tree is installed before the test: %q, %v", v, err)
	}
	var out strings.Builder
	if err := m.Install(ctx, []string{"tree"}, &out); err != nil {
		t.Fatalf("Install() error = %v\n%s", err, out.String())
	}
	v, err := m.Installed(ctx, "tree")
	if err != nil || v == "" {
		t.Fatalf("Installed() after install = %q, %v", v, err)
	}
	t.Logf("installed tree %s", v)
	if err := m.Remove(ctx, []string{"tree"}, &out); err != nil {
		t.Fatalf("Remove() error = %v", err)
	}
	if v, _ := m.Installed(ctx, "tree"); v != "" {
		t.Errorf("Installed() after remove = %q", v)
	}
	if err := m.Install(ctx, []string{"kageos-no-such-package"}, &out); err == nil {
		t.Error("installing a missing package succeeded")
	} else {
		t.Logf("missing package: %v", err)
	}
}
