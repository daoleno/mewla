package brain

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/lifecycle"
	"github.com/daoleno/mewla/daemon/watcher"
	"pgregory.net/rapid"
)

// TestSessionOwnershipAndProgressInvariants drives the real Brain Store (the
// control app's entry points: PrepareInputAdmission for `worker send`,
// ApplyDelegatedTurnProgress for `worker progress`, EscalateStalledTurn for
// the stall supervisor, the lifecycle Sweep for lease expiry, UpdateWork for a
// close, and a restart) with random sequences over two Works and two Worker
// Sessions, and checks after every step the rows of spec/INVARIANTS.md named
// in the failure messages (SESS-*, PROG-*).
//
// A deep run:
//
//	go test ./brain -run TestSessionOwnershipAndProgressInvariants -rapid.checks=2000 -rapid.steps=60
func TestSessionOwnershipAndProgressInvariants(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		m := newOwnerModel(t, rt)
		rt.Repeat(m.actions())
	})
	t.Logf("coverage: %+v", omStats)
}

// omStats shows the run is not vacuous: prompts were admitted, reports
// matched and were refused, Attempts were held and lost.
var omStats = map[string]int{}

var (
	omSessions = []string{"mewla-worker-a:%1", "mewla-worker-b:%2"}
	omKinds    = []string{"running", "attention", "done", "failed"}
)

type omTurn struct {
	id, workID, sessionID string
	seq                   int
}

type ownerModel struct {
	t     *testing.T
	rt    *rapid.T
	root  string
	store *Store
	now   time.Time
	works []string
	turns []omTurn
	seq   int
}

func newOwnerModel(t *testing.T, rt *rapid.T) *ownerModel {
	m := &ownerModel{t: t, rt: rt, root: t.TempDir(), now: time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)}
	m.open()
	for i := 0; i < 2; i++ {
		item, err := m.store.CreateWork(Work{
			Title: fmt.Sprintf("work %d", i), Objective: "model",
			CompletionPolicy: CompletionUntilDone, DoneCriteriaRef: "released",
		})
		if err != nil {
			rt.Fatal(err)
		}
		m.works = append(m.works, item.ID)
	}
	return m
}

func (m *ownerModel) open() {
	if m.store != nil {
		m.store.Close()
	}
	store, err := NewStore(m.root)
	if err != nil {
		m.rt.Fatalf("restart: %v", err)
	}
	store.now = func() time.Time { return m.now }
	m.store = store
}

func (m *ownerModel) tick() time.Time {
	m.now = m.now.Add(time.Second)
	return m.now
}

// snapshot is the lifecycle authority a report may or may not change.
type omSnap struct {
	attempt map[string]string // work -> token@generation on session
	status  map[string]lifecycle.Status
}

func (m *ownerModel) snap() omSnap {
	s := omSnap{attempt: map[string]string{}, status: map[string]lifecycle.Status{}}
	for _, id := range m.works {
		st, err := m.store.FSM().State(lifecycle.WorkID(id))
		if err != nil {
			m.rt.Fatal(err)
		}
		s.status[id] = st.Status
		if st.Attempt != nil {
			s.attempt[id] = fmt.Sprintf("%s@%d on %s", st.Attempt.TurnToken, st.Attempt.Generation, st.Attempt.SessionID)
		}
	}
	return s
}

