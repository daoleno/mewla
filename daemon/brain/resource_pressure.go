package brain

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/lifecycle"
	"github.com/daoleno/mewla/daemon/watcher"
)

// ResourceWorkContext enriches read-only telemetry from canonical Work ownership.
// Reading this context never admits a turn or replaces a Brain host.
func (s *Service) ResourceWorkContext(consumers []watcher.ProcessConsumer) ([]watcher.ProcessConsumer, int, int, error) {
	if s == nil || s.store == nil {
		return consumers, 0, 0, nil
	}
	// The committed image is never changed in place: its rows are only looked
	// at here, and may be after the lock is let go.
	s.store.mu.Lock()
	database := s.store.readPresentationLocked()
	s.store.mu.Unlock()
	byWorker := map[string]*Work{}
	byID := map[string]*Work{}
	queued, inflight := 0, 0
	for index := range database.BrainWork {
		item := &database.BrainWork[index]
		byID[item.ID] = item
		if item.AttemptSessionID != "" {
			old, ok := byWorker[item.AttemptSessionID]
			if !ok || item.UpdatedAt.After(old.UpdatedAt) {
				byWorker[item.AttemptSessionID] = item
			}
		}
		if item.Status == WorkOpen {
			queued++
		}
		if item.Status == WorkRunning {
			inflight++
		}
	}
	// Finished Work can have no current Attempt; accepted Turn lineage retains
	// its exact Session owner for orphan attribution without per-consumer reads.
	latest := map[string]*TurnRecord{}
	for index := range database.BrainTurns {
		turn := &database.BrainTurns[index]
		old, ok := latest[turn.SessionID]
		if !ok || turn.AcceptedAt.After(old.AcceptedAt) {
			latest[turn.SessionID] = turn
		}
	}
	for id, turn := range latest {
		if _, ok := byWorker[id]; !ok {
			if item, ok := byID[turn.WorkID]; ok {
				byWorker[id] = item
			}
		}
	}

	out := append([]watcher.ProcessConsumer{}, consumers...)
	for i := range out {
		item, ok := byWorker[out[i].WorkerID]

		// Only a tree this daemon started is a Worker's: a process that merely
		// carries a Worker id (another Mewla's, an agent's detached service) is not.
		if ok && (out[i].Owner == "worker" || out[i].Owner == "orphaned_worker") {
			out[i].WorkID = item.ID
			out[i].Title = item.Title
			if item.Status == WorkDone || item.Status == WorkCancelled {
				out[i].Status = "done"
				out[i].Owner = "orphaned_worker"
			}
		}
	}
	return out, queued, inflight, nil
}

// RouteResourcePressure records a producer event and uses the durable Host lane
// used by mewla_work_event. It never enters the user-input admission channel.
func (s *Service) RouteResourcePressure(event watcher.ResourcePressureEvent) error {
	if s == nil || s.store == nil {
		return nil
	}
	consumers, queued, inflight, err := s.ResourceWorkContext(event.Consumers)
	if err != nil {
		return err
	}
	event.Consumers = consumers
	event.Queued = queued
	event.InFlight = inflight
	event.Orphaned, _, _, err = s.ResourceWorkContext(event.Orphaned)
	if err != nil {
		return err
	}
	brief := compactResourcePressureEvent(event)
	payload, err := json.Marshal(brief)
	if err != nil {
		return err
	}
	id := resourcePressureWorkPrefix + event.SampledAt.UTC().Format("20060102T150405.000000000Z")
	if s.nowUTC().Sub(event.SampledAt) > resourcePressureQuiet {
		// A sample left pending across a long stop (a machine off for a
		// month) says nothing about the machine now: dropped, not told.
		return nil
	}
	if !s.pressureHeard.news(event) && event.State != watcher.PressureNormal {
		// No news: Brain was told of this pressure (or is waiting for the
		// person's first message to be). Nothing is made, so neither Brain
		// nor the phone hears of it again; Resources shows it as it is
		// without a model call. A Brain turn re-reads Brain's whole context
		// on the person's key: v0.4.5 took one at every flip and spent a
		// friend's Claude quota on an idle Mac (12-20).
		return nil
	}
	if err = s.supersedeResourcePressureWork(id); err != nil {
		return err
	}
	// Recovery is informational: it closes unreviewed pressure Work above and
	// needs no Brain turn. Engaged Work stays with Brain.
	if event.State == watcher.PressureNormal {
		return nil
	}
	_, _, err = s.store.EnsureWork(Work{ID: id, Title: "Machine resource pressure: " + string(event.State), Objective: "Assess the machine resource event and decide whether any Worker action is needed.", CompletionPolicy: CompletionBounded, NextAction: "Decide whether to defer dispatch, ask a Worker to release resources, or close it."})
	if err != nil {
		return err
	}
	recorded, _, err := s.store.AppendWorkEvent(WorkEvent{WorkID: id, Kind: "resource_pressure", DedupeKey: id, SourceName: "machine resource telemetry", Summary: strings.TrimSpace(fmt.Sprintf("Machine pressure changed from %s to %s. %s", event.PreviousState, event.State, event.Warning)), DetailsJSON: string(payload), PayloadRef: resourceSnapshotCommand, Actionable: true})
	if err != nil {
		return err
	}
	if recorded.HandledAt != nil || recorded.DiscardedAt != nil {
		return nil
	}
	if _, err = s.store.FSM().OpenReviewEvent(lifecycle.WorkID(id), resourcePressureReviewReason, recorded.ID, recorded.ID); err != nil {
		return err
	}
	if err = s.store.SyncWorkProjection(id); err != nil {
		return err
	}
	if !s.store.PersonHasSpoken() {
		// Brain takes it after the person's first message; until then the
		// tray says what crossed, and answering it is that first message.
		line := heldResourceLine(brief)
		if _, err = s.store.UpdateWork(id, WorkUpdate{Question: &line}); err != nil {
			return err
		}
		return nil
	}
	_, err = s.ReconcileHostLane()
	return err
}

