package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/daoleno/mewla/daemon/control"
	"github.com/daoleno/mewla/daemon/watcher"
)

// Heavy jobs are admitted by what the machine has left, not one at a time.
//
// The numbers come from this machine (32 cores, 30 GiB; with a few Workers
// busy 12-19 GiB stay available and PSI sits near zero) and from the phone
// lane's rule (phone.sh starts only with 8 GiB available; its Gradle build is
// capped at MemoryMax=6G). A job is expected to take heavyDefaultMemGiB (6, the
// largest single job we run) and the machine keeps heavyReserveGiB (2) for the
// daemon, Brain and the owner's own apps, so a job starts when 8 GiB are
// available: the lane's number. CPU and IO use the daemon's own "elevated"
// lines (PSI cpu some avg10, io full avg10; on macOS memory pressure and load
// per core), so a job never starts onto a machine Mewla already calls strained.
// A job's footprint is not known until it runs, so a start is judged on what is
// free now, and the next start waits heavySettle: PSI's ten-second average and a
// Gradle or emulator start need about that long to show a new job.
const (
	heavyDefaultMemGiB  = 6.0
	heavyReserveGiB     = 2.0
	heavyMaxLoadPerCore = 0.9 // macOS only: it has no PSI
)

var (
	heavySettle = 20 * time.Second
	heavyPoll   = 2 * time.Second
	// heavyProbe reads the machine; tests replace it.
	heavyProbe = readHeavyMachine
	// heavyConsumers names the biggest users of memory, best effort: the daemon may be reloading.
	heavyConsumers = heavyTopConsumers
)

// heavyMachine is one reading of the room. Known is false where memory cannot
// be read; Busy holds a sentence for every pressure line that is over.
type heavyMachine struct {
	TotalBytes, AvailBytes uint64
	Known                  bool
	Busy                   []string
	Load                   string
}

// heavyProc is one row of the process table.
type heavyProc struct {
	PID, PPID  int
	RSS        uint64
	CPUSeconds float64
}

func gib(bytes uint64) float64 { return float64(bytes) / (1 << 30) }

// heavyPressureReadings judges a PSI snapshot against the daemon's thresholds.
func heavyPressureReadings(psi watcher.PressureSnapshot) (busy []string, load string) {
	th := watcher.ResourceThresholdsFromEnv()
	var parts []string
	if psi.CPU.Some != nil {
		parts = append(parts, fmt.Sprintf("CPU pressure %.1f%%", psi.CPU.Some.Avg10))
		if psi.CPU.Some.Avg10 >= th.CPUSome.Elevated {
			busy = append(busy, fmt.Sprintf("CPU pressure %.0f%% (over %.0f)", psi.CPU.Some.Avg10, th.CPUSome.Elevated))
		}
	}
	if psi.IO.Full != nil {
		parts = append(parts, fmt.Sprintf("IO stall %.1f%%", psi.IO.Full.Avg10))
		if psi.IO.Full.Avg10 >= th.IOFull.Elevated {
			busy = append(busy, fmt.Sprintf("IO stall %.0f%% (over %.0f)", psi.IO.Full.Avg10, th.IOFull.Elevated))
		}
	}
	return busy, strings.Join(parts, ", ")
}

// heavyWaitReason is why a job needing needGiB must wait on this reading, or
// "" when there is room. Memory pressure itself is not judged: with the memory
// floor met, a reclaim stall is not the machine running out of room.
func heavyWaitReason(m heavyMachine, needGiB float64) string {
	var why []string
	if m.Known {
		// A small Mac still runs one job: never ask for more than half of RAM.
		need := min(needGiB, gib(m.TotalBytes)/2)
		if gib(m.AvailBytes) < need {
			why = append(why, fmt.Sprintf("memory %.1f GiB free, needs %s", gib(m.AvailBytes), trimFloat(need)))
		}
	}
	return strings.Join(append(why, m.Busy...), "; ")
}

func trimFloat(v float64) string { return strings.TrimSuffix(fmt.Sprintf("%.1f", v), ".0") }

// ---- the registry: one file per job, held by a flock for the job's life ----

type heavyEntry struct {
	PID        int       `json:"pid"`
	ChildPID   int       `json:"child_pid,omitempty"`
	State      string    `json:"state"` // waiting or running
	Command    string    `json:"command"`
	NeedGiB    float64   `json:"need_gib"`
	EnqueuedAt time.Time `json:"enqueued_at"`
	StartedAt  time.Time `json:"started_at,omitempty"`
	Reason     string    `json:"reason,omitempty"`
}

type heavyJob struct {
	name  string
	path  string
	lock  *heavyLock
	entry heavyEntry
}

