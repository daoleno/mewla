package brain

import (
	"fmt"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/watcher"
	"pgregory.net/rapid"
)

// Bug ddf931aca: a prompt queued into a turn already running starts no
// activity of its own, and after a restart the turn's records may name the
// provider's activity another way, so the provider's record (whose latest
// input is that very prompt) was not tied to the turn and a Worker at work was
// released as lost. Property: whatever its other fields, an observation whose
// latest input digest (native or unwrapped) is the turn's own payload digest
// owns the turn.
func TestPropObservationWithTheTurnsDigestOwnsIt(t *testing.T) {
	hex := rapid.StringMatching(`[0-9a-f]{64}`)
	rapid.Check(t, func(t *rapid.T) {
		at := time.Date(2026, 11, 15, 23, 0, 0, 0, time.UTC)
		digest := hex.Draw(t, "digest")
		turn := watcher.TurnSnapshot{
			SessionID:    "mh-worker",
			TurnID:       "turn-" + rapid.StringMatching(`[a-z0-9]{6}`).Draw(t, "turn"),
			ActivityID:   rapid.SampledFrom([]string{"", "activity-old"}).Draw(t, "turn activity"),
			HasAdmission: rapid.Bool().Draw(t, "has admission"),
			AcceptedAt:   at.Add(time.Duration(rapid.IntRange(-600, 600).Draw(t, "accepted s")) * time.Second),
		}
		if turn.HasAdmission {
			turn.Admission = watcher.TurnAdmission{Stream: "stream-a", ID: "msg-1", Cursor: uint64(rapid.IntRange(1, 9).Draw(t, "cursor")), At: turn.AcceptedAt}
		}
		if rapid.Bool().Draw(t, "digest on admission") && turn.HasAdmission {
			turn.Admission.SHA256 = digest
		} else {
			turn.PayloadSHA256 = digest
		}
		observation := watcher.ProviderActivityObservation{
			ID:              fmt.Sprintf("activity-%d", rapid.IntRange(1, 9).Draw(t, "activity")),
			StartedAt:       at.Add(time.Duration(rapid.IntRange(-3600, 0).Draw(t, "started s")) * time.Second),
			AdmissionStream: rapid.SampledFrom([]string{"", "stream-b"}).Draw(t, "stream"),
		}
		other := hex.Draw(t, "other digest")
		if rapid.Bool().Draw(t, "unwrapped") {
			observation.InputUnwrappedSHA256, observation.InputSHA256 = digest, other
		} else {
			observation.InputSHA256 = digest
		}
		if !providerObservationOwnsTurn(turn, observation) {
			t.Fatalf("the provider's latest input is the turn's own prompt, but it does not own the turn:\nturn %+v\nobservation %+v", turn, observation)
		}
	})
}
