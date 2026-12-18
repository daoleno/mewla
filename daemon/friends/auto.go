package friends

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/atomicfile"
)

// Auto-post outcomes in the log.
const (
	AutoNothing = "nothing"
	AutoPosted  = "posted"
	AutoDraft   = "draft"
	AutoRefused = "refused"
	AutoQueued  = "queued"
	// AutoSkipped: decided to post, but pacing or a lost file let it go.
	AutoSkipped = "skipped"
)

const (
	// autoSpacing is the least time between two auto posts.
	autoSpacing = 3 * time.Hour
	// autoSettle is how long a Work stays done before it is considered, so a
	// runtime close Brain reopens at once never posts.
	autoSettle = 10 * time.Minute
	// autoWindow is how old a finished Work or a waiting post may get: older
	// ones are never posted, so a backlog never comes out in a burst.
	autoWindow = 24 * time.Hour
	// autoQueueMax is how many checked posts may wait for their turn.
	autoQueueMax = 3
	// autoRetryAfter is how long a decision the model did not answer stands
	// before the next try.
	autoRetryAfter = 10 * time.Minute
	// autoKeep is how long the log remembers.
	autoKeep    = 60 * 24 * time.Hour
	autoKeepMax = 300
)

// AutoEntry is one line of the auto-post log: what became of one finished
// Work. Brain reads it (mewla friends log) and the decision reads the posts
// the person deleted.
type AutoEntry struct {
	At      time.Time `json:"at"`
	WorkID  string    `json:"work_id"`
	Title   string    `json:"title,omitempty"`
	Outcome string    `json:"outcome"`
	Text    string    `json:"text,omitempty"`
	Media   int       `json:"media,omitempty"`
	PostID  string    `json:"post_id,omitempty"`
	DraftID string    `json:"draft_id,omitempty"`
	Why     string    `json:"why,omitempty"`
	// Format and Series name what kind of piece a post made alone was.
	Format string `json:"format,omitempty"`
	Series string `json:"series,omitempty"`
	// DeletedAt is when the person deleted this auto post.
	DeletedAt *time.Time `json:"deleted_at,omitempty"`
}

// autoWaiting is a checked post waiting for its turn under the pacing.
type autoWaiting struct {
	At     time.Time `json:"at"`
	WorkID string    `json:"work_id"`
	Title  string    `json:"title,omitempty"`
	Text   string    `json:"text"`
	Media  []string  `json:"media,omitempty"`
	Why    string    `json:"why,omitempty"`
	Format string    `json:"format,omitempty"`
	Series string    `json:"series,omitempty"`
}

// autoLedger is <state>/friends/auto.json.
type autoLedger struct {
	// Since: Works that finished before it are never considered. It is set
	// when Friends is turned on, so what finished before is not news.
	Since      time.Time `json:"since"`
	LastPostAt time.Time `json:"last_post_at,omitempty"`
	// LastSittingAt is when the creator last sat down to make something;
	// IdentityAt when it last wrote or revised its creator file.
	LastSittingAt time.Time     `json:"last_sitting_at,omitempty"`
	IdentityAt    time.Time     `json:"identity_at,omitempty"`
	Waiting       []autoWaiting `json:"waiting,omitempty"`
	Log           []AutoEntry   `json:"log,omitempty"`
}

func (s *Store) autoPath() string { return filepath.Join(s.Dir, "auto.json") }

func (s *Store) loadAuto() (autoLedger, error) {
	var ledger autoLedger
	raw, err := os.ReadFile(s.autoPath())
	if errors.Is(err, os.ErrNotExist) {
		return ledger, nil
	}
	if err != nil {
		return ledger, err
	}
	if err := json.Unmarshal(raw, &ledger); err != nil {
		// An unreadable log starts over from now rather than from the start.
		return autoLedger{}, nil
	}
	return ledger, nil
}

