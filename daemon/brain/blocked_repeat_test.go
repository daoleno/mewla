package brain

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/lifecycle"
	"github.com/daoleno/mewla/daemon/watcher"
)

// A Worker left waiting on the person renews its lease with the same blocked
// report every few minutes. Brain hears the question once: each repeat only
// renews the lease and opens no new review, so it never starts another Brain
// turn (12-20: a friend's idle daemon spent his Claude quota on Brain turns
// over unchanged Work events; that day one unchanged request here woke Brain 7
// times in 25 minutes). A different question is a new fact and is heard.
func TestAnUnchangedBlockedRequestWakesBrainOnce(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	base := time.Now().UTC()
	now := base
	store.now = func() time.Time { return now }
	item := createSignalTestWork(t, store, "apple sign-in", "worker")
	sessionID, turnID := "worker", "turn:blocked-repeat"
	if _, created, err := store.PrepareInputAdmission(watcher.InputAdmission{
		WorkID: item.ID, SessionID: sessionID, ProposedTurnID: turnID, Receipt: turnID,
		PayloadSHA256: pendingSubmissionDigest("brief"), ProcessIdentity: "proc", PaneGeneration: "pane",
		AcceptedAt: base, Mode: watcher.InputAdmissionFresh, SignalProtocol: true,
	}); err != nil || !created {
		t.Fatalf("prepare created=%v err=%v", created, err)
	}
	report := func(id, summary string, at time.Duration) {
		t.Helper()
		now = base.Add(at)
		if _, err := store.ApplyDelegatedTurnProgress(watcher.TurnFact{
			SessionID: sessionID, TurnID: turnID, Class: watcher.EvidenceControl, Kind: "attention", Attention: "user_input",
			SourceID: "control\x00" + id, Summary: summary, At: now, LeaseSeconds: 300,
		}); err != nil {
			t.Fatal(err)
		}
	}
	state := func() *lifecycle.State {
		t.Helper()
		st, err := store.FSM().State(lifecycle.WorkID(item.ID))
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	resolve := func() {
		t.Helper()
		st := state()
		if st.Review == nil {
			t.Fatal("no review to resolve")
		}
		if _, err := store.FSM().ResolveReview(lifecycle.WorkID(item.ID), st.Review.EventID, lifecycle.ResolveReviewInput{
			Disposition: lifecycle.DispositionContinue,
		}); err != nil {
			t.Fatal(err)
		}
	}

	const question = "Page ready: Apple sign-in waits at the password step"
	report("first", question, time.Second)
	if st := state(); st.Review == nil || st.Review.EventID != "control\x00first" {
		t.Fatalf("the question opened no review: %+v", st.Review)
	}
	resolve() // Brain told the person and went back to waiting

	for i, id := range []string{"renew-1", "renew-2", "renew-3", "renew-4", "renew-5", "renew-6", "renew-7"} {
		report(id, question, time.Duration(i+1)*4*time.Minute)
		if st := state(); st.Review != nil {
			t.Fatalf("repeat %d of an unchanged request opened a review for Brain: %+v", i+1, st.Review)
		}
	}
	turn, _, _ := store.Turn(sessionID)
	if want := base.Add(28*time.Minute + 300*time.Second); !turn.LeaseDeadline.Equal(want) {
		t.Fatalf("a repeat did not renew the lease: deadline %v, want %v", turn.LeaseDeadline, want)
	}
	if turn.Status != watcher.TurnBlocked {
		t.Fatalf("turn left Blocked: %+v", turn)
	}

	report("new-question", "Apple now asks for the 6-digit code sent to the owner's iPhone", 30*time.Minute)
	if st := state(); st.Review == nil || st.Review.EventID != "control\x00new-question" {
		t.Fatalf("a new question was not heard: %+v", st.Review)
	}
	resolve()
	report("renew-8", "Apple now asks for the 6-digit code sent to the owner's iPhone", 34*time.Minute)
	if st := state(); st.Review != nil {
		t.Fatalf("a repeat of the new question opened a review: %+v", st.Review)
	}
}

// The progress judge does not read a blocked Worker's lease renewals as
// evidence: on 12-20 four of seven unchanged renewals were each judged. A new
// question is evidence again.
func TestAnUnchangedBlockedRequestIsNotJudgedAgain(t *testing.T) {
	f := newProgressJudgeFixture(t, answerOneOfThree)
	const question = "Waiting for the owner's Apple password"
	f.reportVia(t, "attention", "working", question)
	f.advance(progressQuietGap + time.Second)
	if !f.judgeDue(t) {
		t.Fatal("the question was not judged")
	}
	// Brain's disposition of the Work moved once with the question's review:
	// that is judged once, before the renewals start.
	f.advance(progressMinGap)
	f.service.requestChanged()
	f.advance(progressQuietGap + time.Second)
	for f.judgeDue(t) {
	}
	for i := range 5 {
		f.advance(4 * time.Minute)
		f.seq++
		if _, err := f.service.ApplyDelegatedTurnProgress(watcher.TurnFact{
			SessionID: f.sessionID, TurnID: "turn:1", Class: watcher.EvidenceControl, Kind: "attention",
			Attention: "user_input", SourceID: "control\x00renew" + string(rune('a'+i)), At: f.at(),
			Summary: question, Phase: "working", LeaseSeconds: 300,
		}); err != nil {
			t.Fatal(err)
		}
		f.service.background.Wait()
		f.advance(progressQuietGap + time.Second)
		f.service.requestChanged()
		if f.judgeDue(t) {
			t.Fatalf("renewal %d of an unchanged question was judged", i+1)
		}
	}
	f.advance(time.Minute)
	f.reportVia(t, "attention", "working", "Apple now asks for the 6-digit code")
	f.advance(progressQuietGap + time.Second)
	if !f.judgeDue(t) {
		t.Fatal("a new question was not judged")
	}
}

// Case 12-24 (Work c4a1489e): every ask a Worker raised through its own report
// reached Brain as the bare word "session.needs_input". By the time Brain read
// it the Worker was working again, so Brain answered "no question" to a Worker
// that had asked it to pass the new head to a reviewer.
func TestAWorkersAskReachesBrainInItsOwnWords(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	base := time.Now().UTC()
	now := base
	store.now = func() time.Time { return now }
	item := createSignalTestWork(t, store, "key rule", "worker")
	sessionID, turnID := "worker", "turn:asks"
	if _, created, err := store.PrepareInputAdmission(watcher.InputAdmission{
		WorkID: item.ID, SessionID: sessionID, ProposedTurnID: turnID, Receipt: turnID,
		PayloadSHA256: pendingSubmissionDigest("brief"), ProcessIdentity: "proc", PaneGeneration: "pane",
		AcceptedAt: base, Mode: watcher.InputAdmissionFresh, SignalProtocol: true,
	}); err != nil || !created {
		t.Fatalf("prepare created=%v err=%v", created, err)
	}
	report := func(kind, id, summary string, at time.Duration) {
		t.Helper()
		now = base.Add(at)
		if _, err := store.ApplyDelegatedTurnProgress(watcher.TurnFact{
			SessionID: sessionID, TurnID: turnID, Class: watcher.EvidenceControl, Kind: kind,
			SourceID: "control\x00" + id, Summary: summary, At: now, LeaseSeconds: 300,
		}); err != nil {
			t.Fatal(err)
		}
	}
	// review is the one row Brain is delivered.
	review := func(id string) WorkEvent {
		t.Helper()
		events, err := store.ListWorkEvents(item.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, event := range events {
			if event.DedupeKey == "lifecycle:control\x00"+id {
				return event
			}
		}
		t.Fatalf("no review for report %s in %+v", id, events)
		return WorkEvent{}
	}
	want := func(id, words string) {
		t.Helper()
		if row := review(id); row.Summary != words || row.SourceName != sessionID || row.PayloadRef != "session:"+sessionID {
			t.Fatalf("Brain is shown %q from %q (%q), want %q from the Worker", row.Summary, row.SourceName, row.PayloadRef, words)
		}
	}

	report("attention", "first", "Tell the reviewer the head is now abc123", time.Second)
	want("first", "Tell the reviewer the head is now abc123")
	// A newer ask before Brain has read the first is what it reads.
	report("attention", "second", "Tell the reviewer the head is now def456", 2*time.Second)
	want("first", "Tell the reviewer the head is now def456")
	// The Worker goes on working: what it asked stays.
	report("running", "third", "CI is running", 3*time.Second)
	want("first", "Tell the reviewer the head is now def456")

	// The Work's page shows the Worker's report once, not its delivery copy too.
	detail, err := NewService(store, &fakeWatcher{}, nil).WorkDetail(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	asked := 0
	for _, entry := range detail.Thread {
		if strings.Contains(entry.Text, "Tell the reviewer the head is now") {
			asked++
		}
	}
	if asked != 1 {
		t.Fatalf("the ask is on the Work's page %d times: %+v", asked, detail.Thread)
	}

	action, row := claimAndDeliverTestReview(t, store, "brain-host:@asks")
	payload, err := marshalDirectWorkEventInput(action, row)
	if err != nil || !strings.Contains(payload, "Tell the reviewer the head is now def456") {
		t.Fatalf("delivered to Brain: %s (%v)", payload, err)
	}
	// What was claimed does not change under the delivery.
	report("attention", "fourth", "Something newer", 4*time.Second)
	want("first", "Tell the reviewer the head is now def456")
	if strings.Contains(payload, "brain work get") {
		t.Fatalf("a whole question is said to be cut: %s", payload)
	}
	// A question too long for its line says where the rest is.
	action.Summary = strings.Repeat("x", 157) + "..."
	payload, err = marshalDirectWorkEventInput(action, row)
	if err != nil || !strings.Contains(payload, "brain work get -id "+item.ID+" --json") {
		t.Fatalf("a cut question: %s (%v)", payload, err)
	}
}

// A second question asked while Brain still holds the first opens no review
// then, and the Worker's renewals of it read as repeats: the end of Brain's
// handling raises it (#181 review).
func TestASecondQuestionReachesBrainAfterTheFirst(t *testing.T) {
	const first, second = "Which key do I use?", "Which branch do I merge into?"
	for _, c := range []struct {
		name     string
		next     string // asked while Brain holds the first
		ended    bool   // Brain's turn ends without a disposition
		onItsWay bool   // Brain's answer is still being sent when it disposes
	}{
		{name: "answered", next: second},
		{name: "handling ended", next: second, ended: true},
		{name: "nothing new asked", next: first},
		{name: "answer on its way", next: second, onItsWay: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			store, err := NewStore(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			base := time.Now().UTC()
			now := base
			store.now = func() time.Time { return now }
			item := createSignalTestWork(t, store, "key rule", "worker")
			sessionID, turnID := "worker", "turn:two-asks"
			if _, created, err := store.PrepareInputAdmission(watcher.InputAdmission{
				WorkID: item.ID, SessionID: sessionID, ProposedTurnID: turnID, Receipt: turnID,
				PayloadSHA256: pendingSubmissionDigest("brief"), ProcessIdentity: "proc", PaneGeneration: "pane",
				AcceptedAt: base, Mode: watcher.InputAdmissionFresh, SignalProtocol: true,
			}); err != nil || !created {
				t.Fatalf("prepare created=%v err=%v", created, err)
			}
			reports := 0
			ask := func(words string) {
				t.Helper()
				reports++
				now = base.Add(time.Duration(reports) * time.Minute)
				if _, err := store.ApplyDelegatedTurnProgress(watcher.TurnFact{
					SessionID: sessionID, TurnID: turnID, Class: watcher.EvidenceControl, Kind: "attention",
					SourceID: fmt.Sprintf("control\x00%d", reports), Summary: words, At: now, LeaseSeconds: 300,
				}); err != nil {
					t.Fatal(err)
				}
			}
			// carried is how many review rows hold these words for Brain.
			carried := func(words string) int {
				t.Helper()
				events, err := store.ListWorkEvents(item.ID)
				if err != nil {
					t.Fatal(err)
				}
				n := 0
				for _, event := range events {
					if event.ReportCopy() && event.Summary == words {
						n++
					}
				}
				return n
			}

			ask(first)
			claimAndDeliverTestReview(t, store, "brain-host:@two")
			ask(c.next)
			if c.onItsWay {
				// Brain writes to the Worker and disposes before the prompt
				// lands: it is answering, so nothing is opened on the old turn.
				turnID = "turn:answer"
				if _, created, err := store.PrepareInputAdmission(watcher.InputAdmission{
					WorkID: item.ID, SessionID: sessionID, ProposedTurnID: turnID, Receipt: turnID,
					PayloadSHA256: pendingSubmissionDigest("answer"), ProcessIdentity: "proc", PaneGeneration: "pane",
					AcceptedAt: now, Mode: watcher.InputAdmissionFresh, SignalProtocol: true,
				}); err != nil || !created {
					t.Fatalf("prepare the answer created=%v err=%v", created, err)
				}
				resolveDeliveredReview(t, store, item.ID, WorkDispositionContinue)
				if n := carried(c.next); n != 0 {
					t.Fatalf("a question was raised over Brain's answer in flight (%d)", n)
				}
				// The Worker asks it again on the answer's turn: it is news.
			} else if c.ended {
				lease := requireReviewDelivered(t, store, item.ID)
				if _, ended, err := store.EndReviewDelivery(item.ID, lease.HandlingID, lease.ProviderTurnID); err != nil || !ended {
					t.Fatalf("end handling: %v %v", ended, err)
				}
			} else {
				resolveDeliveredReview(t, store, item.ID, WorkDispositionContinue)
			}
			ask(c.next) // a renewal
			ask(c.next)
			if n := carried(c.next); n != 1 {
				t.Fatalf("%q was raised %d times, want once", c.next, n)
			}
			if c.next == first {
				return
			}
			_, row := claimAndDeliverTestReview(t, store, "brain-host:@two")
			if row.ID != item.ID {
				t.Fatalf("Brain was given %+v", row)
			}
			resolveDeliveredReview(t, store, item.ID, WorkDispositionContinue)
			ask(c.next)
			st, err := store.FSM().State(lifecycle.WorkID(item.ID))
			if err != nil || st.Review != nil {
				t.Fatalf("a renewal of an answered question opened a review: %+v %v", st.Review, err)
			}
		})
	}
}
