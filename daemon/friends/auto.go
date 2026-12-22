package friends

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/atomicfile"
)

// Outcomes in the log.
const (
	AutoNothing = "nothing"
	AutoPosted  = "posted"
	AutoDraft   = "draft"
	AutoRefused = "refused"
	AutoQueued  = "queued"
	// AutoSkipped: made to post, but pacing or a lost file let it go.
	AutoSkipped = "skipped"
	// AutoFailed: a sitting that a step did not answer for.
	AutoFailed = "failed"
)

const (
	// autoSpacing is the least time between two auto posts: one a day, also
	// when yesterday's went out late.
	autoSpacing = 20 * time.Hour
	// autoWindow is how old a waiting post may get: older ones are never
	// posted, so a backlog never comes out in a burst.
	autoWindow = 24 * time.Hour
	// autoQueueMax is how many checked posts may wait for their turn.
	autoQueueMax = 3
	// autoRetryAfter is how long the creator waits after a sitting whose
	// model did not answer (on top of waiting for the next day).
	autoRetryAfter = 10 * time.Minute
	// autoKeep is how long the log remembers.
	autoKeep    = 60 * 24 * time.Hour
	autoKeepMax = 300
)

// AutoEntry is one line of the log: what became of one sitting. Brain reads
// it (mewla friends log) and the studio learns from the posts the person
// deleted.
type AutoEntry struct {
	At time.Time `json:"at"`
	// WorkID names the piece ("piece:<id>"); older lines name a Work.
	WorkID  string `json:"work_id"`
	Title   string `json:"title,omitempty"`
	Outcome string `json:"outcome"`
	Text    string `json:"text,omitempty"`
	Media   int    `json:"media,omitempty"`
	PostID  string `json:"post_id,omitempty"`
	DraftID string `json:"draft_id,omitempty"`
	Why     string `json:"why,omitempty"`
	// Format and Series name what kind of piece a post made alone was.
	Format string `json:"format,omitempty"`
	Series string `json:"series,omitempty"`
	// Sources are where the fact check confirmed the post's facts; they stay
	// here and never go out with the post.
	Sources []string `json:"sources,omitempty"`
	// Pieces are what became of every piece the sitting made.
	Pieces []PieceNote `json:"pieces,omitempty"`
	// Troubles are what went wrong without ending the sitting, such as no
	// image connection; Drawn is how many pictures it had drawn.
	Troubles []string `json:"troubles,omitempty"`
	Drawn    int      `json:"drawn,omitempty"`
	// Dir is the sitting's folder, kept a week: scripts and pictures of every
	// piece, posted or not.
	Dir string `json:"dir,omitempty"`
	// DeletedAt is when the person deleted this auto post.
	DeletedAt *time.Time `json:"deleted_at,omitempty"`
}

// autoWaiting is a checked post waiting for its turn under the pacing.
type autoWaiting struct {
	At      time.Time `json:"at"`
	WorkID  string    `json:"work_id"`
	Title   string    `json:"title,omitempty"`
	Text    string    `json:"text"`
	Media   []string  `json:"media,omitempty"`
	Why     string    `json:"why,omitempty"`
	Format  string    `json:"format,omitempty"`
	Series  string    `json:"series,omitempty"`
	Sources []string  `json:"sources,omitempty"`
	// What the log says of the sitting once the post is out.
	Pieces   []PieceNote `json:"pieces,omitempty"`
	Troubles []string    `json:"troubles,omitempty"`
	Drawn    int         `json:"drawn,omitempty"`
	Dir      string      `json:"dir,omitempty"`
	// Cleared is what the checks cleared, and all that may go out unread.
	Cleared *Cleared `json:"cleared,omitempty"`
	// Tried: it was sent once and no answer came, so it may be out already.
	Tried bool `json:"tried,omitempty"`
}

// entry is the log line of a waiting post, its outcome still to come.
func (w autoWaiting) entry(now time.Time) AutoEntry {
	return AutoEntry{
		At: now, WorkID: w.WorkID, Title: w.Title, Text: w.Text, Media: len(w.Media), Why: w.Why, Format: w.Format, Series: w.Series,
		Sources: w.Sources, Pieces: w.Pieces, Troubles: w.Troubles, Drawn: w.Drawn, Dir: w.Dir,
	}
}

