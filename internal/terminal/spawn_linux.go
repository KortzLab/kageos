package terminal

import (
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"strconv"
	"syscall"

	"github.com/creack/pty"

	"github.com/KortzLab/kageos/internal/sysusers"
)

const (
	hangup = syscall.SIGHUP
	kill   = syscall.SIGKILL
)

const defaultPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

// spawn starts argv on a new pseudo-terminal as user u.
//
// The process gets the user's UID, primary group and supplementary groups,
// a new session with the terminal as its controlling terminal, the user's
// home directory, and an environment built from scratch so nothing from
// kaged leaks into it. When kaged does not run as root it cannot change
// identity, so it only starts shells as its own user.
func spawn(u sysusers.User, argv []string, cols, rows uint16) (*exec.Cmd, *os.File, error) {
	attrs := &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if euid := os.Geteuid(); euid == 0 {
		groups, err := groupIDs(u.Name)
		if err != nil {
			return nil, nil, err
		}
		attrs.Credential = &syscall.Credential{Uid: uint32(u.UID), Gid: uint32(u.GID), Groups: groups} //nolint:gosec // IDs come from /etc/passwd and fit in uint32
	} else if euid != u.UID {
		return nil, nil, fmt.Errorf("kaged runs as uid %d and cannot start a shell as %s", euid, u.Name)
	}

	cmd := &exec.Cmd{Path: argv[0], Args: argv[1:], Dir: u.Home}
	if info, err := os.Stat(u.Home); err != nil || !info.IsDir() {
		cmd.Dir = "/"
	}
	cmd.Env = []string{
		"HOME=" + u.Home,
		"USER=" + u.Name,
		"LOGNAME=" + u.Name,
		"SHELL=" + u.Shell,
		"PATH=" + defaultPath,
		"TERM=xterm-256color",
		"COLORTERM=truecolor",
		"LANG=C.UTF-8",
	}
	ptmx, err := pty.StartWithAttrs(cmd, &pty.Winsize{Cols: cols, Rows: rows}, attrs)
	if err != nil {
		return nil, nil, err
	}
	return cmd, ptmx, nil
}

func groupIDs(name string) ([]uint32, error) {
	u, err := user.Lookup(name)
	if err != nil {
		return nil, err
	}
	ids, err := u.GroupIds()
	if err != nil {
		return nil, fmt.Errorf("groups of %s: %w", name, err)
	}
	groups := make([]uint32, 0, len(ids))
	for _, id := range ids {
		gid, err := strconv.ParseUint(id, 10, 32)
		if err != nil {
			return nil, fmt.Errorf("group id %q of %s: %w", id, name, err)
		}
		groups = append(groups, uint32(gid))
	}
	return groups, nil
}

// signalGroup sends sig to the process group led by pid. Each shell leads
// its own session and group, so this reaches everything it started that
// stayed in the group.
func signalGroup(pid int, sig syscall.Signal) {
	_ = syscall.Kill(-pid, sig)
}
