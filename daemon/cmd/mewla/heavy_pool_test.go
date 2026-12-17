//go:build linux || darwin

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeRoom is the machine as a test sets it: memory available and pressure lines.
type fakeRoom struct {
	mu sync.Mutex
	m  heavyMachine
}

func (f *fakeRoom) set(availGiB float64, busy ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.m = heavyMachine{TotalBytes: 32 << 30, AvailBytes: uint64(availGiB * (1 << 30)), Known: true, Busy: busy, Load: "CPU pressure 0.2%"}
}

func (f *fakeRoom) read() heavyMachine {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.m
}

// heavyTestRoom isolates a test from the real daemon, home and pool, and
// shortens the settle and poll times.
func heavyTestRoom(t *testing.T) (heavyPool, *fakeRoom) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("MEWLA_STATE_DIR", t.TempDir())
	room := &fakeRoom{}
	room.set(20)
	oldSettle, oldPoll, oldProbe, oldConsumers := heavySettle, heavyPoll, heavyProbe, heavyConsumers
	heavySettle, heavyPoll, heavyProbe, heavyConsumers = 100*time.Millisecond, 20*time.Millisecond, room.read, func() []string { return nil }
	t.Cleanup(func() {
		heavySettle, heavyPoll, heavyProbe, heavyConsumers = oldSettle, oldPoll, oldProbe, oldConsumers
	})
	return heavyPool{dir: t.TempDir()}, room
}

func heavyStatusOf(t *testing.T, pool heavyPool) string {
	t.Helper()
	var out bytes.Buffer
	if err := heavyStatus(pool, &out); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func heavyWaitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

// Two light jobs run at the same time: each waits for the other's file, which
// only happens if both are running.
func TestHeavyLightJobsRunTogether(t *testing.T) {
	pool, _ := heavyTestRoom(t)
	dir := t.TempDir()
	script := func(mine, theirs string) []string {
		return []string{"sh", "-c", `touch "$1/$2"; i=0; while [ ! -f "$1/$3" ] && [ $i -lt 200 ]; do sleep 0.05; i=$((i+1)); done; [ -f "$1/$3" ]`, "sh", dir, mine, theirs}
	}
	codes := make(chan int, 2)
	for _, argv := range [][]string{script("a", "b"), script("b", "a")} {
		go func(argv []string) {
			code, err := heavyRunPool(pool, 8, time.Minute, argv, &bytes.Buffer{})
			if err != nil {
				t.Error(err)
			}
			codes <- code
		}(argv)
	}
	for range 2 {
		if code := <-codes; code != 0 {
			t.Fatalf("a job exited %d: the two did not run at once", code)
		}
	}
	if left := pool.list(); len(left) != 0 {
		t.Fatalf("jobs left registered: %+v", left)
	}
}

// A job waits while memory or pressure leave no room, says why in status,
// and starts once the room clears.
func TestHeavyJobWaitsForRoom(t *testing.T) {
	for _, tc := range []struct {
		name string
		set  func(*fakeRoom)
		want string
	}{
		{"memory", func(r *fakeRoom) { r.set(3) }, "memory 3.0 GiB free, needs 8"},
		{"pressure", func(r *fakeRoom) { r.set(20, "CPU pressure 31% (over 20)") }, "CPU pressure 31% (over 20)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pool, room := heavyTestRoom(t)
			tc.set(room)
			marker := filepath.Join(t.TempDir(), "ran")
			var stderr bytes.Buffer
			done := make(chan int, 1)
			go func() {
				code, err := heavyRunPool(pool, 8, time.Minute, []string{"touch", marker}, &stderr)
				if err != nil {
					t.Error(err)
				}
				done <- code
			}()
			var status string
			heavyWaitFor(t, "a waiting job in status", func() bool {
				status = heavyStatusOf(t, pool)
				return strings.Contains(status, "0 running, 1 waiting") && strings.Contains(status, tc.want)
			})
			if _, err := os.Stat(marker); err == nil {
				t.Fatal("the job ran without room")
			}
			if !strings.Contains(status, "waiting:") || !strings.Contains(status, "(touch ") {
				t.Fatalf("status does not name the waiting job:\n%s", status)
			}
			room.set(20)
			if code := <-done; code != 0 {
				t.Fatalf("exit %d\n%s", code, stderr.String())
			}
			if _, err := os.Stat(marker); err != nil {
				t.Fatal("the job did not run once the room cleared")
			}
			if !strings.Contains(stderr.String(), "Waiting up to 1m0s for room: "+tc.want) || !strings.Contains(stderr.String(), "Room found") {
				t.Fatalf("the waiting job said:\n%s", stderr.String())
			}
		})
	}
}

