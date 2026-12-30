package watcher

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
)

// Real provider error records observed in local Claude Code and Codex
// transcripts (error category, upstream status). The message is never read, so
// every case carries a misleading one.
func TestClassifyProviderErrorRealRecords(t *testing.T) {
	cases := []struct {
		failure ProviderActivityError
		want    ProviderErrorClass
	}{
		{ProviderActivityError{Code: "server_error", Message: "API Error: Connection lost mid-response."}, ProviderErrorTransient},
		{ProviderActivityError{Code: "rate_limit", HTTPStatus: 429}, ProviderErrorTransient},
		{ProviderActivityError{Code: "server_error", HTTPStatus: 524}, ProviderErrorTransient},
		{ProviderActivityError{Code: "server_error", HTTPStatus: 529}, ProviderErrorTransient},
		{ProviderActivityError{Code: "server_error", HTTPStatus: 503}, ProviderErrorTransient},
		{ProviderActivityError{Code: "model_not_found", HTTPStatus: 404}, ProviderErrorPersistent},
		{ProviderActivityError{Code: "authentication_failed"}, ProviderErrorPersistent},
		{ProviderActivityError{Code: "authentication_failed", HTTPStatus: 403, Message: "429 try again, retry later"}, ProviderErrorPersistent},
		{ProviderActivityError{Code: "invalid_request", HTTPStatus: 400}, ProviderErrorPersistent},
		{ProviderActivityError{Code: "unknown", HTTPStatus: 400}, ProviderErrorPersistent},
		// Codex codex_error_info records.
		{ProviderActivityError{Code: "server_overloaded"}, ProviderErrorTransient},
		{ProviderActivityError{Code: "response_too_many_failed_attempts", HTTPStatus: 429}, ProviderErrorTransient},
		{ProviderActivityError{Code: "http_connection_failed", HTTPStatus: 502}, ProviderErrorTransient},
		{ProviderActivityError{Code: "http_connection_failed"}, ProviderErrorTransient},
		{ProviderActivityError{Code: "http_connection_failed", HTTPStatus: 413}, ProviderErrorPersistent},
		{ProviderActivityError{Code: "usage_limit_exceeded"}, ProviderErrorPersistent},
		{ProviderActivityError{Code: "unauthorized", HTTPStatus: 401}, ProviderErrorPersistent},
		{ProviderActivityError{Code: "context_window_exceeded"}, ProviderErrorPersistent},
		// A failure the provider did not classify is not guessed from its text.
		{ProviderActivityError{Code: "other", Message: "stream disconnected before completion: stream closed"}, ProviderErrorUnclassified},
		{ProviderActivityError{Code: "unknown", Message: "API Error: upstream stream disconnected: connection reset by peer, try again"}, ProviderErrorUnclassified},
		{ProviderActivityError{Code: "other", Message: "unexpected status 402 Payment Required: temporarily over the limit"}, ProviderErrorUnclassified},
		{ProviderActivityError{Message: "Connection lost, timeout, overloaded, 额度不足"}, ProviderErrorUnclassified},
		{ProviderActivityError{}, ProviderErrorUnclassified},
	}
	for _, tc := range cases {
		if got := ClassifyProviderError(tc.failure); got != tc.want {
			t.Errorf("ClassifyProviderError(%+v) = %s, want %s", tc.failure, got, tc.want)
		}
	}
}

// An error the provider did not classify gets two continuations, then Brain is
// told once, whatever its message says.
func TestUnclassifiedProviderErrorGetsTwoResumesThenEscalates(t *testing.T) {
	policy := DefaultTurnRecoveryPolicy()
	stalled := time.Date(2026, 10, 12, 1, 0, 0, 0, time.UTC)
	other := &ProviderActivityError{Code: "other", Message: "everything is fine, retry forever, 额度不足"}
	var records []TurnRecovery
	at := stalled
	for attempt := 1; attempt <= policy.UnclassifiedResumes; attempt++ {
		at = at.Add(policy.Backoff[attempt-1])
		got := decideTurnRecovery(policy, at, stalled, time.Time{}, other, records)
		if got.action != turnRecoveryResume || got.attempt != attempt {
			t.Fatalf("attempt %d = %+v", attempt, got)
		}
		records = append(records, TurnRecovery{Attempt: attempt, At: at})
	}
	got := decideTurnRecovery(policy, at.Add(time.Second), stalled, time.Time{}, other, records)
	if got.action != turnRecoveryEscalate || got.reason != "retries_exhausted" {
		t.Fatalf("after the budget = %+v", got)
	}
	// A persistent code never resumes and a transient one keeps its full budget.
	persistent := &ProviderActivityError{Code: "billing_error"}
	if got := decideTurnRecovery(policy, stalled.Add(time.Hour), stalled, time.Time{}, persistent, nil); got.action != turnRecoveryEscalate || got.reason != "provider_error" {
		t.Fatalf("persistent = %+v", got)
	}
}

