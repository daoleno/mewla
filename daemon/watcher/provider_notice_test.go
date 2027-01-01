package watcher

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOutagePushAndRecoverySurviveRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "provider-outages.json")
	start := time.Date(2027, 1, 1, 0, 46, 0, 0, time.UTC)
	now := start
	restart := func() *Watcher {
		w := New(0)
		w.availability().now = func() time.Time { return now }
		if err := w.PersistProviderOutages(path); err != nil {
			t.Fatal(err)
		}
		return w
	}
	w := restart()
	first := refused(start)
	first.Error.Message = "upstream-private (retry after 118h20m)"
	w.ObserveProviderOutcome("claude", first)
	w.ObserveProviderOutcome("claude", refused(start.Add(time.Second)))
	var notices []ProviderNotice
	tick := func(d time.Duration) {
		now = start.Add(d)
		w.availability().tell(now, func(n ProviderNotice) error { notices = append(notices, n); return nil })
	}
	tick(179 * time.Second)
	if len(notices) != 0 {
		t.Fatal("early push")
	}
	w = restart()
	tick(3 * time.Minute)
	w = restart()
	tick(4 * time.Minute)
	if len(notices) != 1 || !notices[0].Since.Equal(start) || !notices[0].Until.Equal(start.Add(118*time.Hour+20*time.Minute)) {
		t.Fatalf("outage %+v", notices)
	}
	if data, err := os.ReadFile(path); err != nil || strings.Contains(string(data), "upstream-private") {
		t.Fatal("stored raw failure or no state")
	}
	if ok, _ := w.ProviderProbe("claude", now); ok {
		t.Fatal("premature probe")
	}
	w.ProviderChanged("claude")
	if ok, _ := w.ProviderProbe("claude", now); !ok {
		t.Fatal("switch did not release a probe")
	}
	if ok, _ := w.ProviderProbe("claude", now); ok {
		t.Fatal("switch released two probes")
	}
	w.ObserveProviderOutcome("claude", answered(now))
	tick(299 * time.Second)
	if len(notices) != 1 {
		t.Fatal("early recovery")
	}
	w = restart()
	tick(5 * time.Minute)
	w = restart()
	tick(time.Hour)
	if len(notices) != 2 || notices[1].Ended.IsZero() {
		t.Fatalf("recovery %+v", notices)
	}
}

func TestProviderNoticeNeedsEvidenceAndRetriesOnlyFailedDelivery(t *testing.T) {
	start := time.Now().UTC()
	for _, kind := range []string{"authentication_error", "invalid_request", "timeout", "hiccup"} {
		t.Run(kind, func(t *testing.T) {
			a := &providerAvailability{}
			fail := func(d time.Duration) {
				o := refused(start.Add(d))
				o.Error = &ProviderActivityError{Code: kind}
				if kind == "hiccup" {
					o.Error = &ProviderActivityError{HTTPStatus: 403}
				}
				a.observe("claude", o, o.SettledAt)
			}
			fail(0)
			fail(time.Second)
			if kind == "hiccup" {
				a.observe("claude", answered(start.Add(time.Minute)), start.Add(time.Minute))
			}
			calls := 0
			tick := func(d time.Duration) {
				a.tell(start.Add(d), func(n ProviderNotice) error {
					calls++
					if calls == 1 {
						return errors.New("offline")
					}
					return nil
				})
			}
			tick(30 * time.Minute)
			if kind == "timeout" {
				if calls != 0 {
					t.Fatal("no fresh evidence")
				}
				fail(30 * time.Minute)
				tick(30 * time.Minute)
			}
			tick(34 * time.Minute)
			tick(35 * time.Minute)
			tick(45 * time.Minute)
			want := 2
			if kind == "invalid_request" || kind == "hiccup" {
				want = 0
			}
			if calls != want {
				t.Fatalf("attempts %d, want %d", calls, want)
			}
		})
	}
}

func (l *recoveryLedger) ActiveWorkOfSession(string) (string, bool) { return l.workID, !l.lost }

