// Package downtime tells a daemon that starts whether the one before it ended
// without stopping: killed (an out-of-memory kill, SIGKILL), crashed, or the
// computer went off under it. The daemon keeps a mark in its state directory
// that it renews every Interval while it runs and seals when it stops; a
// start that finds the mark unsealed knows the daemon was down from the last
// renewal until now, and asks the OS why when it can (journal_linux.go).
package downtime

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/atomicfile"
)

// Interval is how often a running daemon renews its mark: the error on the
// start of an outage.
const Interval = 30 * time.Second

// Mark is the daemon's own record of being alive.
type Mark struct {
	PID       int       `json:"pid"`
	StartedAt time.Time `json:"started_at"`
	AliveAt   time.Time `json:"alive_at"`
	// Unit is the systemd unit the daemon ran in (Linux), for the journal.
	Unit string `json:"unit,omitempty"`
	// BootID tells a computer that restarted from a daemon that died.
	BootID    string    `json:"boot_id,omitempty"`
	StoppedAt time.Time `json:"stopped_at,omitempty"`
}

// Outage is a daemon that ended without stopping, as the next one found it.
type Outage struct {
	// From is the last time the old daemon was known alive; To is when this
	// one started.
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
	// Rebooted: the computer itself restarted in between.
	Rebooted bool `json:"rebooted,omitempty"`
	// Cause is what the OS said ended it, "" when it said nothing.
	Cause string `json:"cause,omitempty"`
	// Killed lists the processes the kernel's out-of-memory killer killed
	// around From ("chrome (pid 1949895)").
	Killed []string `json:"oom_killed,omitempty"`
	PID    int      `json:"pid"`
	Unit   string   `json:"unit,omitempty"`
}

// Down is how long the daemon was away.
func (o Outage) Down() time.Duration { return o.To.Sub(o.From) }

// Keeper renews and seals one daemon's mark.
type Keeper struct {
	path string
	mu   sync.Mutex
	mark Mark
	stop chan struct{}
	done chan struct{}
}

// Path is where a state directory keeps the mark.
func Path(stateDir string) string { return filepath.Join(stateDir, "run", "daemon-alive.json") }

// pendingPath keeps outages found but not yet told: a daemon that restarts
// again before telling (a dev reload in the wait) tells them next time.
func pendingPath(stateDir string) string {
	return filepath.Join(stateDir, "run", "daemon-outages-pending.json")
}

// Pending is the outages found and not yet told, oldest first.
func Pending(stateDir string) []Outage {
	raw, err := os.ReadFile(pendingPath(stateDir))
	if err != nil {
		return nil
	}
	var outages []Outage
	if json.Unmarshal(raw, &outages) != nil {
		return nil
	}
	return outages
}

// Told removes an outage from the pending ones once it was told.
func Told(stateDir string, told Outage) error {
	var left []Outage
	for _, outage := range Pending(stateDir) {
		if !outage.From.Equal(told.From) {
			left = append(left, outage)
		}
	}
	return writePending(stateDir, left)
}

func writePending(stateDir string, outages []Outage) error {
	if len(outages) == 0 {
		err := os.Remove(pendingPath(stateDir))
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if err := os.MkdirAll(filepath.Dir(pendingPath(stateDir)), 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(outages)
	if err != nil {
		return err
	}
	return atomicfile.Write(pendingPath(stateDir), raw, 0o600)
}

// Start reads what the previous daemon left, writes this one's mark and
// renews it every Interval until Stop. The Outage is nil when the previous
// daemon stopped (or there was none). cause, when set, is asked why an
// unsealed daemon ended (Linux: the journal).
func Start(stateDir string, now time.Time, cause func(Mark, Outage) Outage) (*Keeper, *Outage, error) {
	path := Path(stateDir)
	var outage *Outage
	if raw, err := os.ReadFile(path); err == nil {
		var previous Mark
		if json.Unmarshal(raw, &previous) == nil && previous.StoppedAt.IsZero() && !previous.AliveAt.IsZero() && previous.PID != os.Getpid() {
			found := Outage{From: previous.AliveAt, To: now, PID: previous.PID, Unit: previous.Unit}
			if boot := BootID(); boot != "" && previous.BootID != "" && boot != previous.BootID {
				found.Rebooted = true
			}
			if cause != nil && !found.Rebooted {
				found = cause(previous, found)
			}
			outage = &found
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, nil, err
	}
	if outage != nil {
		pending := Pending(stateDir)
		if len(pending) > 8 {
			pending = pending[len(pending)-8:]
		}
		if err := writePending(stateDir, append(pending, *outage)); err != nil {
			return nil, outage, err
		}
	}
	k := &Keeper{path: path, mark: Mark{PID: os.Getpid(), StartedAt: now, AliveAt: now, Unit: OwnUnit(), BootID: BootID()},
		stop: make(chan struct{}), done: make(chan struct{})}
	if err := k.write(); err != nil {
		return nil, outage, err
	}
	go k.run()
	return k, outage, nil
}

func (k *Keeper) run() {
	defer close(k.done)
	ticker := time.NewTicker(Interval)
	defer ticker.Stop()
	for {
		select {
		case <-k.stop:
			return
		case now := <-ticker.C:
			k.mu.Lock()
			k.mark.AliveAt = now.UTC()
			_ = k.write()
			k.mu.Unlock()
		}
	}
}

// Stop seals the mark: the next daemon knows this one stopped on purpose.
func (k *Keeper) Stop() {
	if k == nil {
		return
	}
	select {
	case <-k.stop:
		return
	default:
		close(k.stop)
	}
	<-k.done
	k.mu.Lock()
	defer k.mu.Unlock()
	now := time.Now().UTC()
	k.mark.AliveAt, k.mark.StoppedAt = now, now
	_ = k.write()
}

func (k *Keeper) write() error {
	if err := os.MkdirAll(filepath.Dir(k.path), 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(k.mark)
	if err != nil {
		return err
	}
	return atomicfile.Write(k.path, raw, 0o600)
}

// OwnUnit is the systemd unit this process runs in, "" when none can be told.
func OwnUnit() string {
	raw, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if path, ok := strings.CutPrefix(strings.TrimSpace(line), "0::"); ok {
			leaf := path[strings.LastIndex(path, "/")+1:]
			if strings.HasSuffix(leaf, ".scope") || strings.HasSuffix(leaf, ".service") {
				return leaf
			}
		}
	}
	return ""
}

// BootID names this boot of the computer (Linux), "" elsewhere.
func BootID() string {
	raw, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

// Summary is the one line a person reads: when, how long, and why if the OS
// said.
func (o Outage) Summary(location *time.Location) string {
	if location == nil {
		location = time.Local
	}
	from, to := o.From.In(location), o.To.In(location)
	layout := "15:04"
	if from.YearDay() != to.YearDay() || from.Year() != to.Year() {
		layout = "01-02 15:04"
	}
	line := fmt.Sprintf("Mewla was down %s–%s (%s)", from.Format(layout), to.Format(layout), roundDown(o.Down()))
	switch {
	case o.Rebooted:
		line += ": the computer restarted"
	case o.Cause != "":
		line += ": " + o.Cause
	default:
		line += ": it ended without stopping, and the system did not say why"
	}
	return line + "."
}

func roundDown(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%d s", int(d.Seconds()))
	}
	minutes := int(d.Round(time.Minute) / time.Minute)
	if minutes < 60 {
		return fmt.Sprintf("%d min", minutes)
	}
	if minutes%60 == 0 {
		return fmt.Sprintf("%d h", minutes/60)
	}
	return fmt.Sprintf("%d h %d min", minutes/60, minutes%60)
}