func TestDecideTurnRecoveryBackoffBudgetAndEscalation(t *testing.T) {
	policy := DefaultTurnRecoveryPolicy()
	stalled := time.Date(2026, 10, 12, 1, 0, 0, 0, time.UTC)
	drop := &ProviderActivityError{Code: "server_error", Message: "API Error: Connection lost mid-response."}
	records := []TurnRecovery{}
	at := stalled
	for attempt := 1; attempt <= len(policy.Backoff); attempt++ {
		wait := policy.Backoff[attempt-1]
		early := decideTurnRecovery(policy, at.Add(wait-time.Second), at, time.Time{}, drop, records)
		if early.action != turnRecoveryWait || !early.due.Equal(at.Add(wait)) {
			t.Fatalf("attempt %d before backoff = %+v, want wait until %s", attempt, early, at.Add(wait))
		}
		due := decideTurnRecovery(policy, at.Add(wait), at, time.Time{}, drop, records)
		if due.action != turnRecoveryResume || due.attempt != attempt || !strings.Contains(due.reason, "Connection lost") {
			t.Fatalf("attempt %d at backoff = %+v, want resume", attempt, due)
		}
		// The resumed Turn drops again a minute after its submission.
		records = append(records, TurnRecovery{Attempt: attempt, At: at.Add(wait)})
		at = at.Add(wait + time.Minute)
	}
	exhausted := decideTurnRecovery(policy, at.Add(time.Hour), at, time.Time{}, drop, records)
	if exhausted.action != turnRecoveryEscalate || exhausted.reason != "retries_exhausted" || exhausted.attempt != len(policy.Backoff) {
		t.Fatalf("after %d resumes = %+v, want retries_exhausted escalation", len(policy.Backoff), exhausted)
	}
}

func TestDecideTurnRecoveryWaitsFromSubmittedResumeAndResetsAfterProgress(t *testing.T) {
	policy := DefaultTurnRecoveryPolicy()
	stalled := time.Date(2026, 10, 12, 1, 0, 0, 0, time.UTC)
	drop := &ProviderActivityError{Code: "server_error", Message: "connection lost"}
	// A resume already submitted for this same stall: the next waits its own backoff.
	resumed := []TurnRecovery{{Attempt: 1, At: stalled.Add(30 * time.Second)}}
	if got := decideTurnRecovery(policy, stalled.Add(time.Minute), stalled, time.Time{}, drop, resumed); got.action != turnRecoveryWait ||
		!got.due.Equal(stalled.Add(30*time.Second+2*time.Minute)) {
		t.Fatalf("second resume of one stall = %+v", got)
	}
	// Resumes from an earlier episode, far before this stall, do not spend budget.
	old := []TurnRecovery{}
	for i := 1; i <= 5; i++ {
		old = append(old, TurnRecovery{Attempt: i, At: stalled.Add(-3*time.Hour + time.Duration(i)*time.Minute)})
	}
	if got := decideTurnRecovery(policy, stalled.Add(30*time.Second), stalled, time.Time{}, drop, old); got.action != turnRecoveryResume || got.attempt != 1 {
		t.Fatalf("new episode = %+v, want first resume", got)
	}
}

func TestDecideTurnRecoveryPersistentAndIdleEscalate(t *testing.T) {
	policy := DefaultTurnRecoveryPolicy()
	stalled := time.Date(2026, 10, 12, 1, 0, 0, 0, time.UTC)
	login := &ProviderActivityError{Code: "authentication_failed", Message: "Not logged in · Please run /login"}
	if got := decideTurnRecovery(policy, stalled.Add(10*time.Second), stalled, time.Time{}, login, nil); got.action != turnRecoveryWait {
		t.Fatalf("persistent error before confirmation = %+v", got)
	}
	if got := decideTurnRecovery(policy, stalled.Add(policy.PersistentAfter), stalled, time.Time{}, login, nil); got.action != turnRecoveryEscalate || got.reason != "provider_error" {
		t.Fatalf("persistent error = %+v, want escalation without resume", got)
	}
	// Idle without an error waits IdleAfter, and never before the Worker's own lease.
	if got := decideTurnRecovery(policy, stalled.Add(policy.IdleAfter-time.Second), stalled, time.Time{}, nil, nil); got.action != turnRecoveryWait {
		t.Fatalf("idle before threshold = %+v", got)
	}
	lease := stalled.Add(time.Hour)
	if got := decideTurnRecovery(policy, stalled.Add(policy.IdleAfter), stalled, lease, nil, nil); got.action != turnRecoveryWait || !got.due.Equal(lease) {
		t.Fatalf("idle inside declared lease = %+v, want wait until %s", got, lease)
	}
	if got := decideTurnRecovery(policy, lease, stalled, lease, nil, nil); got.action != turnRecoveryEscalate || got.reason != "idle" {
		t.Fatalf("idle past lease = %+v, want idle escalation", got)
	}
}

func TestPaneShowsBackgroundWorkReadsOnlyFooter(t *testing.T) {
	busy := "● Waiting on the render.\n────\n❯ \n────\n  ⏵⏵ bypass permissions on · 1 shell · esc to interrupt · ← for agents"
	if !paneShowsBackgroundWork(busy) {
		t.Fatal("footer background shell not recognized")
	}
	idle := "● I started 2 shells earlier.\n· 3 shells in the conversation above\n────\n❯ \n────\n  ⏵⏵ bypass permissions on (shift+tab to cycle) · esc to interrupt"
	if paneShowsBackgroundWork(idle) {
		t.Fatal("conversation text above the footer counted as background work")
	}
}

