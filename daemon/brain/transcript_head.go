package brain

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/work"
)

// A Codex Host's transcript read is bounded (its last 4 MiB, its newest 240
// events). When Chat binds the transcript late, after a wrong binding has
// held it while the right file grew past those bounds, the replies at its
// start were never read, and no later read reaches them.
//
// RepairTranscriptHead is the operator's repair for that one chat (mewla brain
// backfill-head): it reads the start of the current chat's verified Host
// transcript up to the earliest record the chat already holds, and plans the
// rows a chat bound from the start would hold. Nothing is written unless the
// operator applies the plan they were shown, by its id, and the plan read
// again under the store lock is still that plan; then the rows and the
// echoes they credit are written in one transaction.
//
// What a plan may hold is narrow: the chat must be the current one and name
// its start (brain_<unixnano>); the transcript must be the bound Host's own
// session, re-proved now, whose boundary record matches the row the chat holds
// for it; a record must carry its own time and fall after the chat's start;
// private Host turns stay hidden as in every read; a person's message only
// credits its admission; no id may already be stored anywhere; nothing is told
// as a new reply. Rows are keyed by the record's byte offset, as the tail read
// keys them, and a row a repair archived never comes back.

// HeadRepair outcomes beyond the work.CodexHead* reasons.
const (
	HeadRepairPlanned          = "planned"
	HeadRepairApplied          = "applied"
	HeadRepairNothing          = "nothing"
	HeadRepairNotCurrent       = "not_current_thread"
	HeadRepairChatWithoutStart = "chat_without_start"
	HeadRepairUnbound          = "no_verified_binding"
	HeadRepairNoAnchor         = "no_anchor"
	HeadRepairBindingMoved     = "binding_moved"
	HeadRepairAnchorMoved      = "anchor_moved"
	HeadRepairBoundary         = "boundary_mismatch"
	HeadRepairIDElsewhere      = "id_elsewhere"
	HeadRepairPlanMismatch     = "plan_mismatch"
)

// HeadRepair is what mewla brain backfill-head reports: counts, times and the
// plan's id, never a row's words, a path or a credential.
type HeadRepair struct {
	ThreadID string `json:"thread_id"`
	Outcome  string `json:"outcome"`
	// Plan names exactly the rows and credits planned; apply takes it back.
	Plan    string `json:"plan,omitempty"`
	Applied bool   `json:"applied"`
	// Replies are the assistant rows, Others the rest (updates, failures),
	// Credits the person messages whose echo is claimed.
	Replies int    `json:"replies"`
	Others  int    `json:"others"`
	Credits int    `json:"credits"`
	First   string `json:"first,omitempty"`
	Last    string `json:"last,omitempty"`
}

// RepairTranscriptHead plans (apply false) or applies the head repair of the
// current chat thread threadID. Apply needs the plan id a plan returned.
func (s *Service) RepairTranscriptHead(ctx context.Context, threadID, planID string, apply bool) (HeadRepair, error) {
	threadID = strings.TrimSpace(threadID)
	result := HeadRepair{ThreadID: threadID}
	refuse := func(outcome string) (HeadRepair, error) {
		result.Outcome = outcome
		return result, nil
	}
	if s == nil || s.store == nil {
		return result, fmt.Errorf("brain is not configured")
	}
	current, err := s.ChatThreadID()
	if err != nil {
		return result, err
	}
	if threadID == "" || threadID != strings.TrimSpace(current) {
		return refuse(HeadRepairNotCurrent)
	}
	if _, started := chatThreadStart(threadID); !started {
		return refuse(HeadRepairChatWithoutStart)
	}
	// The binding is the one the capture loop proves each second, for a Host
	// this daemon sees running: a saved path alone proves nothing.
	host, err := s.store.HostSession()
	if err != nil {
		return result, err
	}
	if strings.TrimSpace(host.ID) == "" || s.watcher == nil || s.watcher.GetWorker(host.ID) == nil {
		return refuse(HeadRepairUnbound)
	}
	identity, err := s.hostBoundProviderTranscriptIdentity()
	if err != nil {
		return result, err
	}
	provider := strings.TrimSpace(identity.Provider)
	if !identity.Bound() || (provider != work.WorkerProviderCodex && provider != "") ||
		strings.TrimSpace(identity.Path) == "" || strings.TrimSpace(identity.SessionID) == "" {
		return refuse(HeadRepairUnbound)
	}
	binding := hostTranscriptBinding{
		ThreadID:          threadID,
		Provider:          provider,
		ProviderSessionID: strings.TrimSpace(identity.SessionID),
		TranscriptPath:    strings.TrimSpace(identity.Path),
		ProviderDataRoot:  strings.TrimSpace(identity.DataRoot),
	}
	end, err := s.store.hostTranscriptHeadEnd(threadID, binding.ProviderSessionID)
	if err != nil {
		return result, err
	}
	if end == 0 {
		// Nothing of this transcript in the chat: nothing to match it by.
		return refuse(HeadRepairNoAnchor)
	}
	head, err := work.LoadCodexConversationHead(ctx, binding.TranscriptPath, binding.ProviderSessionID, end)
	if err != nil {
		return result, err
	}
	if head.Outcome != work.CodexHeadRead {
		return refuse(head.Outcome)
	}
	return s.store.repairHostTranscriptHead(binding, end, head, planID, apply)
}

