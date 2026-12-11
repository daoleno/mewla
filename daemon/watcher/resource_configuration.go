package watcher

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/daoleno/mewla/daemon/atomicfile"
)

// ConfigureResourceFiles installs optional persistent thresholds and the last
// notified state. Neither file contains process environments or credentials.
func (s *ResourceSampler) ConfigureResourceFiles(stateDir string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.configPath = filepath.Join(stateDir, "resource-telemetry.json")
	s.statePath = filepath.Join(stateDir, "run", "resource-pressure.json")
	raw, err := os.ReadFile(s.statePath)
	if err == nil {
		var state resourcePressureState
		if json.Unmarshal(raw, &state) == nil && state.State.Valid() {
			s.machine.State = state.State
			s.pending = state.Pending
			if state.LastNotification != nil {
				s.machine.lastNotification = state.LastNotification
			}
			// A file from before quiet flips: what it holds was told.
			s.machine.told = state.State
			if state.Told.Valid() {
				s.machine.told = state.Told
			}
			s.machine.toldSignals, s.machine.elevatedAt = state.ToldSignals, state.ElevatedAt
			// A restart (a dev reload, an update) keeps how long a climb
			// has held: it must not start the wait over.
			if state.Candidate.Valid() && !state.CandidateSince.IsZero() {
				s.machine.candidate, s.machine.since = state.Candidate, state.CandidateSince
			}
		}
	}
}

type resourcePressureState struct {
	Pending          []ResourcePressureEvent     `json:"pending,omitempty"`
	State            PressureState               `json:"state"`
	LastNotification map[PressureState]time.Time `json:"last_notification"`
	Candidate        PressureState               `json:"candidate,omitempty"`
	CandidateSince   time.Time                   `json:"candidate_since,omitempty"`
	Told             PressureState               `json:"told,omitempty"`
	ToldSignals      []string                    `json:"told_signals,omitempty"`
	ElevatedAt       time.Time                   `json:"elevated_at,omitempty"`
}

func (s *ResourceSampler) reloadResourceConfig() error {
	if s.configPath == "" {
		return nil
	}
	info, err := os.Stat(s.configPath)
	if os.IsNotExist(err) {
		if !s.configModified.IsZero() {
			s.machine.Config = ResourceThresholdsFromEnv()
			s.configModified = time.Time{}
		}
		return nil
	}
	if err != nil {
		return err
	}
	if info.ModTime() == s.configModified {
		return nil
	}
	if info.Size() > 16384 {
		return fmt.Errorf("resource threshold configuration exceeds 16 KiB")
	}
	raw, err := os.ReadFile(s.configPath)
	if err != nil {
		return err
	}
	c := ResourceThresholdsFromEnv()
	if err = json.Unmarshal(raw, &c); err != nil {
		return err
	}
	if !c.Valid() {
		return fmt.Errorf("invalid resource thresholds")
	}
	s.machine.Config = c
	s.machine.candidate = ""
	s.configModified = info.ModTime()
	return nil
}
func (s *ResourceSampler) saveResourceState() error {
	if s.statePath == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.statePath), 0700); err != nil {
		return err
	}
	state := resourcePressureState{State: s.machine.State, LastNotification: s.machine.lastNotification, Pending: s.pending, Told: s.machine.told, ToldSignals: s.machine.toldSignals, ElevatedAt: s.machine.elevatedAt}
	if s.machine.candidate != "" {
		state.Candidate, state.CandidateSince = s.machine.candidate, s.machine.since
	}
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return atomicfile.Write(s.statePath, raw, 0o600)
}

func (s *ResourceSampler) PendingResourceEvents() []ResourcePressureEvent {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]ResourcePressureEvent{}, s.pending...)
}
func (s *ResourceSampler) AcknowledgeResourceEvent(at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, event := range s.pending {
		if event.SampledAt.Equal(at) {
			s.pending = append(s.pending[:i], s.pending[i+1:]...)
			break
		}
	}
	return s.saveResourceState()
}
