package watcher

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/workerproc"
)

type PressureAverages struct {
	Avg10  float64 `json:"avg10"`
	Avg60  float64 `json:"avg60"`
	Avg300 float64 `json:"avg300"`
}
type PressureResource struct {
	Some *PressureAverages `json:"some,omitempty"`
	Full *PressureAverages `json:"full,omitempty"`
}
type PressureSnapshot struct {
	CPU    PressureResource `json:"cpu"`
	Memory PressureResource `json:"memory"`
	IO     PressureResource `json:"io"`
}

// MemoryPressure is the kernel's own memory pressure verdict on a platform
// without PSI (macOS): Level is normal, warn or critical. It is never PSI and
// is not folded into the psi object.
type MemoryPressure struct {
	Level string `json:"level"`
	// FreePercent is the kernel's free-memory percentage, when it reports one.
	FreePercent *float64 `json:"free_percent,omitempty"`
}
type CPUResource struct {
	Load1              float64   `json:"load1"`
	Load5              float64   `json:"load5"`
	Load15             float64   `json:"load15"`
	UtilizationPercent *float64  `json:"utilization_percent,omitempty"`
	PerCorePercent     []float64 `json:"per_core_percent,omitempty"`
}
type MemoryResource struct {
	TotalBytes     uint64 `json:"total_bytes"`
	AvailableBytes uint64 `json:"available_bytes"`
	UsedBytes      uint64 `json:"used_bytes"`
	CacheBytes     uint64 `json:"cache_bytes"`
	SharedBytes    uint64 `json:"shared_bytes"`
	SwapTotalBytes uint64 `json:"swap_total_bytes"`
	SwapUsedBytes  uint64 `json:"swap_used_bytes"`
	// CommittedBytes is what processes have been promised (Committed_AS,
	// Linux); past RAM plus swap, touching it all would need the OOM killer.
	CommittedBytes uint64 `json:"committed_bytes,omitempty"`
}
type DiskResource struct {
	Mount               string   `json:"mount"`
	TotalBytes          uint64   `json:"total_bytes"`
	FreeBytes           uint64   `json:"free_bytes"`
	UsedBytes           uint64   `json:"used_bytes"`
	ReadBytesPerSecond  *float64 `json:"read_bytes_per_second,omitempty"`
	WriteBytesPerSecond *float64 `json:"write_bytes_per_second,omitempty"`
}
type ConsumerProcess struct {
	PID      int    `json:"pid"`
	Start    string `json:"start"`
	Command  string `json:"command"`
	RSSBytes uint64 `json:"rss_bytes"`
}
type ProcessConsumer struct {
	Processes    []ConsumerProcess `json:"processes,omitempty"`
	ID           string            `json:"id"`
	Owner        string            `json:"owner"`
	WorkerID     string            `json:"worker_id,omitempty"`
	WorkID       string            `json:"work_id,omitempty"`
	Title        string            `json:"title,omitempty"`
	Status       string            `json:"status"`
	Executor     string            `json:"executor,omitempty"`
	Cwd          string            `json:"cwd,omitempty"`
	AgeSeconds   int64             `json:"age_seconds,omitempty"`
	RSSBytes     uint64            `json:"rss_bytes"`
	CPUPercent   *float64          `json:"cpu_percent,omitempty"`
	ProcessCount int               `json:"process_count"`
	Kinds        []string          `json:"kinds"`
	Commands     []string          `json:"commands"`
}
type TelemetryHistoryPoint struct {
	SampledAt               time.Time     `json:"sampled_at"`
	State                   PressureState `json:"state"`
	MemoryAvailableBytes    *uint64       `json:"memory_available_bytes,omitempty"`
	MemoryUsedBytes         *uint64       `json:"memory_used_bytes,omitempty"`
	SwapUsedBytes           *uint64       `json:"swap_used_bytes,omitempty"`
	Load15                  float64       `json:"load15"`
	CPUPercent              *float64      `json:"cpu_percent,omitempty"`
	PSICPUSomeAvg10         *float64      `json:"psi_cpu_some_avg10,omitempty"`
	PSIMemorySomeAvg10      *float64      `json:"psi_memory_some_avg10,omitempty"`
	PSIIOSomeAvg10          *float64      `json:"psi_io_some_avg10,omitempty"`
	DiskReadBytesPerSecond  *float64      `json:"disk_read_bytes_per_second,omitempty"`
	DiskWriteBytesPerSecond *float64      `json:"disk_write_bytes_per_second,omitempty"`
	MemoryPressureLevel     string        `json:"memory_pressure_level,omitempty"`
}

