package watcher

import (
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/google/uuid"
)

// A poll can see the answer that ends the outage before it gets to a
// Session whose own timer fired during it. Give those Sessions a few more
// polls, including after restart. Never revisit arbitrary old failures.
func (w *Watcher) checkSettledSession(item preparedPollWorker, turn TurnSnapshot) bool {
	a := w.availability()
	a.mu.Lock()
	defer a.mu.Unlock()
	st := a.state[workerProviderFamily(item.workerSnap.Command)]
	return st.active() || st != nil && !st.Ended.IsZero() && item.now.Sub(st.Ended) < 5*time.Minute &&
		item.workerSnap.Delegated && turn.Status == TurnDone && turn.SettledAt != nil && turn.SettledAt.Before(st.Ended)
}

func (w *Watcher) refusedDuringOutage(family string, at time.Time) bool {
	a := w.availability()
	a.mu.Lock()
	defer a.mu.Unlock()
	st := a.state[family]
	if st.active() {
		return !at.Before(st.Since)
	}
	return st != nil && !st.PreviousSince.IsZero() && !at.Before(st.PreviousSince) && at.Before(st.Ended)
}

// An agent's timer or background completion can start an Activity after
// its delegated Turn reported Done. The old Turn stays Done. A deterministic
// admission token fences the new input even if the process dies after typing
// but before recording the session.auto_resumed event.
func (w *Watcher) resumeIndependentActivity(item probedPollWorker, s *turnRecoverySupervisor, ledger TurnRecoveryLedger) bool {
	t, p := item.turn, item.provider
	if !item.hasTurn || t.Status != TurnDone || t.SettledAt == nil || !t.SignalProtocol || t.Reclaimed ||
		item.turnErr != nil || !item.alive || item.workerSnap.Hidden || !item.workerSnap.Delegated || len(item.pending) != 0 ||
		p.ID == "" || p.ID == t.ActivityID || !p.StartedAt.After(*t.SettledAt) || !providerActivityTerminal(p.Status) ||
		p.ProbeState != ProbeStateOK || p.Error == nil || !familyRefusal(*p.Error) ||
		item.activity.State == classifier.StateBlocked || classifier.AgentWorkingOnScreen(item.content) {
		return false
	}
	family := workerProviderFamily(item.workerSnap.Command)
	if !w.refusedDuringOutage(family, p.SettledAt) {
		return false
	}
	owner, ok := ledger.(interface {
		SessionWorkLedger
		InputAdmissionLedger
		TurnLedger
	})
	if !ok {
		return false
	}
	key := item.id + "\x00" + t.TurnID + "\x00" + p.ID
	s.mu.Lock()
	if s.inflight[item.id] || item.now.Before(s.nextCheck[key]) {
		s.mu.Unlock()
		return true
	}
	s.inflight[item.id] = true
	s.mu.Unlock()
	s.recheck(item.id, key, item.now.Add(turnRecoveryRecheck))
	s.run(func() {
		defer func() { s.mu.Lock(); delete(s.inflight, item.id); s.mu.Unlock() }()
		workID, open := owner.ActiveWorkOfSession(item.id)
		if !open {
			return
		}
		current, found, err := owner.Turn(item.id)
		if err != nil || !found || current.TurnID != t.TurnID || current.Status != TurnDone {
			return
		}
		pending, err := owner.PendingInputAdmissions(item.id)
		if err != nil || len(pending) != 0 {
			return
		}
		resumeID := "turn:" + uuid.NewSHA1(uuid.NameSpaceOID, []byte(key)).String()
		if previous, exists, err := owner.InputAdmission(item.id, resumeID); err != nil || (exists && previous.State != InputAdmissionAborted) {
			return
		}
		if granted, _ := w.ProviderProbe(family, item.now); !granted {
			return
		}
		w.submitRecovery(ledger, s, item.id, workID, "activity:"+p.ID, resumeID, 1, "provider refused a background wake", TurnContinuationPrompt)
	})
	return true
}
