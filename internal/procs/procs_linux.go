package procs

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/KortzLab/kageos/internal/sysusers"
)

// clockTicks is USER_HZ, the unit of CPU times in /proc. It is 100 on every
// Linux architecture KageOS supports.
const clockTicks = 100

// maxCommand bounds the command line kept per process, in bytes.
const maxCommand = 1024

// Lister reads the process list from /proc. CPU usage is measured between
// two calls, so one Lister should be kept and called repeatedly.
type Lister struct {
	proc string // normally /proc; tests use a fixture directory

	mu       sync.Mutex
	prevCPU  map[int]uint64 // total CPU ticks per PID at the previous call
	prevTime time.Time
}

// NewLister returns a Lister reading /proc.
func NewLister() *Lister {
	return &Lister{proc: "/proc"}
}

// List returns every process, ordered by PID.
func (l *Lister) List() ([]Process, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	boot, err := l.bootTime()
	if err != nil {
		return nil, err
	}
	memTotal, err := l.memTotal()
	if err != nil {
		return nil, err
	}
	users := userNames()
	entries, err := os.ReadDir(l.proc)
	if err != nil {
		return nil, err
	}

	now := time.Now()
	elapsed := now.Sub(l.prevTime).Seconds()
	cpu := make(map[int]uint64, len(entries))
	list := make([]Process, 0, len(entries))
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		p, ticks, err := l.read(pid, boot)
		if err != nil {
			// Processes exit while the list is being read; skip them.
			continue
		}
		cpu[pid] = ticks
		if prev, ok := l.prevCPU[pid]; ok && elapsed > 0 && ticks >= prev {
			p.CPU = float64(ticks-prev) / clockTicks / elapsed * 100
		}
		if memTotal > 0 {
			p.Memory = float64(p.RSS) / float64(memTotal) * 100
		}
		p.User = users[p.UID]
		if p.User == "" {
			p.User = strconv.Itoa(p.UID)
		}
		list = append(list, p)
	}
	l.prevCPU, l.prevTime = cpu, now
	slices.SortFunc(list, func(a, b Process) int { return a.PID - b.PID })
	return list, nil
}

func (l *Lister) read(pid int, boot time.Time) (Process, uint64, error) {
	dir := filepath.Join(l.proc, strconv.Itoa(pid))
	// Paths are built from an integer PID under the proc directory.
	stat, err := os.ReadFile(filepath.Join(dir, "stat")) //nolint:gosec // see above
	if err != nil {
		return Process{}, 0, err
	}
	p, ticks, err := parseStat(stat, boot)
	if err != nil {
		return Process{}, 0, fmt.Errorf("pid %d: %w", pid, err)
	}
	status, err := os.ReadFile(filepath.Join(dir, "status")) //nolint:gosec // integer PID under /proc
	if err != nil {
		return Process{}, 0, err
	}
	uids, err := parseUIDs(status)
	if err != nil {
		return Process{}, 0, fmt.Errorf("pid %d: %w", pid, err)
	}
	p.UID = uids[0]
	if cmdline, err := os.ReadFile(filepath.Join(dir, "cmdline")); err == nil && len(cmdline) > 0 { //nolint:gosec // integer PID under /proc
		p.Command = strings.TrimSpace(string(bytes.ReplaceAll(cmdline, []byte{0}, []byte{' '})))
		// Some programs pack megabytes into their arguments; the list only
		// needs enough to recognise them.
		if len(p.Command) > maxCommand {
			p.Command = strings.ToValidUTF8(p.Command[:maxCommand], "")
		}
	} else {
		// Kernel threads have no command line; ps shows them bracketed.
		p.Command = "[" + p.Name + "]"
	}
	return p, ticks, nil
}

// parseStat reads /proc/<pid>/stat. It returns the process and its total
// CPU time in clock ticks.
func parseStat(data []byte, boot time.Time) (Process, uint64, error) {
	// The command name is in parentheses and may itself contain spaces and
	// parentheses, so it ends at the last ')'.
	open := bytes.IndexByte(data, '(')
	closing := bytes.LastIndexByte(data, ')')
	if open < 0 || closing < open {
		return Process{}, 0, errors.New("malformed stat")
	}
	pid, err := strconv.Atoi(string(bytes.TrimSpace(data[:open])))
	if err != nil {
		return Process{}, 0, errors.New("malformed stat")
	}
	// fields[0] is field 3 of proc(5), the state.
	fields := strings.Fields(string(data[closing+1:]))
	if len(fields) < 22 {
		return Process{}, 0, errors.New("malformed stat")
	}
	num := func(i int) (int64, error) { return strconv.ParseInt(fields[i], 10, 64) }
	ppid, err1 := num(1)
	utime, err2 := num(11)
	stime, err3 := num(12)
	nice, err4 := num(16)
	start, err5 := num(19)
	rssPages, err6 := num(21)
	if err := errors.Join(err1, err2, err3, err4, err5, err6); err != nil {
		return Process{}, 0, fmt.Errorf("malformed stat: %w", err)
	}
	return Process{
		PID:     pid,
		PPID:    int(ppid),
		Name:    string(data[open+1 : closing]),
		State:   fields[0],
		RSS:     uint64(max(rssPages, 0)) * uint64(os.Getpagesize()), //nolint:gosec // page size is positive
		Nice:    int(nice),
		Started: boot.Add(time.Duration(start) * time.Second / clockTicks),
	}, uint64(max(utime+stime, 0)), nil
}