type MachineResourceSnapshot struct {
	Version   int               `json:"version"`
	SampledAt time.Time         `json:"sampled_at"`
	State     PressureState     `json:"state"`
	CPU       *CPUResource      `json:"cpu,omitempty"`
	Memory    *MemoryResource   `json:"memory,omitempty"`
	PSI       *PressureSnapshot `json:"psi,omitempty"`
	// MemoryPressure is present only where the platform reports it (macOS).
	MemoryPressure *MemoryPressure         `json:"memory_pressure,omitempty"`
	Disks          []DiskResource          `json:"disks"`
	Consumers      []ProcessConsumer       `json:"consumers"`
	History        []TelemetryHistoryPoint `json:"history,omitempty"`
	Endpoint       string                  `json:"endpoint"`
	Signals        []PressureSignal        `json:"signals"`
	Unavailable    []string                `json:"unavailable,omitempty"`
}
type PressureSignal struct {
	Name      string        `json:"name"`
	Value     float64       `json:"value"`
	Threshold float64       `json:"threshold"`
	State     PressureState `json:"state"`
}

// PressureState is how strained the machine is.
type PressureState string

const (
	PressureNormal   PressureState = "normal"
	PressureElevated PressureState = "elevated"
	PressureCritical PressureState = "critical"
)

// Valid reports a state this version defines.
func (s PressureState) Valid() bool {
	return s == PressureNormal || s == PressureElevated || s == PressureCritical
}

func (s PressureState) rank() int {
	switch s {
	case PressureCritical:
		return 2
	case PressureElevated:
		return 1
	}
	return 0
}

type ResourcePressureEvent struct {
	State            PressureState           `json:"state"`
	PreviousState    PressureState           `json:"previous_state"`
	SampledAt        time.Time               `json:"sampled_at"`
	Crossed          []PressureSignal        `json:"crossed"`
	Trend            []TelemetryHistoryPoint `json:"trend"`
	CPU              *CPUResource            `json:"cpu,omitempty"`
	Memory           *MemoryResource         `json:"memory,omitempty"`
	PSI              *PressureSnapshot       `json:"psi,omitempty"`
	MemoryPressure   *MemoryPressure         `json:"memory_pressure,omitempty"`
	Consumers        []ProcessConsumer       `json:"consumers"`
	Orphaned         []ProcessConsumer       `json:"orphaned"`
	Queued           int                     `json:"queued"`
	InFlight         int                     `json:"in_flight"`
	SnapshotEndpoint string                  `json:"snapshot_endpoint"`
	// Warning says plainly what memory running out means for the next
	// heavy start (MemoryWarning); "" when memory is not the trouble.
	Warning string `json:"warning,omitempty"`
}

type ResourceSampler struct {
	configPath, statePath string
	pending               []ResourcePressureEvent
	configModified        time.Time
	mu                    sync.RWMutex
	latest                MachineResourceSnapshot
	history               []TelemetryHistoryPoint
	previousCPU           map[string]cpuCounters
	previousProcesses     map[int]workerproc.Process
	previousIO            map[string]ioCounters
	previousAt            time.Time
	machine               PressureMachine
}

func NewResourceSampler() *ResourceSampler {
	return &ResourceSampler{machine: NewPressureMachine(ResourceThresholdsFromEnv())}
}
func (s *ResourceSampler) Snapshot() MachineResourceSnapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	snap := s.latest
	snap.History = append([]TelemetryHistoryPoint{}, s.history...)
	return snap
}

