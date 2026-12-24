package brain

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/lifecycle"
	"github.com/daoleno/mewla/daemon/watcher"
)

// A delegated signal Turn is settled only by the Worker's own report, and a
// provider turn that ends without one is only a provisional hint (one row per
// Turn, so every later end within the same Turn adds nothing). Brain hears of
// a silent Worker from the stall supervisor or the lease sweep, and both wait
// for as long as the Worker's own background shell, agent or monitor runs.
// Case 12-10 (Work 0467588c): a Worker checked in `running`, then ended its
// turn with "Still waiting on Brain:" and three questions; a leftover shell
// kept it "waiting" and Brain heard nothing for four hours.
//
// Two notices close that gap. Both open a session.needs_input review and keep
// the Attempt: the Worker is not released, Brain answers it (worker send) or
// lets it continue.
//
//   - asked: the progress judge reads that the last message of an ended turn
//     leaves Brain something to answer (progress_judge.go, waiting_on_brain).
//   - idle: the Worker's provider turn ended, its own check-in ran out, and
//     only its background work keeps it from being released (the sweep).
//
// An idle notice is raised once per provider turn end and an asked one once per
// message, so a "continue" from Brain is not answered by the same notice again.
// An ask is only what the last message of the turn itself says: without that
// message (a computer that does not send it) none is read from reports, events
// or what was shown before (12-24, Work b9b123fd: a Worker on another computer
// asked Brain to review two merged PRs at the end of every turn).
const (
	idleNoticeAsked = "asked"
	idleNoticeIdle  = "idle"
)

type idleWorkerNotice struct {
	WorkID    string
	SessionID string
	TurnID    string
	// What and End: the notice kind and the provider turn end it is about.
	What string
	End  watcher.ProviderActivityObservation
	// Said names the message an asked notice reads its ask from, and Asks is
	// that ask.
	Said string
	Asks string
	// Kind is the evidence row's kind: session.needs_input (asked) or
	// session.stale (idle).
	Kind    string
	Summary string
	At      time.Time
}

type idleWorkerNoticeDetails struct {
	SessionID string    `json:"session_id"`
	TurnID    string    `json:"turn_id"`
	Reason    string    `json:"reason"`
	EndedAt   time.Time `json:"turn_ended_at"`
	Kept      bool      `json:"attempt_kept"`
	Asks      string    `json:"asks,omitempty"`
}

// providerEndKey names one provider turn end.
func providerEndKey(end watcher.ProviderActivityObservation) string {
	key := strconv.FormatInt(end.SettledAt.UTC().Unix(), 10)
	if id := strings.TrimSpace(end.ID); id != "" {
		key = id + "/" + key
	}
	return key
}

// providerTurnEnded reports a provider record whose last turn ended cleanly.
func providerTurnEnded(end watcher.ProviderActivityObservation) bool {
	return strings.TrimSpace(end.Status) == "completed" && !end.SettledAt.IsZero() && end.Error == nil
}

// raiseIdleWorker tells Brain once per provider turn end about a Worker that
// keeps its Work after its turn ended. Nothing is raised while another review
// of the Work is open (the next pass raises it once that one is answered), or
// when the Attempt is no longer exactly this Turn.
func (s *Store) raiseIdleWorker(notice idleWorkerNotice) (bool, error) {
	if s == nil || s.fsm == nil {
		return false, fmt.Errorf("brain store is not configured")
	}
	st, found := s.liveDelegatedAttempt(notice.SessionID, notice.TurnID)
	if !found || string(st.ID) != strings.TrimSpace(notice.WorkID) || st.Review != nil {
		return false, nil
	}
	// The review's Ref is the Turn and what the notice is about, the message
	// or else the turn end: the projected review takes its summary from the
	// evidence row scoped to that Ref.
	ref := notice.TurnID + "@" + notice.What + ":" + firstNonEmpty(notice.Said, providerEndKey(notice.End))
	details, err := json.Marshal(idleWorkerNoticeDetails{
		SessionID: notice.SessionID, TurnID: notice.TurnID, Reason: notice.What,
		EndedAt: notice.End.SettledAt.UTC(), Kept: true, Asks: notice.Asks,
	})
	if err != nil {
		return false, err
	}
	created, err := s.appendWorkAuditEvent(WorkEvent{
		WorkID: notice.WorkID, Kind: notice.Kind,
		DedupeKey:  sessionTurnEventDedupeKey(notice.SessionID, ref, notice.Kind),
		PayloadRef: "session:" + notice.SessionID, SourceName: notice.SessionID,
		Summary: notice.Summary, DetailsJSON: string(details), CreatedAt: notice.At.UTC(),
	})
	if err != nil || !created {
		return false, err
	}
	if _, err := s.fsm.OpenReview(st.ID, "session.needs_input", ref); err != nil {
		return false, err
	}
	return true, s.SyncWorkProjection(notice.WorkID)
}