// 12-11 Work 2e15c4f9: Claude Code draws a subagent panel (one row per
// subagent) under its footer. With two subagents the footer's "· 1 shell"
// was the fourth line from the bottom and the Worker, waiting on a build
// lock, was reported stopped ~95 s after each turn. The pane is the live
// capture's shape.
func TestPaneShowsBackgroundWorkReadsTheSubagentPanel(t *testing.T) {
	rule := strings.Repeat("─", 120)
	conversation := "● Gap 7's test run gave up again while waiting for the build lock. I sent a progress update with a\n  3600 lease and am waiting for both.\n\n✻ Worked for 7s · done 0:20\n\n"
	footer := "  ⏵⏵ bypass permissions on · 1 shell · /tasks to see subagents · esc to interrupt · ↓ to manage\n\n"
	twoAgents := conversation + rule + "\n❯ \n" + rule + "\n" + footer +
		"  ● main\n  ◯ general-purpose  waiting on 1 shell, 1 monitor · Draft NSH android.minSdk change · since 22:17\n" +
		"  ◯ general-purpose  waiting on 2 shells · Draft NSH JSX spread fix · since 22:19"
	if !paneShowsBackgroundWork(twoAgents) {
		t.Fatal("the footer above a two-row subagent panel was not read")
	}
	panelOnly := conversation + rule + "\n❯ \n" + rule + "\n  ⏵⏵ bypass permissions on · esc to interrupt\n\n" +
		"  ● main\n  ◯ general-purpose  waiting on 2 shells · Draft NSH JSX spread fix · since 22:19\n" +
		"  ◯ general-purpose  working · Draft gap 9 · since 0:31\n  ◯ general-purpose  working · Draft gap 10 · since 0:32"
	if !paneShowsBackgroundWork(panelOnly) {
		t.Fatal("a subagent waiting on its shells was not counted as background work")
	}
	ended := "● Done.\n\n✻ Cooked for 10s · done 22:58 · 3 shells, 1 monitor still running\n\n● All of it finished.\n\n" +
		rule + "\n❯ \n" + rule + "\n  ⏵⏵ bypass permissions on (shift+tab to cycle) · esc to interrupt\n\n  ● main"
	if paneShowsBackgroundWork(ended) {
		t.Fatal("background work the scrollback names above the prompt box was counted as running")
	}
}

// Brain 12-12: a Worker that declared --lease 3600 on its turn is not stopped
// 95 s after its provider turn ends, even idle at its prompt with nothing in
// its footer. It is told to Brain once that lease runs out. A lease declared
// before the turn began is not this turn's.
func TestSuperviseDelegatedTurnsHonoursALeaseTheWorkerDeclaredOnTheTurn(t *testing.T) {
	ledger := &recoveryLedger{fakeTurnLedger: newFakeTurnLedger(), workID: "work-1"}
	submits := []string{}
	w := newRecoveryWatcher(ledger, &submits)
	settled := time.Date(2026, 12, 11, 16, 0, 0, 0, time.UTC)
	reported := settled.Add(-30 * time.Second)
	checkIn := reported.Add(time.Hour)
	stopped := func(at, progressAt time.Time) probedPollWorker {
		item := stalledPollItem(at, settled, "a1", nil)
		item.workerSnap.Command = "claude"
		item.content = "● Queued behind the build lock; I'll report when the tests run.\n────\n❯ \n────\n  ⏵⏵ bypass permissions on (shift+tab to cycle)"
		next := progressAt.Add(time.Hour)
		item.workerSnap.LeaseSeconds, item.workerSnap.LastProgressAt, item.workerSnap.ExpectedNextCheckAt = 3600, &progressAt, &next
		return item
	}
	grace := DefaultTurnRecoveryPolicy().StoppedAfter
	for _, at := range []time.Time{settled.Add(10 * time.Second), settled.Add(grace + time.Second), settled.Add(30 * time.Minute), checkIn.Add(-time.Second)} {
		w.superviseDelegatedTurns([]probedPollWorker{stopped(at, reported)})
	}
	if len(ledger.stalls) != 0 {
		t.Fatalf("a Worker inside the lease it declared was reported stopped: %+v", ledger.stalls)
	}
	w.superviseDelegatedTurns([]probedPollWorker{stopped(checkIn.Add(time.Second), reported)})
	if len(ledger.stalls) != 1 || ledger.stalls[0].Reason != "stopped" {
		t.Fatalf("stalls = %+v, want one stop once the declared lease ran out", ledger.stalls)
	}

	earlier := &recoveryLedger{fakeTurnLedger: newFakeTurnLedger(), workID: "work-1"}
	w = newRecoveryWatcher(earlier, &submits)
	beforeTurn := settled.Add(-2 * time.Hour) // stalledPollItem's turn was accepted an hour before it settled
	w.superviseDelegatedTurns([]probedPollWorker{stopped(settled.Add(10*time.Second), beforeTurn)})
	w.superviseDelegatedTurns([]probedPollWorker{stopped(settled.Add(grace+20*time.Second), beforeTurn)})
	if len(earlier.stalls) != 1 {
		t.Fatalf("a lease from before the turn held off the stop: %+v", earlier.stalls)
	}
}

// A daemon that restarted since the Worker's report holds no lease for it (31
// Dec 2026: the update to 0.5.49 restarted two computers, and both called an
// idle Worker stopped minutes later). The turn's own record still does.
func TestSuperviseDelegatedTurnsHonoursTheDeclaredCheckInAfterARestart(t *testing.T) {
	ledger := &recoveryLedger{fakeTurnLedger: newFakeTurnLedger(), workID: "work-1"}
	submits := []string{}
	w := newRecoveryWatcher(ledger, &submits)
	settled := time.Date(2026, 12, 30, 16, 31, 55, 0, time.UTC)
	until := settled.Add(12 * time.Hour)
	stopped := func(at time.Time) probedPollWorker {
		item := stalledPollItem(at, settled, "a1", nil)
		item.workerSnap.Command = "claude"
		item.content = "● Both ready for train 6.\n────\n❯ \n────\n  ⏵⏵ bypass permissions on (shift+tab to cycle)"
		item.turn.DeclaredUntil = until
		return item
	}
	restarted := settled.Add(104 * time.Minute)
	for _, at := range []time.Time{restarted, restarted.Add(5 * time.Minute), until.Add(-time.Second)} {
		w.superviseDelegatedTurns([]probedPollWorker{stopped(at)})
	}
	if len(ledger.stalls) != 0 {
		t.Fatalf("a Worker inside the check-in it declared was reported stopped: %+v", ledger.stalls)
	}
	w.superviseDelegatedTurns([]probedPollWorker{stopped(until.Add(time.Second))})
	if len(ledger.stalls) != 1 || ledger.stalls[0].Reason != "stopped" {
		t.Fatalf("stalls = %+v, want one stop once the check-in ran out", ledger.stalls)
	}
}