// autoLedger is <state>/friends/auto.json.
type autoLedger struct {
	// Since: Works that finished before it are never considered. It is set
	// when Friends is turned on, so what finished before is not news.
	Since      time.Time `json:"since"`
	LastPostAt time.Time `json:"last_post_at,omitempty"`
	// LastSittingAt is when the creator last sat down to make something;
	// IdentityAt when it last wrote or revised its creator file.
	LastSittingAt time.Time `json:"last_sitting_at,omitempty"`
	IdentityAt    time.Time `json:"identity_at,omitempty"`
	// Interrupted counts the sittings in a row a stopping daemon cut short.
	Interrupted int           `json:"interrupted,omitempty"`
	Waiting     []autoWaiting `json:"waiting,omitempty"`
	// Ideas are the ideas of the last ideaKeep, made or not.
	Ideas []IdeaNote  `json:"ideas,omitempty"`
	Log   []AutoEntry `json:"log,omitempty"`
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

// autoMu keeps one change to auto.json from undoing another: a sitting takes
// many minutes, and meanwhile the person may turn Friends off or delete a post.
var autoMu sync.Mutex

// changeAuto changes auto.json as it is now and returns the result.
func (s *Store) changeAuto(change func(*autoLedger)) (autoLedger, error) {
	autoMu.Lock()
	defer autoMu.Unlock()
	ledger, err := s.loadAuto()
	if err != nil {
		return ledger, err
	}
	before, _ := json.Marshal(ledger)
	change(&ledger)
	if after, _ := json.Marshal(ledger); bytes.Equal(before, after) {
		return ledger, nil
	}
	return ledger, s.saveAuto(ledger)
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
	ideas := ledger.Ideas[:0]
	for _, idea := range ledger.Ideas {
		if idea.At.After(s.now().Add(-ideaKeep)) {
			ideas = append(ideas, idea)
		}
	}
	ledger.Ideas = ideas
	if err := s.ensure(); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(ledger, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(s.autoPath(), raw, 0o600)
}

// restartAuto drops posts waiting their turn, when Friends is turned on
// again: what was made while it was off is not posted.
func (s *Store) restartAuto() error {
	_, err := s.changeAuto(func(ledger *autoLedger) { ledger.Waiting = nil })
	return err
}

// AutoLog is the auto-post log, oldest first.
func (s *Store) AutoLog() ([]AutoEntry, error) {
	ledger, err := s.loadAuto()
	return ledger.Log, err
}

// NoteDeleted records that the person deleted a post. An auto post is
// marked in the log, so the next decisions see it was not wanted.
func (s *Store) NoteDeleted(postID string) (AutoEntry, bool, error) {
	if postID == "" {
		return AutoEntry{}, false, nil
	}
	var noted AutoEntry
	found := false
	_, err := s.changeAuto(func(ledger *autoLedger) {
		for i := range ledger.Log {
			if ledger.Log[i].PostID == postID && ledger.Log[i].Outcome == AutoPosted && ledger.Log[i].DeletedAt == nil {
				at := s.now().UTC()
				ledger.Log[i].DeletedAt = &at
				noted, found = ledger.Log[i], true
				return
			}
		}
	})
	return noted, found, err
}

// Auto is the creator at work: once a day at most, in its quiet hours, it
// sits down (Studio), and the piece it keeps, if any, is posted after the
// checks, kept as a draft, or nothing. The daemon paces it: today's cap,
// autoSpacing between posts, nothing that waited longer than autoWindow.
// Brain's turn is not involved.
type Auto struct {
	Local *Local
	// Works lists the Works that closed as done since a time: a source of
	// ideas, never the trigger.
	Works func(since time.Time) ([]FinishedWork, error)
	// Ask thinks (the creator file, ideas), Scout looks for public numbers on
	// the web and Make writes the scripts (neither sees anything private),
	// Critic judges and Check runs the privacy checks.
	Ask, Scout, Make, Critic, Check AskFunc
	// Facts checks a piece's facts on the web before it is kept.
	Facts AskFunc
	// Draw has an image model draw, and CanDraw says why it cannot tonight;
	// see Studio.
	Draw    DrawFunc
	CanDraw func(ctx context.Context) (pictures int, err error)
	// Told hears of every auto post and draft (the phone, Brain's Work).
	Told    func(AutoEntry)
	Now     func() time.Time
	Spacing time.Duration
	// Every is the least time between two sittings (default a day).
	Every time.Duration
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

// Pass sits down when a sitting is due and posts a piece waiting its turn
// if the pacing allows.
func (a *Auto) Pass(ctx context.Context) error {
	store := a.Local.store()
	state, err := store.State()
	if err != nil {
		return nil // Friends is off: nothing to do
	}
	return a.createPass(ctx, store, state, a.now())
}

// expire drops waiting posts older than the window.
func (l *autoLedger) expire(now time.Time) {
	kept := []autoWaiting{}
	for _, waiting := range l.Waiting {
		if now.Sub(waiting.At) > autoWindow {
			entry := waiting.entry(now)
			entry.Outcome, entry.Why = AutoSkipped, "waited a day for its turn"
			l.Log = append(l.Log, entry)
			continue
		}
		kept = append(kept, waiting)
	}
	l.Waiting = kept
}

// settle takes a post off the queue and logs what became of it.
func (l *autoLedger) settle(entry AutoEntry) {
	kept := []autoWaiting{}
	for _, waiting := range l.Waiting {
		if waiting.WorkID != entry.WorkID {
			kept = append(kept, waiting)
		}
	}
	l.Waiting, l.Log = kept, append(l.Log, entry)
}

// keepDraft keeps a piece for the person to read; entry names it.
func (a *Auto) keepDraft(ctx context.Context, store *Store, entry AutoEntry, plan Plan) AutoEntry {
	entry.Outcome, entry.Text, entry.Media, entry.Why = AutoDraft, plan.Text, len(plan.Media), plan.Why
	source := "Made on its own"
	if entry.Format != "" {
		source += ": " + entry.Format
	}
	prepare := a.Local.prepare()
	draft, err := store.AddDraftWithMedia(plan.Text, source, plan.Media, func(sources []string, dir string) ([]MediaFile, error) {
		return prepare(ctx, sources, dir)
	})
	if err != nil {
		entry.Outcome, entry.Why = AutoSkipped, plan.Why+"; could not keep the draft: "+err.Error()
		return entry
	}
	entry.DraftID = draft.ID
	return entry
}

// errTurnedOff: Friends was turned off while a post was on its way.
var errTurnedOff = errors.New("Friends was turned off")

// sameRun says whether Friends is still on and has been since state was read:
// what was made before it was turned off, even for a moment, is not posted.
func sameRun(store *Store, state State) bool {
	current, err := store.State()
	return err == nil && !current.Off && current.Handle == state.Handle && current.EnabledAt.Equal(state.EnabledAt)
}

// postWaiting posts the oldest waiting post when auto-post is on, today's
// cap has room and the last auto post is autoSpacing old. What goes out is
// what the checks cleared, byte for byte; anything else waits as a draft.
func (a *Auto) postWaiting(ctx context.Context, store *Store, state State, client *Client, now time.Time) error {
	ledger, err := store.loadAuto()
	if err != nil || len(ledger.Waiting) == 0 || !sameRun(store, state) {
		return err
	}
	// Asked again: a sitting takes long enough for the person to change it.
	callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	me, err := client.Me(callCtx)
	cancel()
	if err != nil {
		return fmt.Errorf("the service could not be reached: %w", err)
	}
	asDraft := func(waiting autoWaiting, why string) error {
		if waiting.Tried {
			// A draft of it could go out a second time.
			entry := waiting.entry(now)
			entry.Outcome, entry.Why = AutoSkipped, why+"; it was sent once without an answer and may be out already"
			_, err := store.changeAuto(func(l *autoLedger) { l.settle(entry) })
			return err
		}
		entry := a.keepDraft(ctx, store, waiting.entry(now), Plan{Outcome: PlanDraft, Text: waiting.Text, Media: waiting.Media, Why: why})
		_, err := store.changeAuto(func(l *autoLedger) { l.settle(entry) })
		if err == nil && entry.Outcome == AutoDraft && a.Told != nil {
			a.Told(entry)
		}
		return err
	}
	if !me.AutoPost {
		// Auto-post was turned off while these waited: they wait as drafts.
		for _, waiting := range ledger.Waiting {
			if err := asDraft(waiting, "auto-post was turned off"); err != nil {
				return err
			}
		}
		return nil
	}
	if me.AutoToday >= me.DailyCap || now.Sub(ledger.LastPostAt) < a.spacing() {
		return nil
	}
	waiting := ledger.Waiting[0]
	entry := waiting.entry(now)
	if why := waiting.unlikeCleared(); why != "" {
		return asDraft(waiting, why)
	}
	// The vocabulary may have grown while it waited.
	if findings := a.Local.Scrubber(state.Handle).Check(waiting.Cleared.Words); len(findings) > 0 {
		entry.Outcome, entry.Why = AutoRefused, (&RefusedError{Findings: findings}).Error()
	} else {
		still := func() error {
			if !sameRun(store, state) {
				return errTurnedOff
			}
			_, err := store.changeAuto(func(l *autoLedger) {
				for i := range l.Waiting {
					if l.Waiting[i].WorkID == waiting.WorkID {
						l.Waiting[i].Tried = true
					}
				}
			})
			return err
		}
		// The Work id is the client ref: a retry after a lost answer returns
		// the post that went out instead of making a second one.
		postCtx, cancel := context.WithTimeout(ctx, 15*time.Minute)
		var post Post
		if files := waiting.Cleared.Files; len(files) == 0 {
			if err = still(); err == nil {
				post, err = client.CreatePost(postCtx, waiting.Cleared.Text, "auto", clientRef(waiting.WorkID))
			}
		} else {
			post, err = a.Local.sendWithMedia(postCtx, client, waiting.Cleared.Text, "auto", clientRef(waiting.WorkID), waiting.Cleared.Dir, files, still)
		}
		cancel()
		var refused *MediaRefusedError
		switch {
		case errors.Is(err, errTurnedOff):
			return nil
		case errors.As(err, &refused), err != nil && isMissing(err):
			entry.Outcome, entry.Why = AutoSkipped, "its picture could not be sent: "+err.Error()
		case err != nil:
			// The service is down or refused for today: it waits.
			return fmt.Errorf("post for Work %s waits: %w", waiting.WorkID, err)
		default:
			entry.Outcome, entry.PostID = AutoPosted, post.ID
		}
	}
	if _, err := store.changeAuto(func(l *autoLedger) {
		l.settle(entry)
		if entry.Outcome == AutoPosted {
			l.LastPostAt = now
		}
	}); err != nil {
		return err
	}
	if entry.Outcome == AutoPosted && a.Told != nil {
		a.Told(entry)
	}
	return nil
}

// unlikeCleared says why a waiting post is not what the checks cleared, or "":
// one queued by an older version, or a picture file that changed since.
func (w autoWaiting) unlikeCleared() string {
	if w.Cleared == nil || w.Cleared.Rules != ClearedRules {
		return "it was checked under earlier rules"
	}
	if w.Cleared.Text != w.Text || len(w.Cleared.Files) != len(w.Media) {
		return "it is not what the checks cleared"
	}
	for _, file := range w.Cleared.Files {
		if !unchanged(filepath.Join(w.Cleared.Dir, file.File), file.SHA256) || file.Poster != nil {
			return "its picture is not the one the checks cleared"
		}
	}
	return ""
}

func unchanged(path, sum string) bool {
	raw, err := os.ReadFile(path)
	if err != nil || sum == "" {
		return false
	}
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:]) == strings.ToLower(sum)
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