func (s *Store) saveAuto(ledger autoLedger) error {
	cutoff := s.now().Add(-autoKeep)
	kept := ledger.Log[:0]
	for _, entry := range ledger.Log {
		if entry.At.After(cutoff) {
			kept = append(kept, entry)
		}
	}
	if len(kept) > autoKeepMax {
		kept = kept[len(kept)-autoKeepMax:]
	}
	ledger.Log = kept
	if err := s.ensure(); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(ledger, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(s.autoPath(), raw, 0o600)
}

// restartAuto makes the next auto pass consider only Works that finish from
// now on, and drops posts waiting their turn.
func (s *Store) restartAuto() error {
	ledger, err := s.loadAuto()
	if err != nil {
		return err
	}
	ledger.Since, ledger.Waiting = s.now().UTC(), nil
	return s.saveAuto(ledger)
}

// AutoLog is the auto-post log, oldest first.
func (s *Store) AutoLog() ([]AutoEntry, error) {
	ledger, err := s.loadAuto()
	return ledger.Log, err
}

// NoteDeleted records that the person deleted a post. An auto post is
// marked in the log, so the next decisions see it was not wanted.
func (s *Store) NoteDeleted(postID string) (AutoEntry, bool, error) {
	ledger, err := s.loadAuto()
	if err != nil || postID == "" {
		return AutoEntry{}, false, err
	}
	for i := range ledger.Log {
		if ledger.Log[i].PostID == postID && ledger.Log[i].Outcome == AutoPosted && ledger.Log[i].DeletedAt == nil {
			at := s.now().UTC()
			ledger.Log[i].DeletedAt = &at
			return ledger.Log[i], true, s.saveAuto(ledger)
		}
	}
	return AutoEntry{}, false, nil
}

// Auto posts finished Work by itself: after a Work closes as done it asks
// the decision model (with the person's prompt) whether it makes a post,
// checks the post, and posts it, keeps it as a draft, or does nothing. The
// daemon paces it: today's cap, autoSpacing between posts, nothing older
// than autoWindow. Brain's turn is not involved.
type Auto struct {
	Local *Local
	// Works lists the Works that closed as done since a time.
	Works func(since time.Time) ([]FinishedWork, error)
	// Ask is the decision's model; Check the checks'.
	Ask, Check AskFunc
	// Told hears of every auto post and draft (the phone, Brain's Work).
	Told    func(AutoEntry)
	Now     func() time.Time
	Spacing time.Duration
	Settle  time.Duration

	// Make, when set, turns the creator on: instead of a decision per
	// finished Work, the agent sits down once every Every (default a day) in
	// its quiet hours and makes pieces (Studio); Works are only ideas. Ask
	// thinks, Make makes (it may read the public web), Critic judges.
	Make, Critic AskFunc
	Every        time.Duration
	// Quiet says whether now is in the creator's quiet hours (default 22:00
	// to 06:00 local time): it works while the person is not.
	Quiet func(time.Time) bool

	mu          sync.Mutex
	failedUntil time.Time
	wake        chan struct{}
}

func (a *Auto) now() time.Time {
	if a.Now != nil {
		return a.Now().UTC()
	}
	return time.Now().UTC()
}

func (a *Auto) spacing() time.Duration {
	if a.Spacing > 0 {
		return a.Spacing
	}
	return autoSpacing
}

func (a *Auto) settle() time.Duration {
	if a.Settle > 0 {
		return a.Settle
	}
	return autoSettle
}

// Poke asks for a pass soon, for example after a Work changed.
func (a *Auto) Poke() {
	a.mu.Lock()
	if a.wake == nil {
		a.wake = make(chan struct{}, 1)
	}
	wake := a.wake
	a.mu.Unlock()
	select {
	case wake <- struct{}{}:
	default:
	}
}

// Run passes every interval and when poked, until ctx ends.
func (a *Auto) Run(ctx context.Context, interval time.Duration) {
	a.mu.Lock()
	if a.wake == nil {
		a.wake = make(chan struct{}, 1)
	}
	wake := a.wake
	a.mu.Unlock()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-wake:
		}
		if err := a.Pass(ctx); err != nil && ctx.Err() == nil {
			autoPostChanges.Err(logger, slog.LevelWarn, "pass", "auto-post pass failed", err)
		}
	}
}