// turnCheckIn is the Turn's own check-in deadline: extended only by the
// Worker's own reports (and its admission), never by the sweep's renewals of
// the lifecycle lease.
func (s *Store) turnCheckIn(sessionID, turnID string) (time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	turns, err := s.turnRecordsLocked()
	if err != nil {
		return time.Time{}, false
	}
	turn, found := turns.exact[turnRecordKey(strings.TrimSpace(sessionID), strings.TrimSpace(turnID))]
	if !found || turn.LeaseDeadline.IsZero() {
		return time.Time{}, false
	}
	return turn.LeaseDeadline, true
}

// noteIdleBehindBackgroundWork is the sweep's notice for a Worker it keeps
// because its background work runs: once its provider turn ended and its own
// check-in ran out (with the lease grace), Brain hears it, and the Worker
// keeps the Work.
func (s *Service) noteIdleBehindBackgroundWork(item Work, turn watcher.TurnSnapshot, end watcher.ProviderActivityObservation, now time.Time) {
	if !providerTurnEnded(end) {
		return
	}
	checkIn, ok := s.store.turnCheckIn(item.AttemptSessionID, turn.TurnID)
	if !ok || now.Before(checkIn.Add(lifecycle.LeaseGrace)) {
		return
	}
	summary := "The Worker's turn ended at " + end.SettledAt.UTC().Format("15:04 UTC") +
		" and it has not checked in since; its check-in ran out at " + checkIn.UTC().Format("15:04 UTC") +
		". A background shell, agent or monitor still runs in its Session, so it keeps the Work and is not released. " +
		"Read its last message: it may be waiting on Brain. Answer it with worker send, or let it continue."
	raised, err := s.store.raiseIdleWorker(idleWorkerNotice{
		WorkID: item.ID, SessionID: item.AttemptSessionID, TurnID: turn.TurnID,
		What: idleNoticeIdle, End: end, Kind: workEventKindStalled, Summary: summary, At: now,
	})
	if err != nil {
		passChanges.Err(logger, slog.LevelWarn, "idle notice "+item.ID, "idle Worker notice not raised", err, applog.Work(item.ID))
	} else if raised {
		logger.Info("idle Worker behind background work told to Brain", applog.Work(item.ID), applog.Session(item.AttemptSessionID))
	}
}

// workerSaid is the last message of the turn the live Worker of an open Work is
// in or just ended, read where its Session runs. It is nil for a Work with no
// such Worker, and zero when the Worker has said nothing since it was last
// written to or its computer does not send it.
func (s *Service) workerSaid(item Work) *watcher.AgentMessage {
	sessionID := strings.TrimSpace(item.AttemptSessionID)
	if item.Status == WorkDone || !item.AttemptDelegated || sessionID == "" || s.watcher == nil {
		return nil
	}
	observation, _ := s.watcher.ProbeProviderTranscript(sessionID)
	return &observation.LastMessage
}

