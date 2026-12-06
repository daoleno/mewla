package main

import (
	"github.com/daoleno/mewla/daemon/answered"
	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/computers"
	"github.com/daoleno/mewla/daemon/logonce"
	"github.com/daoleno/mewla/daemon/stats"
	"github.com/daoleno/mewla/daemon/watch"
)

// statsAttribution tells Stats what Brain knows about this computer's
// sessions (stats.Attribution): Brain's links and Work list, the person's own
// answers from the answered-request ledger, and how a folder maps to its
// repository (the same mapping Watch's projects use).
func statsAttribution(store *brain.Store, ledger *answered.Ledger) func() stats.Attribution {
	name := computers.FriendlyName()
	var failures logonce.Log
	return func() stats.Attribution {
		attribution, err := store.UsageAttribution()
		failures.Note("stats.attribution", err)
		for _, request := range ledger.List(answered.Filter{}) {
			if brain.PersonAnswered(request.By.Kind) && !request.AnsweredAt.IsZero() {
				attribution.Person = append(attribution.Person, request.AnsweredAt)
			}
		}
		attribution.RepoRoot = watch.RepoRoot
		attribution.Computer = name
		return attribution
	}
}
