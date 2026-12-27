package link

import (
	"sync"
	"time"
)

// SetRelayRTTs says how far each relay is, by name (one not named is next
// door), in place of the measured round trip; the returned func sets more, and
// the cleanup measures again.
func SetRelayRTTs(rtts map[string]time.Duration) (set func(name string, d time.Duration), counts func(name string) int, cleanup func()) {
	var mu sync.Mutex
	seen := map[string]int{}
	relayRTTForTest = func(candidate RelayCandidate) time.Duration {
		mu.Lock()
		defer mu.Unlock()
		seen[candidate.Name]++
		return rtts[candidate.Name]
	}
	set = func(name string, d time.Duration) {
		mu.Lock()
		rtts[name] = d
		mu.Unlock()
	}
	counts = func(name string) int {
		mu.Lock()
		defer mu.Unlock()
		return seen[name]
	}
	return set, counts, func() { relayRTTForTest = nil }
}