// parseUIDs reads the real, effective, saved and filesystem UIDs from
// /proc/<pid>/status.
func parseUIDs(status []byte) ([4]int, error) {
	for line := range strings.SplitSeq(string(status), "\n") {
		rest, ok := strings.CutPrefix(line, "Uid:")
		if !ok {
			continue
		}
		var uids [4]int
		fields := strings.Fields(rest)
		if len(fields) != 4 {
			break
		}
		for i, f := range fields {
			n, err := strconv.Atoi(f)
			if err != nil {
				return uids, errors.New("malformed Uid line")
			}
			uids[i] = n
		}
		return uids, nil
	}
	return [4]int{}, errors.New("no Uid line")
}

func (l *Lister) bootTime() (time.Time, error) {
	data, err := os.ReadFile(filepath.Join(l.proc, "stat"))
	if err != nil {
		return time.Time{}, err
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if rest, ok := strings.CutPrefix(line, "btime "); ok {
			secs, err := strconv.ParseInt(strings.TrimSpace(rest), 10, 64)
			if err != nil {
				return time.Time{}, err
			}
			return time.Unix(secs, 0), nil
		}
	}
	return time.Time{}, errors.New("no btime in /proc/stat")
}

func (l *Lister) memTotal() (uint64, error) {
	data, err := os.ReadFile(filepath.Join(l.proc, "meminfo"))
	if err != nil {
		return 0, err
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if rest, ok := strings.CutPrefix(line, "MemTotal:"); ok {
			kb, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimSpace(rest), " kB"), 10, 64)
			return kb * 1024, err
		}
	}
	return 0, errors.New("no MemTotal in /proc/meminfo")
}

func userNames() map[int]string {
	users, err := sysusers.All()
	if err != nil {
		return nil
	}
	names := make(map[int]string, len(users))
	for _, u := range users {
		names[u.UID] = u.Name
	}
	return names
}

var signalNumbers = map[string]unix.Signal{"TERM": unix.SIGTERM, "KILL": unix.SIGKILL, "HUP": unix.SIGHUP}

// Signal sends a signal by name to a process on behalf of actorUID.
//
// The process is opened as a pidfd before its owner is checked and the
// signal is sent through that pidfd, so a PID reused in between makes the
// signal fail instead of reaching an unrelated process.
func Signal(pid int, name string, actorUID int) error {
	sig, ok := signalNumbers[name]
	if !ok {
		return fmt.Errorf("unknown signal %q", name)
	}
	if err := protect(pid); err != nil {
		return err
	}
	fd, err := unix.PidfdOpen(pid, 0)
	if err != nil {
		return notFound(err)
	}
	defer unix.Close(fd) //nolint:errcheck // a pidfd holds nothing to flush
	uids, err := readUIDs(pid)
	if err != nil {
		return notFound(err)
	}
	if !permitted(actorUID, uids[0], uids[2]) {
		return ErrNotPermitted
	}
	return notFound(unix.PidfdSendSignal(fd, sig, nil, 0))
}

// SetNice changes a process's niceness on behalf of actorUID. Like Linux,
// it lets users other than root only lower the priority of their own
// processes, never raise it.
func SetNice(pid, nice, actorUID int) error {
	if nice < -20 || nice > 19 {
		return fmt.Errorf("niceness %d is outside -20 to 19", nice)
	}
	if err := protect(pid); err != nil {
		return err
	}
	if actorUID != 0 {
		uids, err := readUIDs(pid)
		if err != nil {
			return notFound(err)
		}
		// setpriority(2) has no pidfd form; between this check and the
		// call the PID could be reused, which at worst lowers the priority
		// of another of the user's processes.
		current, err := unix.Getpriority(unix.PRIO_PROCESS, pid)
		if err != nil {
			return notFound(err)
		}
		// getpriority returns 20 - nice to avoid negative values.
		if !permitted(actorUID, uids[0], uids[1]) || nice < 20-current {
			return ErrNotPermitted
		}
	}
	return notFound(unix.Setpriority(unix.PRIO_PROCESS, pid, nice))
}

func protect(pid int) error {
	if pid <= 1 || pid == os.Getpid() {
		return ErrProtected
	}
	return nil
}

func readUIDs(pid int) ([4]int, error) {
	status, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "status"))
	if err != nil {
		return [4]int{}, err
	}
	return parseUIDs(status)
}

// notFound maps system errors to the package's errors: a process that has
// gone, and the kernel refusing the operation.
func notFound(err error) error {
	switch {
	case errors.Is(err, unix.ESRCH) || errors.Is(err, os.ErrNotExist):
		return ErrNotFound
	case errors.Is(err, unix.EPERM):
		return ErrNotPermitted
	}
	return err
}
