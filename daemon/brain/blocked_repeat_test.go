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
// then. Once that handling is over, however it ends, the newest question reaches
// Brain once, whether the Worker waits, has gone on working or has been sent
// Brain's answer to the first (#181 review).
func TestASecondQuestionReachesBrainAfterTheFirst(t *testing.T) {
	const first, second = "Which key do I use?", "Which branch do I merge into?"
	for _, c := range []struct {
		name   string
		next   string // asked while Brain holds the first
		goesOn bool   // the Worker reports running before Brain is done
		ended  bool   // Brain's turn ends without a disposition
		writes bool   // Brain writes to the Worker, and the prompt lands
		first  bool   // Brain disposes before the prompt lands
		prompt bool   // what came second is a prompt on the Worker's screen
		done   bool   // the Worker then reports its turn done
		quiet  bool   // nothing more may reach Brain
	}{
		{name: "answered", next: second},
		{name: "handling ended", next: second, ended: true},
		{name: "nothing new asked", next: first, quiet: true},
		// Case 12-24 (c4a1489e): a Worker asks and keeps working.
		{name: "asked and went on", next: second, goesOn: true},
		{name: "went on, handling ended", next: second, goesOn: true, ended: true},
		{name: "went on, nothing new asked", next: first, goesOn: true, quiet: true},
		{name: "asked, then done", next: second, goesOn: true, done: true, quiet: true},
		{name: "answered by a message", next: second, writes: true},
		{name: "disposed, the answer still on its way", next: second, writes: true, first: true},
		{name: "a message, nothing new asked", next: first, writes: true, quiet: true},
		{name: "a prompt answered on screen", next: "Waiting on a permission prompt: git push", prompt: true, goesOn: true, quiet: true},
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
			admit := func(id string) {
				t.Helper()
				turnID = id
				if _, created, err := store.PrepareInputAdmission(watcher.InputAdmission{
					WorkID: item.ID, SessionID: sessionID, ProposedTurnID: id, Receipt: id,
					PayloadSHA256: pendingSubmissionDigest(id), ProcessIdentity: "proc", PaneGeneration: "pane",
					AcceptedAt: now, Mode: watcher.InputAdmissionFresh, SignalProtocol: true,
				}); err != nil || !created {
					t.Fatalf("prepare %s created=%v err=%v", id, created, err)
				}
			}
			reports, details := 0, ""
			report := func(kind, attention, words string) {
				t.Helper()
				reports++
				now = base.Add(time.Duration(reports) * time.Minute)
				if _, err := store.ApplyDelegatedTurnProgress(watcher.TurnFact{
					SessionID: sessionID, TurnID: turnID, Class: watcher.EvidenceControl, Kind: kind, Attention: attention,
					SourceID: fmt.Sprintf("control\x00%d", reports), Summary: words, DetailsJSON: details, At: now, LeaseSeconds: 300,
				}); err != nil {
					t.Fatal(err)
				}
			}
			ask := func(words string) { t.Helper(); report("attention", "user_input", words) }
			// raised counts the review rows that carry these words to Brain.
			raised := func(words string) int {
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
			open := func() *lifecycle.ReviewState {
				t.Helper()
				st, err := store.FSM().State(lifecycle.WorkID(item.ID))
				if err != nil {
					t.Fatal(err)
				}
				return st.Review
			}

			admit(turnID)
			ask(first)
			claimAndDeliverTestReview(t, store, "brain-host:@two")
			if c.prompt {
				details = `{"event":"prompt_blocked"}`
			}
			ask(c.next)
			if c.goesOn {
				report("running", "none", "CI is running")
			}
			if c.done {
				// The result takes the place of the first question's review;
				// Brain handles it and hears no question after it.
				report("done", "done", "Merged; nothing left")
				claimAndDeliverTestReview(t, store, "brain-host:@next")
				resolveDeliveredReview(t, store, item.ID, WorkDispositionContinue)
				if review := open(); review != nil || raised(c.next) != 0 {
					t.Fatalf("a finished turn's question is raised: %+v (%d)", review, raised(c.next))
				}
				return
			}
			switch {
			case c.ended:
				lease := requireReviewDelivered(t, store, item.ID)
				if _, ended, err := store.EndReviewDelivery(item.ID, lease.HandlingID, lease.ProviderTurnID); err != nil || !ended {
					t.Fatalf("end handling: %v %v", ended, err)
				}
			case c.writes:
				admit("turn:answer")
				if c.first {
					resolveDeliveredReview(t, store, item.ID, WorkDispositionContinue)
					if n := raised(second); n != 0 {
						t.Fatalf("a question was raised over Brain's answer in flight (%d)", n)
					}
				}
				report("running", "none", "Using the key") // the prompt landed
				// Raised by the landing itself, before the Worker says anything more.
				if n := raised(second); !c.quiet && n != 1 {
					t.Fatalf("%q was raised %d times once the answer landed, want once", second, n)
				}
			default:
				resolveDeliveredReview(t, store, item.ID, WorkDispositionContinue)
			}
			if c.quiet {
				if review := open(); review != nil && !c.ended {
					t.Fatalf("Brain is woken again: %+v", review)
				}
				return
			}
			if !c.goesOn {
				// A renewal, or the same asked again on the answer's turn: it
				// is the one question.
				ask(c.next)
				ask(c.next)
			}
			if n := raised(c.next); n != 1 {
				t.Fatalf("%q was raised %d times, want once", c.next, n)
			}
			action, row := claimAndDeliverTestReview(t, store, "brain-host:@two")
			payload, err := marshalDirectWorkEventInput(action, row)
			if err != nil || row.ID != item.ID || !strings.Contains(payload, c.next) {
				t.Fatalf("Brain is given %s (%v), want %q", payload, err, c.next)
			}
			resolveDeliveredReview(t, store, item.ID, WorkDispositionContinue)
			if review := open(); review != nil {
				t.Fatalf("an answered question is open again: %+v", review)
			}
		})
	}
}
