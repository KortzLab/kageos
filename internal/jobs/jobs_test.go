package jobs

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func wait(t *testing.T, m *Manager, id string) Info {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	info, err := m.Wait(ctx, id)
	if err != nil {
		t.Fatalf("Wait(%s) error = %v", id, err)
	}
	return info
}

func TestLifecycleAndOutput(t *testing.T) {
	var finished []Info
	m := NewManager(func(i Info) { finished = append(finished, i) })
	id := m.Start(Spec{Module: "packages", Action: "install", Target: "nginx", Title: "Install nginx"}, func(_ context.Context, out *Output) error {
		out.Line("Reading package lists")
		out.Line("Setting up nginx")
		return nil
	})
	info := wait(t, m, id)
	if info.State != Succeeded || info.LastLine != "Setting up nginx" || info.Started.IsZero() || info.Ended.IsZero() {
		t.Errorf("info = %+v", info)
	}
	_, out, next, dropped, err := m.Get(id, 0)
	if err != nil || string(out) != "Reading package lists\nSetting up nginx\n" || dropped {
		t.Fatalf("Get() = %q, %d, %v, %v", out, next, dropped, err)
	}
	if _, more, _, _, _ := m.Get(id, next); len(more) != 0 {
		t.Errorf("Get(next) = %q, want nothing new", more)
	}
	if len(finished) != 1 || finished[0].Spec().Target != "nginx" {
		t.Errorf("OnFinish got %+v", finished)
	}
}

func TestFailureAndCancel(t *testing.T) {
	m := NewManager(nil)
	failed := m.Start(Spec{Title: "Fail"}, func(context.Context, *Output) error { return errors.New("dpkg exited 100") })
	if info := wait(t, m, failed); info.State != Failed || info.Error != "dpkg exited 100" {
		t.Errorf("failed job = %+v", info)
	}

	started := make(chan struct{})
	long := m.Start(Spec{Title: "Long"}, func(ctx context.Context, _ *Output) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	})
	<-started
	if err := m.Cancel(long); err != nil {
		t.Fatal(err)
	}
	if info := wait(t, m, long); info.State != Cancelled {
		t.Errorf("cancelled job = %+v", info)
	}
	if err := m.Cancel("missing"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Cancel(missing) error = %v", err)
	}
}

func TestLockRunsOneAtATime(t *testing.T) {
	m := NewManager(nil)
	var running, most atomic.Int32
	var ids []string
	for range 4 {
		ids = append(ids, m.Start(Spec{Title: "Install", Lock: "packages"}, func(context.Context, *Output) error {
			n := running.Add(1)
			for {
				old := most.Load()
				if n <= old || most.CompareAndSwap(old, n) {
					break
				}
			}
			time.Sleep(30 * time.Millisecond)
			running.Add(-1)
			return nil
		}))
	}
	// A queued job can be cancelled before it starts.
	queued := m.Start(Spec{Title: "Queued", Lock: "packages"}, func(context.Context, *Output) error {
		t.Error("a cancelled queued job ran")
		return nil
	})
	_ = m.Cancel(queued)
	for _, id := range ids {
		wait(t, m, id)
	}
	if most.Load() != 1 {
		t.Errorf("%d jobs with the same lock ran at once", most.Load())
	}
	if info := wait(t, m, queued); info.State != Cancelled || !info.Started.IsZero() {
		t.Errorf("queued job = %+v", info)
	}
}

func TestOutputKeepsTheEnd(t *testing.T) {
	o := newOutput()
	line := strings.Repeat("x", 1023) + "\n"
	for range 2 * maxOutput / len(line) {
		_, _ = o.Write([]byte(line))
	}
	part, next, dropped := o.since(0)
	if !dropped || len(part) > maxOutput || next != int64(2*maxOutput) {
		t.Errorf("since(0) = %d bytes, next %d, dropped %v", len(part), next, dropped)
	}
	o.close()
	_, _ = o.Write([]byte("late"))
	if _, n, _ := o.since(next); n != next {
		t.Error("output written after the job ended was kept")
	}
}

func TestOldJobsAreForgotten(t *testing.T) {
	m := NewManager(nil)
	var last string
	for i := range keepFinished + 10 {
		last = m.Start(Spec{Title: fmt.Sprint(i)}, func(context.Context, *Output) error { return nil })
		wait(t, m, last)
	}
	m.Start(Spec{Title: "one more"}, func(context.Context, *Output) error { return nil })
	if n := len(m.List()); n > keepFinished+1 {
		t.Errorf("List() has %d jobs, want at most %d", n, keepFinished+1)
	}
	if got := m.List(); got[0].Title != "one more" {
		t.Errorf("List()[0] = %q, want the newest first", got[0].Title)
	}
}