// -wait 0 does not wait: it is refused with the reason and the busy exit code.
func TestHeavyNoWaitIsRefused(t *testing.T) {
	pool, room := heavyTestRoom(t)
	room.set(3)
	var stderr bytes.Buffer
	code, err := heavyRunPool(pool, 8, 0, []string{"true"}, &stderr)
	if err != nil || code != heavyBusyExit {
		t.Fatalf("code %d, err %v", code, err)
	}
	if !strings.Contains(stderr.String(), "memory 3.0 GiB free, needs 8") {
		t.Fatalf("said %q", stderr.String())
	}
	if left := pool.list(); len(left) != 0 {
		t.Fatalf("a refused job stayed registered: %+v", left)
	}
}

// A start leaves the settle time before the next one, and a waiting job is
// served in the order it came.
func TestHeavyAdmissionSettlesAndKeepsOrder(t *testing.T) {
	pool, room := heavyTestRoom(t)
	enqueue := func(command string) *heavyJob {
		job, err := pool.enqueue(heavyEntry{PID: os.Getpid(), State: "waiting", Command: command, NeedGiB: 8, EnqueuedAt: time.Now()})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(job.leave)
		time.Sleep(2 * time.Millisecond)
		return job
	}
	first, second := enqueue("first"), enqueue("second")
	room.set(3)
	for _, job := range []*heavyJob{first, second} {
		if why, _ := pool.admit(job, time.Now()); !strings.Contains(why, "memory 3.0 GiB free, needs 8") {
			t.Fatalf("%s: %q", job.entry.Command, why)
		}
	}
	first.entry.Reason = "memory 3.0 GiB free, needs 8"
	_ = first.save()
	// Room for first: it would start now, so second waits its turn.
	room.set(20)
	if why, _ := pool.admit(second, time.Now()); !strings.Contains(why, "behind pid") || !strings.Contains(why, "first") {
		t.Fatalf("second should wait its turn: %q", why)
	}
	if why, err := pool.admit(first, time.Now()); err != nil || why != "" {
		t.Fatalf("first with room: %q %v", why, err)
	}
	if why, _ := pool.admit(second, time.Now()); !strings.Contains(why, "just started") {
		t.Fatalf("second should settle: %q", why)
	}
	time.Sleep(heavySettle + 20*time.Millisecond)
	if why, err := pool.admit(second, time.Now()); err != nil || why != "" {
		t.Fatalf("second after the settle: %q %v", why, err)
	}
}

