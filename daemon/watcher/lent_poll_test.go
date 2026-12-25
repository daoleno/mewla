package watcher

import (
	"context"
	"sync"
	"testing"
	"time"
)

// slowOwnerLedger answers nothing about lent until answer is closed.
type slowOwnerLedger struct {
	TurnLedger
	lent   string
	answer chan struct{}

	asked sync.Mutex
	asks  int
}

func (l *slowOwnerLedger) Turn(sessionID string) (TurnSnapshot, bool, error) {
	if sessionID == l.lent {
		l.asked.Lock()
		l.asks++
		l.asked.Unlock()
		<-l.answer
	}
	return TurnSnapshot{}, false, nil
}

func (l *slowOwnerLedger) count() int {
	l.asked.Lock()
	defer l.asked.Unlock()
	return l.asks
}

// A connected owner that does not answer holds the pass over its own Sessions
// and nothing else: this computer's Sessions are read by every poll.
func TestASlowOwnerDoesNotHoldThePoll(t *testing.T) {
	const own, lent = "mh-0123456789abcdef01234567", "mh-aaaaaaaaaaaaaaaaaaaaaaaa"
	w := New(time.Hour)
	ledger := &slowOwnerLedger{lent: lent, answer: make(chan struct{})}
	w.SetTurnLedger(ledger)
	w.SetLentOwner(func(id string) (string, string) {
		if id == lent {
			return "linux", "rw-1"
		}
		return "", ""
	})
	var mu sync.Mutex
	screen := "one"
	listed := []PollPane{{Target: own, Delegated: true, Command: "claude"}, {Target: lent, Delegated: true, Command: "claude"}}
	restore := w.SetPollSources(PollSources{
		ListPanes: func() ([]PollPane, error) { mu.Lock(); defer mu.Unlock(); return listed, nil },
		CapturePane: func(string) (string, bool, int) {
			mu.Lock()
			defer mu.Unlock()
			return screen, true, -1
		},
		SnapshotProcesses: func() map[int]PollProcess { return nil },
		PaneGeneration:    func(id string) string { return id },
	})
	defer restore()
	var answered sync.Once
	answer := func() { answered.Do(func() { close(ledger.answer) }) }
	defer answer()

	poll := func(show string) {
		t.Helper()
		mu.Lock()
		screen = show
		mu.Unlock()
		done := make(chan struct{})
		go func() { w.poll(); close(done) }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("the poll waits for the owner")
		}
	}
	for _, show := range []string{"one", "two", "three"} {
		poll(show)
		// The owner has been asked, and is not again while it owes that answer.
		for end := time.Now().Add(5 * time.Second); ledger.count() == 0; time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("the owner was never asked")
			}
		}
		if worker := w.GetWorker(own); worker == nil || worker.Summary != show {
			t.Fatalf("own Session after %q = %+v", show, worker)
		}
	}
	if !w.SnapshotReady() {
		t.Fatal("the first poll never completed")
	}
	if asks := ledger.count(); asks != 1 {
		t.Fatalf("%d passes over one owner at once", asks)
	}
	short, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if w.WaitForLentSnapshot(short, "linux") == nil {
		t.Fatal("the owner would be told of a Session not read yet")
	}
	// Gone from the inventory while its pass runs: it stays until that ends.
	mu.Lock()
	listed = listed[:1]
	mu.Unlock()
	poll("four")
	if w.GetWorker(lent) == nil {
		t.Fatal("a Session was removed under its running pass")
	}
	mu.Lock()
	listed = append(listed[:1:1], PollPane{Target: lent, Delegated: true, Command: "claude"})
	mu.Unlock()
	answer()
	if err := w.WaitForLentSnapshot(context.Background(), "linux"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		poll("five")
		if worker := w.GetWorker(lent); worker != nil && worker.Summary == "five" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("lent Session once its owner answers = %+v", w.GetWorker(lent))
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// restartedLedger holds one running Turn and what was said about it.
type restartedLedger struct {
	TurnLedger
	turn  TurnSnapshot
	facts []TurnFact
}

func (l *restartedLedger) Turn(string) (TurnSnapshot, bool, error) { return l.turn, true, nil }

func (l *restartedLedger) ApplyTurnFact(fact TurnFact) (TurnSnapshot, bool, error) {
	l.facts = append(l.facts, fact)
	return l.turn, false, nil
}

// A slow pass saw the agent ended and comes to it only after it was started
// again: the Turn it finds then is the new agent's, and is not lost.
func TestAPassLateForARestartDoesNotLoseTheNewTurn(t *testing.T) {
	const id = "mh-0123456789abcdef01234567"
	w := New(time.Hour)
	ledger := &restartedLedger{turn: TurnSnapshot{SessionID: id, TurnID: "turn:new", Status: TurnRunning}}
	w.SetTurnLedger(ledger)
	opts := CreateSessionOptions{Name: "Worker", Command: "claude", Delegated: true}
	w.registerCreatedSession(id, "", opts, time.Now())
	seen := preparedPollWorker{id: id, epoch: w.workerEpoch[id], workerSnap: *w.GetWorker(id), deadStatus: 137, now: time.Now()}

	w.registerCreatedSession(id, "", opts, time.Now()) // started again
	w.collectPollEvidence([]preparedPollWorker{seen}, nil, nil, nil)
	if len(ledger.facts) != 0 {
		t.Fatalf("the new agent's turn was told of the old one's end: %+v", ledger.facts)
	}

	// The same look with nothing changed since does end the turn.
	seen.epoch = w.workerEpoch[id]
	w.collectPollEvidence([]preparedPollWorker{seen}, nil, nil, nil)
	if len(ledger.facts) != 1 || !ledger.facts[0].ProcessDead || ledger.facts[0].TurnID != "turn:new" {
		t.Fatalf("an agent that ended = %+v", ledger.facts)
	}
}
