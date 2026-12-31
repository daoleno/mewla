package lifecycle

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/sqlitedb"
	"pgregory.net/rapid"
)

// TestLifecycleInvariantsHoldOverRandomCommandSequences drives the real Engine
// on a real database with random command sequences and checks, after every
// step, the invariants spec/INVARIANTS.md lists under "Work lifecycle"
// (LC-*). The IDs in the failure messages are those rows; spec/tla/
// WorkLifecycle.tla checks the same names on the abstract model.
//
// Default checks are small enough for `go test ./...`; a deep run is
//
//	go test ./lifecycle -run TestLifecycleInvariants -rapid.checks=20000 -rapid.steps=120
func TestLifecycleInvariantsHoldOverRandomCommandSequences(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		m := newLifecycleModel(t, rt)
		rt.Repeat(m.actions())
	})
}

var (
	lmWorks    = []WorkID{"w1", "w2"}
	lmSessions = []string{"s1", "s2"}
	lmTokens   = []TurnToken{"t1", "t2", "t3", "t4"}
	lmHandlers = []string{"H1", "H2"}
	lmHTokens  = []TurnToken{"h1", "h2", "t3"}
	lmActors   = []string{ActorRuntime, "brain"}
	lmStart    = time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
)

type lifecycleModel struct {
	t   *testing.T
	rt  *rapid.T
	dir string
	db  *sql.DB
	e   *Engine
	now time.Time

	// What the previous step left, to check transitions.
	prevStates map[WorkID]*State
	prevLog    []string // lc_event bodies by seq-1: the append-only witness
	// The action of the current step; terminal entry is legal only for some.
	closing bool
}

func newLifecycleModel(t *testing.T, rt *rapid.T) *lifecycleModel {
	m := &lifecycleModel{t: t, rt: rt, dir: t.TempDir(), now: lmStart}
	m.open()
	// w1 exists from the start so most commands land on a Work; w2 is defined
	// by the "define" action, which also exercises a second Work's sequence.
	if _, err := m.e.DefineWork(lmWorks[0], DefineWorkInput{Title: "T", Objective: "O", Policy: PolicyBounded}); err != nil {
		rt.Fatalf("define: %v", err)
	}
	m.check("define")
	return m
}

func (m *lifecycleModel) open() {
	db, err := sqlitedb.Open(filepath.Join(m.dir, "brain.db"))
	if err != nil {
		m.rt.Fatalf("open database: %v", err)
	}
	m.t.Cleanup(func() { _ = db.Close() })
	e, err := Open(db)
	if err != nil {
		m.rt.Fatalf("LC-LOAD: reopening a reachable image failed: %v", err)
	}
	e.SetNow(func() time.Time { return m.now })
	m.db, m.e = db, e
}

func (m *lifecycleModel) work(rt *rapid.T) (WorkID, *State) {
	id := lmWorks[0]
	if rapid.IntRange(0, 4).Draw(rt, "second-work") == 0 {
		id = lmWorks[1]
	}
	st, err := m.e.State(id)
	if err != nil {
		rt.Skip("work not defined")
	}
	return id, st
}

// token prefers tokens the Work already knows, so commands reach deep states.
func (m *lifecycleModel) token(rt *rapid.T, st *State, label string) TurnToken {
	var known []TurnToken
	if st.Attempt != nil {
		known = append(known, st.Attempt.TurnToken)
	}
	for _, tok := range lmTokens {
		if st.Admissions[tok] != nil {
			known = append(known, tok)
		}
	}
	if len(known) > 0 && rapid.IntRange(0, 9).Draw(rt, label+"-known") < 8 {
		return rapid.SampledFrom(known).Draw(rt, label)
	}
	return rapid.SampledFrom(lmTokens).Draw(rt, label)
}