// Sampling is owned by the single daemon ticker, never by API reads.
func (s *ResourceSampler) Sample(w *Watcher, now time.Time) (MachineResourceSnapshot, *ResourcePressureEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.reloadResourceConfig(); err != nil {
		changes.Err(logger, slog.LevelWarn, "resource thresholds", "resource thresholds unchanged", err)
	} else if changes.Cleared("resource thresholds") {
		logger.Info("resource thresholds load again")
	}
	snap := s.samplePlatform(now)
	snap.Version = 2
	snap.SampledAt = now
	snap.Endpoint = "get_resource_telemetry"
	snap.Consumers = attributeConsumers(snap.Consumers, w)
	previous, climbing := s.machine.State, s.machine.candidate
	state, signals, notify := s.machine.Step(snap, now)
	if !notify && s.machine.candidate != climbing {
		if err := s.saveResourceState(); err != nil {
			changes.Err(logger, slog.LevelWarn, "resource state", "cannot save the resource pressure state", err)
		} else if changes.Cleared("resource state") {
			logger.Info("the resource pressure state saves again")
		}
	}
	snap.State = state
	snap.Signals = signals
	point := TelemetryHistoryPoint{SampledAt: now, State: state}
	if snap.CPU != nil {
		point.Load15 = snap.CPU.Load15
		point.CPUPercent = snap.CPU.UtilizationPercent
	}
	if snap.Memory != nil {
		point.MemoryAvailableBytes = &snap.Memory.AvailableBytes
		point.MemoryUsedBytes = &snap.Memory.UsedBytes
		point.SwapUsedBytes = &snap.Memory.SwapUsedBytes
	}
	if snap.MemoryPressure != nil {
		point.MemoryPressureLevel = snap.MemoryPressure.Level
	}
	if snap.PSI != nil {
		if snap.PSI.CPU.Some != nil {
			point.PSICPUSomeAvg10 = &snap.PSI.CPU.Some.Avg10
		}
		if snap.PSI.Memory.Some != nil {
			point.PSIMemorySomeAvg10 = &snap.PSI.Memory.Some.Avg10
		}
		if snap.PSI.IO.Some != nil {
			point.PSIIOSomeAvg10 = &snap.PSI.IO.Some.Avg10
		}
	}
	for _, d := range snap.Disks {
		if d.ReadBytesPerSecond != nil {
			if point.DiskReadBytesPerSecond == nil {
				v := 0.0
				point.DiskReadBytesPerSecond = &v
			}
			*point.DiskReadBytesPerSecond += *d.ReadBytesPerSecond
		}
		if d.WriteBytesPerSecond != nil {
			if point.DiskWriteBytesPerSecond == nil {
				v := 0.0
				point.DiskWriteBytesPerSecond = &v
			}
			*point.DiskWriteBytesPerSecond += *d.WriteBytesPerSecond
		}
	}
	s.history = append(s.history, point)
	if len(s.history) > 360 {
		s.history = append([]TelemetryHistoryPoint{}, s.history[len(s.history)-360:]...)
	}
	s.latest = snap
	s.previousAt = now
	if !notify {
		return snap, nil
	}
	top := snap.Consumers
	if len(top) > 8 {
		top = top[:8]
	}
	orphans := []ProcessConsumer{}
	for _, c := range snap.Consumers {
		if c.Owner == "orphaned_worker" && len(orphans) < 4 {
			orphans = append(orphans, c)
		}
	}
	trend := []TelemetryHistoryPoint{}
	for i := len(s.history) - 1; i >= 0 && len(trend) < 3; i -= 6 {
		trend = append(trend, s.history[i])
	}
	event := ResourcePressureEvent{State: state, PreviousState: previous, SampledAt: now, Crossed: signals, Trend: trend, CPU: snap.CPU, Memory: snap.Memory, PSI: snap.PSI, MemoryPressure: snap.MemoryPressure, Consumers: top, Orphaned: orphans, SnapshotEndpoint: "get_resource_telemetry"}
	event.Warning = MemoryWarning(event)
	s.pending = append(s.pending, event)
	if err := s.saveResourceState(); err != nil {
		changes.Err(logger, slog.LevelWarn, "resource event", "cannot save the resource pressure event", err)
	} else if changes.Cleared("resource event") {
		logger.Info("the resource pressure event saves again")
	}
	return snap, &event
}

