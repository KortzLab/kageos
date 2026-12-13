// Package services lists systemd units and starts, stops, restarts,
// enables and disables them, over systemd's D-Bus interface rather than by
// running systemctl.
package services

import (
	"context"
	"errors"
	"regexp"
	"time"
)

// Unit is the state of one systemd unit.
type Unit struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// LoadState is "loaded", "not-found", "masked" and so on.
	LoadState string `json:"load_state"`
	// ActiveState is "active", "inactive", "failed", "activating" and so on.
	ActiveState string `json:"active_state"`
	SubState    string `json:"sub_state"`
	// FileState is "enabled", "disabled", "static" and so on; empty in lists.
	FileState string `json:"file_state"`
	MainPID   uint32 `json:"main_pid"`
	// Since is when the unit last entered its active state; zero if never.
	Since time.Time `json:"since"`
}

// Action is something done to a unit.
type Action string

// Actions.
const (
	Start   Action = "start"
	Stop    Action = "stop"
	Restart Action = "restart"
	Enable  Action = "enable"
	Disable Action = "disable"
)

// Actions lists them in the order the desktop offers them.
var Actions = []Action{Start, Stop, Restart, Enable, Disable}

// Destructive reports whether an action can take something away that
// people rely on, such as SSH, so it needs a recent confirmation.
func (a Action) Destructive() bool { return a == Stop || a == Disable }

// Manager reads and changes units.
type Manager interface {
	// List returns the service units systemd has loaded.
	List(ctx context.Context) ([]Unit, error)
	// Get returns one unit, including whether it is enabled.
	Get(ctx context.Context, name string) (Unit, error)
	// Do performs an action and returns once systemd reports its result.
	Do(ctx context.Context, name string, action Action) error
}

// Errors.
var (
	ErrNotFound = errors.New("no such unit")
	ErrInvalid  = errors.New("not a valid unit name")
	// ErrSelf refuses actions on KageOS's own service from the panel.
	ErrSelf = errors.New("KageOS cannot stop, restart or disable itself from the panel; use kage on the server")
)

// Self is the unit KageOS runs as.
const Self = "kaged.service"

var unitPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9:_.@\\-]{0,250}\.(service|socket|timer)$`)

// ValidName reports whether s names a service, socket or timer unit.
func ValidName(s string) bool { return unitPattern.MatchString(s) }

// Check validates a request before it reaches systemd.
func Check(name string, action Action) error {
	if !ValidName(name) {
		return ErrInvalid
	}
	switch action {
	case Start, Stop, Restart, Enable, Disable:
	default:
		return errors.New("unknown action " + string(action))
	}
	if name == Self && action != Start && action != Enable {
		return ErrSelf
	}
	return nil
}