func (m *lifecycleModel) identity(rt *rapid.T, st *State) AttemptIdentity {
	if st.Attempt != nil && rapid.IntRange(0, 9).Draw(rt, "exact-identity") < 7 {
		return AttemptIdentity{SessionID: st.Attempt.SessionID, TurnToken: st.Attempt.TurnToken, Fence: st.Attempt.Generation}
	}
	tok := m.token(rt, st, "id-token")
	if hist, ok, _ := m.e.AdmittedAttempt(st.ID, tok); ok && rapid.Bool().Draw(rt, "historical") {
		return hist
	}
	return AttemptIdentity{
		SessionID: rapid.SampledFrom(lmSessions).Draw(rt, "id-session"),
		TurnToken: tok,
		Fence:     uint64(rapid.IntRange(0, int(st.Fence)+1).Draw(rt, "id-fence")),
	}
}

func prepareInput(tok TurnToken, session string, mode AdmissionMode, existing TurnToken, claim string, purpose AdmissionPurpose, purposeID string, signal bool, at time.Time) PrepareAdmissionInput {
	in := PrepareAdmissionInput{
		SessionID: session, TurnToken: tok, Receipt: "r-" + string(tok), ClaimToken: claim,
		PayloadSHA256: "sha-" + string(tok), ProcessIdentity: "proc-" + session, PaneGeneration: "pane-1",
		Mode: mode, SignalProtocol: signal, Purpose: purpose, PurposeID: purposeID, AttemptedAt: at,
	}
	if mode == AdmissionConditionalSteer {
		in.ExistingTurnToken, in.BaselineActivityID = existing, "act-base"
	}
	return in
}

// step runs one command, then checks every invariant. Commands whose errors
// are part of the contract return them; an error must leave nothing behind.
func (m *lifecycleModel) step(name string, closing bool, run func() error) {
	m.closing = closing
	err := run()
	if err != nil && !errors.Is(err, errInjected) {
		m.checkUnchangedAfterError(name, err)
	}
	m.check(name)
}

var errInjected = errors.New("injected commit failure")