// resourcePressureQuiet is how long pressure must stay clear before its
// return is news again.
const resourcePressureQuiet = 30 * time.Minute

// resourceHeard is the machine pressure Brain has been told of since it was
// last clear for resourcePressureQuiet: the highest state and every signal
// that crossed. The sampler tells each change of state; to Brain only a
// higher state or a new signal is news. Pressure that comes and goes, or
// falls back from critical to elevated, is the same condition (it woke Brain
// at every flip: 960 turns a day for memory pressure moving between warn and
// critical every few minutes). It lives in memory: after a restart the next
// pressure is told once.
type resourceHeard struct {
	mu        sync.Mutex
	rank      int
	signals   map[string]bool
	clearedAt time.Time
}

func pressureRank(state watcher.PressureState) int {
	switch state {
	case watcher.PressureCritical:
		return 2
	case watcher.PressureElevated:
		return 1
	}
	return 0
}

// news records event and says whether Brain has not heard it: pressure
// higher than told, or a signal not told, since pressure was last clear for
// resourcePressureQuiet. A recovery is never news (it only closes unengaged
// pressure Work).
func (h *resourceHeard) news(event watcher.ResourcePressureEvent) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	rank := pressureRank(event.State)
	if rank == 0 {
		if h.rank > 0 && h.clearedAt.IsZero() {
			h.clearedAt = event.SampledAt
		}
		return false
	}
	if !h.clearedAt.IsZero() && event.SampledAt.Sub(h.clearedAt) >= resourcePressureQuiet {
		h.rank, h.signals = 0, nil
	}
	h.clearedAt = time.Time{}
	news := rank > h.rank
	if h.signals == nil {
		h.signals = map[string]bool{}
	}
	for _, signal := range event.Crossed {
		if !h.signals[signal.Name] {
			h.signals[signal.Name] = true
			news = true
		}
	}
	h.rank = max(h.rank, rank)
	return news
}

const (
	resourcePressureWorkPrefix    = "resource-pressure:"
	resourcePressureConsumerLimit = 3
	resourcePressureOrphanLimit   = 2
	resourceSnapshotCommand       = "mewla resources --json"
)

// resourcePressureBrief is the Brain-facing event payload: the transition,
// crossed signals, machine headroom and the largest attributed consumers.
// Process rows, trend samples and PSI detail stay in mewla resources --json,
// which Brain reads only when it acts.
type resourcePressureBrief struct {
	State         watcher.PressureState    `json:"state"`
	PreviousState watcher.PressureState    `json:"previous_state"`
	SampledAt     time.Time                `json:"sampled_at"`
	Crossed       []watcher.PressureSignal `json:"crossed,omitempty"`
	MemoryFreeGiB float64                  `json:"memory_available_gib,omitempty"`
	MemoryGiB     float64                  `json:"memory_total_gib,omitempty"`
	// MemoryPressure is the kernel's normal/warn/critical verdict on a Mac,
	// where there is no PSI.
	MemoryPressure string  `json:"memory_pressure,omitempty"`
	SwapUsedGiB    float64 `json:"swap_used_gib,omitempty"`
	// HeadroomGiB is memory available plus swap free: what is left before
	// the kernel's OOM killer.
	HeadroomGiB float64 `json:"headroom_gib,omitempty"`
	// CommitPercent is what processes were promised, of RAM plus swap.
	CommitPercent float64 `json:"commit_percent,omitempty"`
	// Warning is the plain sentence about the next heavy start.
	Warning    string                  `json:"warning,omitempty"`
	CPUPercent float64                 `json:"cpu_percent,omitempty"`
	Load15     float64                 `json:"load15,omitempty"`
	Consumers  []resourceConsumerBrief `json:"consumers,omitempty"`
	Orphaned   []resourceConsumerBrief `json:"orphaned,omitempty"`
	Queued     int                     `json:"queued"`
	InFlight   int                     `json:"in_flight"`
	Snapshot   string                  `json:"snapshot"`
}