// Pass considers the Works that finished and are due, then posts the oldest
// waiting post if the pacing allows.
func (a *Auto) Pass(ctx context.Context) error {
	local := a.Local
	store := local.store()
	state, err := store.State()
	if err != nil {
		return nil // Friends is off: nothing to do
	}
	ledger, err := store.loadAuto()
	if err != nil {
		return err
	}
	now := a.now()
	if a.Make != nil {
		return a.createPass(ctx, store, state, ledger, now)
	}
	if ledger.Since.IsZero() {
		// The first look only sets the mark: what finished before is not news.
		ledger.Since = now
		return store.saveAuto(ledger)
	}
	due, err := a.due(ledger, now)
	if err != nil {
		return err
	}
	if len(due) == 0 && len(ledger.Waiting) == 0 {
		return nil // nothing to decide or post: the service is not asked
	}
	client, err := local.client()
	if err != nil {
		return err
	}
	callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	me, err := client.Me(callCtx)
	cancel()
	if err != nil {
		return fmt.Errorf("the service could not be reached: %w", err)
	}
	ledger.Waiting = a.expire(&ledger, now)
	if err := a.consider(ctx, store, state, me, &ledger, due, now); err != nil {
		autoPostChanges.Err(logger, slog.LevelWarn, "decision", "auto-post decision failed", err)
	}
	if err := store.saveAuto(ledger); err != nil {
		return err
	}
	return a.postWaiting(ctx, store, state, client, me, &ledger, now)
}

// expire drops waiting posts older than the window.
func (a *Auto) expire(ledger *autoLedger, now time.Time) []autoWaiting {
	kept := []autoWaiting{}
	for _, waiting := range ledger.Waiting {
		if now.Sub(waiting.At) > autoWindow {
			ledger.Log = append(ledger.Log, AutoEntry{At: now, WorkID: waiting.WorkID, Title: waiting.Title, Outcome: AutoSkipped, Text: waiting.Text, Why: "waited a day for its turn"})
			continue
		}
		kept = append(kept, waiting)
	}
	return kept
}

func (l *autoLedger) decided(workID string) bool {
	for _, entry := range l.Log {
		if entry.WorkID == workID {
			return true
		}
	}
	for _, waiting := range l.Waiting {
		if waiting.WorkID == workID {
			return true
		}
	}
	return false
}

// recent returns the posts made lately and the ones the person deleted, for
// the decision.
func (l *autoLedger) recent(now time.Time) (posted, deleted []string) {
	for i := len(l.Log) - 1; i >= 0; i-- {
		entry := l.Log[i]
		if entry.Outcome != AutoPosted {
			continue
		}
		if entry.DeletedAt != nil && len(deleted) < 10 {
			deleted = append(deleted, entry.Text)
		} else if entry.DeletedAt == nil && now.Sub(entry.At) < 14*24*time.Hour && len(posted) < 10 {
			posted = append(posted, entry.Text)
		}
	}
	return posted, deleted
}

// due lists the finished Works waiting for a decision, oldest first: done
// since the mark and within the window, settled, and not decided yet. While
// the decision model is failing, none is due.
func (a *Auto) due(ledger autoLedger, now time.Time) ([]FinishedWork, error) {
	a.mu.Lock()
	failedUntil := a.failedUntil
	a.mu.Unlock()
	if now.Before(failedUntil) || a.Works == nil {
		return nil, nil
	}
	since := ledger.Since
	if floor := now.Add(-autoWindow); since.Before(floor) {
		since = floor
	}
	works, err := a.Works(since)
	if err != nil {
		return nil, err
	}
	var out []FinishedWork
	for _, work := range works {
		if work.ID == "" || work.ClosedAt.Before(since) || now.Sub(work.ClosedAt) < a.settle() || ledger.decided(work.ID) {
			continue
		}
		out = append(out, work)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ClosedAt.Before(out[j].ClosedAt) })
	return out, nil
}