// recoveryLedger is a durable in-memory Work Event store for the supervisor.
type recoveryLedger struct {
	*fakeTurnLedger
	mu        sync.Mutex
	workID    string
	records   []TurnRecovery
	stalls    []TurnStall
	ambiguous []string
	lost      bool
}

func (l *recoveryLedger) TurnRecoveries(sessionID, turnID string) (string, []TurnRecovery, bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.lost {
		return "", nil, false, nil
	}
	return l.workID, append([]TurnRecovery(nil), l.records...), true, nil
}

func (l *recoveryLedger) RecordTurnRecovery(record TurnRecovery) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.records = append(l.records, record)
	return nil
}

func (l *recoveryLedger) EscalateStalledTurn(stall TurnStall) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.lost {
		return nil
	}
	l.lost = true
	l.stalls = append(l.stalls, stall)
	return nil
}

func (l *recoveryLedger) MarkInputAdmissionAmbiguous(sessionID, proposedTurnID, reason string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	// Releasing an admission that is already ambiguous changes nothing, as in
	// the real ledger, where it no longer lists as pending afterwards.
	for _, released := range l.ambiguous {
		if released == proposedTurnID {
			return nil
		}
	}
	l.ambiguous = append(l.ambiguous, proposedTurnID)
	return nil
}

func newRecoveryWatcher(ledger *recoveryLedger, submits *[]string) *Watcher {
	w := &Watcher{turnLedger: ledger}
	w.recovery = &turnRecoverySupervisor{
		policy:    DefaultTurnRecoveryPolicy(),
		inflight:  map[string]bool{},
		nextCheck: map[string]time.Time{},
		submit: func(sessionID, payload, workID, turnID string, at time.Time) (InputResult, error) {
			*submits = append(*submits, payload)
			return InputResult{Outcome: InputAccepted, TurnID: turnID}, nil
		},
		run: func(fn func()) { fn() },
	}
	return w
}

func stalledPollItem(now, settled time.Time, providerID string, failure *ProviderActivityError) probedPollWorker {
	return probedPollWorker{
		preparedPollWorker: preparedPollWorker{
			id: "mewla-worker-a:@1", alive: true, now: now,
			workerSnap: classifier.Worker{ID: "mewla-worker-a:@1", Delegated: true},
			content:    "● Writing the renderer\nAPI Error: Connection lost mid-response.\n────\n❯ \n────\n  ⏵⏵ bypass permissions on",
		},
		hasTurn: true,
		turn: TurnSnapshot{
			SessionID: "mewla-worker-a:@1", TurnID: "turn:original", Status: TurnRunning,
			AcceptedAt: settled.Add(-time.Hour), SignalProtocol: true,
		},
		provider: ProviderActivityObservation{
			ID: providerID, Status: "completed", StartedAt: settled.Add(-time.Minute), SettledAt: settled,
			ProbeState: ProbeStateOK, Error: failure,
		},
	}
}

func TestSuperviseDelegatedTurnsResumesAcrossRestartAndNeverReportsATransientErrorLost(t *testing.T) {
	ledger := &recoveryLedger{fakeTurnLedger: newFakeTurnLedger(), workID: "work-1"}
	submits := []string{}
	drop := &ProviderActivityError{Code: "server_error", Message: "API Error: Connection lost mid-response."}
	start := time.Date(2026, 10, 12, 1, 0, 0, 0, time.UTC)
	w := newRecoveryWatcher(ledger, &submits)

	// Inside the first backoff nothing happens.
	w.superviseDelegatedTurns([]probedPollWorker{stalledPollItem(start.Add(10*time.Second), start, "a1", drop)})
	if len(submits) != 0 {
		t.Fatalf("resumed before backoff: %v", submits)
	}
	settled := start
	for attempt := 1; attempt <= 5; attempt++ {
		if attempt == 3 {
			// A daemon reload: a fresh supervisor reads the durable budget.
			w = newRecoveryWatcher(ledger, &submits)
		}
		due := settled.Add(DefaultTurnRecoveryPolicy().Backoff[attempt-1])
		item := stalledPollItem(due, settled, "a"+string(rune('0'+attempt)), drop)
		w.superviseDelegatedTurns([]probedPollWorker{item})
		// A second poll in the same state does not resubmit.
		item.now = due.Add(time.Second)
		w.superviseDelegatedTurns([]probedPollWorker{item})
		if len(submits) != attempt {
			t.Fatalf("attempt %d: submits=%d, want %d", attempt, len(submits), attempt)
		}
		if !strings.HasPrefix(submits[attempt-1], TurnContinuationPrompt) || !strings.Contains(submits[attempt-1], "--turn-id turn:") {
			t.Fatalf("continuation lacks prompt or turn contract: %q", submits[attempt-1])
		}
		// Recorded at real wall time in production; pin it to the poll clock.
		ledger.records[attempt-1].At = due
		settled = due.Add(time.Minute)
	}
	if got := ledger.records[4].Attempt; got != 5 {
		t.Fatalf("durable attempt numbering = %+v", ledger.records)
	}
	exhausted := stalledPollItem(settled.Add(time.Hour), settled, "a6", drop)
	exhausted.pending = []InputAdmission{{
		ProposedTurnID: "turn:never-signalled", State: InputAdmissionPending, SignalProtocol: true,
		AcceptedAt: settled.Add(-time.Minute),
	}}
	for i := 0; i < 3; i++ {
		exhausted.now = settled.Add(time.Hour + time.Duration(i)*time.Minute)
		w.superviseDelegatedTurns([]probedPollWorker{exhausted})
	}
	// 2026-11-21: a two-hour rate limit spent this budget in 27 minutes and
	// every Worker was reported lost, which let its Work close. A transient
	// error is held instead: once the budget is spent the Turn is resumed
	// again after the last backoff step, once, and never escalated.
	if len(submits) != 6 || len(ledger.stalls) != 0 {
		t.Fatalf("exhaustion: submits=%d stalls=%+v, want one more resume and no stall", len(submits), ledger.stalls)
	}
	if got := ledger.records[5].Attempt; got != 6 {
		t.Fatalf("held resume numbering = %+v", ledger.records)
	}
	if len(ledger.ambiguous) != 1 || ledger.ambiguous[0] != "turn:never-signalled" {
		t.Fatalf("stale prompt fence was not released: %v", ledger.ambiguous)
	}
}