type heavyPool struct{ dir string }

func defaultHeavyPoolDir() string {
	if dir := strings.TrimSpace(os.Getenv("MEWLA_HEAVY_DIR")); dir != "" {
		return dir
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".mewla", "run", "heavy")
}

func (p heavyPool) jobsDir() string { return filepath.Join(p.dir, "jobs") }

// heavyJobs counts the jobs this process registered.
var heavyJobs atomic.Int64

// enqueue registers a waiting job. The file is locked before it gets its
// .job name, so a lister never sees it unlocked and takes it for a dead job.
func (p heavyPool) enqueue(entry heavyEntry) (*heavyJob, error) {
	// Sorted by when it came. The clock alone does not tell two jobs of one
	// process apart: a Mac's counts whole microseconds.
	name := fmt.Sprintf("%020d-%d-%06d.job", entry.EnqueuedAt.UnixNano(), entry.PID, heavyJobs.Add(1))
	tmp := filepath.Join(p.jobsDir(), ".new-"+strings.TrimSuffix(name, ".job")) // a lister takes any *.job
	lock, err := openHeavyLock(tmp)
	if err != nil {
		return nil, err
	}
	if ok, err := lock.try(); err != nil || !ok {
		lock.Close()
		return nil, fmt.Errorf("cannot register the job: %v", err)
	}
	path := filepath.Join(p.jobsDir(), name)
	job := &heavyJob{name: name, path: path, lock: lock, entry: entry}
	if err := job.save(); err != nil {
		lock.Close()
		os.Remove(tmp)
		return nil, err
	}
	if err := os.Rename(tmp, path); err != nil {
		lock.Close()
		os.Remove(tmp)
		return nil, err
	}
	return job, nil
}

func (j *heavyJob) save() error {
	raw, err := json.Marshal(j.entry)
	if err != nil {
		return err
	}
	return j.lock.write(raw)
}

func (j *heavyJob) leave() {
	os.Remove(j.path)
	j.lock.unlock()
	j.lock.Close()
}

// list is every live job, oldest first. A file nobody holds belongs to a job
// that died: it is removed.
func (p heavyPool) list() []heavyJob {
	names, _ := filepath.Glob(filepath.Join(p.jobsDir(), "*.job"))
	sort.Strings(names)
	var jobs []heavyJob
	for _, path := range names {
		lock, err := openHeavyLock(path)
		if err != nil {
			continue
		}
		if ok, _ := lock.try(); ok {
			lock.unlock()
			lock.Close()
			os.Remove(path)
			continue
		}
		raw, err := os.ReadFile(path)
		lock.Close()
		var entry heavyEntry
		if err != nil || json.Unmarshal(raw, &entry) != nil {
			continue
		}
		jobs = append(jobs, heavyJob{name: filepath.Base(path), path: path, entry: entry})
	}
	return jobs
}

// admit starts self if the room allows: "" when it may run (and is marked
// running), else the reason it waits. The admission lock is held only for this
// decision, and the stamp file's time is the last start, so jobs in different
// processes never start together.
func (p heavyPool) admit(self *heavyJob, now time.Time) (string, error) {
	gate, err := openHeavyLock(filepath.Join(p.dir, "admit.lock"))
	if err != nil {
		return "", err
	}
	defer gate.Close()
	// The decision takes microseconds: wait for whoever is making theirs.
	taken := false
	for deadline := time.Now().Add(5 * time.Second); !taken && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if taken, err = gate.try(); err != nil {
			return "", err
		}
	}
	if !taken {
		return "another job is being admitted", nil
	}
	defer gate.unlock()
	m := heavyProbe()
	for _, job := range p.list() {
		// An earlier waiter goes first, but only one that would start now: a
		// big job that does not fit never holds back a small one that does.
		if job.entry.State == "waiting" && job.name < self.name && heavyWaitReason(m, job.entry.NeedGiB) == "" {
			reason := fmt.Sprintf("behind pid %d (%s) in line", job.entry.PID, job.entry.Command)
			if job.entry.Reason != "" {
				reason += ", which waits: " + job.entry.Reason
			}
			return reason, nil
		}
	}
	if why := heavyWaitReason(m, self.entry.NeedGiB); why != "" {
		return why, nil
	}
	stamp := filepath.Join(p.dir, "last-start")
	if info, err := os.Stat(stamp); err == nil && now.Sub(info.ModTime()) < heavySettle {
		return "a job just started; waiting for its footprint to show", nil
	}
	self.entry.State, self.entry.StartedAt, self.entry.Reason = "running", now, ""
	if err := self.save(); err != nil {
		return "", err
	}
	return "", os.WriteFile(stamp, []byte(now.Format(time.RFC3339)+"\n"), 0o644)
}

