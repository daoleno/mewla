package watcher

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
)

// ProviderProbeState distinguishes a successful read (possibly with no new
// fact) from a provably unlocatable or unreadable transcript source. Only
// loss states may drive the bounded provider-evidence session.uncertain;
// "no new fact yet" is never a loss.
type ProviderProbeState string

const (
	// ProbeStateOK means the probe read the provider source successfully;
	// the observation may carry no new fact (healthy, no evidence yet).
	ProbeStateOK ProviderProbeState = ""
	// ProbeStateUnlocatable means the transcript source cannot be found
	// (missing session file, missing rollout, absent session row).
	ProbeStateUnlocatable ProviderProbeState = "unlocatable"
	// ProbeStateUnreadable means the source exists but cannot be read or
	// parsed (stat/open/sqlite/parse failure, WAL lag past the reader guard).
	ProbeStateUnreadable ProviderProbeState = "unreadable"
)

// Loss reports whether the probe state is a bounded evidence loss (as opposed
// to a successful read with no new fact).
func (s ProviderProbeState) Loss() bool {
	return s == ProbeStateUnlocatable || s == ProbeStateUnreadable
}

// ProviderActivityObservation is a provider-neutral view of daemon/work's
// native Activity. Watcher consumes it through an injected probe so the work
// package remains the single parser and lifecycle truth owner. It is
// diagnostic evidence only: the canonical per-turn reducer (brain.Store) is
// the only lifecycle state machine.
type ProviderActivityObservation struct {
	ID        string
	Status    string
	StartedAt time.Time
	SettledAt time.Time
	// ProgressAt is source event time, never the time a cached status was read.
	ProgressAt time.Time
	// AsleepUntil is set while the turn sleeps by its own choice: it writes
	// nothing until then, and is as alive as a turn that writes (Lively).
	AsleepUntil          time.Time
	AdmissionStream      string
	AdmissionID          string
	AdmissionTurnID      string
	AdmissionCursor      uint64
	AdmissionAt          time.Time
	InputSHA256          string
	InputUnwrappedSHA256 string
	Structured           bool
	FallbackAllowed      bool
	// AgentReported marks an observation the agent pushed itself (its hooks or
	// app-server: a turn it ended is a turn it said it ended), not one read
	// back from its transcript or screen.
	AgentReported bool
	// ProbeState is the channel-health classification of this observation:
	// OK (read succeeded, possibly no new fact) vs unlocatable/unreadable.
	ProbeState ProviderProbeState
	// TerminalActivities contains bounded provider-native terminal metadata
	// from the same durable source. It lets the watcher reconcile the exact
	// ActivityID already recorded on a canonical turn even after a reusable
	// provider session has advanced to a later native activity. No transcript
	// text is carried here.
	TerminalActivities []ProviderTerminalActivity
	// Error is the provider's own structured error record that settled the
	// current Activity, if any. A transport drop can settle as completed.
	Error *ProviderActivityError
	// CompactedAt is when the provider last compacted the conversation (zero
	// when it never did, or does not record it).
	CompactedAt time.Time
	// CompactFailedAt is when a compaction the provider was asked for last
	// failed, and CompactFailure what it said.
	CompactFailedAt time.Time
	CompactFailure  string
	// LastMessage is what the agent last said in the turn it is in or just
	// ended: zero when the newest message of its conversation was sent to it.
	// Only a transcript read fills it (ProbeProviderTranscript); a Session on
	// another computer is read there and answers with it.
	LastMessage AgentMessage
}

// AgentMessage is one message of an agent's own conversation. ID names it, so
// the same message read twice is told from a later one with the same words.
type AgentMessage struct {
	ID   string
	Text string
}

// Lively says a running turn moved within grace, or sleeps until a time not
// yet passed by that long.
func (o ProviderActivityObservation) Lively(now time.Time, grace time.Duration) bool {
	if o.ProgressAt.After(now) {
		return false
	}
	oldest := now.Add(-grace)
	return !o.ProgressAt.Before(oldest) || !o.AsleepUntil.IsZero() && !o.AsleepUntil.Before(oldest)
}