func TestATurnHeldThroughAProviderOutageIsResumedOnlyByTheFamilysProbeAndAtOnceOnRecovery(t *testing.T) {
	ledger := &recoveryLedger{fakeTurnLedger: newFakeTurnLedger(), workID: "work-1"}
	submits := []string{}
	w := newRecoveryWatcher(ledger, &submits)
	limit := &ProviderActivityError{Code: "rate_limit", HTTPStatus: 429, Message: "API Error: Request rejected (429) · cooling down"}
	start := time.Date(2026, 11, 20, 23, 3, 0, 0, time.UTC)
	availability := w.availability()
	// Two refusals of the family (any Sessions) make an outage.
	availability.observe("claude", refused(start.Add(-time.Minute)), start)
	availability.observe("claude", refused(start), start)
	if _, ok := w.ProviderOutage("claude"); !ok {
		t.Fatal("setup: no outage")
	}
	poll := func(at time.Time) {
		item := stalledPollItem(at, start, "a1", limit)
		item.workerSnap.Command = "claude --session-id held"
		w.superviseDelegatedTurns([]probedPollWorker{item})
		for index := range ledger.records {
			if ledger.records[index].At.After(at) || ledger.records[index].At.Before(start.Add(-time.Hour)) {
				ledger.records[index].At = at // pin wall-clock records to the poll clock
			}
		}
	}
	// Two hours of polls every 15 s: the ordinary 30 s/2 m/5 m backoff does
	// not run; only the family's probes go out (5, 10, 20, 30, 30, 30 min).
	for at := start.Add(15 * time.Second); at.Before(start.Add(2 * time.Hour)); at = at.Add(15 * time.Second) {
		poll(at)
	}
	if len(ledger.stalls) != 0 {
		t.Fatalf("a Turn held through an outage was reported lost: %+v", ledger.stalls)
	}
	if len(submits) < 4 || len(submits) > 7 {
		t.Fatalf("resumes during a 2 h outage = %d, want one per probe interval", len(submits))
	}
	held := len(submits)
	// The provider answers again (any Session of the family): the held Turn
	// is resumed on the next poll, without waiting for the next probe.
	recovered := start.Add(2*time.Hour + time.Minute)
	availability.observe("claude", answered(recovered), recovered)
	poll(recovered.Add(15 * time.Second))
	if len(submits) != held+1 {
		t.Fatalf("recovery did not resume the held Turn: %d -> %d", held, len(submits))
	}
	for index, record := range ledger.records {
		if record.Attempt != index+1 {
			t.Fatalf("held resumes must keep counting up across quiet gaps: %+v", ledger.records)
		}
	}
}

func TestSuperviseDelegatedTurnsResumesPromptThatNeverGainedAnAttempt(t *testing.T) {
	ledger := &recoveryLedger{fakeTurnLedger: newFakeTurnLedger(), workID: "work-1"}
	submits := []string{}
	w := newRecoveryWatcher(ledger, &submits)
	settled := time.Date(2026, 10, 12, 1, 0, 0, 0, time.UTC)
	item := stalledPollItem(settled.Add(time.Minute), settled, "a1", &ProviderActivityError{Code: "server_error", Message: "connection lost"})
	item.hasTurn, item.turn = false, TurnSnapshot{}
	item.pending = []InputAdmission{{ProposedTurnID: "turn:initial", State: InputAdmissionPending, SignalProtocol: true, AcceptedAt: settled.Add(-2 * time.Minute)}}
	w.superviseDelegatedTurns([]probedPollWorker{item})
	if len(submits) != 1 || len(ledger.records) != 1 || ledger.records[0].FromTurnID != "turn:initial" {
		t.Fatalf("submits=%d records=%+v", len(submits), ledger.records)
	}
	// Without a stale prompt, a Session with no live Turn is not ours to resume.
	other := item
	other.pending = nil
	other.id = "mewla-worker-b:@2"
	w.superviseDelegatedTurns([]probedPollWorker{other})
	if len(submits) != 1 {
		t.Fatalf("resumed a Session without a delegated prompt: %d", len(submits))
	}
}

func TestPaneTailKeepsTheNewestLines(t *testing.T) {
	pane := strings.Repeat("  turn contract line that fills the excerpt with older text\n", 7) +
		"● API Error: Connection lost mid-response. The response above may be\n  incomplete.\n✻ Baked for 5s · done 1:54\n" +
		"────\n❯ \n────\n  ⏵⏵ bypass permissions on"
	got := paneTail(pane, 12)
	if !strings.HasSuffix(got, "incomplete. ⏎ ✻ Baked for 5s · done 1:54") || !strings.Contains(got, "API Error: Connection lost") || len([]rune(got)) > 600 {
		t.Fatalf("paneTail = %q", got)
	}
}