type resourceConsumerBrief struct {
	ID         string  `json:"id,omitempty"`
	WorkerID   string  `json:"worker_id,omitempty"`
	WorkID     string  `json:"work_id,omitempty"`
	Title      string  `json:"title,omitempty"`
	Owner      string  `json:"owner"`
	Status     string  `json:"status,omitempty"`
	RSSMiB     float64 `json:"rss_mib"`
	CPUPercent float64 `json:"cpu_percent,omitempty"`
	Processes  int     `json:"processes,omitempty"`
}

func compactResourcePressureEvent(event watcher.ResourcePressureEvent) resourcePressureBrief {
	brief := resourcePressureBrief{State: event.State, PreviousState: event.PreviousState, SampledAt: event.SampledAt, Queued: event.Queued, InFlight: event.InFlight, Snapshot: resourceSnapshotCommand, Warning: event.Warning}
	for _, signal := range event.Crossed {
		signal.Value = roundTo(signal.Value, 2)
		brief.Crossed = append(brief.Crossed, signal)
	}
	if memory := event.Memory; memory != nil {
		brief.MemoryFreeGiB = roundTo(float64(memory.AvailableBytes)/(1<<30), 1)
		brief.MemoryGiB = roundTo(float64(memory.TotalBytes)/(1<<30), 1)
		brief.SwapUsedGiB = roundTo(float64(memory.SwapUsedBytes)/(1<<30), 1)
		brief.HeadroomGiB = roundTo(float64(memory.Headroom())/(1<<30), 1)
		if memory.CommittedBytes > 0 && memory.TotalBytes+memory.SwapTotalBytes > 0 {
			brief.CommitPercent = roundTo(100*float64(memory.CommittedBytes)/float64(memory.TotalBytes+memory.SwapTotalBytes), 0)
		}
	}
	if event.MemoryPressure != nil {
		brief.MemoryPressure = event.MemoryPressure.Level
	}
	if cpu := event.CPU; cpu != nil {
		if cpu.UtilizationPercent != nil {
			brief.CPUPercent = roundTo(*cpu.UtilizationPercent, 0)
		}
		brief.Load15 = roundTo(cpu.Load15, 1)
	}
	brief.Consumers = compactResourceConsumers(event.Consumers, resourcePressureConsumerLimit)
	brief.Orphaned = compactResourceConsumers(event.Orphaned, resourcePressureOrphanLimit)
	return brief
}

func compactResourceConsumers(consumers []watcher.ProcessConsumer, limit int) []resourceConsumerBrief {
	if len(consumers) > limit {
		consumers = consumers[:limit]
	}
	out := make([]resourceConsumerBrief, 0, len(consumers))
	for _, consumer := range consumers {
		item := resourceConsumerBrief{WorkerID: consumer.WorkerID, WorkID: consumer.WorkID, Owner: consumer.Owner, RSSMiB: roundTo(float64(consumer.RSSBytes)/(1<<20), 0), Processes: consumer.ProcessCount}
		if item.WorkerID == "" {
			item.ID = consumer.ID
		}
		if consumer.Status != "unknown" {
			item.Status = consumer.Status
		}
		// Worker titles repeat the Session id; the worker_id field carries it.
		item.Title = compactDirectWorkEventField(strings.TrimSpace(strings.TrimSuffix(consumer.Title, " ("+consumer.WorkerID+")")), 100)
		if consumer.CPUPercent != nil {
			item.CPUPercent = roundTo(*consumer.CPUPercent, 0)
		}
		out = append(out, item)
	}
	return out
}

func roundTo(value float64, places int) float64 {
	scale := math.Pow(10, float64(places))
	return math.Round(value*scale) / scale
}

// supersedeResourcePressureWork cancels earlier pressure Work that Brain has
// not engaged: each event carries the full current state, so an unreviewed
// older transition is stale and would otherwise accumulate as open Work.
// Work Brain is reading right now or that has an Attempt is left alone; a
// result whose handling already ended is as stale as an unread one.
func (s *Service) supersedeResourcePressureWork(currentID string) error {
	items, err := s.store.ListWork()
	if err != nil {
		return err
	}
	cancelled := WorkCancelled
	next := "Superseded by " + currentID + "."
	for _, item := range items {
		if item.ID == currentID || !strings.HasPrefix(item.ID, resourcePressureWorkPrefix) ||
			item.Status == WorkDone || item.Status == WorkCancelled ||
			item.AttemptSessionID != "" || item.Review == nil ||
			(item.Review.Lease != nil && item.Review.Lease.HandlingEndedAt == nil) {
			continue
		}
		if _, err := s.UpdateWork(item.ID, WorkUpdate{Status: &cancelled, NextAction: &next}); err != nil {
			return err
		}
	}
	return nil
}

func resourcePressureDetails(kind, details string) json.RawMessage {
	if kind != "resource_pressure" || !json.Valid([]byte(details)) {
		return nil
	}
	return json.RawMessage(strings.TrimSpace(details))
}