func (m *lifecycleModel) actions() map[string]func(*rapid.T) {
	return map[string]func(*rapid.T){
		"": func(rt *rapid.T) { m.check("invariants") },

		"define": func(rt *rapid.T) {
			id := rapid.SampledFrom(lmWorks).Draw(rt, "work")
			policy := rapid.SampledFrom([]Policy{PolicyBounded, PolicyUntilDone}).Draw(rt, "policy")
			m.step("define", false, func() error {
				_, err := m.e.DefineWork(id, DefineWorkInput{Title: "T", Objective: "O", Policy: policy, DoneCriteriaRef: "crit"})
				if err != nil && !errors.Is(err, ErrWorkExists) {
					rt.Fatalf("define: %v", err)
				}
				return err
			})
		},
		"prepare": func(rt *rapid.T) {
			id, st := m.work(rt)
			tok := m.token(rt, st, "token")
			session := rapid.SampledFrom(lmSessions).Draw(rt, "session")
			mode := rapid.SampledFrom([]AdmissionMode{AdmissionFresh, AdmissionFresh, AdmissionConditionalSteer}).Draw(rt, "mode")
			existing := TurnToken("")
			if st.Attempt != nil {
				existing = st.Attempt.TurnToken
				if rapid.Bool().Draw(rt, "steer-own-session") {
					session = st.Attempt.SessionID
				}
			}
			claim := rapid.SampledFrom([]string{"", "", "", "c1"}).Draw(rt, "claim")
			purpose, purposeID := AdmissionPurpose(""), ""
			if st.Review != nil && st.Review.Handler != nil && rapid.Bool().Draw(rt, "review-purpose") {
				purpose, purposeID = AdmissionPurposeReview, st.Review.Handler.HandlerID
			}
			signal := rapid.IntRange(0, 3).Draw(rt, "signal") > 0
			in := prepareInput(tok, session, mode, existing, claim, purpose, purposeID, signal, m.now)
			if a := st.Admissions[tok]; a != nil && rapid.IntRange(0, 3).Draw(rt, "exact-repeat") > 0 {
				in = PrepareAdmissionInput{SessionID: a.SessionID, TurnToken: tok, Receipt: a.Receipt, ClaimToken: a.ClaimToken,
					PayloadSHA256: a.PayloadSHA256, ProcessIdentity: a.ProcessIdentity, PaneGeneration: a.PaneGeneration,
					Mode: a.Mode, ExistingTurnToken: a.ExistingTurnToken, BaselineActivityID: a.BaselineActivityID,
					SignalProtocol: a.SignalProtocol, Purpose: a.Purpose, PurposeID: a.PurposeID, AttemptedAt: m.now}
			}
			m.step("prepare", false, func() error { _, _, err := m.e.PrepareAdmission(id, in); return err })
		},
		"transport-started": func(rt *rapid.T) {
			id, st := m.work(rt)
			tok := m.token(rt, st, "token")
			m.step("transport-started", false, func() error { _, err := m.e.MarkAdmissionTransportStarted(id, tok); return err })
		},
		"accept-by-signal": func(rt *rapid.T) {
			id, st := m.work(rt)
			tok := m.token(rt, st, "token")
			session := rapid.SampledFrom(lmSessions).Draw(rt, "session")
			if a := st.Admissions[tok]; a != nil && rapid.IntRange(0, 9).Draw(rt, "own-session") < 8 {
				session = a.SessionID
			}
			m.step("accept-by-signal", false, func() error { _, err := m.e.AcceptAdmissionBySignal(id, tok, session); return err })
		},
		"accept-evidence": func(rt *rapid.T) {
			id, st := m.work(rt)
			tok := m.token(rt, st, "token")
			a := st.Admissions[tok]
			if a == nil {
				rt.Skip("no admission")
			}
			activity := rapid.SampledFrom([]string{"act-base", "act-new", ""}).Draw(rt, "activity")
			in := AcceptAdmissionInput{SessionID: a.SessionID, Receipt: a.Receipt, PayloadSHA256: a.PayloadSHA256,
				ActivityID: activity, AdmissionStream: "stream", AdmissionID: "adm-" + string(tok),
				AdmissionSHA256: a.PayloadSHA256, AdmissionAt: m.now}
			m.step("accept-evidence", false, func() error { _, err := m.e.AcceptAdmission(id, tok, in); return err })
		},
		"ambiguous": func(rt *rapid.T) {
			id, st := m.work(rt)
			tok := m.token(rt, st, "token")
			m.step("ambiguous", false, func() error { _, err := m.e.MarkAdmissionAmbiguous(id, tok, "idle"); return err })
		},
		"abort": func(rt *rapid.T) {
			id, st := m.work(rt)
			tok := m.token(rt, st, "token")
			prepared := rapid.Bool().Draw(rt, "prepared-only")
			m.step("abort", false, func() error {
				var err error
				if prepared {
					_, err = m.e.AbortPreparedAdmission(id, tok, "r-"+string(tok), "sha-"+string(tok))
				} else {
					_, err = m.e.AbortAdmission(id, tok, "r-"+string(tok), "sha-"+string(tok), "not sent")
				}
				return err
			})
		},
		"retire-absent": func(rt *rapid.T) {
			id, st := m.work(rt)
			tok := m.token(rt, st, "token")
			a := st.Admissions[tok]
			if a == nil {
				rt.Skip("no admission")
			}
			prior := *a
			m.step("retire-absent", false, func() error { _, err := m.e.RetireAbsentPreparedAdmission(id, prior); return err })
		},
		"admit-direct": func(rt *rapid.T) {
			id, st := m.work(rt)
			tok := m.token(rt, st, "token")
			session := rapid.SampledFrom(lmSessions).Draw(rt, "session")
			m.step("admit-direct", false, func() error {
				_, _, err := m.e.AdmitTurn(id, AdmitTurnInput{SessionID: session, Delegated: true, TurnToken: tok})
				return err
			})
		},
		"heartbeat": func(rt *rapid.T) {
			id, st := m.work(rt)
			ident := m.identity(rt, st)
			lease := rapid.SampledFrom([]int{0, 60, 600, 1800}).Draw(rt, "lease")
			m.step("heartbeat", false, func() error { _, err := m.e.Heartbeat(id, ident, lease); return err })
		},
		"progress": func(rt *rapid.T) {
			id, st := m.work(rt)
			ident := m.identity(rt, st)
			m.step("progress", false, func() error { _, err := m.e.Progress(id, ident, "p"); return err })
		},
		"done": func(rt *rapid.T) {
			id, st := m.work(rt)
			ident := m.identity(rt, st)
			ok := rapid.Bool().Draw(rt, "ok")
			m.step("done", false, func() error {
				_, err := m.e.ReportTurnDone(id, ident, DoneInput{OK: ok, Summary: "s"})
				return err
			})
		},
		"lost": func(rt *rapid.T) {
			id, st := m.work(rt)
			ident := m.identity(rt, st)
			m.step("lost", false, func() error { _, err := m.e.ReportTurnLost(id, ident, "gone"); return err })
		},
		"revive": func(rt *rapid.T) {
			id, st := m.work(rt)
			tok := m.token(rt, st, "token")
			session := rapid.SampledFrom(lmSessions).Draw(rt, "session")
			if hist, ok, _ := m.e.AdmittedAttempt(id, tok); ok && rapid.IntRange(0, 9).Draw(rt, "own") < 8 {
				session = hist.SessionID
			}
			m.step("revive", false, func() error { _, err := m.e.ReviveLostAttempt(id, session, tok); return err })
		},
		"lease-expired": func(rt *rapid.T) {
			id, st := m.work(rt)
			tok := m.token(rt, st, "token")
			m.step("lease-expired", false, func() error { _, err := m.e.ReportLeaseExpired(id, tok); return err })
		},
		"amend": func(rt *rapid.T) {
			id, st := m.work(rt)
			var in AmendedPayload
			closing := false
			switch rapid.IntRange(0, 3).Draw(rt, "amend-kind") {
			case 0:
				s := rapid.SampledFrom([]Status{StatusDone, StatusCancelled, StatusRunning}).Draw(rt, "amend-status")
				in.Status, closing = &s, s.Terminal()
			case 1:
				p := rapid.SampledFrom([]Policy{PolicyBounded, PolicyUntilDone}).Draw(rt, "amend-policy")
				in.Policy = &p
			default:
				title := "new"
				in.Title = &title
			}
			rev := uint64(0)
			if rapid.Bool().Draw(rt, "cas") {
				rev = st.Revision - uint64(rapid.IntRange(0, 1).Draw(rt, "stale-rev"))
			}
			m.step("amend", closing, func() error { _, err := m.e.Amend(id, rev, in); return err })
		},
		"close": func(rt *rapid.T) {
			id, _ := m.work(rt)
			actor := rapid.SampledFrom(lmActors).Draw(rt, "actor")
			cancel := rapid.Bool().Draw(rt, "cancel")
			m.step("close", true, func() error {
				var err error
				if cancel {
					_, err = m.e.Cancel(id, 0, actor, "r")
				} else {
					_, err = m.e.Complete(id, 0, actor, "r")
				}
				return err
			})
		},
		"reopen": func(rt *rapid.T) {
			id, _ := m.work(rt)
			m.step("reopen", false, func() error { _, err := m.e.Reopen(id, "again"); return err })
		},
		"set-wait": func(rt *rapid.T) {
			id, _ := m.work(rt)
			kind := rapid.SampledFrom([]WakeKind{WakeUserInput, WakeNamed, WakeCalendarResult}).Draw(rt, "wake")
			ref := rapid.SampledFrom([]string{"a", "b"}).Draw(rt, "ref")
			var until *time.Time
			if kind == WakeNamed && rapid.Bool().Draw(rt, "until") {
				u := m.now.Add(time.Hour)
				until = &u
			}
			m.step("set-wait", false, func() error { _, err := m.e.SetWaitUntil(id, kind, ref, until); return err })
		},
		"clear-wait": func(rt *rapid.T) {
			id, st := m.work(rt)
			kind, ref := WakeUserInput, "a"
			if st.Wake != nil && rapid.IntRange(0, 9).Draw(rt, "exact-wake") < 8 {
				kind, ref = st.Wake.Kind, st.Wake.Ref
			}
			occ := rapid.SampledFrom([]string{"o1", "o2"}).Draw(rt, "occurrence")
			m.step("clear-wait", false, func() error { _, err := m.e.ClearWait(id, kind, ref, occ); return err })
		},
		"open-review": func(rt *rapid.T) {
			id, st := m.work(rt)
			reason := rapid.SampledFrom([]string{"turn_lost", "lease_expired", "needs_input"}).Draw(rt, "reason")
			ref := string(m.token(rt, st, "ref"))
			ev := rapid.SampledFrom([]string{"e1", "e2", "e3"}).Draw(rt, "event")
			m.step("open-review", false, func() error { _, err := m.e.OpenReviewEvent(id, reason, ref, ev); return err })
		},
		"claim-review": func(rt *rapid.T) {
			id, _ := m.work(rt)
			handler := rapid.SampledFrom(lmHandlers).Draw(rt, "handler")
			htok := rapid.SampledFrom(lmHTokens).Draw(rt, "handler-token")
			m.step("claim-review", false, func() error { _, err := m.e.ClaimReview(id, "host", handler, htok); return err })
		},
		"review-delivery": func(rt *rapid.T) {
			id, st := m.work(rt)
			htok := rapid.SampledFrom(lmHTokens).Draw(rt, "handler-token")
			if st.Review != nil && st.Review.Handler != nil && rapid.IntRange(0, 9).Draw(rt, "exact-handler") < 8 {
				htok = st.Review.Handler.HandlerToken
			}
			op := rapid.IntRange(0, 4).Draw(rt, "delivery-op")
			m.step("review-delivery", false, func() error {
				var err error
				switch op {
				case 0:
					_, err = m.e.MarkReviewDelivered(id, htok)
				case 1:
					_, err = m.e.ReleaseReview(id, htok)
				case 2:
					_, err = m.e.FailReviewDelivery(id, htok, "unsent")
				case 3:
					_, err = m.e.ReplayInterruptedReview(id, htok, "refused")
				default:
					action := rapid.SampledFrom([]string{ReviewDeliveryMarkDelivered, ReviewDeliveryDiscard, ReviewDeliveryReplay}).Draw(rt, "resolution")
					_, err = m.e.ResolveReviewDelivery(id, action, "brain", "judged")
				}
				return err
			})
		},
		"resolve-review": func(rt *rapid.T) {
			id, st := m.work(rt)
			ev := rapid.SampledFrom([]string{"e1", "e2"}).Draw(rt, "event")
			if st.Review != nil && rapid.IntRange(0, 9).Draw(rt, "exact-event") < 8 {
				ev = st.Review.EventID
			}
			d := rapid.SampledFrom([]Disposition{DispositionContinue, DispositionWait, DispositionComplete, DispositionCancel}).Draw(rt, "disposition")
			in := ResolveReviewInput{Disposition: d, Actor: "brain"}
			if d == DispositionWait {
				in.WakeKind, in.WakeRef = WakeUserInput, "a"
				if rapid.Bool().Draw(rt, "due-retry") {
					at := m.now.Add(rapid.SampledFrom([]time.Duration{time.Minute, 20 * time.Minute}).Draw(rt, "retry-in"))
					in.WakeKind, in.NextAttemptAt = WakeDueRetry, &at
				}
				if st.Attempt != nil && rapid.Bool().Draw(rt, "exact-terminal-wait") {
					in.WakeKind = WakeSessionTerminal
					in.WakeRef = "session:" + st.Attempt.SessionID + ":turn:" + string(st.Attempt.TurnToken)
				}
			}
			closing := d == DispositionComplete || d == DispositionCancel
			m.step("resolve-review", closing, func() error { _, err := m.e.ResolveReview(id, ev, in); return err })
		},
		"sweep": func(rt *rapid.T) {
			m.closing = false
			next, ok := m.e.NextWakeAt()
			before := len(m.prevLog)
			if err := m.e.Sweep(); err != nil {
				rt.Fatalf("sweep: %v", err)
			}
			// LC-WAKE-TIMER: the daemon sleeps until NextWakeAt; a sweep that
			// had something to do must have been due by that timer.
			if grew := len(m.log()) > before; grew && (!ok || next.After(m.now)) {
				rt.Fatalf("LC-WAKE-TIMER: sweep at %s acted but NextWakeAt was %s (set=%v)", m.now, next, ok)
			}
			// The one designed exception: an expired claim whose handler token
			// a live admission still owns is held until evidence settles it
			// (Sweep); runWakeLoop backs off on it (brain/service.go).
			if next, ok := m.e.NextWakeAt(); ok && !next.After(m.now) && !m.heldClaimDue() {
				rt.Fatalf("LC-WAKE-SETTLES: after a sweep at %s the wake %s is still due\n%s", m.now, next, m.snapshot())
			}
			m.check("sweep")
		},
		"clock": func(rt *rapid.T) {
			d := rapid.SampledFrom([]time.Duration{time.Second, time.Minute, 3 * time.Minute, 11 * time.Minute, 41 * time.Minute}).Draw(rt, "advance")
			m.now = m.now.Add(d)
			m.check("clock")
		},
		"sources-put-away": func(rt *rapid.T) {
			// What an hour without a command does to a Work that ended; the
			// next command on it must decide as if nothing had.
			m.e.putSourcesAway(m.now.Add(sourcesKept))
			m.check("sources-put-away")
		},
		"restart": func(rt *rapid.T) {
			before := m.snapshot()
			m.open()
			if after := m.snapshot(); !reflect.DeepEqual(before, after) {
				rt.Fatalf("LC-LOAD: restart changed state\nbefore %s\nafter  %s", before, after)
			}
			m.check("restart")
		},
		"injected-commit-failure": func(rt *rapid.T) {
			// The next command's commit fails inside the transaction; memory
			// and disk must both keep the previous image (dispatch's contract).
			id, st := m.work(rt)
			if _, err := m.db.Exec(`CREATE TRIGGER lm_fail BEFORE INSERT ON lc_event BEGIN SELECT RAISE(ABORT, 'injected'); END`); err != nil {
				rt.Fatalf("arm fault: %v", err)
			}
			before := m.snapshot()
			_, err := m.e.Amend(id, 0, AmendedPayload{Title: ptr("t" + fmt.Sprint(st.Revision))})
			if _, dropErr := m.db.Exec(`DROP TRIGGER lm_fail`); dropErr != nil {
				rt.Fatalf("disarm fault: %v", dropErr)
			}
			if err == nil && !st.Status.Terminal() {
				rt.Fatalf("LC-ATOMIC: a failed commit reported success")
			}
			if after := m.snapshot(); !reflect.DeepEqual(before, after) {
				rt.Fatalf("LC-ATOMIC: a failed commit changed state\nbefore %s\nafter  %s", before, after)
			}
			m.check("injected-commit-failure")
		},
	}
}

