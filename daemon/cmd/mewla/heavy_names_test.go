//go:build linux || darwin

package main

import (
	"os"
	"sync"
	"testing"
	"time"
)

// Jobs that start in one process in the same tick of the clock (a Mac counts
// whole microseconds) are different jobs, in the order they came.
func TestHeavyJobsOfOneInstantAreDifferentJobs(t *testing.T) {
	pool, _ := heavyTestRoom(t)
	if err := os.MkdirAll(pool.jobsDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	entry := heavyEntry{PID: os.Getpid(), State: "waiting", EnqueuedAt: time.Unix(1_798_000_000, 0)}
	const n = 12
	jobs := make([]*heavyJob, n)
	var all sync.WaitGroup
	for i := range jobs {
		all.Add(1)
		go func() {
			defer all.Done()
			job, err := pool.enqueue(entry)
			if err != nil {
				t.Error(err)
			}
			jobs[i] = job
		}()
	}
	all.Wait()
	if t.Failed() {
		return
	}
	if got := len(pool.list()); got != n {
		t.Fatalf("%d of %d jobs are registered", got, n)
	}
	later := entry
	later.EnqueuedAt = entry.EnqueuedAt.Add(time.Microsecond)
	last, err := pool.enqueue(later)
	if err != nil {
		t.Fatal(err)
	}
	if list := pool.list(); list[n].name != last.name {
		t.Fatalf("a later job is not last in line: %+v", list)
	}
	for _, job := range append(jobs, last) {
		job.leave()
	}
	if left := pool.list(); len(left) != 0 {
		t.Fatalf("jobs left registered: %+v", left)
	}
}
