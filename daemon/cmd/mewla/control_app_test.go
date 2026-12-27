package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/computers"
	"github.com/daoleno/mewla/daemon/control"
	"github.com/daoleno/mewla/daemon/lifecycle"
	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/daoleno/mewla/daemon/work"
)

type fakeControlWatcher struct {
	// resolveMu guards what resolveOwned touches: a list asks Workers on
	// other computers at once.
	resolveMu sync.Mutex
	// remoteDelay is how long a Worker on another computer takes to answer.
	remoteDelay       time.Duration
	workers           map[string]*classifier.Worker
	created           []watcher.CreateSessionOptions
	sent              []fakeControlSend
	killed            []string
	captures          map[string]string
	receipts          map[string]string
	progress          []fakeControlProgress
	sendErr           error
	createErr         error
	killErr           error
	killLeavesLive    bool
	reportKillMissing bool
	probeErr          error
	probePresence     *watcher.SessionPresence
	dropWorkerOnSend  bool
	ready             []fakeControlSend
	submitted         []fakeControlSend
	onCreate          func(string)
	turnStore         *brain.Store
	ownershipErr      error
	ownershipCalls    []string
	// mutationChecks are the Sessions checked at the mutation boundary
	// (ResolveOwnedGeneration itself), which may take a live Turn's control.
	mutationChecks    []string
	budgetedSubmitErr error
	// delegatedErr is what SubmitDelegatedInput returns, submitting nothing, when set (a ledger's refusal).
	delegatedErr error
	// reclaimed are the Sessions Mewla closed after their Work was completed.
	reclaimed map[string]bool
	// idle are the Sessions that sit idle at their prompt.
	idle              map[string]bool
	budgetedCalls     int
	delegatedResultID string
}

type fakeControlSend struct {
	id   string
	text string
}

type fakeControlProgress struct {
	id       string
	progress classifier.WorkerProgress
}

func assertDelegatedLifecyclePayload(t *testing.T, payload, original string) string {
	t.Helper()
	prefix := original + "\n\nMewla delegated turn contract:\n"
	if !strings.HasPrefix(payload, prefix) {
		t.Fatalf("original bytes or turn boundary changed: %q", payload)
	}
	_, tail, found := strings.Cut(strings.TrimPrefix(payload, prefix), "--turn-id ")
	fields := strings.Fields(tail)
	if !found || len(fields) == 0 || !strings.HasPrefix(fields[0], "turn:") {
		t.Fatalf("missing exact turn argument: %q", payload)
	}
	identity := fields[0]
	if strings.Count(strings.TrimPrefix(payload, prefix), identity) != 1 {
		t.Fatalf("duplicate turn identity: %q", payload)
	}
	return identity
}

func TestDelegatedLifecyclePayloadNeverSubstitutesAnOlderTurn(t *testing.T) {
	const candidate = "turn:nextAttempt"
	payload := watcher.DelegatedLifecyclePayload("follow-up", candidate)
	if assertDelegatedLifecyclePayload(t, payload, "follow-up") != candidate {
		t.Fatalf("follow-up payload lost exact candidate token: %q", payload)
	}

	fw := newFakeControlWatcher()
	fw.delegatedResultID = "turn:older"
	fw.workers["worker:@1"] = &classifier.Worker{ID: "worker:@1", Delegated: true}
	app := &controlApp{watcher: fw}
	generated, err := app.submitWorkerHandoff("worker:@1", "codex", "follow-up", "", false)
	if err == nil || generated == fw.delegatedResultID ||
		!strings.Contains(err.Error(), "accepted non-exact turn identity") {
		t.Fatalf("older accepted identity generated=%q err=%v", generated, err)
	}
	if len(fw.submitted) != 1 || !strings.Contains(fw.submitted[0].text, "--turn-id "+generated) ||
		strings.Contains(fw.submitted[0].text, "--turn-id "+fw.delegatedResultID) {
		t.Fatalf("submitted payload substituted older identity: generated=%q calls=%#v", generated, fw.submitted)
	}
}

func newFakeControlWatcher() *fakeControlWatcher {
	return &fakeControlWatcher{
		workers:  map[string]*classifier.Worker{},
		captures: map[string]string{},
		receipts: map[string]string{},
	}
}

func newControlBrainStore(t *testing.T) *brain.Store {
	t.Helper()
	store, err := brain.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func admitControlWorkOwner(t *testing.T, store *brain.Store, workID, sessionID string) string {
	t.Helper()
	acceptedAt := time.Now().UTC().Add(-time.Second)
	turnID := sessionID + ":turn:fixture"
	digest := strings.Repeat("a", 64)
	pending, created, err := store.PrepareInputAdmission(watcher.InputAdmission{
		WorkID: workID, SessionID: sessionID, ProposedTurnID: turnID, Receipt: turnID,
		PayloadSHA256: digest, ProcessIdentity: "process-identity", PaneGeneration: "pane-generation",
		AcceptedAt: acceptedAt, Mode: watcher.InputAdmissionFresh,
	})
	if err != nil || !created {
		t.Fatalf("prepare fixture owner=(%+v, %v, %v)", pending, created, err)
	}
	if _, err := store.ResolveInputAdmission(watcher.InputAdmissionResolution{
		SessionID: sessionID, ProposedTurnID: turnID, Receipt: turnID,
		PayloadSHA256: digest, ActivityID: "activity-fixture",
		Admission: watcher.TurnAdmission{
			Stream: "provider", ID: "admission-fixture", Cursor: 1,
			SHA256: digest, At: acceptedAt.Add(time.Millisecond),
		},
		ResolvedAt: acceptedAt.Add(time.Millisecond),
	}); err != nil {
		t.Fatalf("resolve fixture owner: %v", err)
	}
	return turnID
}

func resolveControlHostClaim(t *testing.T, store *brain.Store, claimed brain.WorkReviewAction) {
	t.Helper()
	acceptedAt := time.Now().UTC()
	if claimed.ClaimedAt != nil {
		acceptedAt = claimed.ClaimedAt.UTC()
	}
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte("Host claim "+claimed.EventID)))
	pending, created, err := store.PrepareInputAdmission(watcher.InputAdmission{
		WorkID: claimed.WorkID, SessionID: claimed.DeliveryHostSessionID,
		ProposedTurnID: claimed.ProviderTurnID, Receipt: claimed.ProviderTurnID, ClaimToken: claimed.HandlingID,
		PayloadSHA256: digest, ProcessIdentity: "host-process-identity", PaneGeneration: "host-pane-generation",
		AcceptedAt: acceptedAt, Mode: watcher.InputAdmissionFresh,
	})
	if err != nil || !created {
		t.Fatalf("prepare Host claim created=%v err=%v", created, err)
	}
	resolvedAt := acceptedAt.Add(time.Millisecond)
	if _, err := store.ResolveInputAdmission(watcher.InputAdmissionResolution{
		SessionID: claimed.DeliveryHostSessionID, ProposedTurnID: claimed.ProviderTurnID,
		Receipt: claimed.ProviderTurnID, PayloadSHA256: pending.PayloadSHA256,
		ActivityID: "host-activity-" + claimed.ProviderTurnID,
		Admission: watcher.TurnAdmission{
			Stream: "provider", ID: "host-admission-" + claimed.ProviderTurnID, Cursor: 1,
			SHA256: pending.PayloadSHA256, At: resolvedAt,
		},
		ResolvedAt: resolvedAt,
	}); err != nil {
		t.Fatalf("resolve Host claim: %v", err)
	}
}

func (w *fakeControlWatcher) Workers() []*classifier.Worker {
	out := make([]*classifier.Worker, 0, len(w.workers))
	for _, worker := range w.workers {
		cp := *worker
		out = append(out, &cp)
	}
	return out
}

func (w *fakeControlWatcher) GetWorker(id string) *classifier.Worker {
	worker := w.workers[id]
	if worker == nil {
		return nil
	}
	cp := *worker
	return &cp
}

func (w *fakeControlWatcher) SessionIdleAtPrompt(sessionID string) bool {
	return w.idle[sessionID]
}

func (w *fakeControlWatcher) ScreenAtEmptyPrompt(sessionID string) (bool, error) {
	return w.idle[sessionID], nil
}

func (w *fakeControlWatcher) HasSession(target string) bool {
	presence, err := w.ProbeSession(target)
	return err == nil && presence == watcher.SessionPresencePresent
}

func (w *fakeControlWatcher) ProbeSession(target string) (watcher.SessionPresence, error) {
	if w.probeErr != nil {
		return watcher.SessionPresenceUnknown, w.probeErr
	}
	if w.probePresence != nil {
		return *w.probePresence, nil
	}
	if _, ok := w.workers[target]; ok {
		return watcher.SessionPresencePresent, nil
	}
	return watcher.SessionPresenceAbsent, nil
}

func (w *fakeControlWatcher) ResolveDelegatedAbsence(target string) (bool, error) {
	presence, err := w.ProbeSession(target)
	if err != nil {
		return false, err
	}
	return presence == watcher.SessionPresenceAbsent, nil
}

func (w *fakeControlWatcher) CreateSession(_ string, opts watcher.CreateSessionOptions) (string, error) {
	if w.createErr != nil {
		w.created = append(w.created, opts)
		return "", w.createErr
	}
	id := fmt.Sprintf(
		"mewla-worker-%s:@%d",
		strings.ToLower(strings.ReplaceAll(opts.Name, " ", "-")),
		len(w.created)+1,
	)
	w.created = append(w.created, opts)
	w.workers[id] = &classifier.Worker{
		ID:        id,
		Name:      opts.Name + " (" + id + ")",
		State:     classifier.StateRunning,
		Summary:   "Session starting",
		Cwd:       opts.Cwd,
		Command:   opts.Command,
		Hidden:    opts.Hidden,
		Delegated: opts.Delegated && !opts.Hidden,
		UpdatedAt: time.Date(2026, 5, 27, 9, 0, 0, 0, time.UTC),
	}
	if w.onCreate != nil {
		w.onCreate(id)
	}
	return id, nil
}

func (w *fakeControlWatcher) ReportWorkerProgress(id string, progress classifier.WorkerProgress) (*classifier.Worker, string, error) {
	worker, err := w.UpdateWorkerProgress(id, progress)
	return worker, "", err
}

func (w *fakeControlWatcher) UpdateWorkerProgress(id string, progress classifier.WorkerProgress) (*classifier.Worker, error) {
	worker := w.workers[id]
	if worker == nil {
		return nil, os.ErrNotExist
	}
	w.progress = append(w.progress, fakeControlProgress{id: id, progress: progress})
	classifier.ApplyProgress(worker, progress, time.Date(2026, 6, 8, 9, 0, 0, 0, time.UTC))
	cp := *worker
	return &cp, nil
}

func (w *fakeControlWatcher) RebindDelegatedTurnProjection(id string) (*classifier.Worker, error) {
	worker := w.workers[id]
	if worker == nil {
		return nil, os.ErrNotExist
	}
	worker.State = classifier.StateRunning
	worker.Summary = "Delegated turn running"
	worker.Attention = "none"
	worker.NeedsAttention = false
	worker.Phase = ""
	worker.TaskClass = ""
	worker.EventKind = ""
	worker.DetailsJSON = ""
	worker.LastProgressAt = nil
	worker.ExpectedNextCheckAt = nil
	worker.LeaseSeconds = 0
	cp := *worker
	return &cp, nil
}

func (w *fakeControlWatcher) RecordWorkerInputDispatched(id, turnID string, handoffStartedAt time.Time, phase, summary string) (*classifier.Worker, error) {
	worker := w.workers[id]
	if worker == nil {
		return nil, os.ErrNotExist
	}
	if worker.LastProgressAt == nil || worker.LastProgressAt.Before(handoffStartedAt) {
		worker.State = classifier.StateRunning
		worker.Summary = summary
		worker.Phase = phase
		worker.Attention = "none"
		worker.NeedsAttention = false
		worker.TaskClass = ""
		worker.EventKind = ""
		worker.DetailsJSON = ""
		worker.LastProgressAt = nil
		worker.ExpectedNextCheckAt = nil
		worker.LeaseSeconds = 0
	}
	cp := *worker
	return &cp, nil
}

func (w *fakeControlWatcher) SessionReclaimed(sessionID string) bool { return w.reclaimed[sessionID] }

func (w *fakeControlWatcher) SendInput(sessionID, text string) error {
	w.sent = append(w.sent, fakeControlSend{id: sessionID, text: text})
	if w.dropWorkerOnSend {
		delete(w.workers, sessionID)
	}
	return w.sendErr
}

func (w *fakeControlWatcher) SendInputWithReceiptResult(sessionID, text, receipt string) (watcher.InputResult, error) {
	if w.receipts[sessionID] == receipt {
		return watcher.InputResult{Outcome: watcher.InputAccepted, Receipt: receipt}, nil
	}
	if err := w.SendInput(sessionID, text); err != nil {
		return watcher.InputResult{Outcome: watcher.InputOutcomeFromError(err), Receipt: receipt}, err
	}
	w.receipts[sessionID] = receipt
	return watcher.InputResult{Outcome: watcher.InputAccepted, Receipt: receipt}, nil
}

func (w *fakeControlWatcher) SendInputWithReceiptWhenReadyResult(
	sessionID, _ string, text string,
	receiptFor watcher.InputReceiptForGeneration,
) (watcher.InputResult, watcher.OwnedGeneration, error) {
	owned, err := w.ResolveBrainHostGeneration(sessionID)
	if err != nil {
		return watcher.InputResult{Outcome: watcher.InputNotSubmitted}, watcher.OwnedGeneration{}, err
	}
	result, err := w.SendInputWithReceiptResult(sessionID, text, receiptFor(owned))
	return result, owned, err
}

func (w *fakeControlWatcher) InputReceiptResult(_ string, receipt string) (watcher.InputResult, bool, error) {
	for _, current := range w.receipts {
		if current == receipt {
			return watcher.InputResult{Outcome: watcher.InputAccepted, Receipt: receipt}, true, nil
		}
	}
	return watcher.InputResult{Outcome: watcher.InputNotSubmitted, Receipt: receipt}, false, nil
}

