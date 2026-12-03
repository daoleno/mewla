package brain

import (
	"fmt"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/lifecycle"
	"github.com/daoleno/mewla/daemon/watcher"
)

// LC-HOST-ACCEPTED-CLAIM (spec/INVARIANTS.md): a Host review delivery whose
// admission was accepted, but whose MarkReviewDelivered never ran because the
// daemon stopped between the two, must not hold its review forever. Before
// the fix the lane released such a claim only from the Host's transport
// receipt; with that receipt gone (the per-Session ledger keeps 64 and evicts
// accepted entries first) or unreadable, nothing ever ended it: the review
// stayed claimed and undelivered, and the wake loop kept backing off on its
// expired claim.
func TestAcceptedHostReviewClaimSurvivesACrashBeforeDelivery(t *testing.T) {
	for _, receipt := range []string{"accepted", "evicted", "unreadable"} {
		t.Run(receipt, func(t *testing.T) {
			root := t.TempDir()
			store, err := NewStore(root)
			if err != nil {
				t.Fatal(err)
			}
			const host = "host:@crash"
			if err := store.SetHostSession(host, "claude"); err != nil {
				t.Fatal(err)
			}
			item := createSignalTestWork(t, store, "review", "worker:@crash")
			appendSignalTestEvent(t, store, item, "crash-review")
			claimed, ok, err := store.ClaimNextReviewAction(host)
			if err != nil || !ok {
				t.Fatalf("claim ok=%v err=%v", ok, err)
			}
			// The provider accepted the review input (canonical admission
			// accepted, Turn row projected), then the daemon stopped before
			// ConsumeReviewDelivery.
			resolveClaimedHostTurnForTest(t, store, claimed)

			reopened, err := NewStore(root)
			if err != nil {
				t.Fatal(err)
			}
			fw := &fakeWatcher{sessions: map[string]*classifier.Worker{host: {ID: host, Hidden: true}}, turnStore: reopened}
			switch receipt {
			case "accepted":
				fw.setReceiptOutcome(claimed.ProviderTurnID, watcher.InputAccepted)
			case "unreadable":
				fw.receiptErr = fmt.Errorf("read durable input receipt ledger: session host unavailable")
			}
			service := newTestService(t, reopened, fw, nil)
			later := time.Now().UTC().Add(lifecycle.EventClaimTTL + time.Minute)
			reopened.now = func() time.Time { return later }

			if _, err := service.reconcileHostLaneLocked(); err != nil {
				t.Fatalf("lane pass: %v", err)
			}
			requireReviewDelivered(t, reopened, item.ID)
			if len(fw.sentCalls) != 0 {
				t.Fatalf("recovery replayed the delivered review: %+v", fw.sentCalls)
			}
			// The held claim no longer pins the wake timer in the past.
			if err := reopened.fsm.Sweep(); err != nil {
				t.Fatal(err)
			}
			st, err := reopened.fsmState(item.ID)
			if err != nil {
				t.Fatal(err)
			}
			if st.Review != nil && st.Review.Handler != nil && st.Review.Handler.DeliveredAt == nil {
				t.Fatalf("claim still undelivered after sweep: %+v", st.Review.Handler)
			}
		})
	}
}