type ThresholdPair struct {
	Elevated float64 `json:"elevated"`
	Critical float64 `json:"critical"`
}
type ResourceThresholds struct {
	AvailableMemoryPercent ThresholdPair `json:"available_memory_percent"`
	CPUBusyPercent         ThresholdPair `json:"cpu_busy_percent"`
	CPUSome                ThresholdPair `json:"cpu_some"`
	MemorySome             ThresholdPair `json:"memory_some"`
	MemoryFull             ThresholdPair `json:"memory_full"`
	IOFull                 ThresholdPair `json:"io_full"`
	DiskFreePercent        ThresholdPair `json:"disk_free_percent"`
	// SwapFreePercent: swap with this little of it free (percent) is "used
	// up" in the warning a headroom event carries. It is not pressure on its
	// own: the kernel leaves pages in swap long after a peak, and on 12-11 a
	// machine with full swap and half its RAM available was told every 15
	// minutes. Headroom judges it.
	SwapFreePercent float64 `json:"swap_free_percent"`
	// HeadroomGiB: memory available plus swap free at or under this (or a
	// fifth of RAM, whichever is less) is critical: one more emulator or VM
	// start (2-5 GiB) is likely to make the kernel kill a process. Under
	// twice it is elevated: two such starts away. On 12-01 swap was full
	// from 05:15 and the kill came at 06:47 with nothing said in between.
	HeadroomGiB     float64 `json:"headroom_gib"`
	SustainSeconds  int     `json:"sustain_seconds"`
	RecoverySeconds int     `json:"recovery_seconds"`
	CooldownSeconds int     `json:"cooldown_seconds"`
	// QuietSeconds: going back to elevated with no signal that was not told
	// last time, within this long of last being elevated, changes the state
	// without an event, and so does leaving it again. A signal that comes
	// and goes is told once, not every few minutes (0 tells every flip).
	QuietSeconds int `json:"quiet_seconds"`
}

// Memory PSI counts as pressure only while host memory is actually scarce.
// A container confined by its own cgroup limit stalls on reclaim and raises
// host memory PSI while the host keeps most of its memory available, so the
// stall reading needs an availability gate to stay meaningful.
const memoryPressureAvailableFloorBytes = 4 << 30

func DefaultResourceThresholds() ResourceThresholds {
	return ResourceThresholds{ThresholdPair{15, 7}, ThresholdPair{90, 98}, ThresholdPair{20, 60}, ThresholdPair{2, 10}, ThresholdPair{3, 15}, ThresholdPair{15, 40}, ThresholdPair{10, 3}, 10, 6, 20, 30, 60, 1800}
}

// A single JSON override keeps configuration typed and the complete default
// available for audit. Invalid overrides fall back as a whole.
func ResourceThresholdsFromEnv() ResourceThresholds {
	c := DefaultResourceThresholds()
	raw := os.Getenv("MEWLA_RESOURCE_THRESHOLDS")
	if raw == "" {
		return c
	}
	if json.Unmarshal([]byte(raw), &c) != nil || !c.Valid() {
		return DefaultResourceThresholds()
	}
	return c
}
func (c ResourceThresholds) Valid() bool {
	if c.SustainSeconds < 15 || c.SustainSeconds > 600 || c.RecoverySeconds < 15 || c.RecoverySeconds > 600 || c.CooldownSeconds < 30 || c.CooldownSeconds > 3600 {
		return false
	}
	if c.SwapFreePercent < 0 || c.SwapFreePercent > 100 || c.HeadroomGiB < 0 || c.HeadroomGiB > 1024 || c.QuietSeconds < 0 || c.QuietSeconds > 7200 {
		return false
	}
	for _, p := range []ThresholdPair{c.CPUBusyPercent, c.CPUSome, c.MemorySome, c.MemoryFull, c.IOFull} {
		if p.Elevated <= 0 || p.Critical < p.Elevated || p.Critical > 100 {
			return false
		}
	}
	for _, p := range []ThresholdPair{c.AvailableMemoryPercent, c.DiskFreePercent} {
		if p.Critical <= 0 || p.Elevated < p.Critical || p.Elevated > 100 {
			return false
		}
	}
	return true
}