// hostTranscriptHeadEnd is the earliest record of sessionID's transcript the
// thread holds (a row, or the echo an admission was credited with), as its
// marker; 0 when it holds none.
func (s *Store) hostTranscriptHeadEnd(threadID, sessionID string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	end, _, err := s.hostTranscriptHeadAnchorLocked(threadID, sessionID)
	return end, err
}

// hostTranscriptHeadAnchorLocked is hostTranscriptHeadEnd and the row that
// holds that record: the row itself, or the admission credited with it.
func (s *Store) hostTranscriptHeadAnchorLocked(threadID, sessionID string) (int, TimelineItem, error) {
	if err := s.loadTimelineCacheLocked(); err != nil {
		return 0, TimelineItem{}, err
	}
	end := 0
	var anchor TimelineItem
	note := func(id string, item TimelineItem) {
		if marker, ok := work.CodexEventMarker(id, sessionID); ok && (end == 0 || marker < end) {
			end, anchor = marker, item
		}
	}
	for _, item := range s.timelineCache.items {
		if strings.TrimSpace(item.ThreadID) != threadID {
			continue
		}
		note(item.ID, item)
		if IsBrainInputAdmission(item) {
			note(item.AdmissionEchoEventID, item)
		}
	}
	return end, anchor, nil
}

// headBoundaryMatches reports that the boundary record read from the
// transcript is the record the chat holds a row for: the same row, or the
// echo whose bytes the admission credited with it admitted.
func headBoundaryMatches(anchor TimelineItem, endID, threadID, sessionID string, boundary []work.CodexConversationEvent) bool {
	for _, event := range boundary {
		if strings.TrimSpace(event.ID) != endID {
			continue
		}
		if IsBrainInputAdmission(anchor) && strings.TrimSpace(anchor.AdmissionEchoEventID) == endID {
			if strings.TrimSpace(event.Kind) != timelineKindUserMessage {
				return false
			}
			want := admissionCorrelationDigest(anchor)
			for _, digest := range providerEventInputDigests(event) {
				if want != "" && digest == want {
					return true
				}
			}
			return false
		}
		item, ok := timelineItemFromProviderEvent(threadID, sessionID, event)
		if !ok {
			return false
		}
		item, err := normalizeTimelineItem(item)
		return err == nil && item.ID == anchor.ID && item.Kind == anchor.Kind &&
			item.Body == anchor.Body && item.CreatedAt.Equal(anchor.CreatedAt)
	}
	return false
}

