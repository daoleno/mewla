package watcher

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"pgregory.net/rapid"
)

// Bug 54ca7e4f4: Windows hands a dead parent's pid to a later process, so
// recorded parent ids can form a cycle, and the process-tree walks queued the
// cycle forever until the daemon ran out of memory. Property: for any process
// table, parent ids arbitrary (self-parents and cycles included), both walks
// end and name exactly the processes reachable from the root through child
// links, each once (descendantPIDsIncludingRoot with the root first).
func TestPropProcessTreeWalksEndOnCyclesAndNameEachDescendantOnce(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 12).Draw(t, "n")
		processes := map[int]processInfo{}
		for pid := 1; pid <= n; pid++ {
			processes[pid] = processInfo{pid: pid, ppid: rapid.IntRange(0, n).Draw(t, fmt.Sprintf("ppid of %d", pid))}
		}
		root := rapid.IntRange(1, n).Draw(t, "root")

		// Reference: who can be reached from the root through child links.
		want := map[int]bool{}
		frontier := []int{root}
		for len(frontier) > 0 {
			parent := frontier[0]
			frontier = frontier[1:]
			for pid, proc := range processes {
				if proc.ppid == parent && pid != root && !want[pid] {
					want[pid] = true
					frontier = append(frontier, pid)
				}
			}
		}

		var procs []processInfo
		var pids []int
		walkWithDeadline(t, processes, func() {
			procs = descendantProcesses(root, processes)
			pids = descendantPIDsIncludingRoot(root, processes)
		})

		got := map[int]bool{}
		for _, proc := range procs {
			if got[proc.pid] || proc.pid == root {
				t.Fatalf("descendantProcesses(%d) named %d twice or the root: %v", root, proc.pid, procs)
			}
			got[proc.pid] = true
		}
		if !sameIntSet(got, want) {
			t.Fatalf("descendantProcesses(%d) = %v, want %v", root, sortedIntKeys(got), sortedIntKeys(want))
		}
		if len(pids) == 0 || pids[0] != root {
			t.Fatalf("descendantPIDsIncludingRoot(%d) = %v, want the root first", root, pids)
		}
		got = map[int]bool{}
		for _, pid := range pids[1:] {
			if got[pid] || pid == root {
				t.Fatalf("descendantPIDsIncludingRoot(%d) named %d twice: %v", root, pid, pids)
			}
			got[pid] = true
		}
		if !sameIntSet(got, want) {
			t.Fatalf("descendantPIDsIncludingRoot(%d) = %v, want %v", root, pids, sortedIntKeys(want))
		}
	})
}

// walkWithDeadline runs the walks with a deadline. A walk that never ends would keep
// growing in memory, so it ends the test binary instead of leaving it to run.
func walkWithDeadline(t *rapid.T, processes map[int]processInfo, run func()) {
	done := make(chan struct{})
	go func() { run(); close(done) }()
	select {
	case <-done:
	case <-time.After(500 * time.Millisecond):
		// A panic on its own goroutine cannot be recovered by rapid.
		msg := fmt.Sprintf("process-tree walk did not end on table %v", processes)
		go func() { panic(msg) }()
		select {}
	}
}

func sameIntSet(a, b map[int]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}

func sortedIntKeys(m map[int]bool) []int {
	out := make([]int, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
