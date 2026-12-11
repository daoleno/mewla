package link

import (
	"sync"
	"time"
)

// SetRelayDelays adds a round trip to each relay by name, as distance does;
// the returned func sets more, and the cleanup removes them.
func SetRelayDelays(delays map[string]time.Duration) (set func(name string, d time.Duration), counts func(name string) int, cleanup func()) {
	var mu sync.Mutex
	seen := map[string]int{}
	relayDelayForTest = func(candidate RelayCandidate) time.Duration {
		mu.Lock()
		defer mu.Unlock()
		seen[candidate.Name]++
		return delays[candidate.Name]
	}
	set = func(name string, d time.Duration) {
		mu.Lock()
		delays[name] = d
		mu.Unlock()
	}
	counts = func(name string) int {
		mu.Lock()
		defer mu.Unlock()
		return seen[name]
	}
	return set, counts, func() { relayDelayForTest = nil }
}