// repairHostTranscriptHead re-proves binding, the anchor and the boundary
// record under the store lock, plans the head's rows and credits, and, when
// apply names that same plan, writes them in one transaction.
func (s *Store) repairHostTranscriptHead(binding hostTranscriptBinding, end int, head work.CodexHead, planID string, apply bool) (HeadRepair, error) {
	result := HeadRepair{ThreadID: binding.ThreadID}
	refuse := func(outcome string) (HeadRepair, error) {
		result.Outcome = outcome
		return result, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if current, err := s.hostTranscriptBindingCurrentLocked(binding); err != nil || !current {
		if err != nil {
			return result, err
		}
		return refuse(HeadRepairBindingMoved)
	}
	sessionID := binding.ProviderSessionID
	now, anchor, err := s.hostTranscriptHeadAnchorLocked(binding.ThreadID, sessionID)
	if err != nil {
		return result, err
	}
	if now != end {
		return refuse(HeadRepairAnchorMoved)
	}
	if !headBoundaryMatches(anchor, fmt.Sprintf("%s:%d", sessionID, end), binding.ThreadID, sessionID, head.Boundary) {
		return refuse(HeadRepairBoundary)
	}
	plan, err := s.materializeProviderEventsLocked(binding.ThreadID, head.Conversation, providerMaterialize{head: true, plan: true})
	if err != nil {
		return result, err
	}
	added := make([]TimelineItem, 0, len(plan.added))
	for _, item := range plan.added {
		item, err := normalizeTimelineItem(item)
		if err != nil {
			return result, err
		}
		if _, exists, err := s.timelineItemByIDLocked(item.ID); err != nil {
			return result, err
		} else if exists {
			// Stored in another thread: whose it is cannot be told.
			return refuse(HeadRepairIDElsewhere)
		}
		added = append(added, item)
	}
	if len(added) == 0 && len(plan.claims) == 0 {
		return refuse(HeadRepairNothing)
	}
	result.Plan, err = headPlanID(binding, end, head.Digest, added, plan.claims)
	if err != nil {
		return result, err
	}
	result.Credits = len(plan.claims)
	var first, last time.Time
	for _, item := range added {
		if item.Kind == timelineKindAssistantMessage {
			result.Replies++
		} else {
			result.Others++
		}
		if first.IsZero() || item.CreatedAt.Before(first) {
			first = item.CreatedAt
		}
		if item.CreatedAt.After(last) {
			last = item.CreatedAt
		}
	}
	if !first.IsZero() {
		result.First, result.Last = first.Format(time.RFC3339), last.Format(time.RFC3339)
	}
	if !apply {
		return refuse(HeadRepairPlanned)
	}
	if strings.TrimSpace(planID) != result.Plan {
		return refuse(HeadRepairPlanMismatch)
	}

	items, err := s.readAllTimelineItemsLocked()
	if err != nil {
		return result, err
	}
	items = append([]TimelineItem(nil), items...)
	if len(plan.claims) > 0 {
		admissions := s.readPresentationLocked().BrainInputAdmissions
		_, claims, next := reconcileThreadAdmissionEchoes(items, admissions, binding.ThreadID, sessionID, hostChatEvents(head.Conversation.Events))
		if !sameClaims(claims, plan.claims) {
			return refuse(HeadRepairPlanMismatch)
		}
		items = next
	}
	items = append(items, added...)
	// One transaction: the credits and every row, or nothing.
	if err := s.rewriteTimelineLocked(items); err != nil {
		return result, err
	}
	result.Applied = true
	result.Outcome = HeadRepairApplied
	return result, nil
}

func sameClaims(left, right map[string]string) bool {
	if len(left) != len(right) {
		return false
	}
	for key, value := range left {
		if right[key] != value {
			return false
		}
	}
	return true
}

// headPlanID names a plan by what it was read from and what it would write:
// the binding, the anchor, the digest of every byte the head read took (the
// records before the anchor and the anchor record), each row as it would be
// stored, and the credits. Records the tail read appends after the anchor do
// not change it; any change to a record before it does.
func headPlanID(binding hostTranscriptBinding, end int, readDigest string, added []TimelineItem, claims map[string]string) (string, error) {
	rows := make([]string, 0, len(added))
	for _, item := range added {
		raw, err := json.Marshal(item)
		if err != nil {
			return "", err
		}
		rows = append(rows, string(raw))
	}
	sort.Strings(rows)
	pairs := make([]string, 0, len(claims))
	for admission, echo := range claims {
		pairs = append(pairs, admission+"="+echo)
	}
	sort.Strings(pairs)
	digest := sha256.New()
	for _, part := range []string{binding.ThreadID, binding.ProviderSessionID, binding.TranscriptPath, fmt.Sprint(end), readDigest} {
		digest.Write([]byte(part))
		digest.Write([]byte{0})
	}
	for _, part := range append(rows, pairs...) {
		digest.Write([]byte(part))
		digest.Write([]byte{0})
	}
	return fmt.Sprintf("head-%x", digest.Sum(nil)[:8]), nil
}