// noteJudgedAsk raises what the progress judge read in said, the last message
// of the Worker's turn, as left for Brain to answer. Only a live signal Turn
// whose provider has ended counts, and only while said is still its last
// message: a judgment takes long enough for the Worker to be written to or to
// say more. A Worker that asked through its own report (a blocked Turn) already
// reached Brain.
func (s *Service) noteJudgedAsk(item Work, asks string, said *watcher.AgentMessage) {
	asks = judgedAsk(asks)
	if asks == "" || said == nil || said.ID == "" {
		return
	}
	turn, found, err := s.store.Turn(item.AttemptSessionID)
	if err != nil || !found || !turn.SignalProtocol || watcher.TurnTerminal(turn.Status) || turn.Status == watcher.TurnBlocked {
		return
	}
	end, found, err := s.watcher.ProbeProviderEvidence(item.AttemptSessionID)
	if err != nil || !found || !providerTurnEnded(end) {
		return
	}
	if now := s.workerSaid(item); now == nil || now.ID != said.ID {
		return
	}
	summary := "The Worker's turn ended at " + end.SettledAt.UTC().Format("15:04 UTC") +
		" with a question for Brain in its last message: " + judgeClip(asks, 600) +
		" It did not raise it in a report and keeps the Work. Answer it with worker send, or let it continue."
	raised, err := s.store.raiseIdleWorker(idleWorkerNotice{
		WorkID: item.ID, SessionID: item.AttemptSessionID, TurnID: turn.TurnID,
		What: idleNoticeAsked, End: end, Said: said.ID, Asks: asks, Kind: "session.needs_input", Summary: summary, At: s.nowUTC(),
	})
	if err != nil {
		logger.Warn("judged Worker ask not raised", applog.Work(item.ID), applog.Err(err))
	} else if raised {
		logger.Info("Worker's ended turn asks Brain", applog.Work(item.ID), applog.Session(item.AttemptSessionID))
	}
}

// runtimeNotices are the summaries of the asked and idle notices among events:
// the runtime's words about a Worker, never the Worker's own. The evidence row
// carries the details; the review projected from it only the summary.
func runtimeNotices(events []WorkEvent) map[string]idleWorkerNoticeDetails {
	notices := map[string]idleWorkerNoticeDetails{}
	for _, event := range events {
		var details idleWorkerNoticeDetails
		if event.DetailsJSON == "" || json.Unmarshal([]byte(event.DetailsJSON), &details) != nil || !details.Kept {
			continue
		}
		if details.Reason == idleNoticeAsked || details.Reason == idleNoticeIdle {
			notices[event.Summary] = details
		}
	}
	return notices
}

// handledAsksShown bounds the asks the judge is reminded of.
const handledAsksShown = 8

// handledAsks lists what Brain was asked about this Work and has handled,
// oldest first, each with what was noted when handling it, and returns the
// events that are not part of that list.
func handledAsks(item Work, events []WorkEvent, now time.Time) (lines []string, rest []WorkEvent) {
	notices := runtimeNotices(events)
	// A Worker's own ask is on its evidence row; the review handled later may
	// carry only its kind.
	reported, listed := "", map[string]bool{}
	for _, event := range events {
		if event.Kind != "session.needs_input" || event.CreatedAt.After(now) {
			continue
		}
		ask := event.Summary
		if ask == event.Kind {
			ask = ""
		}
		if event.HandledAt == nil || event.HandledAt.After(now) {
			// A notice's two rows share one time and may load in either order;
			// only a Worker's own ask is waited for by a later row.
			if _, notice := notices[ask]; ask != "" && !notice {
				reported = ask
			}
			continue
		}
		if ask == "" {
			ask, reported = reported, ""
		} else if ask == reported {
			reported = ""
		}
		if ask == "" {
			continue
		}
		notice, runtime := notices[ask]
		if runtime && notice.Reason == idleNoticeIdle {
			continue
		}
		listed[ask] = true
		if notice.Asks != "" {
			ask = notice.Asks
		}
		answer := "no note"
		if note := strings.TrimSpace(event.DispositionSummary); note != "" {
			answer = judgeClip(note, 300)
		}
		lines = append(lines, fmt.Sprintf("- at +%s: %s | handled: %s", progressDuration(event.CreatedAt.Sub(item.CreatedAt)), judgeClip(ask, 400), answer))
	}
	for _, event := range events {
		if event.Kind == "session.needs_input" && (listed[event.Summary] || event.HandledAt != nil && event.Summary == event.Kind) {
			continue
		}
		rest = append(rest, event)
	}
	if len(lines) > handledAsksShown {
		lines = lines[len(lines)-handledAsksShown:]
	}
	return lines, rest
}

// judgedAsk is the judge's waiting_on_brain with its placeholders for nothing
// read as nothing: a model writes `""`, "none" or "N/A" where it means empty
// (12-10 live: a review asked Brain the question `""`).
func judgedAsk(value string) string {
	value = strings.TrimSpace(strings.Trim(strings.TrimSpace(value), "\"'`“”‘’.()[]-–—"))
	switch strings.ToLower(value) {
	case "", "none", "n/a", "na", "nothing", "null", "empty", "no", "no question", "no questions":
		return ""
	}
	for _, r := range value {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return value
		}
	}
	return ""
}
