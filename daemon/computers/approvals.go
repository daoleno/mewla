package computers

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// A Worker another computer started here can stop on an action its agent
// holds for approval (a permission hook). That decision is its owner's: the
// computer whose Brain started it and owns its Work (review). It goes there,
// and the answer comes back; this computer's own Brain never decides it. When
// the owner cannot be told, the person decides here, as for any Worker whose
// Brain does not answer.

const (
	methodApproval  = "worker.approval"
	methodDecide    = "worker.decide"
	methodApprovals = "worker.approvals"
	approvalWait    = 30 * time.Second
)

// ApprovalHooks connect the approvals of this computer's agents to the
// Workers across computers: Tell raises one on this computer's Brain, Decide
// answers one held here, List lists those held here.
type ApprovalHooks struct {
	Tell   func(workerID, summary string, details map[string]any) error
	Decide func(session, approvalID, optionID, basis string) error
	List   func(session string) any
}

type approvalArgs struct {
	ID         string         `json:"id"`
	Summary    string         `json:"summary,omitempty"`
	Details    map[string]any `json:"details,omitempty"`
	ApprovalID string         `json:"approval_id,omitempty"`
	OptionID   string         `json:"option_id,omitempty"`
	Basis      string         `json:"basis,omitempty"`
}

// SetApprovalHooks registers the hooks and the calls that use them.
func (m *Manager) SetApprovalHooks(hooks ApprovalHooks) {
	m.mu.Lock()
	m.approvals = hooks
	m.mu.Unlock()
	m.SetHandler(methodApproval, m.serveApproval)
	m.SetHandler(methodDecide, m.serveDecide)
	m.SetHandler(methodApprovals, m.serveApprovals)
}

// TellOwner raises a held approval of a lent Session on its owner's Brain.
// It answers false for a Session that is this computer's own.
func (m *Manager) TellOwner(session, summary string, details map[string]any) (bool, error) {
	record, ok := m.lentBySession(session)
	if !ok {
		return false, nil
	}
	if !m.lends(record.ID) {
		return true, CodedError(CodeNotAllowed, "the computer that started it may not work with this one now")
	}
	details = swapIDs(details, record.Session, record.ID)
	ctx, cancel := context.WithTimeout(context.Background(), approvalWait)
	defer cancel()
	err := m.Call(ctx, record.PeerKey, methodApproval, approvalArgs{ID: record.ID, Summary: summary, Details: details}, nil)
	return true, err
}

// serveApproval raises, on this computer's Brain, an approval held for one of
// this computer's Workers on the calling computer.
func (m *Manager) serveApproval(_ context.Context, peer Peer, raw json.RawMessage) (any, error) {
	var in approvalArgs
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	if err := m.ownWorkerThere(peer, in.ID); err != nil {
		return nil, err
	}
	m.mu.Lock()
	tell := m.approvals.Tell
	m.mu.Unlock()
	if tell == nil {
		return nil, errors.New("this computer's Brain takes no approvals")
	}
	if in.Details == nil {
		in.Details = map[string]any{}
	}
	in.Details["worker_id"] = in.ID
	return nil, tell(in.ID, in.Summary, in.Details)
}

// ownWorkerThere checks that id is this computer's Worker on peer.
func (m *Manager) ownWorkerThere(peer Peer, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	worker, ok := m.state.Remote[strings.TrimSpace(id)]
	if !ok || worker.PeerKey != peer.Key {
		return CodedError("not_found", "no such Worker")
	}
	return nil
}

// DecideRemote answers an approval held for this computer's Worker id on the
// computer it runs on. It answers false for a Worker that is not remote.
func (m *Manager) DecideRemote(id, approvalID, optionID, basis string) (bool, error) {
	key, ok := m.remoteKey(id)
	if !ok {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), approvalWait)
	defer cancel()
	return true, m.Call(ctx, key, methodDecide, approvalArgs{ID: id, ApprovalID: approvalID, OptionID: optionID, Basis: basis}, nil)
}

// ApprovalsRemote lists the approvals held for this computer's Worker id on
// the computer it runs on, into out.
func (m *Manager) ApprovalsRemote(id string, out any) (bool, error) {
	key, ok := m.remoteKey(id)
	if !ok {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), approvalWait)
	defer cancel()
	return true, m.Call(ctx, key, methodApprovals, approvalArgs{ID: id}, out)
}

func (m *Manager) remoteKey(id string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	worker, ok := m.state.Remote[strings.TrimSpace(id)]
	if !ok || worker.Gone {
		return "", false
	}
	return worker.PeerKey, true
}

// serveDecide answers, as the owner's Brain, an approval a lent Session holds.
func (m *Manager) serveDecide(_ context.Context, peer Peer, raw json.RawMessage) (any, error) {
	var in approvalArgs
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	record, err := m.lentFor(peer, in.ID)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	decide := m.approvals.Decide
	m.mu.Unlock()
	if decide == nil {
		return nil, errors.New("this computer holds no approvals")
	}
	return nil, decide(record.Session, in.ApprovalID, in.OptionID, in.Basis)
}

func (m *Manager) serveApprovals(_ context.Context, peer Peer, raw json.RawMessage) (any, error) {
	var in approvalArgs
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	record, err := m.lentFor(peer, in.ID)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	list := m.approvals.List
	m.mu.Unlock()
	if list == nil {
		return []any{}, nil
	}
	return swapIDs(list(record.Session), record.Session, record.ID), nil
}
