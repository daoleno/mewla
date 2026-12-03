package watcher

import (
	"testing"
	"time"

	"pgregory.net/rapid"
)

// Bug 1f2cc2872: a Brain follow-up sent under a review handling carries a
// Purpose and no claim token, and a Purpose exempted a prepared prompt from
// ever going stale, so it fenced its Work for good ("Work already has an
// active Attempt"). Property: whether a prepared prompt is stale never
// depends on its Purpose, and one the provider settled over and stayed idle
// on for the stale window is stale whatever its Purpose.
func TestPropStaleAdmissionIgnoresPurpose(t *testing.T) {
	base := time.Date(2026, 11, 4, 8, 0, 0, 0, time.UTC)
	at := func(t *rapid.T, label string) time.Time {
		return base.Add(time.Duration(rapid.IntRange(0, 600).Draw(t, label)) * time.Second)
	}
	purpose := rapid.SampledFrom([]string{"", "review", "follow_up", "x"})
	rapid.Check(t, func(t *rapid.T) {
		pending := InputAdmission{
			State:          rapid.SampledFrom([]InputAdmissionState{InputAdmissionPending, InputAdmissionResolved, InputAdmissionAborted}).Draw(t, "state"),
			SignalProtocol: rapid.Bool().Draw(t, "signal protocol"),
			ClaimToken:     rapid.SampledFrom([]string{"", "claim-1"}).Draw(t, "claim"),
			Purpose:        purpose.Draw(t, "purpose"),
			AcceptedAt:     at(t, "accepted"),
		}
		provider := ProviderActivityObservation{
			ProbeState: rapid.SampledFrom([]ProviderProbeState{ProbeStateOK, ProbeStateUnreadable}).Draw(t, "probe"),
			Status:     rapid.SampledFrom([]string{"completed", "failed", "interrupted", "cancelled", "running", ""}).Draw(t, "status"),
		}
		if rapid.Bool().Draw(t, "settled") {
			provider.SettledAt = at(t, "settled at")
		}
		now := at(t, "now")

		without := pending
		without.Purpose = ""
		if got, want := staleSignalAdmission(pending, provider, now), staleSignalAdmission(without, provider, now); got != want {
			t.Fatalf("Purpose %q decided staleness: %v, without it %v", pending.Purpose, got, want)
		}

		// A prepared prompt the provider settled over and stayed idle on.
		pending.State, pending.SignalProtocol, pending.ClaimToken = InputAdmissionPending, true, ""
		provider.ProbeState, provider.Status = ProbeStateOK, "completed"
		provider.SettledAt = pending.AcceptedAt.Add(time.Second)
		now = provider.SettledAt.Add(signalAdmissionStaleAfter + time.Duration(rapid.IntRange(0, 600).Draw(t, "idle beyond"))*time.Second)
		if !staleSignalAdmission(pending, provider, now) {
			t.Fatalf("a prompt with Purpose %q the provider settled over %s ago is not stale", pending.Purpose, now.Sub(provider.SettledAt))
		}
	})
}