// A big job that does not fit never holds back a small one that does.
func TestHeavySmallJobPassesBigWaiter(t *testing.T) {
	pool, room := heavyTestRoom(t)
	room.set(5)
	big, err := pool.enqueue(heavyEntry{PID: os.Getpid(), State: "waiting", Command: "big", NeedGiB: 8, EnqueuedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	defer big.leave()
	time.Sleep(2 * time.Millisecond)
	small, err := pool.enqueue(heavyEntry{PID: os.Getpid(), State: "waiting", Command: "small", NeedGiB: 3, EnqueuedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	defer small.leave()
	if why, _ := pool.admit(big, time.Now()); !strings.Contains(why, "memory 5.0 GiB free, needs 8") {
		t.Fatalf("big: %q", why)
	}
	if why, err := pool.admit(small, time.Now()); err != nil || why != "" {
		t.Fatalf("small was held back: %q %v", why, err)
	}
}

// Status lists a running job with who it is and what it uses now.
func TestHeavyStatusListsRunningJob(t *testing.T) {
	pool, _ := heavyTestRoom(t)
	if got := heavyStatusOf(t, pool); !strings.HasPrefix(got, "free") {
		t.Fatalf("empty pool: %q", got)
	}
	done := make(chan int, 1)
	go func() {
		code, _ := heavyRunPool(pool, 8, time.Minute, []string{"sleep", "3"}, &bytes.Buffer{})
		done <- code
	}()
	var status string
	heavyWaitFor(t, "a running job in status", func() bool {
		status = heavyStatusOf(t, pool)
		return strings.Contains(status, "1 running, 0 waiting")
	})
	for _, want := range []string{"memory 20.0 of 32.0 GiB available", "running:", "sleep 3", ", since ", "cpu ", " GiB"} {
		if !strings.Contains(status, want) {
			t.Fatalf("status lacks %q:\n%s", want, status)
		}
	}
	for _, job := range pool.list() {
		if job.entry.ChildPID == 0 {
			t.Fatalf("the running job has no child pid: %+v", job.entry)
		}
	}
}

// A job that died leaves a file nobody holds; the next listing removes it.
func TestHeavyDeadJobIsPruned(t *testing.T) {
	pool, _ := heavyTestRoom(t)
	if err := os.MkdirAll(pool.jobsDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	dead := filepath.Join(pool.jobsDir(), "00000000000000000001-1.job")
	if err := os.WriteFile(dead, []byte(`{"pid":1,"state":"running","command":"gone"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if jobs := pool.list(); len(jobs) != 0 {
		t.Fatalf("a dead job listed: %+v", jobs)
	}
	if _, err := os.Stat(dead); err == nil {
		t.Fatal("the dead job's file stayed")
	}
}

func TestHeavyWaitReason(t *testing.T) {
	gb := func(v uint64) uint64 { return v << 30 }
	for _, tc := range []struct {
		name string
		m    heavyMachine
		need float64
		want string
	}{
		{"room", heavyMachine{TotalBytes: gb(32), AvailBytes: gb(12), Known: true}, 8, ""},
		{"short of memory", heavyMachine{TotalBytes: gb(32), AvailBytes: gb(3), Known: true}, 8, "memory 3.0 GiB free, needs 8"},
		{"a small machine still runs one job", heavyMachine{TotalBytes: gb(8), AvailBytes: gb(5), Known: true}, 8, ""},
		{"a small machine is held to half its RAM", heavyMachine{TotalBytes: gb(8), AvailBytes: gb(3), Known: true}, 8, "memory 3.0 GiB free, needs 4"},
		{"pressure", heavyMachine{TotalBytes: gb(32), AvailBytes: gb(12), Known: true, Busy: []string{"IO stall 20% (over 15)"}}, 8, "IO stall 20% (over 15)"},
		{"memory and pressure", heavyMachine{TotalBytes: gb(32), AvailBytes: gb(1), Known: true, Busy: []string{"CPU pressure 30% (over 20)"}}, 8, "memory 1.0 GiB free, needs 8; CPU pressure 30% (over 20)"},
		{"unmeasurable", heavyMachine{}, 8, ""},
	} {
		if got := heavyWaitReason(tc.m, tc.need); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

// -lock PATH stays a mutex: a second job is refused while the first holds it,
// runs once it lets go, and neither enters the pool.
func TestHeavyExplicitLockStaysAMutex(t *testing.T) {
	pool, _ := heavyTestRoom(t)
	path := filepath.Join(t.TempDir(), "device.lock")
	held, err := openHeavyLock(path)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if ok, _ := held.try(); !ok {
		t.Fatal("could not take the lock")
	}
	var stderr bytes.Buffer
	if code, err := heavyRunMutex(path, 0, []string{"true"}, &stderr); err != nil || code != heavyBusyExit {
		t.Fatalf("code %d, err %v", code, err)
	}
	if !strings.Contains(stderr.String(), "Another heavy job runs here") {
		t.Fatalf("said %q", stderr.String())
	}
	held.unlock()
	if code, err := heavyRunMutex(path, 0, []string{"true"}, &stderr); err != nil || code != 0 {
		t.Fatalf("after release: code %d, err %v", code, err)
	}
	if jobs := pool.list(); len(jobs) != 0 {
		t.Fatalf("a mutex job entered the pool: %+v", jobs)
	}
	var out bytes.Buffer
	if err := heavyMutexStatus(path, &out); err != nil || strings.TrimSpace(out.String()) != "free" {
		t.Fatalf("status %q, %v", out.String(), err)
	}
}

func TestHeavyTreeUsageCountsDescendants(t *testing.T) {
	usage := heavyTreeUsage([]int{os.Getpid()})[os.Getpid()]
	if usage.RSS == 0 {
		t.Fatalf("this test process has no resident memory: %+v", usage)
	}
}
