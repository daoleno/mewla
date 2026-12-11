package computers

import (
	"context"
	"encoding/json"
	"time"
)

// A computer that may use another shows how busy that one is: its CPU,
// memory and disk as that computer measures them (the same telemetry its own
// Resources page shows), asked over the channel while it is up. A computer
// too old to answer has no load, which the app shows as nothing, never as 0.

const methodLoad = "computer.load"

// loadEvery is how often a computer in use is asked; the answer is a sample
// its own sampler already took, so asking costs it nothing more.
var loadEvery = 20 * time.Second

// Load is one computer's resource use at SampledAt.
type Load struct {
	SampledAt time.Time `json:"sampled_at"`
	// State is its pressure state (ok, warn, critical), as its own
	// Resources page says it.
	State string `json:"state,omitempty"`
	// CPUPercent is how busy all its cores were, where the system says;
	// Load1 and Cores always come.
	CPUPercent  *float64 `json:"cpu_percent,omitempty"`
	Load1       float64  `json:"load1"`
	Cores       int      `json:"cores,omitempty"`
	MemoryTotal uint64   `json:"memory_total,omitempty"`
	MemoryUsed  uint64   `json:"memory_used,omitempty"`
	// DiskTotal and DiskFree are the disk that holds its home folder.
	DiskTotal uint64 `json:"disk_total,omitempty"`
	DiskFree  uint64 `json:"disk_free,omitempty"`
}

func (m *Manager) serveLoad(_ context.Context, _ Peer, _ json.RawMessage) (any, error) {
	if m.opts.Load == nil {
		return nil, CodedError("unavailable", "%s does not measure its load", m.name())
	}
	load, ok := m.opts.Load()
	if !ok {
		return nil, CodedError("unavailable", "%s has not measured its load yet", m.name())
	}
	return load, nil
}

// loadLoop asks the computer behind key for its load while the channel is
// up and this computer may use it. It ends with the channel, or at once when
// that computer does not know the call (an older Mewla).
func (m *Manager) loadLoop(ctx context.Context, key string) {
	defer func() {
		m.mu.Lock()
		delete(m.loads, key)
		m.mu.Unlock()
	}()
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		timer.Reset(loadEvery)
		m.mu.Lock()
		hello, ok := m.hellos[key]
		m.mu.Unlock()
		if !ok || !hello.AllowsYou {
			continue
		}
		callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		var load Load
		err := m.Call(callCtx, key, methodLoad, struct{}{}, &load)
		cancel()
		if ErrorCode(err) == "unknown_method" {
			return
		}
		if err != nil || load.SampledAt.IsZero() {
			continue
		}
		m.mu.Lock()
		m.loads[key] = load
		m.mu.Unlock()
		m.changed()
	}
}