func (m *ownerModel) actions() map[string]func(*rapid.T) {
	return map[string]func(*rapid.T){
		"": m.check,
		"send": func(rt *rapid.T) {
			work := rapid.SampledFrom(m.works).Draw(rt, "work")
			session := rapid.SampledFrom(omSessions).Draw(rt, "session")
			m.seq++
			turn := omTurn{id: fmt.Sprintf("turn-%d", m.seq), workID: work, sessionID: session, seq: m.seq}
			candidate := delegatedSubmissionCandidate(work, session, turn.id, "input "+turn.id, m.tick())
			candidate.SignalProtocol = true
			if _, created, err := m.store.PrepareInputAdmission(candidate); err == nil && created {
				m.turns = append(m.turns, turn)
				omStats["sent"]++
			} else {
				why := fmt.Sprint(err)
				why = strings.ReplaceAll(why, turn.id, "T")
				for _, w := range m.works {
					why = strings.ReplaceAll(why, w, "W")
				}
				if len(why) > 45 {
					why = why[:45]
				}
				omStats["send refused: "+why]++
			}
		},
		"report": func(rt *rapid.T) {
			if len(m.turns) == 0 {
				rt.Skip("nothing sent")
			}
			turn := rapid.SampledFrom(m.turns).Draw(rt, "turn")
			if rapid.Bool().Draw(rt, "newest") {
				turn, _ = m.newestOn(turn.sessionID)
			}
			kind := rapid.SampledFrom(append([]string{"running", "running"}, omKinds...)).Draw(rt, "kind")
			lease := rapid.SampledFrom([]int{0, 60, 600}).Draw(rt, "lease")
			m.report(turn, kind, lease)
		},
		"stall": func(rt *rapid.T) {
			if len(m.turns) == 0 {
				rt.Skip("nothing sent")
			}
			turn := rapid.SampledFrom(m.turns).Draw(rt, "turn")
			before := m.lostCount()
			_ = m.store.EscalateStalledTurn(watcher.TurnStall{
				WorkID: turn.workID, SessionID: turn.sessionID, TurnID: turn.id,
				Reason: "idle", Summary: "Worker stopped", At: m.tick(),
			})
			_ = before
		},
		"advance": func(rt *rapid.T) {
			step := rapid.SampledFrom([]time.Duration{time.Minute, 10 * time.Minute, 45 * time.Minute}).Draw(rt, "by")
			m.now = m.now.Add(step)
			if err := m.store.SweepLifecycle(); err != nil {
				rt.Fatalf("sweep: %v", err)
			}
		},
		"close": func(rt *rapid.T) {
			if rapid.IntRange(0, 7).Draw(rt, "rare") != 0 {
				rt.Skip("close is rare: a closed Work refuses every later prompt")
			}
			work := rapid.SampledFrom(m.works).Draw(rt, "work")
			done := WorkStatus("done")
			m.tick()
			_, _ = m.store.UpdateWork(work, WorkUpdate{Status: &done})
		},
		"restart": func(rt *rapid.T) {
			m.open()
		},
	}
}

func (m *ownerModel) newestOn(session string) (omTurn, bool) {
	var newest omTurn
	found := false
	for _, turn := range m.turns {
		if turn.sessionID == session && (!found || turn.seq > newest.seq) {
			newest, found = turn, true
		}
	}
	return newest, found
}