// A provider that stopped without an error and sits idle at its prompt, with
// no lease the Worker declared on this turn, has nothing left running that
// could still check in: Brain hears about it after StoppedAfter, not after the
// turn row's own grace or IdleAfter.
func TestSuperviseDelegatedTurnsTellsBrainOnceWhenWorkerStopped(t *testing.T) {
	ledger := &recoveryLedger{fakeTurnLedger: newFakeTurnLedger(), workID: "work-1"}
	submits := []string{}
	w := newRecoveryWatcher(ledger, &submits)
	settled := time.Date(2026, 10, 24, 5, 0, 0, 0, time.UTC)
	stopped := func(at time.Time) probedPollWorker {
		item := stalledPollItem(at, settled, "a1", nil)
		item.workerSnap.Command = "claude"
		item.content = "● Stage 1 is built and checked.\n────\n❯ \n────\n  ⏵⏵ bypass permissions on (shift+tab to cycle)"
		item.turn.LeaseDeadline = settled.Add(time.Hour)
		return item
	}

	grace := DefaultTurnRecoveryPolicy().StoppedAfter
	first := settled.Add(10 * time.Second)
	w.superviseDelegatedTurns([]probedPollWorker{stopped(first)})
	w.superviseDelegatedTurns([]probedPollWorker{stopped(first.Add(grace - time.Second))})
	if len(ledger.stalls) != 0 {
		t.Fatalf("told Brain inside the settle grace: %+v", ledger.stalls)
	}
	for i := 0; i < 3; i++ {
		w.superviseDelegatedTurns([]probedPollWorker{stopped(first.Add(grace + time.Duration(i)*time.Minute))})
	}
	if len(ledger.stalls) != 1 || len(submits) != 0 {
		t.Fatalf("stalls=%+v submits=%v, want exactly one escalation and no resume", ledger.stalls, submits)
	}
	got := ledger.stalls[0]
	if got.Reason != "stopped" || !strings.HasPrefix(got.Summary, "Worker's turn ended without a progress report; review the result") ||
		!strings.Contains(got.Summary, "Stage 1 is built and checked") {
		t.Fatalf("stall = %+v", got)
	}
}

// A Claude paste reaches the transcript inside a transport envelope, so the
// provider's first digest is the wrapped one. The fact must carry the turn's
// own submitted digest or no provider fact ever binds.
func TestProviderFactCarriesTheTurnsSubmittedDigestWhenTheProviderWrappedIt(t *testing.T) {
	turn := TurnSnapshot{SessionID: "%1", TurnID: "turn:a", PayloadSHA256: "payload", Status: TurnRunning}
	provider := ProviderActivityObservation{
		ID: "act", Status: "completed", AdmissionStream: "s", AdmissionID: "i", AdmissionCursor: 7,
		InputSHA256: "wrapped", InputUnwrappedSHA256: "payload",
	}
	if got := activityFactFromObservation("%1", turn, provider).Admission.SHA256; got != "payload" {
		t.Fatalf("wrapped input digest = %q, want the turn's payload digest", got)
	}
	provider.InputUnwrappedSHA256 = "other"
	if got := activityFactFromObservation("%1", turn, provider).Admission.SHA256; got != "wrapped" {
		t.Fatalf("a different input's digest was rewritten: %q", got)
	}
}

// Idle at the prompt while a background Monitor runs is not a stop. When the
// Monitor ends, the footer count disappears before the provider's next
// Activity shows; the wait is counted from that first stalled poll, not from
// when the provider settled long before, so the Worker is not reported stopped
// in that gap and its later report still binds.
func TestSuperviseDelegatedTurnsDoesNotReportAWorkerWakingFromABackgroundMonitor(t *testing.T) {
	ledger := &recoveryLedger{fakeTurnLedger: newFakeTurnLedger(), workID: "work-1"}
	submits := []string{}
	w := newRecoveryWatcher(ledger, &submits)
	settled := time.Date(2026, 10, 24, 5, 0, 0, 0, time.UTC)
	poll := func(at time.Time, footer string) probedPollWorker {
		item := stalledPollItem(at, settled, "a1", nil)
		item.workerSnap.Command = "claude"
		status := "  ⏵⏵ auto mode on (shift+tab to cycle)"
		if footer != "" {
			status = "  ⏵⏵ auto mode on" + footer + " · ↓ to manage"
		}
		item.content = "● Monitor started · task b55oocn6e\n✻ Cooked for 8s · done 19:00" + footer + "\n────\n❯ \n────\n" + status
		item.turn.LeaseDeadline = settled.Add(time.Minute)
		return item
	}
	// A quarter of an hour of waiting on the Monitor: never stalled.
	for minute := 1; minute <= 20; minute++ {
		w.superviseDelegatedTurns([]probedPollWorker{poll(settled.Add(time.Duration(minute)*time.Minute), " · 1 monitor")})
	}
	// The Monitor ends; the Worker is about to wake but the provider still reads settled.
	end := settled.Add(21 * time.Minute)
	w.superviseDelegatedTurns([]probedPollWorker{poll(end, "")})
	w.superviseDelegatedTurns([]probedPollWorker{poll(end.Add(30*time.Second), "")})
	if len(ledger.stalls) != 0 {
		t.Fatalf("reported a Worker waking from its Monitor as stopped: %+v", ledger.stalls)
	}
	// It wakes: the provider is running again, and the wait starts over.
	running := poll(end.Add(45*time.Second), "")
	running.provider.Status = "running"
	w.superviseDelegatedTurns([]probedPollWorker{running})
	w.superviseDelegatedTurns([]probedPollWorker{poll(end.Add(10*time.Minute), "")})
	if len(ledger.stalls) != 0 {
		t.Fatalf("the wait was not restarted after the Worker woke: %+v", ledger.stalls)
	}
	// Left genuinely idle past the grace, it is reported once.
	w.superviseDelegatedTurns([]probedPollWorker{poll(end.Add(10*time.Minute+DefaultTurnRecoveryPolicy().StoppedAfter), "")})
	if len(ledger.stalls) != 1 || ledger.stalls[0].Reason != "stopped" {
		t.Fatalf("stalls = %+v, want one stopped escalation", ledger.stalls)
	}
}