func (w *fakeControlWatcher) SendInputWhenReady(sessionID, _ string, text string) error {
	w.ready = append(w.ready, fakeControlSend{id: sessionID, text: text})
	return w.SendInput(sessionID, text)
}

func (w *fakeControlWatcher) submitInput(sessionID, payload string) error {
	w.submitted = append(w.submitted, fakeControlSend{id: sessionID, text: payload})
	return w.SendInput(sessionID, payload)
}

func (w *fakeControlWatcher) SubmitDelegatedInput(
	sessionID, payload, turnID string,
	_ time.Time,
) (watcher.InputResult, error) {
	if w.delegatedErr != nil {
		return watcher.InputResult{Outcome: watcher.InputNotSubmitted, Receipt: turnID}, w.delegatedErr
	}
	err := w.submitInput(sessionID, payload)
	resultTurnID := turnID
	if w.delegatedResultID != "" {
		resultTurnID = w.delegatedResultID
	}
	return watcher.InputResult{
		Outcome: watcher.InputOutcomeFromError(err),
		Receipt: turnID,
		TurnID:  resultTurnID,
	}, err
}

func (w *fakeControlWatcher) SubmitDelegatedInputWhenReady(
	sessionID, _ string, payload, workID, turnID string,
	acceptedAt time.Time,
) (watcher.InputResult, error) {
	if w.turnStore != nil {
		digest := strings.Repeat("b", 64)
		pending, created, prepareErr := w.turnStore.PrepareInputAdmission(watcher.InputAdmission{
			WorkID: workID, SessionID: sessionID, ProposedTurnID: turnID, Receipt: turnID,
			PayloadSHA256: digest, ProcessIdentity: "process-identity", PaneGeneration: "pane-generation",
			AcceptedAt: acceptedAt, Mode: watcher.InputAdmissionFresh, SignalProtocol: true,
		})
		if prepareErr != nil {
			result := watcher.InputResult{Outcome: watcher.InputNotSubmitted, Receipt: turnID, TurnID: turnID}
			return result, &watcher.InputSubmissionError{Result: result, Cause: prepareErr}
		}
		if !created {
			result := watcher.InputResult{Outcome: watcher.InputAmbiguous, Receipt: turnID, TurnID: turnID}
			return result, &watcher.InputSubmissionError{Result: result, Cause: errors.New("pending submission was not freshly prepared")}
		}
		if err := w.submitInput(sessionID, payload); err != nil {
			outcome := watcher.InputOutcomeFromError(err)
			if outcome == watcher.InputNotSubmitted {
				if _, abortErr := w.turnStore.AbortInputAdmission(sessionID, turnID, turnID, pending.PayloadSHA256); abortErr != nil {
					outcome = watcher.InputAmbiguous
					err = errors.Join(err, abortErr)
				}
			}
			result := watcher.InputResult{Outcome: outcome, Receipt: turnID, TurnID: turnID}
			return result, &watcher.InputSubmissionError{Result: result, Cause: err}
		}
		if _, err := w.turnStore.ResolveInputAdmission(watcher.InputAdmissionResolution{
			SessionID: sessionID, ProposedTurnID: turnID, Receipt: turnID,
			PayloadSHA256: pending.PayloadSHA256, ActivityID: "activity-accepted",
			Admission: watcher.TurnAdmission{
				Stream: "provider", ID: "admission-accepted", Cursor: 1,
				SHA256: pending.PayloadSHA256, At: acceptedAt.Add(time.Millisecond),
			},
			ResolvedAt: acceptedAt.Add(time.Millisecond),
		}); err != nil {
			result := watcher.InputResult{Outcome: watcher.InputAmbiguous, Receipt: turnID, TurnID: turnID}
			return result, &watcher.InputSubmissionError{Result: result, Cause: err}
		}
		return watcher.InputResult{Outcome: watcher.InputAccepted, Receipt: turnID, TurnID: turnID}, nil
	}
	err := w.submitInput(sessionID, payload)
	resultTurnID := turnID
	if w.delegatedResultID != "" {
		resultTurnID = w.delegatedResultID
	}
	return watcher.InputResult{
		Outcome: watcher.InputOutcomeFromError(err),
		Receipt: turnID,
		TurnID:  resultTurnID,
	}, err
}

func (w *fakeControlWatcher) SubmitDelegatedInputWhenReadyBudgeted(
	sessionID, command, payload, workID, turnID string,
	acceptedAt time.Time,
	_ time.Duration,
) (watcher.InputResult, error) {
	w.budgetedCalls++
	if w.budgetedSubmitErr != nil {
		return watcher.InputResult{
			Outcome: watcher.InputOutcomeFromError(w.budgetedSubmitErr),
			Receipt: turnID,
			TurnID:  turnID,
		}, w.budgetedSubmitErr
	}
	return w.SubmitDelegatedInputWhenReady(sessionID, command, payload, workID, turnID, acceptedAt)
}

func (w *fakeControlWatcher) SubmitDelegatedWorkInput(
	sessionID, payload, workID, turnID, purpose, purposeID string,
	acceptedAt time.Time,
) (watcher.InputResult, error) {
	if w.turnStore == nil {
		return w.SubmitDelegatedInput(sessionID, payload, turnID, acceptedAt)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(payload)))
	pending, created, err := w.turnStore.PrepareInputAdmission(watcher.InputAdmission{
		WorkID: workID, SessionID: sessionID, ProposedTurnID: turnID, Receipt: turnID,
		PayloadSHA256: digest, ProcessIdentity: "process-identity", PaneGeneration: "pane-generation",
		AcceptedAt: acceptedAt, Mode: watcher.InputAdmissionFresh, SignalProtocol: true,
		Purpose: purpose, PurposeID: purposeID,
	})
	if err != nil || !created {
		if err == nil && pending.State == watcher.InputAdmissionResolved &&
			pending.WorkID == workID && pending.SessionID == sessionID &&
			pending.Receipt == turnID && pending.Purpose == purpose && pending.PurposeID == purposeID {
			return watcher.InputResult{
				Outcome: watcher.InputAccepted, Receipt: turnID, TurnID: pending.ResolvedTurnID, Duplicate: true,
			}, nil
		}
		result := watcher.InputResult{Outcome: watcher.InputNotSubmitted, Receipt: turnID, TurnID: turnID}
		if err == nil {
			err = errors.New("review admission was not freshly prepared")
		}
		return result, &watcher.InputSubmissionError{Result: result, Cause: err}
	}
	if err := w.submitInput(sessionID, payload); err != nil {
		result := watcher.InputResult{Outcome: watcher.InputOutcomeFromError(err), Receipt: turnID, TurnID: turnID}
		return result, &watcher.InputSubmissionError{Result: result, Cause: err}
	}
	resolvedAt := acceptedAt.Add(time.Millisecond)
	if _, err := w.turnStore.ResolveInputAdmission(watcher.InputAdmissionResolution{
		SessionID: sessionID, ProposedTurnID: turnID, Receipt: turnID,
		PayloadSHA256: pending.PayloadSHA256, ActivityID: "activity-review-accepted",
		Admission: watcher.TurnAdmission{
			Stream: "provider", ID: "admission-review-accepted", Cursor: 1,
			SHA256: pending.PayloadSHA256, At: resolvedAt,
		},
		ResolvedAt: resolvedAt,
	}); err != nil {
		result := watcher.InputResult{Outcome: watcher.InputAmbiguous, Receipt: turnID, TurnID: turnID}
		return result, &watcher.InputSubmissionError{Result: result, Cause: err}
	}
	return watcher.InputResult{Outcome: watcher.InputAccepted, Receipt: turnID, TurnID: turnID}, nil
}

func (w *fakeControlWatcher) SubmitBrainHostInput(
	sessionID, payload, claimToken, workID, providerTurnID string,
	acceptedAt time.Time,
) (watcher.InputResult, error) {
	if w.turnStore != nil {
		digest := fmt.Sprintf("%x", sha256.Sum256([]byte(payload)))
		pending, created, err := w.turnStore.PrepareInputAdmission(watcher.InputAdmission{
			WorkID: workID, SessionID: sessionID, ProposedTurnID: providerTurnID,
			Receipt: providerTurnID, ClaimToken: claimToken, PayloadSHA256: digest,
			ProcessIdentity: "host-process-identity", PaneGeneration: "host-pane-generation",
			AcceptedAt: acceptedAt.UTC(), Mode: watcher.InputAdmissionFresh,
		})
		if err != nil {
			return watcher.InputResult{Outcome: watcher.InputNotSubmitted, Receipt: providerTurnID, TurnID: providerTurnID},
				err
		}
		if !created {
			return watcher.InputResult{Outcome: watcher.InputNotSubmitted, Receipt: providerTurnID, TurnID: providerTurnID},
				errors.New("Host submission was not freshly prepared")
		}
		if err := w.submitInput(sessionID, payload); err != nil {
			return watcher.InputResult{Outcome: watcher.InputOutcomeFromError(err), Receipt: providerTurnID, TurnID: providerTurnID}, err
		}
		resolvedAt := acceptedAt.Add(time.Millisecond).UTC()
		resolved, err := w.turnStore.ResolveInputAdmission(watcher.InputAdmissionResolution{
			SessionID: sessionID, ProposedTurnID: providerTurnID, Receipt: providerTurnID,
			PayloadSHA256: pending.PayloadSHA256, ActivityID: "host-activity-" + providerTurnID,
			Admission: watcher.TurnAdmission{
				Stream: "provider", ID: "host-admission-" + providerTurnID, Cursor: 1,
				SHA256: pending.PayloadSHA256, At: resolvedAt,
			},
			ResolvedAt: resolvedAt,
		})
		if err != nil {
			return watcher.InputResult{Outcome: watcher.InputAmbiguous, Receipt: providerTurnID, TurnID: providerTurnID}, err
		}
		return watcher.InputResult{Outcome: watcher.InputAccepted, Receipt: providerTurnID, TurnID: resolved.ResolvedTurnID}, nil
	}
	err := w.submitInput(sessionID, payload)
	return watcher.InputResult{
		Outcome: watcher.InputOutcomeFromError(err), Receipt: providerTurnID, TurnID: providerTurnID,
	}, err
}

func (w *fakeControlWatcher) KillCompletedSession(sessionID, turnID string) error {
	turn, found, err := w.turnStore.Turn(sessionID)
	if err != nil {
		return err
	}
	if !found || turn.TurnID != turnID || !watcher.TurnImmutable(turn.Status) {
		return fmt.Errorf("completed Session ownership changed")
	}
	if worker := w.GetWorker(sessionID); worker != nil && (worker.Hidden || !worker.Delegated) {
		return fmt.Errorf("not a delegated Worker")
	}
	return w.KillSession(sessionID)
}

func (w *fakeControlWatcher) KillSession(sessionID string) error {
	w.killed = append(w.killed, sessionID)
	if w.killLeavesLive && w.killErr != nil {
		return w.killErr
	}
	_, existed := w.workers[sessionID]
	delete(w.workers, sessionID)
	if w.killErr != nil {
		return w.killErr
	}
	if !existed && w.reportKillMissing {
		// Production KillSession treats target-missing as idempotent success.
		return nil
	}
	return nil
}

func (w *fakeControlWatcher) CapturePaneContent(sessionID string) (string, error) {
	return w.captures[sessionID], nil
}

func (w *fakeControlWatcher) ProbeProviderEvidence(string) (watcher.ProviderActivityObservation, bool, error) {
	return watcher.ProviderActivityObservation{}, false, nil
}

func (w *fakeControlWatcher) ResolveOwnedGeneration(sessionID string) (watcher.OwnedGeneration, error) {
	w.mutationChecks = append(w.mutationChecks, sessionID)
	return w.resolveOwned(sessionID)
}

func (w *fakeControlWatcher) resolveOwned(sessionID string) (watcher.OwnedGeneration, error) {
	if w.remoteDelay > 0 && computers.IsRemoteWorkerID(sessionID) {
		time.Sleep(w.remoteDelay)
	}
	w.resolveMu.Lock()
	defer w.resolveMu.Unlock()
	w.ownershipCalls = append(w.ownershipCalls, sessionID)
	if w.ownershipErr != nil {
		if worker := w.workers[sessionID]; worker != nil {
			worker.State = classifier.StateUnknown
			worker.Attention = "ownership_lost"
			worker.NeedsAttention = true
		}
		return watcher.OwnedGeneration{}, w.ownershipErr
	}
	return watcher.OwnedGeneration{SessionID: sessionID, Generation: "owned-generation"}, nil
}

func (w *fakeControlWatcher) ResolveBrainHostGeneration(sessionID string) (watcher.OwnedGeneration, error) {
	return w.resolveOwned(sessionID)
}

func (w *fakeControlWatcher) ResolveDelegatedControl(sessionID string) (watcher.OwnedGeneration, error) {
	return w.resolveOwned(sessionID)
}