func (m *ownerModel) report(turn omTurn, kind string, lease int) {
	before := m.snap()
	fact := watcher.TurnFact{
		SessionID: turn.sessionID, TurnID: turn.id, Class: watcher.EvidenceControl,
		Kind: kind, SourceID: fmt.Sprintf("control\x00%s\x00%s\x00%d", turn.id, kind, m.seq),
		At: m.tick(), Summary: "report " + kind, LeaseSeconds: lease,
	}
	m.seq++
	if kind == "attention" {
		fact.Attention, fact.EventKind = "user_input", "needs_judgment"
	}
	result, err := m.store.ApplyDelegatedTurnProgress(fact)
	after := m.snap()
	switch {
	case result.Rejection != "":
		omStats["report refused"]++
	case result.Matched:
		omStats["report "+kind+" matched"]++
	default:
		omStats["report other"]++
	}
	if len(after.attempt) > 0 {
		omStats["attempt held"]++
	}
	label := fmt.Sprintf("report %s %s on %s (work %s)", kind, turn.id, turn.sessionID, turn.workID)

	// PROG-REFUSED-LOUD: every report on a Session that runs delegated
	// prompts is applied or refused with a reason; never silently dropped.
	if err == nil && !result.Matched && result.Rejection == "" {
		m.rt.Fatalf("PROG-REFUSED-LOUD: %s was neither applied nor refused: %+v", label, result)
	}
	// ... and a refusal names the turn to use when one exists.
	if result.Rejection != "" && result.CurrentTurnID != "" && !strings.Contains(result.Rejection, result.CurrentTurnID) {
		m.rt.Fatalf("PROG-REFUSED-LOUD: %s refusal does not name current turn %s: %q", label, result.CurrentTurnID, result.Rejection)
	}
	// PROG-REFUSED-INERT: a refused report changes no Work's lifecycle.
	if result.Rejection != "" || err != nil {
		for _, id := range m.works {
			if before.attempt[id] != after.attempt[id] || before.status[id] != after.status[id] {
				m.rt.Fatalf("PROG-REFUSED-INERT: refused %s changed Work %s: attempt %q→%q status %s→%s (err=%v, %q)",
					label, id, before.attempt[id], after.attempt[id], before.status[id], after.status[id], err, result.Rejection)
			}
		}
	}
	// PROG-SUPERSEDED: a heartbeat or terminal report from a turn that is not
	// the Session's newest prompt never ends or replaces the newer turn's
	// Attempt (an ask is recorded on the current turn instead).
	if newest, ok := m.newestOn(turn.sessionID); ok && newest.id != turn.id && kind != "attention" {
		if a, held := before.attempt[newest.workID]; held && strings.HasPrefix(a, newest.id+"@") && after.attempt[newest.workID] != a {
			m.rt.Fatalf("PROG-SUPERSEDED: %s moved the newer turn %s's Attempt %q→%q",
				label, newest.id, a, after.attempt[newest.workID])
		}
	}
}

func (m *ownerModel) lostCount() map[string]int {
	rows, err := m.store.db.Query(`SELECT work_id, turn_token, body FROM lc_event WHERE kind = ?`, string(lifecycle.KTurnLost))
	if err != nil {
		m.rt.Fatal(err)
	}
	defer rows.Close()
	counts := map[string]int{}
	for rows.Next() {
		var work, token, body string
		if err := rows.Scan(&work, &token, &body); err != nil {
			m.rt.Fatal(err)
		}
		var ev struct {
			Fence uint64 `json:"fence"`
		}
		_ = json.Unmarshal([]byte(body), &ev)
		counts[fmt.Sprintf("%s/%s@%d", work, token, ev.Fence)]++
	}
	return counts
}

func (m *ownerModel) check(rt *rapid.T) {
	// SESS-OWNER: a Worker Session holds the active Attempt of at most one
	// Work, and that Attempt is a prompt that was sent to it for that Work.
	owner := map[string]string{}
	for _, id := range m.works {
		st, err := m.store.FSM().State(lifecycle.WorkID(id))
		if err != nil {
			rt.Fatal(err)
		}
		if st.Attempt == nil {
			continue
		}
		if other, taken := owner[st.Attempt.SessionID]; taken {
			rt.Fatalf("SESS-OWNER: Session %s holds the Attempts of Works %s and %s", st.Attempt.SessionID, other, id)
		}
		owner[st.Attempt.SessionID] = id
		sent := false
		for _, turn := range m.turns {
			if turn.id == string(st.Attempt.TurnToken) {
				sent = turn.workID == id && turn.sessionID == st.Attempt.SessionID
			}
		}
		if !sent {
			rt.Fatalf("SESS-OWNER: Work %s's Attempt %s on %s is not a prompt sent to that Session for it", id, st.Attempt.TurnToken, st.Attempt.SessionID)
		}
		// A closed Work holds no Attempt (LC-TERMINAL-CLEAN, re-checked at
		// the Brain boundary).
		if st.Status.Terminal() {
			rt.Fatalf("SESS-OWNER: closed Work %s still holds Attempt %s", id, st.Attempt.TurnToken)
		}
	}
	// PROG-LOST-ONCE: an Attempt (turn, generation) is lost at most once.
	lost := m.lostCount()
	omStats["lost max"] = max(omStats["lost max"], len(lost))
	for key, n := range lost {
		if n > 1 {
			rt.Fatalf("PROG-LOST-ONCE: %s was lost %d times", key, n)
		}
	}
}
