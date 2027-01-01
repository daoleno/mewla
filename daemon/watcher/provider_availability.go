package watcher

import (
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
)

// Provider availability: whether an agent family's model provider is
// answering right now, read only from what the agents themselves record.
//
// A provider that refuses every request (a rate limit, a 5xx, a dropped
// network) makes every turn of that family fail at once: Brain's, every
// Worker's, a scheduled action's. None of those failures is an outcome. While
// the family is unavailable Mewla holds still: Brain receives no new deliveries,
// a Worker's cut-off turn waits instead of being reported lost, and a scheduled
// action that never started waits instead of failing. One request per probe
// interval goes out for the whole family, and the first answer that family gets
// ends the outage: everything held continues. An answer counts when it comes,
// also in the middle of a turn: turns run for many minutes, and on 2027-01-01
// two single timeouts among 120 answers made an outage nothing ended, because
// no turn did.
//
// The evidence is the provider's own structured error record on a settled
// Activity, classified by ClassifyProviderError: only a transient error (rate
// limit, overload, 5xx, timeout, dropped connection) counts. A persistent
// error (sign-in, billing, a bad request) needs a person and is not an outage;
// an unclassified one is left to each caller's own handling.

// ProviderOutage is one agent family whose provider is refusing requests.
type ProviderOutage struct {
	// Provider is the agent family (claude, codex, pi, opencode, …).
	Provider string `json:"provider"`
	// Since is when the first refused request of this outage settled.
	Since time.Time `json:"since"`
	// Cause is the newest refusal in the provider's own words, for the log
	// and Brain, e.g. "rate_limit, HTTP 429: …".
	Cause string `json:"cause"`
	// Kind is the refusal in two words for a person: rate limit, overloaded,
	// server error, timeout or connection lost.
	Kind string `json:"kind"`
}

// ProviderRefusalKind names a transient refusal for a person, from the same
// structured code and status ClassifyProviderError reads.
func ProviderRefusalKind(failure ProviderActivityError) string {
	code := strings.ToLower(strings.TrimSpace(failure.Code))
	switch {
	case failure.HTTPStatus == 429 || strings.Contains(code, "rate_limit"):
		return "rate limit"
	case failure.HTTPStatus == 529 || strings.Contains(code, "overloaded"):
		return "overloaded"
	case failure.HTTPStatus == 408 || code == "timeout":
		return "timeout"
	case failure.HTTPStatus >= 500 || code == "server_error" || code == "api_error" || code == "internal_server_error":
		return "server error"
	case strings.Contains(code, "stream") || strings.Contains(code, "connection"):
		return "connection lost"
	default:
		return "error"
	}
}

const (
	// providerOutageFresh: a refusal older than this does not start an
	// outage. A Session that has sat on an old error for days says nothing
	// about the provider now.
	providerOutageFresh = 30 * time.Minute
)

// providerProbeIntervals spaces the requests that test an unavailable
// provider: one per interval for the whole family, the last one repeating.
var providerProbeIntervals = []time.Duration{5 * time.Minute, 10 * time.Minute, 20 * time.Minute, 30 * time.Minute}

type providerAvailabilityState struct {
	// first is a refusal seen with no success since; a second distinct one
	// makes it an outage (since), so one dropped request is not.
	first   time.Time
	since   time.Time
	lastErr time.Time
	lastOK  time.Time
	cause   string
	kind    string
	probes  int
	next    time.Time
}

func (s *providerAvailabilityState) active() bool { return s != nil && !s.since.IsZero() }

type providerAvailability struct {
	mu       sync.Mutex
	state    map[string]*providerAvailabilityState
	listener func()
	// sessions are this computer's Sessions as the last poll saw them, whose
	// agents' own records say when the family last got an answer.
	sessions []classifier.Worker
	lookedAt map[string]time.Time
	now      func() time.Time
}

// answersEvery spaces the looks for an answer while a family is suspected.
const answersEvery = 2 * time.Second