type PressureMachine struct {
	Config           ResourceThresholds
	State            PressureState
	candidate        PressureState
	since            time.Time
	lastNotification map[PressureState]time.Time
	// told is the state the last event told; toldSignals the signals an
	// elevated event last named; elevatedAt the last sample the state was
	// elevated or above. QuietSeconds keeps flips that are not news quiet.
	told        PressureState
	toldSignals []string
	elevatedAt  time.Time
}

func NewPressureMachine(c ResourceThresholds) PressureMachine {
	return PressureMachine{Config: c, State: PressureNormal, told: PressureNormal, lastNotification: map[PressureState]time.Time{}}
}

// quiet reports a change to desired that is not news: back to elevated with
// no signal that the last elevated event did not name, soon after the state
// was last elevated; or leaving such a quiet elevation.
func (m *PressureMachine) quiet(desired PressureState, signals []PressureSignal, now time.Time) bool {
	if m.Config.QuietSeconds <= 0 || m.told != PressureNormal {
		return false
	}
	if desired == PressureNormal {
		return true
	}
	if desired != PressureElevated || m.elevatedAt.IsZero() || now.Sub(m.elevatedAt) >= time.Duration(m.Config.QuietSeconds)*time.Second {
		return false
	}
	for _, signal := range signals {
		if !slices.Contains(m.toldSignals, signal.Name) {
			return false
		}
	}
	return true
}
func (m *PressureMachine) Step(s MachineResourceSnapshot, now time.Time) (PressureState, []PressureSignal, bool) {
	signals := m.signals(s)
	if m.State.rank() >= 1 {
		m.elevatedAt = now
	}
	// A failed platform read is not evidence of recovery.
	if s.Memory == nil && s.MemoryPressure == nil && (s.CPU == nil || s.CPU.UtilizationPercent == nil) && len(s.Disks) == 0 && (s.PSI == nil || (s.PSI.CPU.Some == nil && s.PSI.Memory.Some == nil && s.PSI.Memory.Full == nil && s.PSI.IO.Full == nil)) {
		m.candidate = ""
		return m.State, signals, false
	}
	desired := PressureNormal
	memoryCritical := false
	for _, sig := range signals {
		if sig.State.rank() > desired.rank() {
			desired = sig.State
		}
		if sig.State == PressureCritical && strings.HasPrefix(sig.Name, "memory.") {
			memoryCritical = true
		}
	}
	if desired == m.State {
		m.candidate = ""
		return m.State, signals, false
	}
	if desired != m.candidate {
		// A climb that goes on climbing (elevated, then critical) keeps the
		// time it started: memory collapsing in seconds must not restart
		// the wait at every step.
		if m.candidate == "" || m.candidate.rank() <= m.State.rank() || desired.rank() <= m.State.rank() {
			m.since = now
		}
		m.candidate = desired
		return m.State, signals, false
	}
	duration := time.Duration(m.Config.SustainSeconds) * time.Second
	if desired.rank() < m.State.rank() {
		duration = time.Duration(m.Config.RecoverySeconds) * time.Second
	} else if desired == PressureCritical && memoryCritical {
		// Memory running out is told on the next sample: on 12-01 the last
		// of it went in 17 s, under the ordinary wait.
		duration = memoryCriticalSustain
	}
	if now.Sub(m.since) < duration {
		return m.State, signals, false
	}
	// Recovery always gets one event; recurring escalations to the same state
	// wait out cooldown before publishing another transition.
	if desired != PressureNormal && !m.lastNotification[desired].IsZero() && now.Sub(m.lastNotification[desired]) < time.Duration(m.Config.CooldownSeconds)*time.Second {
		return m.State, signals, false
	}
	m.State = desired
	m.candidate = ""
	quiet := m.quiet(desired, signals, now)
	if desired.rank() >= 1 {
		m.elevatedAt = now
	}
	if quiet {
		return m.State, signals, false
	}
	m.told = desired
	if desired == PressureElevated {
		m.toldSignals = m.toldSignals[:0]
		for _, signal := range signals {
			m.toldSignals = append(m.toldSignals, signal.Name)
		}
	}
	m.lastNotification[desired] = now
	return m.State, signals, true
}