func TestControlAppWorkerSpawnCreatesVisibleDetachedSession(t *testing.T) {
	fw := newFakeControlWatcher()
	store := newControlBrainStore(t)
	fw.turnStore = store
	app := &controlApp{
		watcher:    fw,
		brainStore: store,
		execs: work.NewExecutorConfig(map[string]work.Executor{
			"codex": {Name: "codex", Command: "codex --no-alt-screen"},
		}),
		stateDir: "/tmp/mewla state",
	}
	promptPath := filepath.Join(t.TempDir(), "prompt.md")
	if err := os.WriteFile(promptPath, []byte("implement this"), 0o600); err != nil {
		t.Fatalf("WriteFile returned error: %v", err)
	}

	resp := app.HandleControlRequest(control.Request{
		Type: "worker_spawn", Thing: brain.ThingRef{Name: "A thing"},
		Name:       "Franklin",
		Executor:   "codex",
		Cwd:        "/repo/mewla",
		Prompt:     "delegated by Brain",
		PromptFile: promptPath,
	})

	if !resp.OK || resp.Worker == nil {
		t.Fatalf("spawn response = %#v", resp)
	}
	if resp.BrainWork == nil ||
		resp.BrainWork.AttemptSessionID != resp.Worker.ID ||
		resp.BrainWork.Status != brain.WorkRunning ||
		resp.BrainWork.CompletionPolicy != brain.CompletionBounded {
		t.Fatalf("spawn Work = %#v", resp.BrainWork)
	}
	if resp.Worker.Name != "Franklin (mewla-worker-franklin:@1)" {
		t.Fatalf("agent name = %q", resp.Worker.Name)
	}
	if resp.Worker.Hidden {
		t.Fatal("delegated Mewla Worker should be visible by default")
	}
	if !resp.Worker.Delegated {
		t.Fatal("brain-spawned visible agent should be marked delegated")
	}
	if len(fw.created) != 1 {
		t.Fatalf("created sessions = %#v", fw.created)
	}
	created := fw.created[0]
	if created.Name != "Franklin" || created.Cwd != "/repo/mewla" {
		t.Fatalf("create options = %+v", created)
	}
	if got, want := created.Command, "codex --no-alt-screen --dangerously-bypass-approvals-and-sandbox"; got != want {
		t.Fatalf("delegated codex command = %q, want %q", got, want)
	}
	if !created.Detached || created.Hidden {
		t.Fatalf("create visibility options = %+v", created)
	}
	if !created.ProgressEnv {
		t.Fatalf("progress env was not enabled: %+v", created)
	}
	progressBin, ok := created.Env["MEWLA_WORKER_PROGRESS_CMD"]
	if !ok || progressBin == "" {
		t.Fatalf("MEWLA_WORKER_PROGRESS_CMD not set: %#v", created.Env)
	}
	if progressBin == "mewla worker progress" {
		t.Fatalf("MEWLA_WORKER_PROGRESS_CMD must not be the legacy space-separated command, got %q", progressBin)
	}
	// The value must be the current executable's path, not a stale "mewla"
	// resolved via PATH (this guards dev daemons launched as mewla-dev).
	if exe, err := os.Executable(); err == nil {
		if exe = strings.TrimSpace(exe); exe != "" && progressBin != exe {
			t.Fatalf("MEWLA_WORKER_PROGRESS_CMD = %q, want current executable %q", progressBin, exe)
		}
	}
	if created.Env["MEWLA_STATE_DIR"] != "/tmp/mewla state" {
		t.Fatalf("progress command env = %#v", created.Env)
	}
	if len(fw.sent) != 1 {
		t.Fatalf("sent calls = %#v", fw.sent)
	}
	if fw.sent[0].id != resp.Worker.ID {
		t.Fatalf("prompt sent to %q, want %q", fw.sent[0].id, resp.Worker.ID)
	}
	for _, want := range []string{
		"delegated by Brain\n\nimplement this",
		"Mewla lifecycle protocol:",
		"You are the delegated Worker: execute the assigned work directly",
		"Brain workspace role/delegation instructions apply to Brain, not this Worker Session.",
		"\"$MEWLA_WORKER_PROGRESS_CMD\" worker progress",
		"objective and acceptance criteria",
		"report resource limits rather than bypassing them",
		"Scratch goes in TMPDIR",
		"$MEWLA_CACHE_DIR",
		"mewla gc keep PATH --until DATE --why WHY",
		"needs_judgment",
		"MEWLA_WORKER_ID identifies this Session",
		"--status running|done|failed|blocked",
		"Mewla delegated turn contract:",
		"--turn-id turn:",
	} {
		if !strings.Contains(fw.sent[0].text, want) {
			t.Fatalf("prompt missing %q:\n%s", want, fw.sent[0].text)
		}
	}
	if strings.Contains(fw.sent[0].text, "[mewla:"+"progress]") {
		t.Fatalf("prompt should not contain stdout marker protocol:\n%s", fw.sent[0].text)
	}
}

func TestPrepareSpawnWorkAllowsNamedNextAttemptOnlyDuringDeliveredHandling(t *testing.T) {
	store := newControlBrainStore(t)
	item, err := store.CreateWork(brain.Work{
		Title: "Review correction", Objective: "Attach a nextAttempt only through disposition.",
		Status: brain.WorkOpen, CompletionPolicy: brain.CompletionBounded,
	})
	if err != nil {
		t.Fatal(err)
	}
	incumbentTurnID := admitControlWorkOwner(t, store, item.ID, "mewla-worker-incumbent:@1")
	app := &controlApp{brainStore: store}
	req := control.Request{WorkID: item.ID}
	if _, err := app.prepareSpawnWork(req, "Correction", "correct it"); !errors.Is(err, brain.ErrWorkAttemptConflict) {
		t.Fatalf("spawn outside handling err=%v, want owner conflict", err)
	}
	incumbentTurn, found, err := store.Turn("mewla-worker-incumbent:@1")
	if err != nil || !found || incumbentTurn.TurnID != incumbentTurnID {
		t.Fatalf("canonical incumbent Turn=%+v found=%v err=%v", incumbentTurn, found, err)
	}
	acceptedAt := incumbentTurn.AcceptedAt
	if _, changed, err := store.ApplyTurnFact(watcher.TurnFact{
		SessionID: "mewla-worker-incumbent:@1", TurnID: incumbentTurnID,
		Class: watcher.EvidenceProvider, Kind: "done", Bound: true,
		SourceID: "provider-incumbent-done", Admission: incumbentTurn.Admission,
		ActivityID: incumbentTurn.ActivityID, StartedAt: acceptedAt.Add(time.Second),
		SettledAt: acceptedAt.Add(2 * time.Second), At: acceptedAt.Add(2 * time.Second),
	}); err != nil || !changed {
		t.Fatalf("terminalize incumbent changed=%v err=%v", changed, err)
	}
	claimed, ok, err := store.ClaimNextReviewAction("mewla-worker-brain-hidden:@1")
	if err != nil || !ok {
		t.Fatalf("claim=%+v ok=%v err=%v", claimed, ok, err)
	}
	resolveControlHostClaim(t, store, claimed)
	if _, _, err := store.ConsumeReviewDelivery(claimed.WorkID, claimed.HandlingID, claimed.ProviderTurnID); err != nil {
		t.Fatal(err)
	}
	if _, err := app.prepareSpawnWork(req, "Correction", "correct it"); err != nil {
		t.Fatalf("delivered handling rejected nextAttempt: %v", err)
	}
	if _, err := app.prepareSpawnWork(req, "Correction", ""); !errors.Is(err, brain.ErrWorkAttemptConflict) {
		t.Fatalf("promptless nextAttempt err=%v, want owner conflict", err)
	}
}

func TestControlAppWorkerSpawnRequiresExplicitWorkingDirectory(t *testing.T) {
	app := &controlApp{watcher: newFakeControlWatcher()}

	resp := app.HandleControlRequest(control.Request{Type: "worker_spawn", Thing: brain.ThingRef{Name: "A thing"}, Name: "Franklin"})

	if resp.OK || resp.Error == nil || resp.Error.Code != "missing_cwd" {
		t.Fatalf("response = %#v", resp)
	}
}

func TestControlAppHiddenSpawnCreatesNoWork(t *testing.T) {
	store := newControlBrainStore(t)
	fw := newFakeControlWatcher()
	app := &controlApp{
		watcher:    fw,
		brainStore: store,
		execs: work.NewExecutorConfig(map[string]work.Executor{
			"codex": {Name: "codex", Command: "codex"},
		}),
	}
	resp := app.HandleControlRequest(control.Request{
		Type: "worker_spawn", Thing: brain.ThingRef{Name: "A thing"},
		Name:   "Hidden host",
		Cwd:    "/repo/mewla",
		Prompt: "host only",
		Hidden: true,
	})
	if !resp.OK || resp.Worker == nil || !resp.Worker.Hidden || resp.BrainWork != nil {
		t.Fatalf("hidden spawn response = %#v", resp)
	}
	items, err := store.ListWork()
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 0 {
		t.Fatalf("hidden spawn Work = %#v", items)
	}
}

func TestControlAppWorkerSpawnUsesNamedExecutorOrBrainHost(t *testing.T) {
	store, err := brain.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetHostSession("mewla-worker-brain-hidden:@1", "claude"); err != nil {
		t.Fatal(err)
	}
	fw := newFakeControlWatcher()
	app := &controlApp{
		watcher:    fw,
		brainStore: store,
		execs: work.NewExecutorConfig(map[string]work.Executor{
			"claude": {Name: "claude", Command: "claude"},
			"codex":  {Name: "codex", Command: "codex"},
			"pi":     {Name: "pi", Command: "pi", Kind: "pi"},
		}),
	}

	// Brain names executor, model and reasoning per launch.
	routed := app.HandleControlRequest(control.Request{
		Type: "worker_spawn", Thing: brain.ThingRef{Name: "A thing"},
		WorkerID:        "mewla-worker-brain-hidden:@1",
		Executor:        "codex",
		ModelID:         "gpt-6-astra",
		ReasoningEffort: "high",
		Name:            "Patch",
		Cwd:             "/repo/mewla",
		Prompt:          "make the scoped patch",
	})
	if !routed.OK || routed.Worker == nil {
		t.Fatalf("routed response = %#v", routed)
	}
	if got := fw.created[0].Command; got != `codex --model gpt-6-astra -c 'model_reasoning_effort="high"' --dangerously-bypass-approvals-and-sandbox` {
		t.Fatalf("routed command = %q", got)
	}

	// Without -executor the launch uses the executor the user runs Brain on.
	fallback := app.HandleControlRequest(control.Request{
		Type: "worker_spawn", Thing: brain.ThingRef{Name: "A thing"},
		Name:   "General",
		Cwd:    "/repo/mewla",
		Prompt: "general spawn",
	})
	if !fallback.OK || fallback.Worker == nil {
		t.Fatalf("fallback response = %#v", fallback)
	}
	if got := stripClaudeSessionID(fw.created[1].Command); got != "claude --permission-mode bypassPermissions" {
		t.Fatalf("fallback command = %q", got)
	}

	// Pi itself says which levels it takes.
	if runtime.GOOS == "windows" {
		return
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "pi"), []byte("#!/bin/sh\necho '  --thinking <level>  Set thinking level: off, low, high'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	unsupported := app.HandleControlRequest(control.Request{
		Type: "worker_spawn", Thing: brain.ThingRef{Name: "A thing"},
		Executor:        "pi",
		ReasoningEffort: "extreme",
		Name:            "Bad",
		Cwd:             "/repo/mewla",
		Prompt:          "x",
	})
	if unsupported.OK || unsupported.Error == nil || !strings.Contains(unsupported.Error.Message, `Pi has no reasoning level "extreme"; it has: off, low, high`) {
		t.Fatalf("unsupported response = %#v", unsupported)
	}
	if len(fw.created) != 2 {
		t.Fatalf("rejected launch created a session: %#v", fw.created)
	}
}

func TestControlAppWorkerSpawnHardensDelegatedCodexAndPreservesOverrides(t *testing.T) {
	fw := newFakeControlWatcher()
	app := &controlApp{
		watcher:    fw,
		brainStore: newControlBrainStore(t),
		execs: work.NewExecutorConfig(map[string]work.Executor{
			"codex":  {Name: "codex", Command: "codex"},
			"claude": {Name: "claude", Command: "claude"},
		}),
	}

	// Delegated Codex spawn is hardened so internal progress commands do not
	// block on approval prompts.
	codexResp := app.HandleControlRequest(control.Request{
		Type: "worker_spawn", Thing: brain.ThingRef{Name: "A thing"},
		Executor: "codex",
		Name:     "Codex Worker",
		Cwd:      "/repo/mewla",
		Prompt:   "run progress",
	})
	if !codexResp.OK || codexResp.Worker == nil {
		t.Fatalf("codex spawn response = %#v", codexResp)
	}
	if got := fw.created[0].Command; got != "codex --dangerously-bypass-approvals-and-sandbox" {
		t.Fatalf("delegated codex command = %q, want hardened", got)
	}

	// Manual hidden Sessions preserve an explicit restricted command.
	// Delegated conflicts are rejected by the adapter (covered separately).
	overrideResp := app.HandleControlRequest(control.Request{
		Type: "worker_spawn", Thing: brain.ThingRef{Name: "A thing"},
		Command: "codex -s read-only -a on-request",
		Hidden:  true,
		Name:    "Pinned Codex",
		Cwd:     "/repo/mewla",
		Prompt:  "stay restricted",
	})
	if !overrideResp.OK || overrideResp.Worker == nil {
		t.Fatalf("override response = %#v", overrideResp)
	}
	if got := fw.created[1].Command; got != "codex -s read-only -a on-request" {
		t.Fatalf("explicit command override mutated = %q", got)
	}

	// Claude delegated spawn is also hardened so internal progress commands do not
	// block on approval prompts.
	claudeResp := app.HandleControlRequest(control.Request{
		Type: "worker_spawn", Thing: brain.ThingRef{Name: "A thing"},
		Executor: "claude",
		Name:     "Claude Worker",
		Cwd:      "/repo/mewla",
		Prompt:   "use claude",
	})
	if !claudeResp.OK || claudeResp.Worker == nil {
		t.Fatalf("claude spawn response = %#v", claudeResp)
	}
	if got := stripClaudeSessionID(fw.created[2].Command); got != "claude --permission-mode bypassPermissions" {
		t.Fatalf("delegated claude command = %q, want hardened", got)
	}

	// Manual hidden Claude command override is preserved.
	claudeOverrideResp := app.HandleControlRequest(control.Request{
		Type: "worker_spawn", Thing: brain.ThingRef{Name: "A thing"},
		Command: "claude --permission-mode dontAsk",
		Hidden:  true,
		Name:    "Pinned Claude",
		Cwd:     "/repo/mewla",
		Prompt:  "manual mode",
	})
	if !claudeOverrideResp.OK || claudeOverrideResp.Worker == nil {
		t.Fatalf("claude override response = %#v", claudeOverrideResp)
	}
	if got := fw.created[3].Command; got != "claude --permission-mode dontAsk" {
		t.Fatalf("explicit claude override mutated = %q", got)
	}
}

