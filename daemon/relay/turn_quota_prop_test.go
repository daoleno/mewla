package relay

import (
	"maps"
	"slices"
	"testing"

	"pgregory.net/rapid"
)

// Bug b40f5a9c8: a TURN quota was only counted once its allocation existed,
// so allocations asked at once on separate connections all passed a full
// quota. Property: over any interleaving of quota checks, allocations made
// and allocations deleted, the allocations made plus those admitted and not
// made yet never exceed a limit, in all, per route or per credential.
func TestPropTURNQuotaTakenWhenChecked(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		limits := TURNLimits{
			Allocations:              rapid.IntRange(1, 4).Draw(t, "all"),
			AllocationsPerRoute:      rapid.IntRange(1, 3).Draw(t, "route"),
			AllocationsPerCredential: rapid.IntRange(1, 2).Draw(t, "cred"),
		}
		server := &TURNServer{limits: limits, byRoute: map[string]int{}, byCred: map[string]int{}}
		users := []string{"9:r1:a", "9:r1:b", "9:r2:c"}
		clients := []string{"1.1.1.1:1", "1.1.1.1:2", "2.2.2.2:1", "3.3.3.3:1"}

		pending := map[string]string{} // client -> username admitted, not made
		var made []string              // usernames of allocations that exist
		check := func() {
			total, route, cred := 0, map[string]int{}, map[string]int{}
			for _, user := range append(append([]string{}, made...), mapValues(pending)...) {
				total++
				route[turnRoute(user)]++
				cred[user]++
			}
			if total > limits.Allocations {
				t.Fatalf("%d allocations held, limit %d", total, limits.Allocations)
			}
			for r, n := range route {
				if n > limits.AllocationsPerRoute {
					t.Fatalf("route %s holds %d, limit %d", r, n, limits.AllocationsPerRoute)
				}
			}
			for c, n := range cred {
				if n > limits.AllocationsPerCredential {
					t.Fatalf("credential %s holds %d, limit %d", c, n, limits.AllocationsPerCredential)
				}
			}
		}
		t.Repeat(map[string]func(*rapid.T){
			"admit": func(t *rapid.T) {
				client := rapid.SampledFrom(clients).Draw(t, "client")
				user := rapid.SampledFrom(users).Draw(t, "user")
				// A client's requests are served in turn: its earlier admitted
				// request that made nothing has failed.
				delete(pending, client)
				if server.admit(user, client) {
					pending[client] = user
				}
				check()
			},
			"made": func(t *rapid.T) {
				if len(pending) == 0 {
					t.Skip("nothing admitted")
				}
				client := rapid.SampledFrom(mapKeys(pending)).Draw(t, "client")
				server.created(pending[client], client)
				made = append(made, pending[client])
				delete(pending, client)
				check()
			},
			"deleted": func(t *rapid.T) {
				if len(made) == 0 {
					t.Skip("no allocation")
				}
				i := rapid.IntRange(0, len(made)-1).Draw(t, "i")
				server.deleted(made[i])
				made = append(made[:i], made[i+1:]...)
				check()
			},
		})
	})
}

func mapKeys(m map[string]string) []string { return slices.Sorted(maps.Keys(m)) }

func mapValues(m map[string]string) []string {
	values := make([]string, 0, len(m))
	for _, k := range mapKeys(m) {
		values = append(values, m[k])
	}
	return values
}