// MemoryWarning is the plain sentence a pressure event carries when memory is
// what runs out: how much is left and what the next heavy start (an emulator
// takes 2-3 GiB, a VM its -m) is likely to do. "" otherwise.
func MemoryWarning(event ResourcePressureEvent) string {
	crossed := map[string]PressureSignal{}
	for _, signal := range event.Crossed {
		crossed[signal.Name] = signal
	}
	gib := func(bytes uint64) string { return fmt.Sprintf("%.1f GiB", float64(bytes)/(1<<30)) }
	switch {
	case event.MemoryPressure != nil && event.MemoryPressure.Level == "critical":
		return "macOS reports critical memory pressure: the next emulator or VM start will likely make it end a process. Start nothing heavy until memory is freed."
	case event.Memory == nil:
		return ""
	}
	memory := *event.Memory
	headroom, short := crossed["memory.headroom_gib"]
	available, low := crossed["memory.available_percent"]
	switch {
	case short && headroom.State == PressureCritical || low && available.State == PressureCritical:
		left := " of memory and swap is left"
		if memory.SwapTotalBytes == 0 {
			left = " of memory is left"
		}
		return "Only " + gib(memory.Headroom()) + left + ": the next emulator or VM start (2-5 GiB) will likely make the kernel's OOM killer kill a process, possibly a Worker's. Start nothing heavy until memory is freed."
	case short && DefaultResourceThresholds().SwapUsedUp(memory):
		return "Swap is used up: the " + gib(memory.AvailableBytes) + " of memory available is all that is left before the kernel's OOM killer kills a process. An emulator or VM start takes 2-5 GiB of it."
	case short:
		return "Only " + gib(memory.Headroom()) + " of memory and swap is left before the kernel's OOM killer kills a process: an emulator or VM start takes 2-5 GiB of it."
	}
	return ""
}

// memoryCriticalSustain is how long critical memory must hold before it is
// told: one more sample, so one bad reading is not an event.
const memoryCriticalSustain = 5 * time.Second

// Headroom is what is left before the kernel's OOM killer: memory available
// plus swap still free.
func (r MemoryResource) Headroom() uint64 {
	return r.AvailableBytes + (r.SwapTotalBytes - min(r.SwapUsedBytes, r.SwapTotalBytes))
}

// HeadroomCriticalBytes is the headroom at which one heavy start is likely to
// set off the OOM killer: HeadroomGiB, or a fifth of RAM on a small machine.
func (c ResourceThresholds) HeadroomCriticalBytes(total uint64) uint64 {
	return min(uint64(c.HeadroomGiB*(1<<30)), total/5)
}

// SwapUsedUp is swap with SwapFreePercent of it or less free. It words a
// headroom warning; it is not pressure on its own.
func (c ResourceThresholds) SwapUsedUp(r MemoryResource) bool {
	if c.SwapFreePercent <= 0 || r.SwapTotalBytes == 0 {
		return false
	}
	free := r.SwapTotalBytes - min(r.SwapUsedBytes, r.SwapTotalBytes)
	return 100*float64(free)/float64(r.SwapTotalBytes) <= c.SwapFreePercent
}

// headroomSignals: headroom (memory available plus swap free) under two
// heavy starts is elevated, under one critical. Leaving either needs a fifth
// more room than entering it. Swap used up alone is not pressure: the kernel
// leaves pages in swap after a peak while memory is plentiful again.
func (m *PressureMachine) headroomSignals(r MemoryResource) []PressureSignal {
	// Without swap, headroom is what is available, which
	// memory.available_percent already judges.
	limit := m.Config.HeadroomCriticalBytes(r.TotalBytes)
	if limit == 0 || r.SwapTotalBytes == 0 {
		return nil
	}
	critical := float64(limit) / (1 << 30)
	elevated := 2 * critical
	if m.State.rank() >= 1 {
		elevated *= 1.2
	}
	if m.State == PressureCritical {
		critical *= 1.2
	}
	headroom := float64(r.Headroom()) / (1 << 30)
	switch {
	case headroom <= critical:
		return []PressureSignal{{"memory.headroom_gib", headroom, critical, PressureCritical}}
	case headroom <= elevated:
		return []PressureSignal{{"memory.headroom_gib", headroom, elevated, PressureElevated}}
	}
	return nil
}