func TestControlAppWorkerListFiltersHiddenWorkers(t *testing.T) {
	fw := newFakeControlWatcher()
	fw.workers["main:@1"] = &classifier.Worker{
		ID:        "main:@1",
		Name:      "Franklin",
		State:     classifier.StateRunning,
		UpdatedAt: time.Date(2026, 5, 27, 8, 0, 0, 0, time.UTC),
	}
	fw.workers["main:@2"] = &classifier.Worker{
		ID:        "main:@2",
		Name:      "Brain",
		State:     classifier.StateRunning,
		Hidden:    true,
		UpdatedAt: time.Date(2026, 5, 27, 9, 0, 0, 0, time.UTC),
	}
	app := &controlApp{watcher: fw}

	resp := app.HandleControlRequest(control.Request{Type: "worker_list"})

	if !resp.OK || len(resp.Workers) != 1 || resp.Workers[0].ID != "main:@1" {
		t.Fatalf("response = %#v", resp)
	}
}

func TestControlAppOwnedSurfacesShareGenerationResolverAndDeprojectBeforeRejecting(t *testing.T) {
	sessionID := "mewla-worker-ownership-loss:@1"
	for _, test := range []struct {
		name      string
		request   control.Request
		wantOK    bool
		wantError string
	}{
		{name: "list", request: control.Request{Type: "worker_list"}, wantOK: true},
		{name: "status", request: control.Request{Type: "worker_status", WorkerID: sessionID}, wantOK: true},
		{name: "capture", request: control.Request{Type: "worker_capture", WorkerID: sessionID}, wantError: "worker_ownership_lost"},
		{name: "follow-up", request: control.Request{Type: "worker_send", WorkerID: sessionID, Text: "continue", Submit: true}, wantError: "worker_ownership_lost"},
	} {
		t.Run(test.name, func(t *testing.T) {
			fw := newFakeControlWatcher()
			fw.workers[sessionID] = &classifier.Worker{
				ID: sessionID, State: classifier.StateRunning, Delegated: true,
				Command: "codex", Attention: "none",
			}
			fw.ownershipErr = errors.New("owned generation no longer matches canonical turn")
			app := &controlApp{watcher: fw}

			response := app.HandleControlRequest(test.request)
			if response.OK != test.wantOK {
				t.Fatalf("response = %#v, want ok=%v", response, test.wantOK)
			}
			if test.wantError != "" && (response.Error == nil || response.Error.Code != test.wantError) {
				t.Fatalf("response = %#v, want error %q", response, test.wantError)
			}
			if len(fw.ownershipCalls) != 1 || fw.ownershipCalls[0] != sessionID {
				t.Fatalf("owned-generation resolutions = %#v", fw.ownershipCalls)
			}
			projected := fw.workers[sessionID]
			if projected.State != classifier.StateUnknown || projected.Attention != "ownership_lost" ||
				!projected.NeedsAttention {
				t.Fatalf("surface returned before ownership-loss deprojection: %+v", projected)
			}
			if test.name == "list" {
				if len(response.Workers) != 1 || response.Workers[0].Status != "unknown" ||
					response.Workers[0].Attention != "ownership_lost" {
					t.Fatalf("list projection = %#v", response.Workers)
				}
			}
			if test.name == "status" && (response.Worker == nil || response.Worker.Status != "unknown" ||
				response.Worker.Attention != "ownership_lost") {
				t.Fatalf("status projection = %#v", response)
			}
			if len(fw.sent) != 0 || len(fw.submitted) != 0 {
				t.Fatalf("rejected surface mutated provider: sent=%#v submitted=%#v", fw.sent, fw.submitted)
			}
		})
	}
}

func TestControlAppWorkerListOrderingStableAcrossNoopAndFollowsActivity(t *testing.T) {
	fw := newFakeControlWatcher()
	workers := []*classifier.Worker{
		{
			ID:        "main:@1",
			Name:      "Franklin",
			State:     classifier.StateRunning,
			UpdatedAt: time.Date(2026, 8, 7, 10, 0, 1, 0, time.UTC),
		},
		{
			ID:        "main:@2",
			Name:      "Brain",
			State:     classifier.StateRunning,
			UpdatedAt: time.Date(2026, 8, 7, 10, 0, 2, 0, time.UTC),
		},
		{
			ID:        "main:@3",
			Name:      "Chrome",
			State:     classifier.StateRunning,
			UpdatedAt: time.Date(2026, 8, 7, 10, 0, 3, 0, time.UTC),
		},
	}
	for _, worker := range workers {
		fw.workers[worker.ID] = worker
	}
	app := &controlApp{watcher: fw}

	// No-op list: timestamps unchanged, ordering must be identical every call.
	var previous []string
	for attempt := 0; attempt < 3; attempt++ {
		resp := app.HandleControlRequest(control.Request{Type: "worker_list"})
		if !resp.OK {
			t.Fatalf("worker_list attempt %d failed: %#v", attempt, resp)
		}
		got := make([]string, 0, len(resp.Workers))
		for _, worker := range resp.Workers {
			got = append(got, worker.ID)
		}
		want := []string{"main:@3", "main:@2", "main:@1"}
		if len(got) != len(want) {
			t.Fatalf("worker_list attempt %d order = %#v, want %#v", attempt, got, want)
		}
		for index := range want {
			if got[index] != want[index] {
				t.Fatalf("worker_list attempt %d order = %#v, want %#v", attempt, got, want)
			}
		}
		if previous != nil && !slicesEqual(previous, got) {
			t.Fatalf("no-op worker_list reordered rows: %#v -> %#v", previous, got)
		}
		previous = got
	}

	// Newer meaningful activity on the oldest session must move it to the front.
	fw.workers["main:@1"].UpdatedAt = time.Date(2026, 8, 7, 10, 0, 5, 0, time.UTC)
	resp := app.HandleControlRequest(control.Request{Type: "worker_list"})
	got := make([]string, 0, len(resp.Workers))
	for _, worker := range resp.Workers {
		got = append(got, worker.ID)
	}
	want := []string{"main:@1", "main:@3", "main:@2"}
	if len(got) != len(want) {
		t.Fatalf("post-activity order = %#v, want %#v", got, want)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("post-activity order = %#v, want %#v", got, want)
		}
	}
}