func ptr[T any](v T) *T { return &v }

func (m *lifecycleModel) heldClaimDue() bool {
	for _, st := range m.states() {
		if r := st.Review; r != nil && r.Handler != nil && r.Handler.DeliveredAt == nil && !m.now.Before(r.Handler.ClaimExpiresAt) {
			if a := st.Admissions[r.Handler.HandlerToken]; a != nil && a.Status != AdmissionAborted {
				return true
			}
		}
	}
	return false
}

// snapshot is the comparable image of everything the Engine holds in memory.
func (m *lifecycleModel) snapshot() string {
	m.e.mu.Lock()
	defer m.e.mu.Unlock()
	ids := make([]string, 0, len(m.e.works))
	for id := range m.e.works {
		ids = append(ids, string(id))
	}
	sort.Strings(ids)
	out := fmt.Sprintf("next=%d", m.e.nextSeq)
	for _, id := range ids {
		raw, _ := json.Marshal(m.whole(m.e.works[WorkID(id)]))
		out += "\n" + string(raw)
	}
	return out
}

// whole is a copy of st with its sources, wherever the engine has them.
func (m *lifecycleModel) whole(st *State) *State {
	out, err := withSources(m.db, st)
	if err != nil {
		m.rt.Fatalf("read the sources of Work %s: %v", st.ID, err)
	}
	return out
}