// observe takes one provider Activity observation of a Session of family
// provider and reports whether the family's availability changed.
func (a *providerAvailability) observe(provider string, observation ProviderActivityObservation, now time.Time) bool {
	provider = strings.TrimSpace(provider)
	settled := observation.SettledAt
	if provider == "" || observation.ProbeState != ProbeStateOK || settled.IsZero() || !providerActivityTerminal(observation.Status) {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.state == nil {
		a.state = map[string]*providerAvailabilityState{}
	}
	st := a.state[provider]
	if st == nil {
		st = &providerAvailabilityState{}
		a.state[provider] = st
	}
	if failure := observation.Error; failure != nil {
		if ClassifyProviderError(*failure) != ProviderErrorTransient || !settled.After(st.lastOK) || !settled.After(st.lastErr) {
			return false
		}
		st.lastErr, st.cause, st.kind = settled, ProviderErrorSummary(*failure), ProviderRefusalKind(*failure)
		if st.active() {
			return false
		}
		if now.Sub(settled) > providerOutageFresh {
			st.first = time.Time{}
			return false
		}
		if st.first.IsZero() {
			st.first = settled
			return false
		}
		st.since, st.probes = st.first, 0
		st.next = settled.Add(providerProbeIntervals[0])
		return true
	}
	if strings.TrimSpace(observation.Status) != "completed" {
		return false
	}
	return st.answered(settled)
}

// answered takes an answer the family got at at, and reports whether it ended
// an outage.
func (st *providerAvailabilityState) answered(at time.Time) bool {
	if !at.After(st.lastOK) {
		return false
	}
	st.lastOK = at
	if !at.After(st.lastErr) {
		return false
	}
	wasActive := st.active()
	st.first, st.since, st.probes, st.next = time.Time{}, time.Time{}, 0, time.Time{}
	return wasActive
}

// suspects are the families refused since their last answer, whose Sessions are
// due a look for a newer one.
func (a *providerAvailability) suspects(now time.Time) []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []string
	for provider, st := range a.state {
		if (st.active() || !st.first.IsZero()) && now.Sub(a.lookedAt[provider]) >= answersEvery {
			out = append(out, provider)
		}
	}
	return out
}

