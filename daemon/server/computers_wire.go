package server

import (
	"context"
	"github.com/daoleno/mewla/daemon/actor"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/asks"
	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/computers"
	"github.com/daoleno/mewla/daemon/remote"
	"github.com/gorilla/websocket"
)

// openRequestsTTL bounds how often the count is projected: every computer
// channel asks for it each tick.
const openRequestsTTL = 5 * time.Second

type openRequestsCache struct {
	mu    sync.Mutex
	at    time.Time
	count int
}

// OpenRequestCount is how many requests on this computer wait for the
// person, the count other computers show beside its name ("1 needs you")
// and the red dot on their cat: openRequestsOf. A blocked action Brain holds
// is Brain's, not the person's, until Brain hands it over. DSH interactions
// are not counted (they live in the Session's own runtime).
func (s *Server) OpenRequestCount() int {
	s.openRequests.mu.Lock()
	defer s.openRequests.mu.Unlock()
	now := time.Now()
	if !s.openRequests.at.IsZero() && now.Sub(s.openRequests.at) < openRequestsTTL {
		return s.openRequests.count
	}
	s.openRequests.count = s.countOpenRequests(now)
	s.openRequests.at = now
	return s.openRequests.count
}

func (s *Server) countOpenRequests(now time.Time) int {
	var current []brain.CurrentWork
	var asked []asks.Ask
	var host *classifier.Worker
	if s.brain != nil {
		if snapshot, err := s.liveSnapshot(); err == nil {
			current, asked = snapshot.CurrentWork, snapshot.Asks
		}
		if hostID := s.brain.CurrentHostSessionID(); hostID != "" {
			host = s.lookupWorker(hostID)
		}
	}
	return openRequestsOf(current, asked, host, s.currentVisibleWorkerSessions(), s.pendingApprovals, now)
}

// openRequestsOf is the needs-you count, the one rule the app's Needs you
// list follows too (client/core/tray/model.ts requestsOf; both are held to
// client/core/tray/testdata/needs-you.json):
//
//   - each Work that asks a question and is not done, cancelled or snoozed,
//     whatever kind it is (Brain's resource checks included): a question is
//     always the person's to answer, and the app shows it under Needs you;
//   - Brain's own Session, one while it is blocked on an identified prompt;
//   - each visible Session: its pending decisions (an AskUserQuestion is not
//     one: it is the prompt on its terminal), else one when it asks the owner
//     (asksOwner: a prompt on its terminal, or needs_attention on a Session
//     the owner started; a delegated Worker's own report is Brain's).
func openRequestsOf(current []brain.CurrentWork, asked []asks.Ask, host *classifier.Worker, workers []*classifier.Worker, approvals func(workerID string) []ApprovalWire, now time.Time) int {
	count := openWorkQuestions(current, now)
	for _, ask := range asked {
		if ask.State == asks.Open {
			count++
		}
	}
	if host != nil && host.State == classifier.StateBlocked && host.Prompt != nil {
		count++
	}
	for _, worker := range workers {
		if worker == nil || worker.Hidden {
			continue
		}
		decisions := 0
		if approvals != nil {
			for _, approval := range approvals(worker.ID) {
				if !isQuestionApprovalWire(approval) {
					decisions++
				}
			}
		}
		switch {
		case decisions > 0:
			count += decisions
		case asksOwner(worker, 0):
			count++
		}
	}
	return count
}

// isQuestionApprovalWire is an agent's question to the person
// (AskUserQuestion) listed with its decisions: the app answers it as the
// prompt on the Session's terminal, so it is that one request, not another.
func isQuestionApprovalWire(approval ApprovalWire) bool {
	return strings.EqualFold(strings.TrimSpace(approval.Tool), "askuserquestion")
}

func openWorkQuestions(current []brain.CurrentWork, now time.Time) int {
	count := 0
	for _, item := range current {
		if strings.TrimSpace(item.Question) == "" || item.Status == brain.WorkDone || item.Status == brain.WorkCancelled {
			continue
		}
		if item.SnoozedUntil != nil && item.SnoozedUntil.After(now) {
			continue
		}
		count++
	}
	return count
}