func (m *lifecycleModel) checkUnchangedAfterError(name string, err error) {
	if !reflect.DeepEqual(m.prevStates, m.states()) {
		m.rt.Fatalf("LC-ATOMIC: %s returned %v but changed state", name, err)
	}
}

func (m *lifecycleModel) states() map[WorkID]*State {
	out := map[WorkID]*State{}
	m.e.mu.Lock()
	defer m.e.mu.Unlock()
	for id, st := range m.e.works {
		out[id] = m.whole(st)
	}
	return out
}

type loggedEvent struct {
	seq    uint64
	work   WorkID
	kind   Kind
	source string
	body   string
}

func (m *lifecycleModel) log() []loggedEvent {
	rows, err := m.db.Query(`SELECT seq, work_id, kind, source_id, body FROM lc_event ORDER BY seq`)
	if err != nil {
		m.rt.Fatalf("read log: %v", err)
	}
	defer rows.Close()
	var out []loggedEvent
	for rows.Next() {
		var ev loggedEvent
		if err := rows.Scan(&ev.seq, &ev.work, &ev.kind, &ev.source, &ev.body); err != nil {
			m.rt.Fatalf("scan log: %v", err)
		}
		out = append(out, ev)
	}
	return out
}

func (m *lifecycleModel) check(step string) {
	rt := m.rt
	states := m.states()
	log := m.log()

	// LC-LOG-APPEND: the log only grows; earlier rows are byte-identical and
	// sequence numbers are dense from 1 with next_seq just past the last.
	if len(log) < len(m.prevLog) {
		rt.Fatalf("LC-LOG-APPEND (%s): log shrank %d -> %d", step, len(m.prevLog), len(log))
	}
	for i, ev := range log {
		if ev.seq != uint64(i+1) {
			rt.Fatalf("LC-LOG-DENSE (%s): row %d has seq %d", step, i, ev.seq)
		}
		if i < len(m.prevLog) && m.prevLog[i] != ev.body {
			rt.Fatalf("LC-LOG-APPEND (%s): event %d rewritten\nwas %s\nnow %s", step, ev.seq, m.prevLog[i], ev.body)
		}
	}
	m.e.mu.Lock()
	nextSeq := m.e.nextSeq
	m.e.mu.Unlock()
	if nextSeq != uint64(len(log)+1) {
		rt.Fatalf("LC-LOG-DENSE (%s): next_seq=%d with %d events", step, nextSeq, len(log))
	}

	// LC-LOAD: the durable image loads, passes the startup checks and equals
	// memory, so a reachable state can never stop the daemon from starting.
	loaded, loadedNext, err := loadWorks(m.db)
	if err != nil {
		rt.Fatalf("LC-LOAD (%s): reachable image does not load: %v", step, err)
	}
	if loadedNext != nextSeq {
		rt.Fatalf("LC-LOAD (%s): next_seq on disk %d, in memory %d", step, loadedNext, nextSeq)
	}
	for id, st := range states {
		a, _ := json.Marshal(st)
		b, _ := json.Marshal(m.whole(loaded[id]))
		if string(a) != string(b) {
			rt.Fatalf("LC-LOAD (%s): Work %s differs after load\nmemory %s\ndisk   %s", step, id, a, b)
		}
	}

	perWork := map[WorkID][]loggedEvent{}
	for _, ev := range log {
		perWork[ev.work] = append(perWork[ev.work], ev)
	}
	for id, st := range states {
		events := perWork[id]
		// LC-REV: Revision counts the Work's events (applied or audit-only).
		if st.Revision != uint64(len(events)) {
			rt.Fatalf("LC-REV (%s): Work %s revision %d with %d events", step, id, st.Revision, len(events))
		}
		// LC-SOURCE-ONCE: SeenSources is exactly the Work's event sources,
		// and no source appears twice.
		sources := map[string]bool{}
		for _, ev := range events {
			if ev.source == "" {
				continue
			}
			if sources[ev.source] {
				rt.Fatalf("LC-SOURCE-ONCE (%s): source %q appended twice", step, ev.source)
			}
			sources[ev.source] = true
		}
		if !reflect.DeepEqual(sources, nonNil(st.SeenSources)) {
			rt.Fatalf("LC-SOURCE-ONCE (%s): SeenSources %v != log sources %v", step, st.SeenSources, sources)
		}

		// LC-ONE-ATTEMPT / LC-FENCE: the Attempt's generation is the fence.
		if st.Attempt != nil {
			if st.Attempt.Generation != st.Fence || st.Attempt.SessionID == "" || st.Attempt.TurnToken == "" {
				rt.Fatalf("LC-FENCE (%s): Attempt %+v with fence %d", step, *st.Attempt, st.Fence)
			}
			// LC-ADMITTED-IDENTITY: the newest turn.admitted of the active
			// turn names exactly the active Attempt. Late results and revival
			// read this identity from the log.
			hist, ok, err := m.e.AdmittedAttempt(id, st.Attempt.TurnToken)
			want := AttemptIdentity{SessionID: st.Attempt.SessionID, TurnToken: st.Attempt.TurnToken, Fence: st.Attempt.Generation}
			if err != nil || !ok || hist != want {
				rt.Fatalf("LC-ADMITTED-IDENTITY (%s): active %+v, log says %+v (found=%v err=%v)", step, want, hist, ok, err)
			}
		}
		// LC-RUNNING: running exactly when an Attempt executes.
		if (st.Status == StatusRunning) != (st.Attempt != nil) {
			rt.Fatalf("LC-RUNNING (%s): status %s with Attempt %v", step, st.Status, st.Attempt != nil)
		}
		// LC-WAKE: a Wake exists only without an Attempt, only on a waiting
		// Work.
		if st.Wake != nil && (st.Attempt != nil || st.Status != StatusWaiting) {
			rt.Fatalf("LC-WAKE (%s): Wake %+v with status %s attempt=%v", step, *st.Wake, st.Status, st.Attempt != nil)
		}
		// LC-TERMINAL-CLEAN: a closed Work holds no Attempt, Wake or Review.
		if st.Status.Terminal() && (st.Attempt != nil || st.Wake != nil || st.Review != nil || st.TerminalAt == nil) {
			rt.Fatalf("LC-TERMINAL-CLEAN (%s): %s Work holds attempt=%v wake=%v review=%v", step, st.Status,
				st.Attempt != nil, st.Wake != nil, st.Review != nil)
		}
		// LC-ONE-PREPARED is part of validateWorks (checked by LC-LOAD).

		prev := m.prevStates[id]
		if prev == nil {
			continue
		}
		// LC-FENCE-MONO and LC-REV-MONO.
		if st.Fence < prev.Fence || st.Revision < prev.Revision {
			rt.Fatalf("LC-FENCE-MONO (%s): fence %d->%d revision %d->%d", step, prev.Fence, st.Fence, prev.Revision, st.Revision)
		}
		// LC-FENCE-STRICT: a change of execution authority moves the fence.
		if !sameAttempt(prev.Attempt, st.Attempt) && st.Fence == prev.Fence {
			rt.Fatalf("LC-FENCE-STRICT (%s): Attempt changed %+v -> %+v at fence %d", step, prev.Attempt, st.Attempt, st.Fence)
		}
		// LC-TERMINAL-ENTRY: only an explicit close command terminalizes.
		if !prev.Status.Terminal() && st.Status.Terminal() && !m.closing {
			rt.Fatalf("LC-TERMINAL-ENTRY (%s): Work became %s without a close command", step, st.Status)
		}
		// LC-TERMINAL-EXIT: only Reopen of a runtime close leaves a terminal
		// state.
		if prev.Status.Terminal() && !st.Status.Terminal() && (step != "reopen" || prev.ClosedBy != ActorRuntime) {
			rt.Fatalf("LC-TERMINAL-EXIT (%s): %s Work (closed by %q) reopened to %s", step, prev.Status, prev.ClosedBy, st.Status)
		}
	}

	m.prevStates = states
	m.prevLog = m.prevLog[:0]
	for _, ev := range log {
		m.prevLog = append(m.prevLog, ev.body)
	}
}

func sameAttempt(a, b *Attempt) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.SessionID == b.SessionID && a.TurnToken == b.TurnToken && a.Generation == b.Generation
}

func nonNil(m map[string]bool) map[string]bool {
	if m == nil {
		return map[string]bool{}
	}
	return m
}