func (m *PressureMachine) signals(s MachineResourceSnapshot) []PressureSignal {
	signals := []PressureSignal{}
	check := func(name string, value float64, p ThresholdPair, low bool) {
		// Hysteresis: exiting an active state requires 20% headroom.
		elevated, critical := p.Elevated, p.Critical
		if m.State.rank() >= 1 {
			if low {
				elevated *= 1.2
			} else {
				elevated *= 0.8
			}
		}
		if m.State == PressureCritical {
			if low {
				critical *= 1.2
			} else {
				critical *= 0.8
			}
		}
		var state PressureState
		threshold := elevated
		if (low && value <= critical) || (!low && value >= critical) {
			state = PressureCritical
			threshold = critical
		} else if (low && value <= elevated) || (!low && value >= elevated) {
			state = PressureElevated
		}
		if state != "" {
			signals = append(signals, PressureSignal{name, value, threshold, state})
		}
	}
	c := m.Config
	// Where the kernel reports its own memory pressure (macOS) it is the memory
	// authority: Activity-Monitor-style availability sits low on a healthy Mac,
	// which the share-of-RAM threshold would read as scarcity.
	if s.MemoryPressure != nil {
		switch s.MemoryPressure.Level {
		case "warn":
			signals = append(signals, PressureSignal{"memory.pressure_level", 2, 2, PressureElevated})
		case "critical":
			signals = append(signals, PressureSignal{"memory.pressure_level", 4, 4, PressureCritical})
		}
	} else if s.Memory != nil && s.Memory.TotalBytes > 0 {
		check("memory.available_percent", 100*float64(s.Memory.AvailableBytes)/float64(s.Memory.TotalBytes), c.AvailableMemoryPercent, true)
		signals = append(signals, m.headroomSignals(*s.Memory)...)
	}
	if s.CPU != nil && s.CPU.UtilizationPercent != nil {
		check("cpu.busy_percent", *s.CPU.UtilizationPercent, c.CPUBusyPercent, false)
	}
	if s.PSI != nil {
		// Memory PSI is evaluated on the one-minute average and only while
		// memory is scarce: one avg10 sample spikes on transient reclaim from
		// a cgroup limit, which is not host memory pressure.
		memoryConstrained := false
		if s.Memory != nil && s.Memory.TotalBytes > 0 {
			availablePercent := 100 * float64(s.Memory.AvailableBytes) / float64(s.Memory.TotalBytes)
			memoryConstrained = availablePercent <= c.AvailableMemoryPercent.Elevated || s.Memory.AvailableBytes <= memoryPressureAvailableFloorBytes
		}
		for _, x := range []struct {
			name       string
			a          *PressureAverages
			p          ThresholdPair
			memoryOnly bool
		}{{"psi.cpu.some.avg10", s.PSI.CPU.Some, c.CPUSome, false}, {"psi.memory.some.avg60", s.PSI.Memory.Some, c.MemorySome, true}, {"psi.memory.full.avg60", s.PSI.Memory.Full, c.MemoryFull, true}, {"psi.io.full.avg10", s.PSI.IO.Full, c.IOFull, false}} {
			if x.a == nil || (x.memoryOnly && !memoryConstrained) {
				continue
			}
			value := x.a.Avg10
			if x.memoryOnly {
				value = x.a.Avg60
			}
			check(x.name, value, x.p, false)
		}
	}
	for _, d := range s.Disks {
		if d.TotalBytes > 0 {
			check("disk.free_percent:"+d.Mount, 100*float64(d.FreeBytes)/float64(d.TotalBytes), c.DiskFreePercent, true)
		}
	}
	return signals
}