func TestOwnTimerAfterDoneIsContinuedOnceAcrossRestart(t *testing.T) {
	start := time.Now().UTC().Add(-time.Hour)
	done := start.Add(-time.Minute)
	item := stalledPollItem(start.Add(4*time.Minute), start.Add(2*time.Minute), "timer-1", &ProviderActivityError{HTTPStatus: 403})
	item.workerSnap.Command = "claude"
	item.turn.Status, item.turn.SettledAt = TurnDone, &done
	ledger := &recoveryLedger{fakeTurnLedger: newFakeTurnLedger(), workID: "open"}
	ledger.turns[item.id] = item.turn
	var submits []string
	poll := func(healed bool) {
		w := newRecoveryWatcher(ledger, &submits)
		a := w.availability()
		a.observe("claude", refused(start), start)
		a.observe("claude", refused(start.Add(time.Second)), start)
		if healed {
			a.observe("claude", answered(item.now), item.now)
		}
		w.recovery.submit = func(id, payload, work, turn string, at time.Time) (InputResult, error) {
			submits = append(submits, payload)
			ledger.submissions[fakeSubmissionKey(id, turn)] = InputAdmission{SessionID: id, ProposedTurnID: turn, State: InputAdmissionRetired}
			return InputResult{Outcome: InputAccepted, TurnID: turn}, nil
		}
		w.superviseDelegatedTurns([]probedPollWorker{item})
	}
	poll(false)
	ledger.lost = true
	poll(true)
	ledger.lost = false
	item.pending = []InputAdmission{{State: InputAdmissionPending}}
	poll(true)
	item.pending = nil
	item.turn.ActivityID = item.provider.ID
	poll(true)
	item.turn.ActivityID = ""
	if len(submits) != 0 {
		t.Fatal("continued a held, closed, pending or original turn")
	}
	poll(true)
	poll(true)
	if len(submits) != 1 || len(ledger.records) != 1 || ledger.records[0].FromTurnID != "activity:timer-1" || !strings.Contains(submits[0], TurnContinuationPrompt) {
		t.Fatalf("submits %d records %+v", len(submits), ledger.records)
	}
}

// A second poll, an input arriving after the poll, and a lost delivery
// acknowledgement must not each type a continuation for the same Activity.
func TestTimerRecoveryRechecksOwnershipAndFencesAmbiguousDelivery(t *testing.T) {
	now := time.Now().UTC()
	done := now.Add(-time.Hour)
	item := stalledPollItem(now, now.Add(-time.Minute), "background", &ProviderActivityError{HTTPStatus: 429})
	item.workerSnap.Command = "claude"
	item.turn.Status, item.turn.SettledAt = TurnDone, &done
	l := &recoveryLedger{fakeTurnLedger: newFakeTurnLedger(), workID: "running"}
	l.turns[item.id] = item.turn
	var ids []string
	w := newRecoveryWatcher(l, &ids)
	a := w.availability()
	a.observe("claude", refused(now.Add(-5*time.Minute)), now)
	a.observe("claude", refused(now.Add(-4*time.Minute)), now)
	a.observe("claude", answered(now), now)
	var queued []func()
	w.recovery.run = func(fn func()) { queued = append(queued, fn) }
	w.recovery.submit = func(id, payload, work, turn string, at time.Time) (InputResult, error) {
		ids = append(ids, turn)
		admission := InputAdmission{SessionID: id, ProposedTurnID: turn, State: InputAdmissionRetired}
		outcome := InputAmbiguous
		if len(ids) == 1 {
			admission.State = InputAdmissionAborted
			outcome = InputNotSubmitted
		}
		l.submissions[fakeSubmissionKey(id, turn)] = admission
		return InputResult{Outcome: outcome, TurnID: turn}, nil
	}
	poll := func(beforeRun func()) {
		t.Helper()
		item.now = item.now.Add(time.Minute)
		w.superviseDelegatedTurns([]probedPollWorker{item})
		w.superviseDelegatedTurns([]probedPollWorker{item})
		if len(queued) != 1 {
			t.Fatalf("scheduled %d continuations", len(queued))
		}
		if beforeRun != nil {
			beforeRun()
		}
		queued[0]()
		queued = nil
	}
	poll(func() { l.turns[item.id] = TurnSnapshot{TurnID: "other", Status: TurnDone} })
	l.turns[item.id] = item.turn
	poll(func() { l.submissions["new"] = InputAdmission{SessionID: item.id, State: InputAdmissionPending} })
	delete(l.submissions, "new")
	if len(ids) != 0 {
		t.Fatal("sent into a changed Session")
	}
	poll(nil)
	if len(ids) != 1 || len(l.records) != 0 {
		t.Fatal("a delivery that never started consumed the continuation")
	}
	poll(nil)
	poll(nil)
	if len(ids) != 2 || ids[0] != ids[1] || len(l.records) != 1 || l.records[0].Outcome != InputAmbiguous {
		t.Fatalf("admissions %v, recovery events %+v", ids, l.records)
	}
}