// A prompt answered by typing into the pane is never admitted as a user prompt:
// its prepared admission stays pending after the Worker moved on, and blocked
// every later send ("Work already has an active Attempt: admission ... is still
// prepared"). It must be released on its own once the provider has settled and
// stayed idle, even when no recovery record exists for the proposed turn.
func TestStalePreparedAdmissionIsReleasedWithoutARecoveryRecord(t *testing.T) {
	ledger := &recoveryLedger{fakeTurnLedger: newFakeTurnLedger(), workID: "work-1", lost: true}
	submits := []string{}
	w := newRecoveryWatcher(ledger, &submits)
	settled := time.Date(2026, 10, 12, 1, 0, 0, 0, time.UTC)
	item := stalledPollItem(settled.Add(2*time.Minute), settled, "a1", nil)
	item.hasTurn, item.turn = false, TurnSnapshot{}
	item.pending = []InputAdmission{{ProposedTurnID: "turn:answer-1", State: InputAdmissionPending, SignalProtocol: true, AcceptedAt: settled.Add(-2 * time.Minute)}}

	w.superviseDelegatedTurns([]probedPollWorker{item})

	if len(ledger.ambiguous) != 1 || ledger.ambiguous[0] != "turn:answer-1" {
		t.Fatalf("the stale prepared admission was not released: %v", ledger.ambiguous)
	}
}

// A Brain follow-up sent under a review handling carries Purpose "review" and
// no claim token. When the Worker's own turn then ended without reporting under
// that prompt's identity, its prepared admission fenced the Work for good:
// every later send failed with "Work already has an active Attempt: admission
// ... is still prepared". The Worker here is the shape seen live: a blocked
// signal turn whose lease expired, idle at its prompt. Releasing must not
// depend on the Worker's attention, the pane's classification, or a recovery
// record, and a fresh supervisor (a daemon reload) reaches the same verdict.
func TestStaleReviewPurposedAdmissionIsReleasedWhateverTheWorkersAttention(t *testing.T) {
	settled := time.Date(2026, 11, 3, 23, 26, 0, 0, time.UTC)
	attempted := settled.Add(-6*time.Minute - 30*time.Second)
	review := InputAdmission{
		ProposedTurnID: "turn:review-1", State: InputAdmissionPending, SignalProtocol: true,
		Purpose: "review", PurposeID: "handling:1", AcceptedAt: attempted,
	}
	cases := map[string]func(*probedPollWorker){
		"blocked turn, idle prompt": func(item *probedPollWorker) {
			item.turn.Status, item.turn.Attention = TurnBlocked, "user_input"
			item.turn.LeaseDeadline = settled.Add(-time.Hour)
		},
		"pane classified blocked": func(item *probedPollWorker) {
			item.turn.Status = TurnBlocked
			item.activity.State = classifier.StateBlocked
		},
		"turn already ended": func(item *probedPollWorker) {
			item.hasTurn, item.turn = false, TurnSnapshot{}
		},
	}
	for name, shape := range cases {
		t.Run(name, func(t *testing.T) {
			ledger := &recoveryLedger{fakeTurnLedger: newFakeTurnLedger(), workID: "work-1", lost: true}
			submits := []string{}
			item := stalledPollItem(settled.Add(DefaultTurnRecoveryPolicy().StoppedAfter), settled, "a1", nil)
			item.pending = []InputAdmission{review}
			shape(&item)

			newRecoveryWatcher(ledger, &submits).superviseDelegatedTurns([]probedPollWorker{item})
			// A reload mid-way: a fresh supervisor sees the same durable state.
			newRecoveryWatcher(ledger, &submits).superviseDelegatedTurns([]probedPollWorker{item})

			if len(ledger.ambiguous) != 1 || ledger.ambiguous[0] != "turn:review-1" {
				t.Fatalf("the stale review admission was not released exactly once: %v", ledger.ambiguous)
			}
		})
	}
}

// A Brain-host delivery is owned by its handling claim and is never released
// here, whatever the provider is doing.
func TestClaimedAdmissionIsNotReleasedByTheSupervisor(t *testing.T) {
	ledger := &recoveryLedger{fakeTurnLedger: newFakeTurnLedger(), workID: "work-1", lost: true}
	submits := []string{}
	w := newRecoveryWatcher(ledger, &submits)
	settled := time.Date(2026, 11, 3, 23, 26, 0, 0, time.UTC)
	item := stalledPollItem(settled.Add(10*time.Minute), settled, "a1", nil)
	item.pending = []InputAdmission{{
		ProposedTurnID: "turn:host-1", State: InputAdmissionPending, SignalProtocol: true,
		ClaimToken: "handling:2", AcceptedAt: settled.Add(-time.Minute),
	}}
	w.superviseDelegatedTurns([]probedPollWorker{item})
	if len(ledger.ambiguous) != 0 {
		t.Fatalf("released a claimed host delivery: %v", ledger.ambiguous)
	}
}