// newRefusal says whether observation is a refusal of provider the family has
// not counted yet.
func (a *providerAvailability) newRefusal(provider string, observation ProviderActivityObservation) bool {
	if observation.Error == nil || ClassifyProviderError(*observation.Error) != ProviderErrorTransient {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	st := a.state[provider]
	return st == nil || observation.SettledAt.After(st.lastErr)
}

func (a *providerAvailability) outage(provider string) (ProviderOutage, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	st := a.state[strings.TrimSpace(provider)]
	if !st.active() {
		return ProviderOutage{}, false
	}
	return ProviderOutage{Provider: strings.TrimSpace(provider), Since: st.since, Cause: st.cause, Kind: st.kind}, true
}

func (a *providerAvailability) outages() []ProviderOutage {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := []ProviderOutage{}
	for provider, st := range a.state {
		if st.active() {
			out = append(out, ProviderOutage{Provider: provider, Since: st.since, Cause: st.cause, Kind: st.kind})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Since.Before(out[j].Since) })
	return out
}

// probe grants one request to family provider: always while it is available,
// and once per probe interval while it is not. The second result is when the
// next probe is due (zero while available).
func (a *providerAvailability) probe(provider string, now time.Time) (bool, time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	st := a.state[strings.TrimSpace(provider)]
	if !st.active() {
		return true, time.Time{}
	}
	if now.Before(st.next) {
		return false, st.next
	}
	st.probes++
	st.next = now.Add(providerProbeIntervals[min(st.probes, len(providerProbeIntervals)-1)])
	return true, st.next
}

func (w *Watcher) availability() *providerAvailability {
	w.availabilityOnce.Do(func() {
		if w.providerAvailability == nil {
			w.providerAvailability = &providerAvailability{}
		}
	})
	return w.providerAvailability
}

// noteProviderObservation feeds one Session's provider observation to the
// family's availability and tells the listener when it changed.
func (w *Watcher) noteProviderObservation(command string, observation ProviderActivityObservation) {
	availability := w.availability()
	family := workerProviderFamily(command)
	if family == "" {
		return
	}
	// A refusal counts against the answers the family's other Sessions got.
	if availability.newRefusal(family, observation) {
		w.lookForAnswer(family)
	}
	if availability.observe(family, observation, availability.clock()) {
		w.providerAvailabilityChanged(family)
	}
}

// ProviderAnswerProbe is a ProviderActivityProbe that can say when one of these
// Sessions' agents last got an answer from its model, by the agent's own
// record: a reply, a thought or a tool call it wrote, never what was sent to it
// and never the record of a refusal. Zero when none says.
type ProviderAnswerProbe interface {
	LastProviderAnswer(workers []classifier.Worker, now time.Time) time.Time
}

// noteProviderAnswers keeps the Sessions of this poll and looks for an answer
// of every family that was refused since its last one.
func (w *Watcher) noteProviderAnswers(prepared []preparedPollWorker) {
	availability := w.availability()
	sessions := make([]classifier.Worker, 0, len(prepared))
	for _, item := range prepared {
		sessions = append(sessions, item.workerSnap)
	}
	availability.mu.Lock()
	availability.sessions = sessions
	availability.mu.Unlock()
	for _, family := range availability.suspects(availability.clock()) {
		w.lookForAnswer(family)
	}
}

func (w *Watcher) lookForAnswer(family string) {
	w.mu.RLock()
	probe, ok := w.providerActivityProbe.(ProviderAnswerProbe)
	w.mu.RUnlock()
	if !ok {
		return
	}
	availability := w.availability()
	now := availability.clock()
	availability.mu.Lock()
	if availability.lookedAt == nil {
		availability.lookedAt = map[string]time.Time{}
	}
	availability.lookedAt[family] = now
	var sessions []classifier.Worker
	for _, worker := range availability.sessions {
		if workerProviderFamily(worker.Command) == family {
			sessions = append(sessions, worker)
		}
	}
	availability.mu.Unlock()
	at := probe.LastProviderAnswer(sessions, now)
	if at.IsZero() {
		return
	}
	availability.mu.Lock()
	if availability.state == nil {
		availability.state = map[string]*providerAvailabilityState{}
	}
	st := availability.state[family]
	if st == nil {
		st = &providerAvailabilityState{}
		availability.state[family] = st
	}
	ended := st.answered(at)
	availability.mu.Unlock()
	if ended {
		w.providerAvailabilityChanged(family)
	}
}

func (a *providerAvailability) clock() time.Time {
	if a.now != nil {
		return a.now().UTC()
	}
	return time.Now().UTC()
}

// providerAvailabilityChanged says in the log, and to the listener, that the
// family became unavailable or answers again.
func (w *Watcher) providerAvailabilityChanged(family string) {
	availability := w.availability()
	if outage, unavailable := availability.outage(family); unavailable {
		logger.Warn("provider is refusing requests, work is held", "provider", family, "since", outage.Since.Format(time.RFC3339), "cause", outage.Cause)
	} else {
		logger.Info("provider answers again, held work continues", "provider", family)
	}
	availability.mu.Lock()
	listener := availability.listener
	availability.mu.Unlock()
	if listener != nil {
		go listener()
	}
}

// ObserveProviderOutcome accepts an agent-pushed settled Activity. Fast turns
// can finish between watcher polls, so their provider result must be recorded
// when the agent reports it.
func (w *Watcher) ObserveProviderOutcome(command string, observation ProviderActivityObservation) {
	w.noteProviderObservation(command, observation)
}

// providerFamilyDown says whether command's agent family is in an outage.
func (w *Watcher) providerFamilyDown(command string) bool {
	family := workerProviderFamily(command)
	if family == "" {
		return false
	}
	_, down := w.availability().outage(family)
	return down
}

// SetProviderAvailabilityListener installs what runs when an agent family's
// provider becomes unavailable or answers again (Brain's snapshot and lane).
func (w *Watcher) SetProviderAvailabilityListener(listener func()) {
	availability := w.availability()
	availability.mu.Lock()
	availability.listener = listener
	availability.mu.Unlock()
}

// ProviderFamily is the agent family a command runs ("" when unknown).
func ProviderFamily(command string) string { return workerProviderFamily(command) }

// ProviderOutage reports whether family provider is refusing requests now.
func (w *Watcher) ProviderOutage(provider string) (ProviderOutage, bool) {
	return w.availability().outage(provider)
}

// ProviderOutages lists every family whose provider is refusing requests now,
// oldest first.
func (w *Watcher) ProviderOutages() []ProviderOutage { return w.availability().outages() }

// ProviderProbe grants one request to family provider: always while it is
// available, once per probe interval for the whole family while it is not.
// next is when the following probe is due while it is unavailable.
func (w *Watcher) ProviderProbe(provider string, now time.Time) (granted bool, next time.Time) {
	return w.availability().probe(provider, now)
}