// computerWire is one paired computer as the app's computer page reads it.
type computerWire struct {
	DaemonID string     `json:"daemon_id,omitempty"`
	Name     string     `json:"name"`
	Online   bool       `json:"online"`
	LastSeen *time.Time `json:"last_seen,omitempty"`
	// OpenRequests is reported by the computer itself over its live channel:
	// absent while offline or from a computer that predates it (unknown,
	// never zero).
	OpenRequests *int   `json:"open_requests,omitempty"`
	Version      string `json:"version,omitempty"`
	// Load is how busy it is (CPU, memory, disk), from a computer this one
	// may use that reports it; absent otherwise.
	Load *computers.Load `json:"load,omitempty"`
	// AllowedThere: whether that computer lets this one start Workers there,
	// as it last said; absent while unknown. Its page says so when it stops.
	AllowedThere *bool `json:"allowed_there,omitempty"`
	// Direction is who dialed whom: outbound (this computer uses it) or
	// inbound (it paired into this one). Allowed: the person let it start
	// Workers here (an inbound one without it waits for their yes, in
	// Settings › Permissions). DeviceID is an inbound one's device here.
	Direction string `json:"direction,omitempty"`
	Allowed   bool   `json:"allowed"`
	DeviceID  string `json:"device_id,omitempty"`
	// AddedBy is the Session that paired it here, and when; absent when the person did.
	AddedBy actor.Actor `json:"added_by,omitzero"`
	AddedAt *time.Time  `json:"added_at,omitempty"`
	// OS and Distro are what it said it runs ("darwin", "linux" and
	// "manjaro"): the app draws its mark. Absent until it has said.
	OS     string `json:"os,omitempty"`
	Distro string `json:"distro,omitempty"`
}

// systemWire is what this computer runs, for the app's mark of it.
type systemWire struct {
	OS     string `json:"os"`
	Distro string `json:"distro,omitempty"`
}

// connectionWire is this computer's remote access connection, from
// remote-status.json. Absent when remote access is off.
type connectionWire struct {
	Phase         string     `json:"phase"`
	Relay         string     `json:"relay,omitempty"`
	Cause         string     `json:"cause,omitempty"`
	ConnectedAt   *time.Time `json:"connected_at,omitempty"`
	LastFailure   string     `json:"last_failure,omitempty"`
	LastFailureAt *time.Time `json:"last_failure_at,omitempty"`
}

func (s *Server) computersMessage(requestID string) map[string]any {
	peers := []computerWire{}
	if s.computers != nil {
		if result, err := s.computers.Handle(context.Background(), computers.Request{Action: "list"}); err == nil {
			for _, view := range result.Computers {
				system, distro := "", ""
				if view.Caps != nil {
					system, distro = view.Caps.OS, view.Caps.Distro
				}
				peers = append(peers, computerWire{
					OS: system, Distro: distro,
					DaemonID: view.DaemonID, Name: view.Name, Online: view.Online,
					LastSeen: view.LastSeen, OpenRequests: view.OpenRequests, Version: view.Version, Load: view.Load,
					AllowedThere: view.AllowedThere, Direction: view.Direction, Allowed: view.Allowed, DeviceID: view.DeviceID,
					AddedBy: view.AddedBy, AddedAt: view.AddedAt,
				})
			}
		}
	}
	message := map[string]any{
		"type":          "computers",
		"computers":     peers,
		"open_requests": s.OpenRequestCount(),
		// This computer shows its Workers on other computers in their Terminal
		// view (remote_terminal.go); an app opens them here, not there.
		"remote_terminal": true,
		// What this computer runs: the app draws its mark beside its name.
		"system": s.systemOf(),
	}
	if requestID != "" {
		message["request_id"] = requestID
	}
	if s.auth != nil {
		if status, ok := remote.LoadStatus(s.auth.StorageDir()); ok {
			message["connection"] = connectionWire{
				Phase: status.Phase, Relay: status.Relay, Cause: status.LastError,
				ConnectedAt: status.ConnectedAt, LastFailure: status.LastFailure, LastFailureAt: status.LastFailureAt,
			}
		}
	}
	return message
}

// systemOf is what this computer runs, as its computers frame says it.
func (s *Server) systemOf() systemWire {
	system, distro := computers.ThisSystem()
	return systemWire{OS: system, Distro: distro}
}

func (s *Server) handleComputersList(conn *websocket.Conn, raw clientMessage) {
	s.sendJSON(conn, s.computersMessage(raw.RequestID))
}

// NotifyComputers tells every app what the computer page shows changed: a
// paired computer came or went or reported a new count, or this computer's
// connection changed.
func (s *Server) NotifyComputers() {
	s.broadcastJSON(s.computersMessage(""))
}