// ProviderActivityError mirrors the provider-native error record: category
// code, upstream HTTP status when recorded, and the one-line message.
type ProviderActivityError struct {
	Code       string
	HTTPStatus int
	Message    string
}

type ProviderTerminalActivity struct {
	ID        string
	Status    string
	StartedAt time.Time
	SettledAt time.Time
}

type ProviderActivityProbe interface {
	ObserveProviderActivity(worker classifier.Worker, now time.Time) ProviderActivityObservation
	ForgetProviderActivity(workerID string)
}

// ProviderTranscriptProbe is a ProviderActivityProbe that can also answer from
// the agent's own transcript alone, for the facts only the transcript records:
// an API error's HTTP status and a compaction. (Claude's StopFailure hook says
// "invalid_request" for a request too large to send, with no status, and no
// hook reports a compaction.)
type ProviderTranscriptProbe interface {
	ObserveProviderTranscript(worker classifier.Worker, now time.Time) ProviderActivityObservation
}

func delegatedTurnIdentity(identity targetProcessIdentity) string {
	raw := fmt.Sprintf(
		"%s\x00%d\x00%d\x00%d\x00%d\x00%d\x00%d",
		identity.Command,
		identity.PanePID,
		identity.PaneStart,
		identity.ForegroundID,
		identity.ForegroundStart,
		identity.ProcessID,
		identity.ProcessStart,
	)
	sum := sha256.Sum256([]byte(raw))
	return fmt.Sprintf("%x", sum[:])
}

// sameRecordedProcess reports whether a recorded Turn identity names the
// process observed now. Besides an exact match it accepts the one other
// reading the same process can have produced: the same pane, foreground and
// provider pids and start times with only the bare command name, which is
// what a launch records when it reads the process before the kernel has made
// its command line readable ("claude" for "claude --session-id X"). Any other
// difference is a different process.
func sameRecordedProcess(recorded string, current targetProcessIdentity) bool {
	recorded = strings.TrimSpace(recorded)
	if recorded == "" {
		return false
	}
	if recorded == delegatedTurnIdentity(current) {
		return true
	}
	bare := current
	bare.Command = bareProcessCommand(current.Command)
	return bare.Command != current.Command && recorded == delegatedTurnIdentity(bare)
}

// bareProcessCommand is the command an identity carries when its process's
// command line could not be read: the provider name alone.
func bareProcessCommand(command string) string {
	fields := strings.Fields(command)
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

// ProviderSleepProbe also says, from what the agent pushed and without reading
// anything, until when a Session's running turn sleeps in a mode made for it
// (Codex's Persistent): every Session's list row shows it, not only a
// delegated Worker's.
type ProviderSleepProbe interface {
	AsleepUntil(sessionID string) time.Time
}

// ProviderFactSourceID derives the stable provider source identity for the
// frozen deterministic FactID formula (C.3.1): the adapter's native durable
// event/message identity plus its monotone cursor. No wall-clock observation
// time and no per-run UUID appear, so restart re-read and reordered replay
// dedupe identically.
func ProviderFactSourceID(sessionID string, observation ProviderActivityObservation) string {
	return fmt.Sprintf(
		"provider\x00%s\x00%s\x00%s\x00%d",
		strings.TrimSpace(sessionID),
		firstNonEmptyString(observation.AdmissionStream, "stream"),
		firstNonEmptyString(observation.ID, observation.AdmissionID),
		observation.AdmissionCursor,
	)
}

func AdmissionFromObservation(observation ProviderActivityObservation) TurnAdmission {
	admissionAt := observation.AdmissionAt
	if admissionAt.IsZero() {
		// Adapters without a dedicated admission timestamp anchor the window
		// on the activity start: the input began before the activity.
		admissionAt = observation.StartedAt
	}
	return TurnAdmission{
		Stream: strings.TrimSpace(observation.AdmissionStream),
		ID:     strings.TrimSpace(observation.AdmissionID),
		Cursor: observation.AdmissionCursor,
		SHA256: strings.TrimSpace(observation.InputSHA256),
		At:     admissionAt.UTC(),
	}
}