func (a *Auto) consider(ctx context.Context, store *Store, state State, me Me, ledger *autoLedger, works []FinishedWork, now time.Time) error {
	for _, work := range works {
		guidance, _, err := store.Prompt()
		if err != nil {
			return err
		}
		posted, deleted := ledger.recent(now)
		considerer := &Considerer{
			Ask: a.Ask, Check: a.Check, Scrub: a.Local.Scrubber(state.Handle).Check, Private: a.Local.PrivateNames(state.Handle), Public: a.Local.Public(),
			MediaAllowed: me.AutoMedia, Prepare: a.Local.prepare(), Scratch: store.scratch(),
		}
		decideCtx, cancel := context.WithTimeout(ctx, 6*time.Minute)
		plan, err := considerer.Consider(decideCtx, guidance, work, posted, deleted)
		cancel()
		if err != nil {
			a.mu.Lock()
			a.failedUntil = now.Add(autoRetryAfter)
			a.mu.Unlock()
			return fmt.Errorf("Work %s: %w (next try in %s)", work.ID, err, autoRetryAfter)
		}
		entry := AutoEntry{At: now, WorkID: work.ID, Title: clipText(work.Title, 120), Outcome: plan.Outcome, Text: plan.Text, Media: len(plan.Media), Why: plan.Why}
		switch plan.Outcome {
		case PlanPost:
			if !me.AutoPost {
				plan.Why = "auto-post is off"
				entry = a.keepDraft(ctx, store, work, plan, now)
				break
			}
			waiting := autoWaiting{At: now, WorkID: work.ID, Title: entry.Title, Text: plan.Text, Media: plan.Media, Why: plan.Why}
			if len(ledger.Waiting) >= autoQueueMax {
				oldest := ledger.Waiting[0]
				ledger.Log = append(ledger.Log, AutoEntry{At: now, WorkID: oldest.WorkID, Title: oldest.Title, Outcome: AutoSkipped, Text: oldest.Text, Why: "too many posts were waiting for their turn"})
				ledger.Waiting = ledger.Waiting[1:]
			}
			ledger.Waiting = append(ledger.Waiting, waiting)
			continue
		case PlanDraft:
			entry = a.keepDraft(ctx, store, work, plan, now)
		}
		ledger.Log = append(ledger.Log, entry)
		if entry.Outcome == AutoDraft && a.Told != nil {
			a.Told(entry)
		}
	}
	return nil
}

// keepDraft keeps a plan for the person to read.
func (a *Auto) keepDraft(ctx context.Context, store *Store, work FinishedWork, plan Plan, now time.Time) AutoEntry {
	entry := AutoEntry{At: now, WorkID: work.ID, Title: clipText(work.Title, 120), Outcome: AutoDraft, Text: plan.Text, Media: len(plan.Media), Why: plan.Why}
	prepare := a.Local.prepare()
	draft, err := store.AddDraftWithMedia(plan.Text, "Work: "+clipText(work.Title, 120), plan.Media, func(sources []string, dir string) ([]MediaFile, error) {
		return prepare(ctx, sources, dir)
	})
	if err != nil {
		entry.Outcome, entry.Why = AutoSkipped, plan.Why+"; could not keep the draft: "+err.Error()
		return entry
	}
	entry.DraftID = draft.ID
	return entry
}

