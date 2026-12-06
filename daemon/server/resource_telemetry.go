package server

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/userunit"
	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/gorilla/websocket"
)

func (s *Server) SetResourceSampler(sampler *watcher.ResourceSampler) { s.resourceSampler = sampler }

// GuardChildrenFromOOM has every resource sample raise the oom_score_adj of
// what the daemon started above its own (userunit.RaiseChildrenOOMScore).
// Only the daemon itself turns it on: a test's cgroup is its runner's.
func (s *Server) GuardChildrenFromOOM() { s.oomGuard = true }

func (s *Server) resourceTelemetryPayload(requestID string) map[string]any {
	snap := s.resourceSampler.Snapshot()
	if s.brain != nil {
		if consumers, _, _, err := s.brain.ResourceWorkContext(snap.Consumers); err == nil {
			snap.Consumers = consumers
		}
	}
	raw, _ := json.Marshal(snap)
	var payload map[string]any
	_ = json.Unmarshal(raw, &payload)
	if holds := s.holds(time.Now()); holds != nil {
		payload["holds"] = holds
	}
	payload["type"] = "resource_telemetry"
	if requestID != "" {
		payload["request_id"] = requestID
	}
	return payload
}
func (s *Server) handleGetResourceTelemetry(conn *websocket.Conn, raw clientMessage) {
	if s.resourceSampler == nil || s.resourceSampler.Snapshot().SampledAt.IsZero() {
		s.sendErrorWithRequestID(conn, raw.RequestID, "resource_telemetry_unavailable", "The first resource sample is not available yet")
		return
	}
	s.sendJSON(conn, s.resourceTelemetryPayload(raw.RequestID))
}
func (s *Server) handleResourceTelemetryHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if _, ok := s.authenticateRequest(w, r, "mewla-resource-telemetry"); !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if s.resourceSampler == nil || s.resourceSampler.Snapshot().SampledAt.IsZero() {
		http.Error(w, "resource telemetry unavailable", http.StatusServiceUnavailable)
		return
	}
	s.writeJSONWithAssertion(w, http.StatusOK, "mewla-resource-telemetry", s.resourceTelemetryPayload(""))
}
func (s *Server) runResourceTelemetry(ctx context.Context) {
	if s.resourceSampler == nil {
		return
	}
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	wake := make(chan struct{}, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-ctx.Done():
				return
			case <-wake:
				if s.brain == nil {
					continue
				}
				for _, event := range s.resourceSampler.PendingResourceEvents() {
					if ctx.Err() != nil {
						return
					}
					if err := s.brain.RouteResourcePressure(event); err != nil {
						logger.Warn("Brain resource pressure delivery deferred", applog.Err(err))
						break
					}
					if err := s.resourceSampler.AcknowledgeResourceEvent(event.SampledAt); err != nil {
						logger.Warn("could not persist resource event acknowledgement", applog.Err(err))
					}
				}
			}
		}
	}()
	defer func() { <-done }()
	for {
		// What the daemon started (its browser, display, judges, builds) goes
		// before it when memory runs out; a new child is raised within a tick.
		if s.oomGuard {
			_, _ = userunit.RaiseChildrenOOMScore()
		}
		s.resourceSampler.Sample(s.watcher, time.Now().UTC())
		select {
		case wake <- struct{}{}:
		default:
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
