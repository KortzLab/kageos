package services

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-systemd/v22/dbus"
)

// Systemd talks to the system's systemd. The connection is opened on first
// use and opened again after systemd restarts.
type Systemd struct {
	mu   sync.Mutex
	conn *dbus.Conn
}

// NewSystemd returns a Manager for the system's systemd.
func NewSystemd() *Systemd { return &Systemd{} }

func (s *Systemd) connect(ctx context.Context) (*dbus.Conn, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn != nil && s.conn.Connected() {
		return s.conn, nil
	}
	conn, err := dbus.NewSystemConnectionContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("connect to systemd: %w", err)
	}
	s.conn = conn
	return conn, nil
}

// List returns the loaded service units, sorted by name.
func (s *Systemd) List(ctx context.Context) ([]Unit, error) {
	conn, err := s.connect(ctx)
	if err != nil {
		return nil, err
	}
	statuses, err := conn.ListUnitsByPatternsContext(ctx, nil, []string{"*.service"})
	if err != nil {
		return nil, err
	}
	units := make([]Unit, 0, len(statuses))
	for _, u := range statuses {
		units = append(units, Unit{
			Name: u.Name, Description: u.Description, LoadState: u.LoadState,
			ActiveState: u.ActiveState, SubState: u.SubState,
		})
	}
	slices.SortFunc(units, func(a, b Unit) int { return strings.Compare(a.Name, b.Name) })
	return units, nil
}

// Get returns one unit with its enablement, main process and since when it
// has been active.
func (s *Systemd) Get(ctx context.Context, name string) (Unit, error) {
	if !ValidName(name) {
		return Unit{}, ErrInvalid
	}
	conn, err := s.connect(ctx)
	if err != nil {
		return Unit{}, err
	}
	props, err := conn.GetUnitPropertiesContext(ctx, name)
	if err != nil {
		return Unit{}, err
	}
	u := Unit{
		Name:        name,
		Description: str(props["Description"]),
		LoadState:   str(props["LoadState"]),
		ActiveState: str(props["ActiveState"]),
		SubState:    str(props["SubState"]),
		FileState:   str(props["UnitFileState"]),
	}
	if u.LoadState == "not-found" {
		return Unit{}, ErrNotFound
	}
	if p, err := conn.GetServicePropertyContext(ctx, name, "MainPID"); err == nil {
		if pid, ok := p.Value.Value().(uint32); ok {
			u.MainPID = pid
		}
	}
	if usec, ok := props["ActiveEnterTimestamp"].(uint64); ok && usec > 0 {
		u.Since = time.UnixMicro(int64(usec)) //nolint:gosec // microseconds since 1970 fit in an int64
	}
	return u, nil
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

// Do performs an action. Start, stop and restart wait for systemd's job to
// finish and fail unless it reports "done". Enable and disable change the
// unit's links and reload systemd, as systemctl does.
func (s *Systemd) Do(ctx context.Context, name string, action Action) error {
	if err := Check(name, action); err != nil {
		return err
	}
	conn, err := s.connect(ctx)
	if err != nil {
		return err
	}
	switch action {
	case Enable:
		if _, _, err := conn.EnableUnitFilesContext(ctx, []string{name}, false, false); err != nil {
			return err
		}
		return conn.ReloadContext(ctx)
	case Disable:
		if _, err := conn.DisableUnitFilesContext(ctx, []string{name}, false); err != nil {
			return err
		}
		return conn.ReloadContext(ctx)
	}

	start := map[Action]func(context.Context, string, string, chan<- string) (int, error){
		Start: conn.StartUnitContext, Stop: conn.StopUnitContext, Restart: conn.RestartUnitContext,
	}[action]
	result := make(chan string, 1)
	if _, err := start(ctx, name, "replace", result); err != nil {
		return err
	}
	select {
	case r := <-result:
		if r != "done" {
			return jobError(name, action, r)
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// jobError explains a systemd job result other than "done".
func jobError(name string, action Action, result string) error {
	reasons := map[string]string{
		"failed":     "failed; see its log",
		"timeout":    "timed out",
		"canceled":   "was cancelled",
		"dependency": "failed because a unit it depends on failed",
		"skipped":    "was skipped",
	}
	reason, ok := reasons[result]
	if !ok {
		reason = "ended with " + result
	}
	return errors.New(string(action) + " " + name + " " + reason)
}