// A Worker that wakes itself on a finished background agent writes its answer
// into the pane before the provider transcript shows the new Activity. A pane
// that keeps changing is a Worker at work, so the idle clock restarts with
// each change; once it stops moving the Worker is judged stopped after the
// usual grace (the static-pane Codex shape keeps escalating).
func TestSuperviseDelegatedTurnsStoppedWaitsWhileThePaneKeepsChanging(t *testing.T) {
	ledger := &recoveryLedger{fakeTurnLedger: newFakeTurnLedger(), workID: "work-1"}
	submits := []string{}
	w := newRecoveryWatcher(ledger, &submits)
	settled := time.Date(2026, 11, 10, 19, 43, 40, 0, time.UTC)
	poll := func(at time.Time, answer string) {
		item := stalledPollItem(at, settled, "a1", nil)
		item.workerSnap.Command = "claude"
		item.content = "✻ Waiting for 1 background agent to finish\n● Agent \"Map Brain chat protocol\" finished · 5m 30s\n" +
			answer + "\n────\n❯ \n────\n  ⏵⏵ bypass permissions on (shift+tab to cycle)"
		item.turn.LeaseDeadline = settled.Add(time.Hour)
		w.superviseDelegatedTurns([]probedPollWorker{item})
	}
	grace := DefaultTurnRecoveryPolicy().StoppedAfter
	start := settled.Add(5*time.Minute + 30*time.Second) // the agent just finished; the footer count is gone
	poll(start, "● The protocol map is back")
	poll(start.Add(grace-time.Second), "● The protocol map is back, with four key facts:")
	poll(start.Add(2*grace-2*time.Second), "● The protocol map is back, with four key facts:\n- brain_snapshot carries no messages.")
	if len(ledger.stalls) != 0 {
		t.Fatalf("told Brain while the Worker was still writing: %+v", ledger.stalls)
	}
	last := start.Add(2*grace - 2*time.Second)
	poll(last.Add(grace-time.Second), "● The protocol map is back, with four key facts:\n- brain_snapshot carries no messages.")
	if len(ledger.stalls) != 0 {
		t.Fatalf("escalated inside the grace after the last pane change: %+v", ledger.stalls)
	}
	poll(last.Add(grace+time.Second), "● The protocol map is back, with four key facts:\n- brain_snapshot carries no messages.")
	if len(ledger.stalls) != 1 || ledger.stalls[0].Reason != "stopped" {
		t.Fatalf("a pane that stopped moving must escalate once after the grace: %+v", ledger.stalls)
	}
}

// A plain screen capture reads any text in Claude's composer, a dim hint
// included, as typed. A turn the agent itself said it ended (its Stop hook) has
// stopped whatever the composer shows, so Brain hears after StoppedAfter, not
// at the Worker's lease (owner 2026-11-13).
func TestSuperviseDelegatedTurnsAgentReportedStopIgnoresTheComposersText(t *testing.T) {
	ledger := &recoveryLedger{fakeTurnLedger: newFakeTurnLedger(), workID: "work-1"}
	submits := []string{}
	w := newRecoveryWatcher(ledger, &submits)
	settled := time.Date(2026, 11, 13, 13, 3, 0, 0, time.UTC)
	stopped := func(at time.Time, reported bool) probedPollWorker {
		item := stalledPollItem(at, settled, "a1", nil)
		item.workerSnap.Command = "claude --session-id 304ebc75-4efb-4742-a93a-7933248a9418"
		item.content = "● Both commands ran.\n✻ Churned for 8s · done 21:03\n────\n❯ ls hook-proof.txt\n────\n  ⏵⏵ bypass permissions on (shift+tab to cycle)"
		item.turn.LeaseDeadline = settled.Add(time.Hour)
		item.provider.AgentReported = reported
		return item
	}
	grace := DefaultTurnRecoveryPolicy().StoppedAfter
	first := settled.Add(5 * time.Second)
	w.superviseDelegatedTurns([]probedPollWorker{stopped(first, false)})
	w.superviseDelegatedTurns([]probedPollWorker{stopped(first.Add(grace+time.Minute), false)})
	if len(ledger.stalls) != 0 {
		t.Fatalf("a screen read alone escalated past the composer text: %+v", ledger.stalls)
	}
	w.superviseDelegatedTurns([]probedPollWorker{stopped(first.Add(grace+2*time.Minute), true)})
	if len(ledger.stalls) != 1 || ledger.stalls[0].Reason != "stopped" || len(submits) != 0 {
		t.Fatalf("stalls=%+v submits=%v, want one stopped escalation", ledger.stalls, submits)
	}
}

// A provider record that says the turn settled while the Session's own screen
// shows Claude at work (a real 2.1.325 capture: "✻ Fermenting… (8m 48s · ↓
// 35.1k tokens)" over the interrupt hint) is a record that lost the turn, not
// a stalled Worker: Brain is not told, however long it lasts.
func TestSuperviseDelegatedTurnsLeavesAWorkerItsScreenShowsWorkingAlone(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "classifier", "testdata", "claude-2.1.325", "screen-working-fermenting.txt"))
	if err != nil {
		t.Fatal(err)
	}
	ledger := &recoveryLedger{fakeTurnLedger: newFakeTurnLedger(), workID: "work-1"}
	submits := []string{}
	w := newRecoveryWatcher(ledger, &submits)
	settled := time.Date(2026, 11, 15, 14, 30, 0, 0, time.UTC)
	for minutes := 1; minutes <= 120; minutes += 5 {
		item := stalledPollItem(settled.Add(time.Duration(minutes)*time.Minute), settled, "a1", nil)
		item.workerSnap.Command = "claude"
		item.content = string(raw)
		w.superviseDelegatedTurns([]probedPollWorker{item})
	}
	if len(ledger.stalls) != 0 || len(submits) != 0 {
		t.Fatalf("a Worker its screen shows at work was reported: stalls=%+v submits=%v", ledger.stalls, submits)
	}
}
