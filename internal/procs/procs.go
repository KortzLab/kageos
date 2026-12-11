// Package procs lists processes and sends them signals, within the limits
// Linux would apply to the panel account's mapped user.
package procs

import (
	"errors"
	"time"
)

// Process is one entry of the process list.
type Process struct {
	PID     int    `json:"pid"`
	PPID    int    `json:"ppid"`
	UID     int    `json:"uid"`
	User    string `json:"user"`
	Name    string `json:"name"`
	Command string `json:"command"`
	// State is the one-letter state from /proc, such as R, S or Z.
	State string `json:"state"`
	// CPU is the share of one core used since the previous list, in
	// percent; a busy multi-threaded process can exceed 100.
	CPU float64 `json:"cpu"`
	// RSS is resident memory in bytes, and Memory that as a percentage of
	// physical memory.
	RSS     uint64    `json:"rss"`
	Memory  float64   `json:"memory"`
	Nice    int       `json:"nice"`
	Started time.Time `json:"started"`
}

var (
	// ErrNotFound means no process has that PID.
	ErrNotFound = errors.New("no such process")
	// ErrNotPermitted means the mapped user may not do this to the process.
	ErrNotPermitted = errors.New("not permitted")
	// ErrProtected means the process is PID 1 or kaged itself, which the
	// panel never signals.
	ErrProtected = errors.New("this process cannot be changed from the panel")
)

// Signals are the signal names accepted from the API.
var Signals = []string{"TERM", "KILL", "HUP"}

// permitted reports whether a user may act on a process owned by the given
// real and saved user IDs, as kill(2) decides it: root may act on anything,
// other users on processes they own.
func permitted(actorUID int, owners ...int) bool {
	if actorUID == 0 {
		return true
	}
	for _, uid := range owners {
		if uid == actorUID {
			return true
		}
	}
	return false
}