// describeHeavyEntry names a pool job: its Worker (asked of the daemon), pid and command.
func describeHeavyEntry(e heavyEntry) string {
	who := fmt.Sprintf("pid %d (%s)", e.PID, e.Command)
	if worker := heavyHolderWorker(e.PID); worker != "" {
		who = worker + ", " + who
	}
	return who
}

// ---- who uses the room ----

type heavyUse struct {
	RSS        uint64
	CPUPercent float64
}

// heavyTreeUsage is what each root's process tree uses now: resident memory,
// and CPU over a short sample (a lifetime average would say nothing now).
func heavyTreeUsage(roots []int) map[int]heavyUse {
	first := map[int]float64{}
	for _, row := range heavyProcTable() {
		first[row.PID] = row.CPUSeconds
	}
	begin := time.Now()
	time.Sleep(400 * time.Millisecond)
	table := heavyProcTable()
	span := time.Since(begin).Seconds()
	children := map[int][]heavyProc{}
	byPID := map[int]heavyProc{}
	for _, row := range table {
		children[row.PPID] = append(children[row.PPID], row)
		byPID[row.PID] = row
	}
	out := map[int]heavyUse{}
	for _, root := range roots {
		var usage heavyUse
		seen := map[int]bool{}
		queue := []int{root}
		for len(queue) > 0 {
			pid := queue[0]
			queue = queue[1:]
			if seen[pid] {
				continue
			}
			seen[pid] = true
			if row, ok := byPID[pid]; ok {
				usage.RSS += row.RSS
				usage.CPUPercent += max(0, row.CPUSeconds-first[pid]) / span * 100
			}
			for _, child := range children[pid] {
				queue = append(queue, child.PID)
			}
		}
		out[root] = usage
	}
	return out
}

func heavyRoot(e heavyEntry) int {
	if e.ChildPID > 0 {
		return e.ChildPID
	}
	return e.PID
}

func describeHeavyUsage(u heavyUse) string {
	return fmt.Sprintf("cpu %.0f%%, %.1f GiB", u.CPUPercent, gib(u.RSS))
}

// heavyRoomLines says who uses the room: the running pool jobs with what they
// use now, a holder of the old shared lock (raw flock callers), and the
// biggest users the daemon knows of.
func heavyRoomLines(p heavyPool) []string {
	var lines []string
	var running []heavyJob
	for _, job := range p.list() {
		if job.entry.State == "running" {
			running = append(running, job)
		}
	}
	roots := make([]int, 0, len(running))
	for _, job := range running {
		roots = append(roots, heavyRoot(job.entry))
	}
	usage := heavyTreeUsage(roots)
	for _, job := range running {
		lines = append(lines, fmt.Sprintf("%s: %s", describeHeavyEntry(job.entry), describeHeavyUsage(usage[heavyRoot(job.entry)])))
	}
	if line := legacyHeavyHolder(); line != "" {
		lines = append(lines, line)
	}
	if top := heavyConsumers(); len(top) > 0 {
		lines = append(lines, "largest users of memory: "+strings.Join(top, "; "))
	}
	return lines
}

// legacyHeavyHolder reports a process holding the old shared lock file, which
// some scripts still flock themselves; it is outside the pool and the
// measured memory already counts it.
func legacyHeavyHolder() string {
	home, _ := os.UserHomeDir()
	path := filepath.Join(home, ".mewla", "t", "0g-heavy.lock")
	if _, err := os.Stat(path); err != nil {
		return ""
	}
	if _, _, ok := heavyLockHolder(path); !ok {
		return ""
	}
	return "outside the pool, holding " + path + ": " + describeHeavyHolder(path)
}

func heavyTopConsumers() []string {
	resp, err := callControlWithin(cliConfig{stateDir: resolveCLIStateDir("")}, control.Request{Type: "resource_telemetry"}, 3*time.Second)
	if err != nil || !resp.OK || resp.ResourceTelemetry == nil {
		return nil
	}
	consumers := append([]watcher.ProcessConsumer{}, resp.ResourceTelemetry.Consumers...)
	sort.Slice(consumers, func(i, j int) bool { return consumers[i].RSSBytes > consumers[j].RSSBytes })
	var out []string
	for _, c := range consumers {
		if len(out) == 3 || gib(c.RSSBytes) < 0.5 {
			break
		}
		name := c.Title
		if name == "" {
			name = c.ID
		}
		out = append(out, fmt.Sprintf("%s %.1f GiB", clipCommand(name), gib(c.RSSBytes)))
	}
	return out
}