// postWaiting posts the oldest waiting post when auto-post is on, today's
// cap has room and the last auto post is autoSpacing old.
func (a *Auto) postWaiting(ctx context.Context, store *Store, state State, client *Client, me Me, ledger *autoLedger, now time.Time) error {
	if len(ledger.Waiting) == 0 {
		return nil
	}
	if !me.AutoPost {
		// Auto-post was turned off while these waited: they wait as drafts.
		for _, waiting := range ledger.Waiting {
			entry := a.keepDraft(ctx, store, FinishedWork{ID: waiting.WorkID, Title: waiting.Title}, Plan{Outcome: PlanDraft, Text: waiting.Text, Media: waiting.Media, Why: "auto-post was turned off"}, now)
			ledger.Log = append(ledger.Log, entry)
		}
		ledger.Waiting = nil
		return store.saveAuto(*ledger)
	}
	if me.AutoToday >= me.DailyCap || now.Sub(ledger.LastPostAt) < a.spacing() {
		return nil
	}
	waiting := ledger.Waiting[0]
	entry := AutoEntry{At: now, WorkID: waiting.WorkID, Title: waiting.Title, Text: waiting.Text, Media: len(waiting.Media), Why: waiting.Why, Format: waiting.Format, Series: waiting.Series}
	// The vocabulary may have grown while it waited.
	if findings := a.Local.Scrubber(state.Handle).Check(waiting.Text); len(findings) > 0 {
		entry.Outcome, entry.Why = AutoRefused, (&RefusedError{Findings: findings}).Error()
	} else {
		// The Work id is the client ref: a retry after a lost answer returns
		// the post that went out instead of making a second one.
		postCtx, cancel := context.WithTimeout(ctx, 15*time.Minute)
		post, err := a.Local.postPrepared(postCtx, client, waiting.Text, "auto", clientRef(waiting.WorkID), waiting.Media, a.Local.prepare())
		cancel()
		var refused *MediaRefusedError
		switch {
		case errors.As(err, &refused), err != nil && isMissing(err):
			entry.Outcome, entry.Why = AutoSkipped, "its picture could not be sent: "+err.Error()
		case err != nil:
			// The service is down or refused for today: it waits.
			return fmt.Errorf("post for Work %s waits: %w", waiting.WorkID, err)
		default:
			entry.Outcome, entry.PostID = AutoPosted, post.ID
			ledger.LastPostAt = now
		}
	}
	ledger.Waiting = ledger.Waiting[1:]
	ledger.Log = append(ledger.Log, entry)
	if err := store.saveAuto(*ledger); err != nil {
		return err
	}
	if entry.Outcome == AutoPosted && a.Told != nil {
		a.Told(entry)
	}
	return nil
}

func isMissing(err error) bool { return errors.Is(err, os.ErrNotExist) }

// clientRef names an auto post by its Work, within the service's 80 bytes.
func clientRef(workID string) string {
	ref := "auto:" + workID
	if len(ref) > 80 {
		ref = "auto:" + promptDigest(workID)[:40]
	}
	return ref
}

func (s *Store) scratch() string {
	dir := filepath.Join(s.Dir, "scratch")
	_ = os.MkdirAll(dir, 0o700)
	return dir
}

// prepare is the media preparation in use.
func (l *Local) prepare() func(ctx context.Context, sources []string, dir string) ([]MediaFile, error) {
	if l.Prepare != nil {
		return l.Prepare
	}
	return prepareAll
}

// PrivateNames are this computer's private names, for the privacy check.
func (l *Local) PrivateNames(owner string) []string {
	vocabulary := l.Scrubber(owner).Vocabulary
	seen := map[string]bool{}
	allowed := map[string]bool{}
	for _, name := range vocabulary.Allow {
		allowed[squash(name)] = true
	}
	var out []string
	for _, term := range vocabulary.Terms {
		key := strings.ToLower(strings.TrimSpace(term))
		if len([]rune(key)) < 3 || seen[key] || allowed[squash(term)] {
			continue
		}
		seen[key] = true
		out = append(out, term)
		if len(out) >= 200 {
			break
		}
	}
	return out
}