func slicesEqual(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func TestControlAppWorkerSendAndCapture(t *testing.T) {
	fw := newFakeControlWatcher()
	fw.workers["mewla-worker-worker:@1"] = &classifier.Worker{
		ID:        "mewla-worker-worker:@1",
		Name:      "Franklin",
		State:     classifier.StateRunning,
		Command:   "codex --no-alt-screen",
		Delegated: true,
	}
	fw.captures["mewla-worker-worker:@1"] = "current pane\n<codex_internal_context source=\"goal\">hidden objective</codex_internal_context>"
	app := &controlApp{watcher: fw}

	sendResp := app.HandleControlRequest(control.Request{
		Type:     "worker_send",
		WorkerID: "mewla-worker-worker:@1",
		Text:     "continue",
		Submit:   true,
	})
	if !sendResp.OK {
		t.Fatalf("send response = %#v", sendResp)
	}
	if len(fw.sent) != 1 {
		t.Fatalf("sent calls = %#v", fw.sent)
	}
	identity := assertDelegatedLifecyclePayload(t, fw.sent[0].text, "continue")
	if len(fw.submitted) != 1 || fw.submitted[0].text != fw.sent[0].text || len(fw.ready) != 0 {
		t.Fatalf("structured submits = %#v ready sends = %#v", fw.submitted, fw.ready)
	}
	if !strings.Contains(fw.submitted[0].text, "--turn-id "+identity) {
		t.Fatalf("structured submit lost turn identity: %q", fw.submitted[0].text)
	}

	captureResp := app.HandleControlRequest(control.Request{Type: "worker_capture", WorkerID: "mewla-worker-worker:@1"})
	if !captureResp.OK || captureResp.Text != "current pane" || captureResp.Worker == nil {
		t.Fatalf("capture response = %#v", captureResp)
	}
}

func TestControlAppWorkerSendAllowsSubmitOnlyEnter(t *testing.T) {
	fw := newFakeControlWatcher()
	fw.workers["mewla-worker-worker:@1"] = &classifier.Worker{
		ID:        "mewla-worker-worker:@1",
		Name:      "Franklin",
		State:     classifier.StateRunning,
		Delegated: true,
	}
	app := &controlApp{watcher: fw}

	resp := app.HandleControlRequest(control.Request{
		Type:     "worker_send",
		WorkerID: "mewla-worker-worker:@1",
		Submit:   true,
	})

	if !resp.OK {
		t.Fatalf("send response = %#v", resp)
	}
	if len(fw.sent) != 1 || fw.sent[0].text != "\n" {
		t.Fatalf("sent calls = %#v", fw.sent)
	}
}

func TestControlAppWorkerSendUsesStructuredSubmitForEveryProvider(t *testing.T) {
	for _, command := range []string{"claude", "grok", "custom-agent --interactive"} {
		t.Run(command, func(t *testing.T) {
			fw := newFakeControlWatcher()
			fw.workers["mewla-worker-worker:@1"] = &classifier.Worker{
				ID:        "mewla-worker-worker:@1",
				State:     classifier.StateRunning,
				Command:   command,
				Delegated: true,
			}
			app := &controlApp{watcher: fw}
			resp := app.HandleControlRequest(control.Request{
				Type:     "worker_send",
				WorkerID: "mewla-worker-worker:@1",
				Text:     "provider follow-up",
				Submit:   true,
			})
			if !resp.OK {
				t.Fatalf("response = %#v", resp)
			}
			if len(fw.submitted) != 1 || len(fw.ready) != 0 {
				t.Fatalf("submitted=%#v ready=%#v; provider bypassed structured submit", fw.submitted, fw.ready)
			}
			assertDelegatedLifecyclePayload(t, fw.submitted[0].text, "provider follow-up")
		})
	}
}

func TestControlAppWorkerSendFailurePreservesRunningLifecycle(t *testing.T) {
	fw := newFakeControlWatcher()
	fw.sendErr = os.ErrDeadlineExceeded
	fw.workers["mewla-worker-worker:@1"] = &classifier.Worker{
		ID:        "mewla-worker-worker:@1",
		Name:      "Franklin",
		State:     classifier.StateRunning,
		Command:   "codex --no-alt-screen",
		Delegated: true,
	}
	app := &controlApp{watcher: fw}

	resp := app.HandleControlRequest(control.Request{
		Type:     "worker_send",
		WorkerID: "mewla-worker-worker:@1",
		Text:     "continue safely",
		Submit:   true,
	})

	if resp.OK || resp.Error == nil || resp.Error.Code != "send_failed" {
		t.Fatalf("response = %#v", resp)
	}
	worker := fw.workers["mewla-worker-worker:@1"]
	if worker.State != classifier.StateRunning || worker.Attention != "" || worker.NeedsAttention {
		t.Fatalf("agent after failed submission = %#v", worker)
	}
	if len(fw.submitted) != 1 || len(fw.ready) != 0 {
		t.Fatalf("structured submits = %#v ready sends = %#v", fw.submitted, fw.ready)
	}
}

func TestControlAppConfirmedProviderSendClearsStickyLaunchFailure(t *testing.T) {
	fw := newFakeControlWatcher()
	failedAt := time.Date(2026, 6, 8, 8, 59, 0, 0, time.UTC)
	fw.workers["mewla-worker-worker:@1"] = &classifier.Worker{
		ID:             "mewla-worker-worker:@1",
		Name:           "Franklin",
		State:          classifier.StateFailed,
		Summary:        "Initial delegated prompt was not submitted: provider startup did not become ready",
		Phase:          "starting",
		Attention:      "failed",
		NeedsAttention: true,
		LastProgressAt: &failedAt,
		Command:        "codex --no-alt-screen",
		Delegated:      true,
	}
	app := &controlApp{watcher: fw}

	resp := app.HandleControlRequest(control.Request{
		Type:     "worker_send",
		WorkerID: "mewla-worker-worker:@1",
		Text:     "the exact initial delegated prompt",
		Submit:   true,
	})

	if !resp.OK || resp.Worker == nil {
		t.Fatalf("response = %#v", resp)
	}
	worker := fw.workers["mewla-worker-worker:@1"]
	if worker.State != classifier.StateRunning || worker.Attention != "none" || worker.NeedsAttention {
		t.Fatalf("agent after confirmed recovery send = %#v", worker)
	}
	if strings.Contains(worker.Summary, "not submitted") {
		t.Fatalf("sticky launch failure survived confirmed provider acceptance: %#v", worker)
	}
	if len(fw.submitted) != 1 || len(fw.ready) != 0 || len(fw.sent) != 1 {
		t.Fatalf("submitted=%#v ready=%#v sent=%#v, want one handoff transaction", fw.submitted, fw.ready, fw.sent)
	}
}

func TestControlAppStructuredSubmitPreservesOriginalBytesBeforeTurnContract(t *testing.T) {
	fw := newFakeControlWatcher()
	fw.workers["mewla-worker-worker:@1"] = &classifier.Worker{
		ID:        "mewla-worker-worker:@1",
		State:     classifier.StateRunning,
		Command:   "codex --no-alt-screen",
		Delegated: true,
	}
	app := &controlApp{watcher: fw}

	resp := app.HandleControlRequest(control.Request{
		Type:     "worker_send",
		WorkerID: "mewla-worker-worker:@1",
		Text:     "alpha\r\nβ\n",
		Submit:   true,
	})
	if !resp.OK {
		t.Fatalf("response = %#v", resp)
	}
	if len(fw.submitted) != 1 {
		t.Fatalf("structured payload = %#v", fw.submitted)
	}
	assertDelegatedLifecyclePayload(t, fw.submitted[0].text, "alpha\r\nβ\n")
}

func TestControlAppWorkerSpawnSubmissionFailureReturnsErrorAndAttention(t *testing.T) {
	fw := newFakeControlWatcher()
	fw.sendErr = os.ErrDeadlineExceeded
	app := &controlApp{
		watcher:    fw,
		brainStore: newControlBrainStore(t),
		execs: work.NewExecutorConfig(map[string]work.Executor{
			"codex": {Name: "codex", Command: "codex"},
		}),
	}

	resp := app.HandleControlRequest(control.Request{
		Type: "worker_spawn", Thing: brain.ThingRef{Name: "A thing"},
		Name:   "Unsubmitted",
		Cwd:    "/repo/mewla",
		Prompt: "must execute",
	})

	if resp.OK || resp.Error == nil || resp.Error.Code != "send_prompt_failed" {
		t.Fatalf("response = %#v", resp)
	}
	// A definite zero-Turn non-submission tears down the disposable Session and
	// cancels the auto-created Work instead of leaving a phantom owner.
	worker := fw.workers["mewla-worker-unsubmitted:@1"]
	if worker != nil || len(fw.killed) != 1 {
		t.Fatalf("agent after failed initial prompt = %#v", worker)
	}
	items, err := app.brainStore.ListWork()
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Status != brain.WorkCancelled ||
		items[0].AttemptSessionID != "" {
		t.Fatalf("Work after failed initial prompt = %#v", items)
	}
}

func TestControlAppSpawnSubmissionFailureReconcilesExactlyOnceAcrossRestart(t *testing.T) {
	root := t.TempDir()
	store, err := brain.NewStore(root)
	if err != nil {
		t.Fatal(err)
	}

	fw := newFakeControlWatcher()
	fw.turnStore = store
	fw.sendErr = &watcher.InputSubmissionError{
		Result: watcher.InputResult{Outcome: watcher.InputNotSubmitted},
		Cause:  errors.New("provider composer was not ready"),
	}
	app := &controlApp{
		watcher: fw, brainStore: store,
		execs: work.NewExecutorConfig(map[string]work.Executor{
			"codex": {Name: "codex", Command: "codex"},
		}),
	}
	resp := app.HandleControlRequest(control.Request{
		Type: "worker_spawn", Thing: brain.ThingRef{Name: "A thing"}, Name: "Failed admission", Cwd: "/repo/mewla",
		Prompt: "must execute exactly once",
	})
	if resp.OK || resp.Error == nil || resp.Error.Code != "send_prompt_failed" {
		t.Fatalf("spawn failure response=%#v", resp)
	}
	items, err := store.ListWork()
	if err != nil || len(items) != 1 || items[0].Status != brain.WorkCancelled ||
		items[0].AttemptSessionID != "" {
		t.Fatalf("failed spawn Work=%+v err=%v", items, err)
	}
	if len(fw.sent) != 1 || len(fw.submitted) != 1 || len(fw.created) != 1 || len(fw.killed) != 1 {
		t.Fatalf("provider effects sent=%d submitted=%d created=%d, want one each",
			len(fw.sent), len(fw.submitted), len(fw.created))
	}
	reopened, err := brain.NewStore(root)
	if err != nil {
		t.Fatal(err)
	}
	events, err := reopened.ListWorkEvents(items[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 0 {
		t.Fatalf("non-submission created legacy lifecycle Events=%+v", events)
	}
	original, _, hasContract := strings.Cut(fw.submitted[0].text, "\n\nMewla delegated turn contract:\n")
	if !hasContract {
		t.Fatalf("submission payload lacks turn contract: %q", fw.submitted[0].text)
	}
	turnID := assertDelegatedLifecyclePayload(t, fw.submitted[0].text, original)
	submission, found, err := reopened.InputAdmission(fw.submitted[0].id, turnID)
	if err != nil || !found || submission.State != watcher.InputAdmissionAborted ||
		submission.Receipt != turnID {
		t.Fatalf("aborted submission=%+v found=%v err=%v", submission, found, err)
	}
	if turn, found, err := reopened.Turn(fw.submitted[0].id); err != nil || found {
		t.Fatalf("definite non-submission created Turn=%+v found=%v err=%v", turn, found, err)
	}

	hostID := "mewla-worker-brain-hidden:@spawn-failure"
	if event, claimed, err := reopened.ClaimNextReviewAction(hostID); err != nil || claimed {
		t.Fatalf("cancelled auto-spawn audit became actionable: event=%+v claimed=%v err=%v", event, claimed, err)
	}

	reopenedAgain, err := brain.NewStore(root)
	if err != nil {
		t.Fatal(err)
	}
	if replay, claimed, err := reopenedAgain.ClaimNextReviewAction(hostID); err != nil || claimed {
		t.Fatalf("resolved spawn failure replayed: event=%+v claimed=%v err=%v", replay, claimed, err)
	}
	finalEvents, err := reopenedAgain.ListWorkEvents(items[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(finalEvents) != 0 {
		t.Fatalf("restart created legacy submission events: %+v", finalEvents)
	}
}

func TestControlAppAmbiguousSpawnWithVanishedOwnedSessionStillReturnsFailure(t *testing.T) {
	fw := newFakeControlWatcher()
	fw.sendErr = &watcher.InputSubmissionError{
		Result: watcher.InputResult{Outcome: watcher.InputAmbiguous},
		Cause:  fmt.Errorf("provider Session disappeared"),
	}
	fw.dropWorkerOnSend = true
	store := newControlBrainStore(t)
	fw.turnStore = store
	app := &controlApp{
		watcher: fw, brainStore: store,
		execs: work.NewExecutorConfig(map[string]work.Executor{
			"codex": {Name: "codex", Command: "codex"},
		}),
	}

	resp := app.HandleControlRequest(control.Request{
		Type: "worker_spawn", Thing: brain.ThingRef{Name: "A thing"}, Name: "Vanished", Cwd: "/repo/mewla", Prompt: "cannot remain live",
	})
	if resp.OK || resp.Error == nil || resp.Error.Code != "send_prompt_failed" {
		t.Fatalf("vanished response = %#v", resp)
	}
	items, err := store.ListWork()
	if err != nil || len(items) != 1 || items[0].Status != brain.WorkNeedsInput ||
		items[0].AttemptSessionID != "" || items[0].AttemptDelegated || items[0].Review == nil {
		t.Fatalf("vanished Work = %+v err=%v", items, err)
	}
	if len(fw.sent) != 1 {
		t.Fatalf("vanished submission calls = %d, want one", len(fw.sent))
	}
}

func TestControlAppPreSubmitLaunchFailureRemainsDefinitive(t *testing.T) {
	fw := newFakeControlWatcher()
	fw.createErr = errors.New("injected Session launch failure")
	store := newControlBrainStore(t)
	app := &controlApp{
		watcher: fw, brainStore: store,
		execs: work.NewExecutorConfig(map[string]work.Executor{
			"codex": {Name: "codex", Command: "codex"},
		}),
	}

	resp := app.HandleControlRequest(control.Request{
		Type: "worker_spawn", Thing: brain.ThingRef{Name: "A thing"}, Name: "Never launched", Cwd: "/repo/mewla", Prompt: "must not submit",
	})
	if resp.OK || resp.Error == nil || resp.Error.Code != "spawn_failed" ||
		!strings.Contains(resp.Error.Message, fw.createErr.Error()) {
		t.Fatalf("pre-submit response = %#v", resp)
	}
	if len(fw.sent) != 0 {
		t.Fatalf("pre-submit failure sent input: %#v", fw.sent)
	}
	items, err := store.ListWork()
	if err != nil || len(items) != 1 || items[0].Status != brain.WorkCancelled {
		t.Fatalf("pre-submit Work = %+v err=%v", items, err)
	}
}

func TestControlAppDefinitelyNotSubmittedSpawnFailureStillProjectsFailure(t *testing.T) {
	fw := newFakeControlWatcher()
	fw.sendErr = &watcher.InputSubmissionError{
		Result: watcher.InputResult{Outcome: watcher.InputNotSubmitted},
		Cause:  fmt.Errorf("target provider could not be proven"),
	}
	app := &controlApp{
		watcher:    fw,
		brainStore: newControlBrainStore(t),
		execs: work.NewExecutorConfig(map[string]work.Executor{
			"codex": {Name: "codex", Command: "codex"},
		}),
	}

	resp := app.HandleControlRequest(control.Request{
		Type: "worker_spawn", Thing: brain.ThingRef{Name: "A thing"},
		Name:   "NotSubmitted",
		Cwd:    "/repo/mewla",
		Prompt: "cannot be delivered",
	})
	if resp.OK || resp.Error == nil || resp.Error.Code != "send_prompt_failed" {
		t.Fatalf("response = %#v", resp)
	}
	// The input provably never reached the provider: the zero-Turn Session is
	// removed and its auto-created Work is cancelled.
	worker := fw.workers["mewla-worker-notsubmitted:@1"]
	if worker != nil || len(fw.killed) != 1 {
		t.Fatalf("definitely-not-submitted spawn projected a false failure: %#v", worker)
	}
	items, err := app.brainStore.ListWork()
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Status != brain.WorkCancelled || items[0].AttemptSessionID != "" {
		t.Fatalf("Work after not-submitted spawn = %#v", items)
	}
}

func TestControlAppWorkerSendRejectsExternalSessionWithoutForce(t *testing.T) {
	fw := newFakeControlWatcher()
	fw.workers["mewla-worker-user-owned:@1"] = &classifier.Worker{
		ID:        "mewla-worker-user-owned:@1",
		Name:      "User owned",
		State:     classifier.StateRunning,
		Delegated: false,
	}
	app := &controlApp{watcher: fw}

	resp := app.HandleControlRequest(control.Request{
		Type:     "worker_send",
		WorkerID: "mewla-worker-user-owned:@1",
		Text:     "continue",
		Submit:   true,
	})

	if resp.OK || resp.Error == nil || resp.Error.Code != "worker_not_delegated" {
		t.Fatalf("send response = %#v", resp)
	}
	if len(fw.sent) != 0 {
		t.Fatalf("sent input = %#v", fw.sent)
	}

	forced := app.HandleControlRequest(control.Request{
		Type:     "worker_send",
		WorkerID: "mewla-worker-user-owned:@1",
		Text:     "continue",
		Submit:   true,
		Force:    true,
	})
	if !forced.OK || len(fw.sent) != 1 {
		t.Fatalf("forced send response = %#v sent=%#v", forced, fw.sent)
	}
}

// F49: a lease past 24 h is cut to it (not refused), the answer says so, and
// the next, shorter lease is the one that applies.
func TestControlAppWorkerProgressCapsLeaseAndTakesTheLatest(t *testing.T) {
	fw := newFakeControlWatcher()
	fw.workers["mewla-worker-worker:@1"] = &classifier.Worker{
		ID: "mewla-worker-worker:@1", Name: "Worker", State: classifier.StateRunning, Delegated: true,
	}
	app := &controlApp{watcher: fw}
	report := func(lease int) control.Response {
		return app.HandleControlRequest(control.Request{
			Type: "worker_progress", WorkerID: "mewla-worker-worker:@1", TurnID: "turn:control-app",
			Status: "running", Phase: "working", Attention: "none", Summary: "Waiting for the backfill",
			LeaseSeconds: lease,
		})
	}

	long := report(999999)
	if !long.OK || long.Worker == nil || long.Worker.LeaseSeconds != 86400 || !long.LeaseCapped {
		t.Fatalf("999999 s answer = ok %v lease %v capped %v (%+v)", long.OK, long.Worker, long.LeaseCapped, long.Error)
	}
	short := report(62716)
	if !short.OK || short.Worker == nil || short.Worker.LeaseSeconds != 62716 || short.LeaseCapped {
		t.Fatalf("62716 s answer = ok %v lease %v capped %v (%+v)", short.OK, short.Worker, short.LeaseCapped, short.Error)
	}
	if got, want := short.Worker.ExpectedNextCheckAt.Sub(*short.Worker.LastProgressAt), 62716*time.Second; got != want {
		t.Fatalf("expected_next_check_at is %s after the report, want %s", got, want)
	}
}

func TestControlAppWorkerStatusReturnsProgressFields(t *testing.T) {
	fw := newFakeControlWatcher()
	now := time.Date(2026, 6, 7, 8, 0, 0, 0, time.UTC)
	nextCheck := now.Add(5 * time.Minute)
	fw.workers["main:@1"] = &classifier.Worker{
		ID:                  "main:@1",
		Name:                "Franklin",
		State:               classifier.StateRunning,
		Summary:             "Adding close guard",
		Phase:               "working",
		Attention:           "none",
		TaskClass:           "lasting_design",
		EventKind:           "invariant",
		DetailsJSON:         `{"invariants":["durable state is canonical"]}`,
		NeedsAttention:      false,
		LastProgressAt:      &now,
		ExpectedNextCheckAt: &nextCheck,
		LeaseSeconds:        300,
	}
	app := &controlApp{watcher: fw}

	resp := app.HandleControlRequest(control.Request{Type: "worker_status", WorkerID: "main:@1"})

	if !resp.OK || resp.Worker == nil {
		t.Fatalf("status response = %#v", resp)
	}
	if resp.Worker.Phase != "working" || resp.Worker.Attention != "none" || resp.Worker.LeaseSeconds != 300 {
		t.Fatalf("worker progress fields = %#v", resp.Worker)
	}
	if resp.Worker.TaskClass != "lasting_design" || resp.Worker.EventKind != "invariant" {
		t.Fatalf("agent semantic progress fields = %#v", resp.Worker)
	}
	if resp.Worker.LastProgressAt == nil || !resp.Worker.LastProgressAt.Equal(now) {
		t.Fatalf("last progress = %#v, want %s", resp.Worker.LastProgressAt, now)
	}
}

func TestControlAppWorkerProgressUpdatesWorker(t *testing.T) {
	fw := newFakeControlWatcher()
	fw.workers["mewla-worker-worker:@1"] = &classifier.Worker{
		ID:        "mewla-worker-worker:@1",
		Name:      "Worker",
		State:     classifier.StateRunning,
		Delegated: true,
	}
	app := &controlApp{watcher: fw}

	resp := app.HandleControlRequest(control.Request{
		Type:         "worker_progress",
		WorkerID:     "mewla-worker-worker:@1",
		TurnID:       "turn:control-app",
		Status:       "blocked",
		Phase:        "working",
		Attention:    "user_input",
		Summary:      "Need a decision",
		TaskClass:    "lasting_design",
		EventKind:    "needs_judgment",
		DetailsJSON:  `{"question":"choose root model"}`,
		LeaseSeconds: 300,
	})

	if !resp.OK || resp.Worker == nil {
		t.Fatalf("progress response = %#v", resp)
	}
	if resp.Worker.Status != "blocked" || resp.Worker.Phase != "working" || resp.Worker.Attention != "user_input" {
		t.Fatalf("agent response = %#v", resp.Worker)
	}
	if !resp.Worker.NeedsAttention || resp.Worker.Summary != "Need a decision" || resp.Worker.LeaseSeconds != 300 {
		t.Fatalf("worker progress metadata = %#v", resp.Worker)
	}
	if resp.Worker.TaskClass != "lasting_design" || resp.Worker.EventKind != "needs_judgment" || resp.Worker.DetailsJSON == "" {
		t.Fatalf("agent semantic metadata = %#v", resp.Worker)
	}
	if resp.Worker.LastProgressAt == nil || resp.Worker.ExpectedNextCheckAt == nil {
		t.Fatalf("progress timestamps missing: %#v", resp.Worker)
	}
	if len(fw.progress) != 1 || fw.progress[0].id != "mewla-worker-worker:@1" {
		t.Fatalf("progress calls = %#v", fw.progress)
	}
	if fw.progress[0].progress.TaskClass != "lasting_design" || fw.progress[0].progress.EventKind != "needs_judgment" {
		t.Fatalf("watcher progress semantic fields = %#v", fw.progress[0].progress)
	}
	if fw.progress[0].progress.TurnID != "turn:control-app" {
		t.Fatalf("watcher progress turn identity = %#v", fw.progress[0].progress)
	}
}

func TestControlAppWorkerProgressRejectsInvalidValues(t *testing.T) {
	fw := newFakeControlWatcher()
	fw.workers["mewla-worker-worker:@1"] = &classifier.Worker{ID: "mewla-worker-worker:@1", State: classifier.StateRunning}
	app := &controlApp{watcher: fw}

	resp := app.HandleControlRequest(control.Request{
		Type:      "worker_progress",
		WorkerID:  "mewla-worker-worker:@1",
		Status:    "completed",
		Phase:     "working",
		Attention: "none",
	})

	if resp.OK || resp.Error == nil || resp.Error.Code != "invalid_progress" {
		t.Fatalf("progress response = %#v", resp)
	}
	if len(fw.progress) != 0 {
		t.Fatalf("unexpected progress calls = %#v", fw.progress)
	}
}

func TestControlAppWorkerCloseKillsSession(t *testing.T) {
	fw := newFakeControlWatcher()
	fw.workers["mewla-worker-worker:@1"] = &classifier.Worker{
		ID:        "mewla-worker-worker:@1",
		Name:      "Worker",
		State:     classifier.StateDone,
		Delegated: true,
	}
	app := &controlApp{watcher: fw}

	resp := app.HandleControlRequest(control.Request{Type: "worker_close", WorkerID: "mewla-worker-worker:@1"})

	if !resp.OK || resp.Worker == nil {
		t.Fatalf("close response = %#v", resp)
	}
	if len(fw.killed) != 1 || fw.killed[0] != "mewla-worker-worker:@1" {
		t.Fatalf("killed sessions = %#v", fw.killed)
	}
	if fw.HasSession("mewla-worker-worker:@1") {
		t.Fatal("closed session still exists")
	}
	if resp.Worker.Status != string(classifier.StateRemoved) {
		t.Fatalf("closed status = %q", resp.Worker.Status)
	}
}

func TestControlAppWorkerCloseReleasesCanonicalWorkOwner(t *testing.T) {
	fw := newFakeControlWatcher()
	const sessionID = "mewla-worker-worker:@owner"
	fw.workers[sessionID] = &classifier.Worker{
		ID: sessionID, Name: "Worker", State: classifier.StateDone, Delegated: true,
	}
	store := newControlBrainStore(t)
	item, err := store.CreateWork(brain.Work{
		Title: "owned Work", Objective: "release owner after explicit close",
		CompletionPolicy: brain.CompletionBounded,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.FSM().AdmitTurn(lifecycle.WorkID(item.ID), lifecycle.AdmitTurnInput{
		SessionID: sessionID, Delegated: true, TurnToken: "turn-close-control",
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.SyncWorkProjection(item.ID); err != nil {
		t.Fatal(err)
	}
	app := &controlApp{watcher: fw, brainStore: store}

	resp := app.HandleControlRequest(control.Request{
		Type: "worker_close", WorkerID: sessionID, Force: true,
	})
	if !resp.OK {
		t.Fatalf("close response = %#v", resp)
	}
	state, err := store.FSM().State(lifecycle.WorkID(item.ID))
	if err != nil {
		t.Fatal(err)
	}
	projected, err := store.Work(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if state.Attempt != nil || projected.AttemptSessionID != "" {
		t.Fatalf("state=%+v projected=%+v", state, projected)
	}
}

func TestControlAppWorkerCloseRequiresForceForRunningDelegatedWorker(t *testing.T) {
	fw := newFakeControlWatcher()
	fw.workers["mewla-worker-worker:@1"] = &classifier.Worker{
		ID:        "mewla-worker-worker:@1",
		Name:      "Worker",
		State:     classifier.StateRunning,
		Delegated: true,
	}
	app := &controlApp{watcher: fw}

	resp := app.HandleControlRequest(control.Request{Type: "worker_close", WorkerID: "mewla-worker-worker:@1"})

	if resp.OK || resp.Error == nil || resp.Error.Code != "worker_running_requires_force" {
		t.Fatalf("close response = %#v", resp)
	}
	if len(fw.killed) != 0 {
		t.Fatalf("killed sessions = %#v", fw.killed)
	}

	forced := app.HandleControlRequest(control.Request{Type: "worker_close", WorkerID: "mewla-worker-worker:@1", Force: true})
	if !forced.OK || len(fw.killed) != 1 {
		t.Fatalf("forced close response = %#v killed=%#v", forced, fw.killed)
	}
}

// Eight finished scheduled-action Sessions (11-19) showed "unknown" (their
// lease lapsed) and `worker close` refused each with
// worker_running_requires_force although each sat idle at its prompt.
func TestControlAppWorkerCloseOfAnIdleSessionNeedsNoForce(t *testing.T) {
	for _, state := range []classifier.WorkerState{classifier.StateUnknown, classifier.StateRunning} {
		fw := newFakeControlWatcher()
		fw.workers["mh-idle"] = &classifier.Worker{ID: "mh-idle", Name: "claude", State: state, Delegated: true}
		fw.idle = map[string]bool{"mh-idle": true}
		app := &controlApp{watcher: fw}
		resp := app.HandleControlRequest(control.Request{Type: "worker_close", WorkerID: "mh-idle"})
		if !resp.OK || len(fw.killed) != 1 {
			t.Fatalf("%s idle Session close = %#v killed=%#v", state, resp, fw.killed)
		}
	}
}

// 12-11: Workers on a Mac stayed listed on Manjaro as unknown after their
// Sessions there had ended (the end was lost in a link drop), and a close
// asked for a person's -force. A Session its computer says it no longer has
// closes without one; one still there that is not idle still needs it.
func TestControlAppWorkerCloseOfASessionAlreadyGoneNeedsNoForce(t *testing.T) {
	fw := newFakeControlWatcher()
	fw.workers["rw-gone"] = &classifier.Worker{ID: "rw-gone", Name: "claude", State: classifier.StateUnknown, Delegated: true}
	absent := watcher.SessionPresenceAbsent
	fw.probePresence = &absent
	app := &controlApp{watcher: fw}
	resp := app.HandleControlRequest(control.Request{Type: "worker_close", WorkerID: "rw-gone"})
	if !resp.OK || len(fw.killed) != 1 {
		t.Fatalf("close of a Session already gone = %#v killed=%#v", resp, fw.killed)
	}

	fw = newFakeControlWatcher()
	fw.workers["rw-there"] = &classifier.Worker{ID: "rw-there", Name: "claude", State: classifier.StateUnknown, Delegated: true}
	fw.probeErr = errors.New("its computer did not answer")
	app = &controlApp{watcher: fw}
	resp = app.HandleControlRequest(control.Request{Type: "worker_close", WorkerID: "rw-there"})
	if resp.OK || resp.Error == nil || resp.Error.Code != "worker_running_requires_force" || len(fw.killed) != 0 {
		t.Fatalf("close of a Session that could not be looked at = %#v killed=%#v", resp, fw.killed)
	}
}

func TestControlAppWorkerCloseRejectsExternalSessionWithoutForce(t *testing.T) {
	fw := newFakeControlWatcher()
	fw.workers["mewla-worker-user-owned:@1"] = &classifier.Worker{
		ID:        "mewla-worker-user-owned:@1",
		Name:      "User owned",
		State:     classifier.StateDone,
		Delegated: false,
	}
	app := &controlApp{watcher: fw}

	resp := app.HandleControlRequest(control.Request{Type: "worker_close", WorkerID: "mewla-worker-user-owned:@1"})

	if resp.OK || resp.Error == nil || resp.Error.Code != "worker_not_delegated" {
		t.Fatalf("close response = %#v", resp)
	}
	if len(fw.killed) != 0 {
		t.Fatalf("killed sessions = %#v", fw.killed)
	}

	forced := app.HandleControlRequest(control.Request{Type: "worker_close", WorkerID: "mewla-worker-user-owned:@1", Force: true})
	if !forced.OK || len(fw.killed) != 1 {
		t.Fatalf("forced close response = %#v killed=%#v", forced, fw.killed)
	}
}

func TestControlAppMarkDeliveredCanonicalReviewIsIdempotent(t *testing.T) {
	store := newControlBrainStore(t)
	app := &controlApp{brainStore: store}
	item, err := store.CreateWork(brain.Work{
		Title: "ambiguous review delivery", Objective: "exercise canonical mark_delivered",
		CompletionPolicy: brain.CompletionBounded,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.FSM().OpenReview(lifecycle.WorkID(item.ID), "operator_review", "canonical-only"); err != nil {
		t.Fatal(err)
	}
	if err := store.SyncWorkProjection(item.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := store.ClaimNextReviewAction("mewla-worker-brain-hidden:@mark-delivered"); err != nil || !ok {
		t.Fatalf("claim ok=%v err=%v", ok, err)
	}

	request := control.Request{
		Type: "brain_work_event_resolve", WorkID: item.ID,
		Operation: "mark_delivered", Actor: "operator", Reason: "visible in Host transcript",
	}
	for attempt := 0; attempt < 2; attempt++ {
		response := app.HandleControlRequest(request)
		if !response.OK {
			t.Fatalf("attempt %d response = %#v", attempt+1, response)
		}
	}
	state, err := store.FSM().State(lifecycle.WorkID(item.ID))
	if err != nil {
		t.Fatal(err)
	}
	if state.Review == nil || state.Review.Handler != nil {
		t.Fatalf("canonical review handler remained after mark_delivered: %+v", state.Review)
	}
}

func TestControlAppBrainWorkCloseUsesAuditedRevisionGate(t *testing.T) {
	store := newControlBrainStore(t)
	service := brain.NewService(store, nil, nil)
	app := &controlApp{brainStore: store, brainService: service}
	item, err := store.CreateWork(brain.Work{
		Title: "obsolete queued Work", Objective: "close outside the Host lane",
		Status: brain.WorkNeedsInput, CompletionPolicy: brain.CompletionBounded,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.AppendWorkEvent(brain.WorkEvent{
		WorkID: item.ID, Kind: "brain.reconcile_required", DedupeKey: "control-close",
		Actionable: true,
	}); err != nil {
		t.Fatal(err)
	}
	item, err = store.Work(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	stale := app.HandleControlRequest(control.Request{
		Type: "brain_work_close", WorkID: item.ID, Revision: int64(item.Revision - 1),
		Status: string(brain.WorkCancelled), Actor: "brain", Reason: "stale request",
	})
	if stale.OK || stale.Error == nil || stale.Error.Code != "brain_work_revision_conflict" {
		t.Fatalf("stale close response = %#v", stale)
	}
	closed := app.HandleControlRequest(control.Request{
		Type: "brain_work_close", WorkID: item.ID, Revision: int64(item.Revision),
		Status: string(brain.WorkCancelled), Actor: "brain", Reason: "verified obsolete Work",
	})
	if !closed.OK || closed.BrainWork == nil || closed.BrainWork.Status != brain.WorkCancelled ||
		closed.Confirmation == "" {
		t.Fatalf("close response = %#v", closed)
	}
	events, err := store.ListWorkEvents(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || closed.BrainWork.Review != nil ||
		events[1].Kind != "brain.work_closed" || events[1].Summary != "verified obsolete Work" {
		t.Fatalf("closed event ledger = %#v", events)
	}
}

func TestControlAppBrainWorkCloseRejectsClaimedAttention(t *testing.T) {
	store := newControlBrainStore(t)
	service := brain.NewService(store, nil, nil)
	app := &controlApp{brainStore: store, brainService: service}
	item, err := store.CreateWork(brain.Work{
		Title: "claimed Work", Objective: "retain exact Host authority",
		Status: brain.WorkNeedsInput, CompletionPolicy: brain.CompletionBounded,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.FSM().OpenReviewEvent(
		lifecycle.WorkID(item.ID), "brain.reconcile_required", "control-claimed", "event-control-claimed",
	); err != nil {
		t.Fatal(err)
	}
	if err := store.SyncWorkProjection(item.ID); err != nil {
		t.Fatal(err)
	}
	claimed, ok, err := store.ClaimNextReviewAction("mewla-worker-brain-hidden:@1")
	if err != nil || !ok {
		t.Fatalf("claim=%+v ok=%v err=%v", claimed, ok, err)
	}
	item, err = store.Work(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	resp := app.HandleControlRequest(control.Request{
		Type: "brain_work_close", WorkID: item.ID, Revision: int64(item.Revision),
		Status: string(brain.WorkCancelled), Actor: "user", Reason: "must not bypass claim",
	})
	if resp.OK || resp.Error == nil || resp.Error.Code != "brain_work_close_conflict" {
		t.Fatalf("claimed close response = %#v", resp)
	}
}

func TestControlAppBrainWorkspaceReturnsStoreWorkspace(t *testing.T) {
	store, err := brain.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app := &controlApp{brainStore: store}

	resp := app.HandleControlRequest(control.Request{Type: "brain_workspace"})

	if !resp.OK || resp.Workspace != store.WorkspacePath() {
		t.Fatalf("response = %#v, want workspace %q", resp, store.WorkspacePath())
	}
}

func TestControlAppBrainContextReturnsStructuredContext(t *testing.T) {
	store, err := brain.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(store.WorkspacePath(), "current.md"), []byte("# Current Brain Context\n\n## Active Objective\n\nShip context.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.SetChatState(brain.ChatState{
		ThreadID: "thread-main",
	}); err != nil {
		t.Fatal(err)
	}
	app := &controlApp{
		brainStore: store,
		execs: work.NewExecutorConfig(map[string]work.Executor{
			"codex": {Name: "codex", Command: "codex"},
		}),
	}

	resp := app.HandleControlRequest(control.Request{Type: "brain_context"})

	if !resp.OK || resp.Context == nil {
		t.Fatalf("response = %#v", resp)
	}
	context, ok := resp.Context.(brain.BrainContext)
	if !ok {
		t.Fatalf("context type = %T", resp.Context)
	}
	if context.ThreadID != "thread-main" || len(context.Notes) != 4 || context.Notes[3].Path != "routing.md" || context.Notes[0].Path != "current.md" || context.Notes[0].Bytes == 0 {
		t.Fatalf("context = %#v", context)
	}
	if len(context.Playbooks) != 6 {
		t.Fatalf("playbooks = %#v", context.Playbooks)
	}
}

func TestControlAppBrainPlaybooksReturnsCatalog(t *testing.T) {
	store, err := brain.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app := &controlApp{brainStore: store}

	resp := app.HandleControlRequest(control.Request{Type: "brain_playbooks"})

	if !resp.OK || resp.Playbooks == nil {
		t.Fatalf("response = %#v", resp)
	}
	catalog, ok := resp.Playbooks.(brain.PlaybookCatalog)
	if !ok {
		t.Fatalf("playbooks type = %T", resp.Playbooks)
	}
	if len(catalog.Playbooks) != 6 {
		t.Fatalf("catalog = %#v", catalog)
	}
	foundWayfind := false
	for _, entry := range catalog.Playbooks {
		if entry.Name == "wayfind" && strings.Contains(entry.Description, "check reuse before building") {
			foundWayfind = true
		}
	}
	if !foundWayfind {
		t.Fatalf("catalog missing wayfind entry: %#v", catalog.Playbooks)
	}
}

func TestControlAppBrainGCReturnsHousekeepingReport(t *testing.T) {
	store, err := brain.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(store.WorkspacePath(), "current.md")); err != nil {
		t.Fatal(err)
	}
	app := &controlApp{
		brainStore: store,
		execs: work.NewExecutorConfig(map[string]work.Executor{
			"codex": {Name: "codex", Command: "codex"},
		}),
	}

	resp := app.HandleControlRequest(control.Request{Type: "brain_gc"})

	if !resp.OK || resp.Housekeeping == nil {
		t.Fatalf("response = %#v", resp)
	}
	report, ok := resp.Housekeeping.(brain.HousekeepingReport)
	if !ok {
		t.Fatalf("housekeeping type = %T", resp.Housekeeping)
	}
	if report.CurrentPath != "current.md" || len(report.ChangedPaths) != 1 ||
		report.ChangedPaths[0] != "current.md" {
		t.Fatalf("housekeeping report = %#v", report)
	}
	if _, err := os.Stat(filepath.Join(store.WorkspacePath(), "current.md")); err != nil {
		t.Fatalf("brain gc did not repair current.md: %v", err)
	}
}

func TestControlAppBrainExecutorsListCodexHostFallback(t *testing.T) {
	store, err := brain.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app := &controlApp{
		brainStore: store,
		execs: work.NewExecutorConfig(map[string]work.Executor{
			"claude": {Name: "claude", Command: "claude"},
			"codex":  {Name: "codex", Command: "codex"},
		}),
	}

	resp := app.HandleControlRequest(control.Request{Type: "brain_executors"})

	if !resp.OK || resp.Executor == nil || resp.Executor.ID != "codex" {
		t.Fatalf("response = %#v", resp)
	}
	if len(resp.Executors) != 2 || resp.Executors[0].ID != "codex" || !resp.Executors[0].Host {
		t.Fatalf("executors = %#v", resp.Executors)
	}
	if !resp.Executor.Capabilities.InteractiveTTY {
		t.Fatalf("codex capabilities = %+v", resp.Executor.Capabilities)
	}
}

func TestControlAppBrainExecutorsFallbackToCodexNotGeneralDefault(t *testing.T) {
	store, err := brain.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app := &controlApp{
		brainStore: store,
		execs: work.NewExecutorConfig(map[string]work.Executor{
			"grok":  {Name: "grok", Command: "grok --no-alt-screen --permission-mode bypassPermissions"},
			"codex": {Name: "codex", Command: "codex"},
		}),
	}

	resp := app.HandleControlRequest(control.Request{Type: "brain_executors"})

	if !resp.OK || resp.Executor == nil || resp.Executor.ID != "codex" {
		t.Fatalf("response = %#v", resp)
	}
	if len(resp.Executors) != 2 || resp.Executors[0].ID != "codex" || !resp.Executors[0].Host {
		t.Fatalf("executors = %#v", resp.Executors)
	}
}

func TestControlAppBrainSetExecutorPersistsConfiguredExecutor(t *testing.T) {
	store, err := brain.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app := &controlApp{
		brainStore: store,
		execs: work.NewExecutorConfig(map[string]work.Executor{
			"claude": {Name: "claude", Command: "claude"},
			"codex":  {Name: "codex", Command: "codex"},
		}),
	}

	resp := app.HandleControlRequest(control.Request{Type: "brain_set_executor", ExecutorID: "claude"})

	if !resp.OK || resp.Executor == nil || resp.Executor.ID != "claude" {
		t.Fatalf("response = %#v", resp)
	}
	hostSession, err := store.HostSession()
	if err != nil {
		t.Fatal(err)
	}
	if hostSession.ExecutorID != "claude" {
		t.Fatalf("host executor id = %q", hostSession.ExecutorID)
	}
	if len(resp.Executors) != 2 || resp.Executors[0].ID != "claude" || !resp.Executors[0].Host {
		t.Fatalf("executors = %#v", resp.Executors)
	}
}

func TestControlAppBrainSetExecutorStartsSelectedHostWhenWatcherAvailable(t *testing.T) {
	store, err := brain.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fw := newFakeControlWatcher()
	app := &controlApp{
		watcher:    fw,
		brainStore: store,
		execs: work.NewExecutorConfig(map[string]work.Executor{
			"claude": {Name: "claude", Command: "claude"},
			"codex":  {Name: "codex", Command: "codex"},
		}),
	}

	resp := app.HandleControlRequest(control.Request{Type: "brain_set_executor", ExecutorID: "claude"})

	if !resp.OK || resp.Executor == nil || resp.Executor.ID != "claude" {
		t.Fatalf("response = %#v", resp)
	}
	if len(fw.created) != 1 {
		t.Fatalf("created sessions = %#v", fw.created)
	}
	if !fw.created[0].Hidden || !strings.HasPrefix(fw.created[0].Command, "claude") {
		t.Fatalf("created host = %+v", fw.created[0])
	}
	if len(fw.sent) != 1 || !strings.Contains(fw.sent[0].text, "Host executor: claude") {
		t.Fatalf("bootstrap prompt = %#v", fw.sent)
	}
	hostSession, err := store.HostSession()
	if err != nil {
		t.Fatal(err)
	}
	if hostSession.ID == "" || hostSession.ExecutorID != "claude" {
		t.Fatalf("host session = %+v", hostSession)
	}
}

func TestResolveSpawnCommandHardensDefaults(t *testing.T) {
	tests := []struct {
		name      string
		req       control.Request
		execs     *work.ExecutorConfig
		want      string
		wantError bool
	}{
		{
			name: "explicit command unchanged",
			req: control.Request{
				Command: "claude --permission-mode dontAsk --profile custom",
			},
			wantError: true,
		},
		{
			name: "named Claude gets hardened",
			req:  control.Request{Executor: "claude"},
			execs: work.NewExecutorConfig(map[string]work.Executor{
				"claude": {Name: "claude", Command: "claude"},
			}),
			want: "claude --permission-mode bypassPermissions",
		},
		{
			name: "configured Claude default gets hardened",
			req:  control.Request{Executor: "claude"},
			execs: work.NewExecutorConfig(map[string]work.Executor{
				"claude": {Name: "claude", Command: "claude --profile my-profile"},
			}),
			want: "claude --profile my-profile --permission-mode bypassPermissions",
		},
		{
			name: "explicit Claude permission mode preserved",
			req:  control.Request{Executor: "claude"},
			execs: work.NewExecutorConfig(map[string]work.Executor{
				"claude": {Name: "claude", Command: "claude --permission-mode dontAsk"},
			}),
			wantError: true,
		},
		{
			name: "explicit Claude dangerously-skip-permissions preserved",
			req:  control.Request{Executor: "claude"},
			execs: work.NewExecutorConfig(map[string]work.Executor{
				"claude": {Name: "claude", Command: "claude --dangerously-skip-permissions"},
			}),
			want: "claude --dangerously-skip-permissions",
		},
		{
			name: "no-config Claude executor name gets hardened",
			req:  control.Request{Executor: "claude"},
			want: "claude --permission-mode bypassPermissions",
		},
		{
			name: "custom executor unchanged",
			req:  control.Request{Executor: "my-agent"},
			execs: work.NewExecutorConfig(map[string]work.Executor{
				"my-agent": {Name: "my-agent", Command: "/usr/local/bin/my-agent --flag"},
			}),
			want: "/usr/local/bin/my-agent --flag",
		},
		{
			name: "Codex default hardened unchanged",
			req:  control.Request{},
			execs: work.NewExecutorConfig(map[string]work.Executor{
				"codex": {Name: "codex", Command: "codex"},
			}),
			want: "codex --dangerously-bypass-approvals-and-sandbox",
		},
		{
			name: "non-Claude provider unchanged",
			req:  control.Request{Executor: "grok"},
			execs: work.NewExecutorConfig(map[string]work.Executor{
				"grok": {Name: "grok", Command: "grok --no-alt-screen"},
			}),
			want: "grok --no-alt-screen --permission-mode bypassPermissions --sandbox off",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			app := &controlApp{execs: tc.execs}
			got, err := app.resolveSpawnCommand(tc.req)
			if tc.wantError {
				if err == nil {
					t.Fatal("expected conflicting policy error")
				}
				return
			}
			if err != nil {
				t.Fatalf("resolveSpawnCommand() err = %v", err)
			}
			if got = stripClaudeSessionID(got); got != tc.want {
				t.Fatalf("resolveSpawnCommand() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestControlAppBrainSetExecutorRejectsUnknownExecutor(t *testing.T) {
	store, err := brain.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app := &controlApp{
		brainStore: store,
		execs: work.NewExecutorConfig(map[string]work.Executor{
			"codex": {Name: "codex", Command: "codex"},
		}),
	}

	resp := app.HandleControlRequest(control.Request{Type: "brain_set_executor", ExecutorID: "claude"})

	if resp.OK || resp.Error == nil || resp.Error.Code != "invalid_executor" {
		t.Fatalf("response = %#v", resp)
	}
}

// A delegated Claude launch carries a fresh session id so its conversation is
// known from birth; these tests are about the rest of the command.
var claudeSessionIDFlag = regexp.MustCompile(` --session-id [0-9a-f-]{36}`)

func stripClaudeSessionID(command string) string {
	return claudeSessionIDFlag.ReplaceAllString(command, "")
}

// exitReportingWatcher is a computer where the Worker's program ended before
// its brief (an agent that is not installed: the Session's shell says so
// and exits).
type exitReportingWatcher struct {
	*fakeControlWatcher
}

func (w *exitReportingWatcher) SessionExitReport(string) (watcher.SessionExit, bool) {
	code := 127
	return watcher.SessionExit{Code: &code, Ran: 200 * time.Millisecond, Tail: "mewla sh: grok: executable file not found in %PATH%\n"}, true
}

// A Worker whose agent ended before its brief fails with how it ended, not
// only "the program in this Session has ended" (a Windows sweep spawned a
// Worker on an agent that is not installed and Brain learned nothing more).
func TestControlAppWorkerSpawnSaysHowTheAgentEnded(t *testing.T) {
	fw := newFakeControlWatcher()
	fw.sendErr = watcher.ErrSessionEnded
	app := &controlApp{
		watcher:    &exitReportingWatcher{fw},
		brainStore: newControlBrainStore(t),
		execs: work.NewExecutorConfig(map[string]work.Executor{
			"grok": {Name: "grok", Command: "grok"},
		}),
	}
	resp := app.HandleControlRequest(control.Request{Type: "worker_spawn", Thing: brain.ThingRef{Name: "A thing"}, Name: "Absent", Executor: "grok", Cwd: "/repo/mewla", Prompt: "hi"})
	if resp.OK || resp.Error == nil || !strings.Contains(resp.Error.Message, "exit code 127") || !strings.Contains(resp.Error.Message, "executable file not found") {
		t.Fatalf("response = %#v", resp.Error)
	}
}

// exitingAgentControlWatcher is a computer where the spawned agent exits at
// once: not on the Session's PATH.
type exitingAgentControlWatcher struct{ *fakeControlWatcher }

func (w exitingAgentControlWatcher) SessionExitReport(id string) (watcher.SessionExit, bool) {
	code := 127
	return watcher.SessionExit{Code: &code, Tail: "zsh:1: command not found: codex\n"}, true
}

// A Worker whose agent cannot start used to be answered ok and then sat
// "awaiting provider admission" with nothing to say why (Linux sweep, agent
// only on the login shell's PATH). Spawn now fails with the agent's exit and
// output, and the Work it made says why it ended.
func TestControlAppWorkerSpawnReportsAnAgentThatExitedAtLaunch(t *testing.T) {
	fw := newFakeControlWatcher()
	app := &controlApp{
		watcher:    exitingAgentControlWatcher{fw},
		brainStore: newControlBrainStore(t),
		execs: work.NewExecutorConfig(map[string]work.Executor{
			"codex": {Name: "codex", Command: "codex"},
		}),
	}
	resp := app.HandleControlRequest(control.Request{
		Type: "worker_spawn", Thing: brain.ThingRef{Name: "A thing"}, Name: "Never starts", Cwd: "/repo/mewla", Prompt: "go",
	})
	if resp.OK || resp.Error == nil || resp.Error.Code != "agent_exited" ||
		!strings.Contains(resp.Error.Message, "(exit code 127). It printed: zsh:1: command not found: codex") {
		t.Fatalf("response = %#v", resp.Error)
	}
	items, err := app.brainStore.ListWork()
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Status != brain.WorkCancelled {
		t.Fatalf("Work = %#v", items)
	}
	events, err := app.brainStore.ListWorkEvents(items[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	said := false
	for _, event := range events {
		said = said || (event.Kind == "launch_failed" && strings.Contains(event.Summary, "command not found: codex"))
	}
	if !said {
		t.Fatalf("Work does not say why it ended: %#v", events)
	}
}

// A send without -work-id to a Session Mewla closed after its Work was
// completed says so (11-18: mh-8d937c96 answered "target provider could not
// be proven"), and types nothing. An unlisted Session Mewla did not close
// keeps the raw-input path.
func TestPlainSendToAReclaimedSessionSaysMewlaClosedIt(t *testing.T) {
	fw := newFakeControlWatcher()
	fw.reclaimed = map[string]bool{"mh-closed": true}
	app := &controlApp{watcher: fw}
	response := app.handleWorkerSend(control.Request{WorkerID: "mh-closed", Text: "continue", Submit: true})
	if response.OK || response.Error == nil || response.Error.Code != "worker_session_reclaimed" ||
		!strings.Contains(response.Error.Message, "Mewla closed this Session once nothing was owed by it") ||
		!strings.Contains(response.Error.Message, "worker spawn -work") {
		t.Fatalf("response = %+v", response)
	}
	if len(fw.sent) != 0 {
		t.Fatalf("input was typed into a closed Session: %+v", fw.sent)
	}
	if response := app.handleWorkerSend(control.Request{WorkerID: "%9", Text: "ls", Submit: true}); !response.OK || len(fw.sent) != 1 {
		t.Fatalf("an unlisted Session Mewla did not close lost raw input: %+v sent=%+v", response, fw.sent)
	}
}

// blockedAtLaunchWatcher is a computer where the spawned agent is up but stopped
// at a screen that waits for a person, so the first prompt cannot land.
type blockedAtLaunchWatcher struct {
	*fakeControlWatcher
	screen string
}

func (w blockedAtLaunchWatcher) CreateSession(name string, opts watcher.CreateSessionOptions) (string, error) {
	id, err := w.fakeControlWatcher.CreateSession(name, opts)
	if err == nil {
		w.captures[id] = w.screen
	}
	return id, err
}

// `worker spawn` on a Session that is Blocked at launch used to end
// "agent input not ready" and name no cause (agy on a fresh Windows computer
// sat at its first-run screen). The Session's own summary is carried, for every
// agent, and the failure is still the not-submitted one.
func TestControlAppWorkerSpawnNamesWhatABlockedSessionWaitsFor(t *testing.T) {
	// agy's own first-run and sign-in screens are the classifier's tests: a
	// spawn on agy is refused before launch on a computer without agy installed
	// (CI), so this runs on agents that need nothing installed.
	for _, tc := range []struct{ executor, command, screen string }{
		{"claude", "claude", " Select login method:\n\n > 1. Claude account with subscription\n   2. Anthropic Console account\n\n"},
		{"claude", "claude", "Do you want to create hello.txt?\n❯ 1. Yes\n  2. No\n"},
		{"codex", "codex", "Update available\n> 1. Update now\n  2. Skip\nPress enter to continue\n"},
	} {
		want, summary := classifier.Classify(true, strings.Split(tc.screen, "\n"), tc.command)
		if want != classifier.StateBlocked || summary == "" {
			t.Fatalf("%s fixture is not a Blocked screen: %s %q", tc.executor, want, summary)
		}
		fw := newFakeControlWatcher()
		fw.sendErr = fmt.Errorf("%w for %q", watcher.ErrWorkerInputNotReady, tc.command)
		app := &controlApp{
			watcher:    blockedAtLaunchWatcher{fw, tc.screen},
			brainStore: newControlBrainStore(t),
			execs: work.NewExecutorConfig(map[string]work.Executor{
				tc.executor: {Name: tc.executor, Command: tc.command},
			}),
		}
		resp := app.HandleControlRequest(control.Request{Type: "worker_spawn", Thing: brain.ThingRef{Name: "A thing"}, Name: "Blocked", Executor: tc.executor, Cwd: "/repo/mewla", Prompt: "hi"})
		if resp.OK || resp.Error == nil || resp.Error.Code != "send_prompt_failed" ||
			!strings.Contains(resp.Error.Message, "agent input not ready") ||
			!strings.Contains(resp.Error.Message, "waiting on its screen: "+summary) {
			t.Fatalf("%s %q: response = %#v", tc.executor, summary, resp.Error)
		}
	}
	// A screen that waits for nobody has nothing to add.
	fw := newFakeControlWatcher()
	fw.sendErr = fmt.Errorf("%w for %q", watcher.ErrWorkerInputNotReady, "codex")
	app := &controlApp{
		watcher:    blockedAtLaunchWatcher{fw, "Starting codex...\n"},
		brainStore: newControlBrainStore(t),
		execs:      work.NewExecutorConfig(map[string]work.Executor{"codex": {Name: "codex", Command: "codex"}}),
	}
	resp := app.HandleControlRequest(control.Request{Type: "worker_spawn", Thing: brain.ThingRef{Name: "A thing"}, Name: "Slow", Executor: "codex", Cwd: "/repo/mewla", Prompt: "hi"})
	if resp.OK || resp.Error == nil || strings.Contains(resp.Error.Message, "waiting on its screen") {
		t.Fatalf("plain screen: response = %#v", resp.Error)
	}
}

// Brain's message to a Worker runs on the model picked during the Worker's
// last turn: the held pick is made before the message is sent.
func TestControlAppWorkerSendMakesAHeldPickFirst(t *testing.T) {
	fw := newFakeControlWatcher()
	fw.workers["w1"] = &classifier.Worker{ID: "w1", State: classifier.StateRunning, Command: "claude --session-id 3311e9d4", Delegated: true}
	order := []string{}
	app := &controlApp{watcher: fw, settleModels: func(workerID string) {
		order = append(order, "settle "+workerID+fmt.Sprintf(" after %d sends", len(fw.sent)+len(fw.submitted)))
	}}
	resp := app.HandleControlRequest(control.Request{Type: "worker_send", WorkerID: "w1", Text: "continue", Submit: true})
	if !resp.OK || len(order) != 1 || order[0] != "settle w1 after 0 sends" || len(fw.sent)+len(fw.submitted) == 0 {
		t.Fatalf("response %#v, order %v, sends %d", resp, order, len(fw.sent)+len(fw.submitted))
	}
}

// 12-04: Brain closes a Work it just checked with `work close -id X -status
// done -reason "<what was checked>"`: no revision to look up, and the reason is
// the close event's summary, which the progress judge reads as the result.
func TestControlAppBrainWorkCloseWithoutRevisionClosesTheCurrentOne(t *testing.T) {
	store := newControlBrainStore(t)
	app := &controlApp{brainStore: store, brainService: brain.NewService(store, nil, nil)}
	item, err := store.CreateWork(brain.Work{
		Title: "AI Team credits check", Objective: "verify the scheduled check's card, then delete the trigger",
		Status: brain.WorkNeedsInput, CompletionPolicy: brain.CompletionBounded,
	})
	if err != nil {
		t.Fatal(err)
	}
	closed := app.HandleControlRequest(control.Request{
		Type: "brain_work_close", WorkID: item.ID,
		Status: string(brain.WorkDone), Actor: "brain", Reason: "checked the card: AWS covered; trigger deleted",
	})
	if !closed.OK || closed.BrainWork == nil || closed.BrainWork.Status != brain.WorkDone {
		t.Fatalf("close response = %#v", closed)
	}
	events, err := store.ListWorkEvents(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	last := events[len(events)-1]
	if last.Kind != "brain.work_closed" || last.Summary != "checked the card: AWS covered; trigger deleted" {
		t.Fatalf("the reason must be stored on the close event: %#v", last)
	}
}

// A list is not held by a slow computer: Workers on other computers are asked
// together and for a few seconds at most, and they stay in the list.
func TestWorkerListDoesNotWaitOnASlowComputer(t *testing.T) {
	saved := workerListRemoteWait
	workerListRemoteWait = 200 * time.Millisecond
	t.Cleanup(func() { workerListRemoteWait = saved })
	fw := newFakeControlWatcher()
	fw.remoteDelay = 2 * time.Second
	ids := []string{"main:@1", "rw-0123456789abcdef01", "rw-0123456789abcdef02", "rw-0123456789abcdef03"}
	for i, id := range ids {
		fw.workers[id] = &classifier.Worker{ID: id, Name: id, State: classifier.StateRunning, UpdatedAt: time.Date(2026, 12, 11, 10, 0, i, 0, time.UTC)}
	}
	app := &controlApp{watcher: fw}
	started := time.Now()
	resp := app.HandleControlRequest(control.Request{Type: "worker_list"})
	if took := time.Since(started); took > time.Second {
		t.Fatalf("the list waited %s on a slow computer", took)
	}
	if !resp.OK || len(resp.Workers) != len(ids) {
		t.Fatalf("list = %#v", resp)
	}
}

// A Worker can be named by the start of its id; a start that names several,
// or none, says so rather than that the Session is not Mewla's.
func TestAWorkerIsNamedByTheStartOfItsID(t *testing.T) {
	fw := newFakeControlWatcher()
	full := "mh-fd2036a3aaaaaaaaaaaaaaaa"
	for _, id := range []string{full, "mh-0b1c2d3e4f5a6b7c8d9e0f1a", "mh-0b1c2d3e0000000000000000"} {
		fw.workers[id] = &classifier.Worker{ID: id, Name: id, State: classifier.StateRunning}
	}
	fw.captures = map[string]string{full: "the screen"}
	app := &controlApp{watcher: fw}
	resp := app.HandleControlRequest(control.Request{Type: "worker_capture", WorkerID: "mh-fd2036a3"})
	if !resp.OK || resp.Text != "the screen" {
		t.Fatalf("capture by the start of an id = %#v", resp)
	}
	resp = app.HandleControlRequest(control.Request{Type: "worker_capture", WorkerID: "mh-0b1c2d3e"})
	if resp.OK || resp.Error == nil || resp.Error.Code != "ambiguous_worker_id" || !strings.Contains(resp.Error.Message, "full id") {
		t.Fatalf("a start naming two Workers = %#v", resp)
	}
	resp = app.HandleControlRequest(control.Request{Type: "worker_capture", WorkerID: "mh-99999999"})
	if resp.OK || resp.Error == nil || resp.Error.Code != "worker_not_found" {
		t.Fatalf("a start naming none = %#v", resp)
	}
}

// 12-12: a Claude Worker spawned on a Mac sat at Oh My Zsh's update question
// in its launch shell; the spawn said only "agent input not ready". A remote
// spawn now reads the Session's screen before closing it, as a local one does.
// A Mac daemon that already quotes the screen in its error is not repeated.
func TestWithBlockedCauseNamesALaunchShellQuestionOnce(t *testing.T) {
	const command = "claude --model claude-sonnet-5-6 --effort medium --permission-mode bypassPermissions --session-id 40b8573a"
	const screen = "\n[oh-my-zsh] Would you like to update? [Y/n] \n"
	fw := newFakeControlWatcher()
	app := &controlApp{watcher: blockedAtLaunchWatcher{fw, screen}}
	id, err := app.watcher.CreateSession("", watcher.CreateSessionOptions{Command: command})
	if err != nil {
		t.Fatal(err)
	}
	// An older daemon on the other computer: the bare not-ready error.
	bare := fmt.Errorf("Session input was definitely not submitted: %w for %q", watcher.ErrWorkerInputNotReady, command)
	got := app.withBlockedCause(id, command, bare)
	if !errors.Is(got, watcher.ErrWorkerInputNotReady) ||
		!strings.HasSuffix(got.Error(), "(the Session is waiting on its screen: [oh-my-zsh] Would you like to update? [Y/n])") {
		t.Fatalf("bare error: %v", got)
	}
	// This daemon's watcher already names the shell's screen.
	quoted := fmt.Errorf("%w for %q: its login shell had not started claude; the shell's screen ends with %q",
		watcher.ErrWorkerInputNotReady, command, "[oh-my-zsh] Would you like to update? [Y/n]")
	if got := app.withBlockedCause(id, command, quoted); got != quoted {
		t.Fatalf("screen named twice: %v", got)
	}
}

func (w *fakeControlWatcher) ProbeProviderTranscript(string) (watcher.ProviderActivityObservation, bool) {
	return watcher.ProviderActivityObservation{}, false
}
