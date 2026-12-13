package services

import (
	"errors"
	"testing"
)

func TestCheck(t *testing.T) {
	for _, name := range []string{"nginx.service", "getty@tty1.service", "docker.socket", "fstrim.timer", "systemd-journald.service", `dev-disk-by\x2duuid.service`} {
		if err := Check(name, Restart); err != nil {
			t.Errorf("Check(%q) error = %v", name, err)
		}
	}
	for _, name := range []string{"", "nginx", "-nginx.service", "nginx.mount", "a b.service", "../x.service", "nginx.service\n"} {
		if err := Check(name, Start); !errors.Is(err, ErrInvalid) {
			t.Errorf("Check(%q) error = %v, want ErrInvalid", name, err)
		}
	}
	if err := Check("nginx.service", "reboot"); err == nil {
		t.Error("an unknown action was accepted")
	}
	for _, a := range []Action{Stop, Restart, Disable} {
		if err := Check(Self, a); !errors.Is(err, ErrSelf) {
			t.Errorf("Check(kaged, %s) error = %v, want ErrSelf", a, err)
		}
	}
	if err := Check(Self, Start); err != nil {
		t.Errorf("starting kaged was refused: %v", err)
	}
	if !Stop.Destructive() || !Disable.Destructive() || Restart.Destructive() || Start.Destructive() {
		t.Error("Destructive() is wrong")
	}
}
