package trigger

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
)

// Event is what a Trigger appends to its Work.
type Event struct {
	WorkID      string
	Kind        string
	DedupeKey   string
	PayloadRef  string
	Summary     string
	DetailsJSON string
	Actionable  bool
}

// Recorded is the appended event; Actionable is false when the Work could
// not take a wake (it already has a typed wait or an owner).
type Recorded struct {
	ID         string
	Actionable bool
}

// Sink is the Work store the Trigger reports into (Brain's, in the daemon).
type Sink interface {
	Append(Event) (Recorded, error)
	// EventHandled says whether Brain handled the event; found is false
	// when the Work no longer has it.
	EventHandled(workID, eventID string) (handled, found bool, err error)
}

// A message sink can move on from an already delivered message when a
// follow-up is durably pending. An unconfirmed input keeps its exact lease.
type messageSink interface {
	AdvanceMessage(workID, eventID string) error
}

// Engine runs every Trigger's checks on one timer.
type Engine struct {
	store *Store
	sink  Sink
	run   RunFunc
	now   func() time.Time
	sem   chan struct{}
	wake  chan struct{}

	mu      sync.Mutex
	running map[string]bool
	// noticeTried paces notice retries of paused Triggers (they run no
	// checks to retry on).
	noticeTried map[string]time.Time
}

// MaxConcurrentChecks bounds checks running at once across all Triggers.
const MaxConcurrentChecks = 2

func NewEngine(store *Store, sink Sink, run RunFunc) *Engine {
	if run == nil {
		run = RunCheck
	}
	return &Engine{
		store: store, sink: sink, run: run, now: time.Now,
		sem: make(chan struct{}, MaxConcurrentChecks), wake: make(chan struct{}, 1),
		running: map[string]bool{}, noticeTried: map[string]time.Time{},
	}
}

// retryPausedNotice retries a paused Trigger's held notice at most once a
// minute, so a failing notice reaches Brain once the Work is free.
func (e *Engine) retryPausedNotice(id string, now time.Time) {
	e.mu.Lock()
	if last, ok := e.noticeTried[id]; ok && now.Sub(last) < time.Minute {
		e.mu.Unlock()
		return
	}
	e.noticeTried[id] = now
	e.mu.Unlock()
	item, err := e.store.Get(id)
	if err != nil || item.HeldNotice == nil {
		return
	}
	next := item
	e.retryNotice(&next)
	_, _ = e.store.Update(id, func(current *Trigger) (bool, bool, error) {
		current.HeldNotice, current.NoisyTold = next.HeldNotice, next.NoisyTold
		return true, false, nil
	})
}

// SetClock replaces the engine's clock (tests).
func (e *Engine) SetClock(now func() time.Time) {
	e.now = now
	e.store.now = now
}

func (e *Engine) Store() *Store { return e.store }

func (e *Engine) poke() {
	select {
	case e.wake <- struct{}{}:
	default:
	}
}

// Run checks each Trigger when it is due until ctx ends. It sleeps on one
// timer armed for the earliest due check, and looks again when a Trigger
// changes; a one-minute safety net covers a clock jump or sleep.
func (e *Engine) Run(ctx context.Context) {
	var pendingAt time.Time
	for {
		now := e.now()
		next := now.Add(time.Minute)
		drain := !now.Before(pendingAt)
		if drain {
			pendingAt = now.Add(10 * time.Second)
		}
		for _, item := range e.store.List() {
			if item.Paused && item.HeldNotice != nil {
				e.retryPausedNotice(item.ID, now)
			}
			due := item.NextCheckAt()
			if due.IsZero() || e.isRunning(item.ID) {
				continue
			}
			if !due.After(now) {
				e.start(ctx, item.ID, false)
				continue
			}
			// The check already found news. Do not wait another check
			// interval (up to a day), or run the check a second time.
			if item.Pending != nil {
				if drain {
					e.start(ctx, item.ID, true)
				}
				if pendingAt.Before(next) {
					next = pendingAt
				}
			}
			if due.Before(next) {
				next = due
			}
		}
		timer := time.NewTimer(max(next.Sub(now), 50*time.Millisecond))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		case <-e.store.Changed():
			timer.Stop()
		case <-e.wake:
			timer.Stop()
		}
	}
}

func (e *Engine) isRunning(id string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.running[id]
}

func (e *Engine) claim(id string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.running[id] {
		return false
	}
	e.running[id] = true
	return true
}

func (e *Engine) release(id string) {
	e.mu.Lock()
	delete(e.running, id)
	e.mu.Unlock()
	e.poke()
}

func (e *Engine) start(ctx context.Context, id string, pendingOnly bool) {
	if !e.claim(id) {
		return
	}
	go func() {
		defer e.release(id)
		select {
		case e.sem <- struct{}{}:
		case <-ctx.Done():
			return
		}
		defer func() { <-e.sem }()
		var err error
		if pendingOnly {
			err = e.sendPending(id)
		} else {
			_, err = e.checkOnce(ctx, id)
		}
		if err != nil && !errors.Is(err, ErrNotFound) && ctx.Err() == nil {
			logger.Warn("trigger check failed", applog.Err(err), "trigger", id)
		}
	}()
}

var ErrBusy = errors.New("a check of this Trigger is already running")

// CheckNow runs one check at once and returns what it did.
func (e *Engine) CheckNow(ctx context.Context, id string) (Trigger, Result, error) {
	item, err := e.store.Get(id)
	if err != nil {
		return Trigger{}, Result{}, err
	}
	if item.Paused {
		return item, Result{}, fmt.Errorf("%w: the Trigger is paused; resume it first", ErrInvalid)
	}
	if !e.claim(item.ID) {
		return item, Result{}, ErrBusy
	}
	defer e.release(item.ID)
	select {
	case e.sem <- struct{}{}:
	case <-ctx.Done():
		return item, Result{}, ctx.Err()
	}
	defer func() { <-e.sem }()
	return e.checkOnceResult(ctx, item.ID)
}

func (e *Engine) checkOnce(ctx context.Context, id string) (Trigger, error) {
	item, _, err := e.checkOnceResult(ctx, id)
	return item, err
}

func (e *Engine) checkOnceResult(ctx context.Context, id string) (Trigger, Result, error) {
	item, err := e.store.Get(id)
	if err != nil {
		return Trigger{}, Result{}, err
	}
	if item.Paused {
		return item, Result{}, nil
	}
	result := e.run(ctx, item)
	if ctx.Err() != nil {
		// The daemon is stopping: a check it cut short says nothing.
		return item, result, ctx.Err()
	}
	at := e.now().UTC()
	next := item
	if !result.Failed() && next.HeldNotice != nil && next.HeldNotice.Kind == KindFailing {
		// The check works again: a failing notice that never reached Brain
		// has nothing left for it to fix (the recovery record says what
		// happened), so it is not raised now either.
		next.HeldNotice = nil
	}
	// Commit, then wake. First what the Work already has to take: the held
	// notice and firing, as committed. An earlier wake whose commit failed
	// asks again under the same dedupe key, so it is the same event.
	held := e.settle(&next, at, effects{})
	// Then the check itself, as state only: nothing reaches the Work and no
	// payload file changes until it is committed.
	fx := e.apply(&next, result, at, held)
	saved, err := e.commitAndDeliver(next, at, fx)
	return saved, result, err
}

// sendPending shares the check's per-Trigger lock and commit-before-wake
// protocol. A restart finds the gathered outputs in the same row.
func (e *Engine) sendPending(id string) error {
	item, err := e.store.Get(id)
	if err != nil || item.Paused || item.Pending == nil {
		return err
	}
	at := e.now().UTC()
	if latest := item.LatestFiring(); latest.open() {
		if latest.EventID == "" {
			return nil // a held/uncertain firing retries under its own key
		}
		if sink, ok := e.sink.(messageSink); ok && item.Messages {
			if err := sink.AdvanceMessage(item.WorkID, latest.EventID); err != nil {
				return err
			}
		}
		if !e.refreshLatest(&item, at) {
			return nil
		}
	}
	drop := e.flush(&item, at)
	_, err = e.commitAndDeliver(item, at, effects{drop: drop})
	return err
}

func (e *Engine) commitAndDeliver(next Trigger, at time.Time, fx effects) (Trigger, error) {
	id := next.ID
	saved, err := e.store.Update(id, func(current *Trigger) (bool, bool, error) {
		mergeRuntime(current, next)
		return true, false, nil
	})
	if err != nil {
		return saved, err
	}
	next = saved
	before, _ := json.Marshal(next)
	e.settle(&next, at, fx)
	if after, _ := json.Marshal(next); string(after) == string(before) {
		return saved, nil
	}
	saved, err = e.store.Update(id, func(current *Trigger) (bool, bool, error) {
		mergeRuntime(current, next)
		return true, false, nil
	})
	return saved, err
}

// mergeRuntime copies what a check changed onto the current Trigger, which
// the person may have edited (paused, retitled) while the check ran.
func mergeRuntime(current *Trigger, next Trigger) {
	current.LastCheckedAt = next.LastCheckedAt
	current.LastOutputHash = next.LastOutputHash
	current.Failures = next.Failures
	current.FailingSince = next.FailingSince
	current.LastFailure = next.LastFailure
	current.Failing = next.Failing
	current.FailingNotifiedAt = next.FailingNotifiedAt
	current.GapFrom, current.GapTo = next.GapFrom, next.GapTo
	current.FireSeq = next.FireSeq
	current.Firings = next.Firings
	current.Pending = next.Pending
	current.Sent, current.Repeats = next.Sent, next.Repeats
	current.ChangedSince, current.ChangedRuns, current.NoisyTold = next.ChangedSince, next.ChangedRuns, next.NoisyTold
	current.NoticeSeq = next.NoticeSeq
	current.HeldNotice = next.HeldNotice
}

// effects are what a committed check still does outside the Trigger's row:
// record the recovery, delete the payloads of pruned firings.
type effects struct {
	recovered bool
	drop      []string
}

// delivery is what an attempt to hand a held firing or notice to the Work
// came to.
type delivery int

const (
	deliveryNone    delivery = iota // nothing held
	deliveryOpened                  // it is (or was) Brain's Review
	deliveryRefused                 // recorded as history: the Work could not take a wake
	deliveryFailed                  // no answer: it may have reached the Work
)

// apply records one check's result on t as state only. A changed output
// joins the held firing only when the Work has just refused that firing:
// after an attempt with no answer it may be with Brain already, so the
// output waits in Pending instead.
func (e *Engine) apply(t *Trigger, result Result, at time.Time, held delivery) effects {
	var fx effects
	last := t.LastCheckedAt
	if t.ResumedAt != nil && (last == nil || t.ResumedAt.After(*last)) {
		last = t.ResumedAt
	}
	if last != nil && at.Sub(*last) > GapFactor*t.Interval() {
		from := *last
		t.GapFrom, t.GapTo = &from, &at
	}
	t.LastCheckedAt = &at
	if result.Failed() {
		if t.Failures == 0 || t.FailingSince == nil {
			since := at
			t.FailingSince = &since
		}
		t.Failures++
		t.LastFailure = clip(result.Failure(), MaxStderrBytes+256)
		if t.Failures >= FailAfterChecks && at.Sub(*t.FailingSince) >= FailAfter &&
			(t.FailingNotifiedAt == nil || at.Sub(*t.FailingNotifiedAt) >= FailReminder) {
			t.Failing = true
			t.FailingNotifiedAt = &at
			payload := e.writeFile(t.ID, "failure.txt", fmt.Sprintf("# %s: %d failed checks in a row since %s\n# check: %s\n%s\n",
				at.Format(time.RFC3339), t.Failures, t.FailingSince.Format(time.RFC3339), t.Check, t.LastFailure))
			t.NoticeSeq++
			t.HeldNotice = &Notice{Kind: KindFailing, Seq: t.NoticeSeq, Payload: payload,
				Summary: fmt.Sprintf("Trigger %q keeps failing (%d checks in a row): %s", t.Title, t.Failures, failureLine(t.LastFailure))}
		}
		releaseRepeats(t, at, false, held)
		fx.drop = e.flush(t, at)
		return fx
	}
	fx.recovered = t.Failing
	t.Failures, t.FailingSince, t.LastFailure, t.Failing, t.FailingNotifiedAt = 0, nil, "", false, nil

	output := strings.TrimRight(result.Stdout, " \t\r\n")
	if strings.TrimSpace(output) == "" {
		output = ""
	}
	if output != "" && result.Truncated {
		output += fmt.Sprintf("\n[output cut at %d KiB]", MaxOutputBytes/1024)
	}
	hash := ""
	if output != "" {
		hash = outputHash(output)
	}
	changed := hash != t.LastOutputHash
	t.LastOutputHash = hash
	// Printing nothing is a check saying so: it ends the run of changes.
	noteChurn(t, changed && hash != "", at)
	// What this check brings that Brain has not just been sent.
	var news *Output
	if changed && hash != "" {
		if wentRecently(t, hash, at) {
			keepRepeat(t, Output{At: at, Text: output})
		} else {
			news = &Output{At: at, Text: output}
		}
	}
	// Repeats go first, so what Brain reads ends with what is printed now.
	releaseRepeats(t, at, news != nil, held)
	if news != nil {
		noteSent(t, hash, at)
		gather(t, *news, held)
	}
	fx.drop = e.flush(t, at)
	return fx
}

// wentRecently says an output went on to Brain within RepeatWindow of at.
func wentRecently(t *Trigger, hash string, at time.Time) bool {
	return slices.ContainsFunc(t.Sent, func(sent Sent) bool { return sent.Hash == hash && at.Sub(sent.At) < RepeatWindow })
}

// noteSent records that an output goes on to Brain now, and drops the records
// whose window is over.
func noteSent(t *Trigger, hash string, at time.Time) {
	var kept []Sent
	for _, sent := range t.Sent {
		if sent.Hash != hash && at.Sub(sent.At) < RepeatWindow {
			kept = append(kept, sent)
		}
	}
	t.Sent = append(kept, Sent{Hash: hash, At: at})
}

func outputHash(output string) string {
	sum := sha256.Sum256([]byte(output))
	return hex.EncodeToString(sum[:])
}

func keepRepeat(t *Trigger, output Output) {
	t.Repeats = append(t.Repeats, output)
	for size := outputsSize(t.Repeats); size > MaxPayloadBytes && len(t.Repeats) > 1; size = outputsSize(t.Repeats) {
		t.Repeats = t.Repeats[1:]
	}
}

// releaseRepeats sends the kept repeats on with whatever goes anyway (news, a
// gathered change, a firing not yet with Brain), or on their own once one's
// window is over, whatever the check prints by then.
func releaseRepeats(t *Trigger, at time.Time, news bool, held delivery) {
	latest := t.LatestFiring()
	going := news || t.Pending != nil || latest.open() && latest.EventID == "" && held == deliveryRefused && len(latest.Held) > 0
	due := slices.ContainsFunc(t.Repeats, func(o Output) bool { return !wentRecently(t, outputHash(o.Text), at) })
	if !going && !due {
		return
	}
	for _, output := range t.Repeats {
		noteSent(t, outputHash(output.Text), at)
		gather(t, output, held)
	}
	t.Repeats = nil
}

// noteChurn counts checks in a row with a new output each, and holds one
// notice for Brain when that shows the check itself is wrong.
func noteChurn(t *Trigger, changed bool, at time.Time) {
	if !changed {
		t.ChangedSince, t.ChangedRuns = nil, 0
		return
	}
	if t.ChangedSince == nil {
		since := at
		t.ChangedSince = &since
	}
	t.ChangedRuns++
	if t.NoisyTold || t.HeldNotice != nil || t.Interval() >= NoisyAfter ||
		t.ChangedRuns < NoisyChecks || at.Sub(*t.ChangedSince) < NoisyAfter {
		return
	}
	t.HeldNotice = &Notice{Kind: KindNoisy, Seq: 1, Summary: fmt.Sprintf(
		"Trigger %q printed something different on each of its last %d checks, since %s: the check is badly written (it likely prints a time, a count or an order that always changes). Its news still reaches you; replace it with a check that prints only what matters.",
		t.Title, t.ChangedRuns, t.ChangedSince.Format("15:04 UTC"))}
}

// settle hands the Work what the committed t holds for it: the held notice,
// then the held firing, then the recovery record; then it deletes pruned
// payloads. It reports the held firing's delivery.
func (e *Engine) settle(t *Trigger, at time.Time, fx effects) delivery {
	e.refreshLatest(t, at)
	e.retryNotice(t)
	result := deliveryNone
	if latest := t.LatestFiring(); latest.open() && latest.EventID == "" {
		result = e.deliver(t, latest, at)
	}
	if fx.recovered {
		e.sendNotice(t, Notice{Kind: KindRecovered, Seq: t.NoticeSeq, Summary: fmt.Sprintf("Trigger %q checks again.", t.Title)}, false)
	}
	for _, path := range fx.drop {
		_ = os.Remove(path)
	}
	return result
}

// refreshLatest asks the Work whether Brain handled the newest firing.
func (e *Engine) refreshLatest(t *Trigger, at time.Time) bool {
	latest := t.LatestFiring()
	if !latest.open() || latest.EventID == "" || e.sink == nil {
		return false
	}
	handled, found, err := e.sink.EventHandled(t.WorkID, latest.EventID)
	switch {
	case err != nil:
		return false
	case !found:
		latest.Lost = true
	case handled:
		when := at
		latest.HandledAt = &when
	default:
		return false
	}
	return true
}

// gather adds a changed output to the next wake. A held firing the Work has
// just refused (it has not reached Brain, so nobody read it) takes it;
// otherwise it waits in Pending for the firing Brain holds now, so nothing it
// already read changes under it and nothing gathered meanwhile is lost.
func gather(t *Trigger, output Output, held delivery) {
	if latest := t.LatestFiring(); latest.open() && latest.EventID == "" && held == deliveryRefused && len(latest.Held) > 0 {
		latest.hold([]Output{output})
		return
	}
	if t.Pending == nil {
		t.Pending = &Pending{Since: output.At}
	}
	t.Pending.Outputs = append(t.Pending.Outputs, output)
	for size := outputsSize(t.Pending.Outputs); size > MaxPayloadBytes && len(t.Pending.Outputs) > 1; size = outputsSize(t.Pending.Outputs) {
		t.Pending.Outputs = t.Pending.Outputs[1:]
	}
}

func outputsSize(outputs []Output) int {
	size := 0
	for _, output := range outputs {
		size += len(output.Text) + 40
	}
	return size
}

// flush turns pending outputs into a new firing once the previous one is
// handled, as state: its number and outputs are committed before any event
// carries its dedupe key. It returns the payloads of pruned firings.
func (e *Engine) flush(t *Trigger, at time.Time) []string {
	if t.Pending == nil || len(t.Pending.Outputs) == 0 || t.LatestFiring().open() {
		return nil
	}
	t.FireSeq++
	firing := Firing{Seq: t.FireSeq, At: at}
	firing.Payload = filepath.Join(e.store.Dir(t.ID), "fires", strconv.Itoa(firing.Seq)+".txt")
	firing.hold(t.Pending.Outputs)
	t.Pending = nil
	t.Firings = append(t.Firings, firing)
	return e.prune(t)
}

// hold adds outputs to a firing that has not reached Brain, up to
// MaxPayloadBytes; past it they are counted and left out.
func (f *Firing) hold(outputs []Output) {
	for _, output := range outputs {
		if f.Cut || outputsSize(f.Held)+len(output.Text)+40 > MaxPayloadBytes {
			f.Cut = true
		} else {
			f.Held = append(f.Held, output)
		}
		f.Outputs++
	}
}

// deliver writes the held firing's payload whole from its committed outputs
// and raises its event. The dedupe key moves to a new try only after the
// Work answered that it could not take the wake; after no answer the same
// key asks again, so an event that did reach the Work is the same event.
func (e *Engine) deliver(t *Trigger, firing *Firing, at time.Time) delivery {
	// A firing held before its outputs were kept in the row (an older
	// daemon) has them only in its file: that file is its payload as it is.
	if len(firing.Held) > 0 || firing.Cut {
		if err := writePayload(firing); err != nil {
			logger.Warn("cannot write the payload of a firing", applog.Err(err), "trigger", t.ID, "firing", firing.Seq)
			return deliveryFailed
		}
	}
	if e.sink == nil {
		return deliveryRefused
	}
	key := fmt.Sprintf("trigger:%s:fire:%d", t.ID, firing.Seq)
	if firing.Tries > 0 {
		key += ":try:" + strconv.Itoa(firing.Tries)
	}
	preview := ""
	if raw, err := os.ReadFile(firing.Payload); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "# ") {
				preview = firstLine(line)
				break
			}
		}
	}
	summary := fmt.Sprintf("Trigger %q fired: %s", t.Title, preview)
	if firing.Outputs > 1 {
		summary += fmt.Sprintf(" (%d changes)", firing.Outputs)
	}
	details, _ := json.Marshal(map[string]any{
		"trigger_id": t.ID, "title": t.Title, "firing": firing.Seq, "outputs": firing.Outputs,
		"payload": firing.Payload, "instruction": t.Instruction, "check": t.Check,
	})
	kind := KindFired
	if t.Messages {
		kind = KindMessage
	}
	recorded, err := e.sink.Append(Event{
		WorkID: t.WorkID, Kind: kind, DedupeKey: key, PayloadRef: firing.Payload,
		Summary: summary, DetailsJSON: string(details), Actionable: true,
	})
	if err != nil {
		logger.Warn("firing did not reach its Work", applog.Err(err), "trigger", t.ID, "firing", firing.Seq, applog.Work(t.WorkID))
		return deliveryFailed
	}
	if !recorded.Actionable {
		// The Work cannot take a wake right now; the next check tries again.
		firing.Tries++
		return deliveryRefused
	}
	firing.EventID = recorded.ID
	firing.Held, firing.Cut = nil, false // the payload file is the record now
	return deliveryOpened
}

// retryNotice raises the held notice unless a firing is with Brain (it is
// the Work's Review); like a firing, it moves to a new key only after the
// Work refused it.
func (e *Engine) retryNotice(t *Trigger) {
	if t.HeldNotice == nil || t.LatestFiring().open() && t.LatestFiring().EventID != "" {
		return
	}
	switch e.sendNotice(t, *t.HeldNotice, true) {
	case deliveryOpened:
		// Told only once it is with Brain: a failing notice can take the
		// held one's place.
		t.NoisyTold = t.NoisyTold || t.HeldNotice.Kind == KindNoisy
		t.HeldNotice = nil
	case deliveryRefused:
		t.HeldNotice.Tries++
	}
}

func (e *Engine) sendNotice(t *Trigger, notice Notice, actionable bool) delivery {
	if e.sink == nil {
		return deliveryFailed
	}
	key := fmt.Sprintf("trigger:%s:%s:%d", t.ID, strings.TrimPrefix(notice.Kind, "trigger."), notice.Seq)
	if notice.Tries > 0 {
		key += ":try:" + strconv.Itoa(notice.Tries)
	}
	details, _ := json.Marshal(map[string]any{"trigger_id": t.ID, "title": t.Title, "check": t.Check, "failure": t.LastFailure})
	recorded, err := e.sink.Append(Event{
		WorkID: t.WorkID, Kind: notice.Kind, DedupeKey: key, PayloadRef: notice.Payload,
		Summary: notice.Summary, DetailsJSON: string(details), Actionable: actionable,
	})
	if err != nil {
		logger.Warn("notice did not reach its Work", applog.Err(err), "trigger", t.ID, "kind", notice.Kind, applog.Work(t.WorkID))
		return deliveryFailed
	}
	if !recorded.Actionable {
		return deliveryRefused
	}
	return deliveryOpened
}

// writePayload writes a firing's payload file whole from its held outputs,
// replacing what an earlier attempt wrote.
func writePayload(firing *Firing) error {
	var b strings.Builder
	for _, output := range firing.Held {
		fmt.Fprintf(&b, "# checked %s\n%s\n", output.At.Format(time.RFC3339), output.Text)
	}
	if firing.Cut {
		fmt.Fprintf(&b, "# more changes left out: the payload is capped at %d KiB\n", MaxPayloadBytes/1024)
	}
	if err := os.MkdirAll(filepath.Dir(firing.Payload), 0o700); err != nil {
		return err
	}
	tmp := firing.Payload + ".tmp"
	if err := os.WriteFile(tmp, []byte(b.String()), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, firing.Payload)
}

func (e *Engine) writeFile(id, name, body string) string {
	path := filepath.Join(e.store.Dir(id), name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return ""
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		return ""
	}
	return path
}

// prune keeps the newest KeepFirings firings and returns the payloads of
// the older ones, deleted once the change is committed.
func (e *Engine) prune(t *Trigger) []string {
	if len(t.Firings) <= KeepFirings {
		return nil
	}
	var drop []string
	fires := filepath.Join(e.store.Dir(t.ID), "fires") + string(filepath.Separator)
	for _, firing := range t.Firings[:len(t.Firings)-KeepFirings] {
		if strings.HasPrefix(firing.Payload, fires) {
			drop = append(drop, firing.Payload)
		}
	}
	t.Firings = append([]Firing(nil), t.Firings[len(t.Firings)-KeepFirings:]...)
	return drop
}

// Pause stops checking until Resume.
func (e *Engine) Pause(id string) (Trigger, error) {
	return e.store.Update(id, func(t *Trigger) (bool, bool, error) {
		if t.Paused {
			return false, false, nil
		}
		t.Paused = true
		return true, true, nil
	})
}

// Resume checks again at once.
func (e *Engine) Resume(id string) (Trigger, error) {
	return e.store.Update(id, func(t *Trigger) (bool, bool, error) {
		if !t.Paused {
			return false, false, nil
		}
		now := e.now().UTC()
		t.Paused, t.ResumedAt = false, &now
		return true, true, nil
	})
}

// Views are the Triggers as the person sees them now, with whether Brain
// handled each newest firing read fresh from the Work.
func (e *Engine) Views() []View {
	items := e.store.List()
	views := make([]View, 0, len(items))
	for _, item := range items {
		views = append(views, e.view(item))
	}
	return views
}

func (e *Engine) View(id string) (View, error) {
	item, err := e.store.Get(id)
	if err != nil {
		return View{}, err
	}
	return e.view(item), nil
}

func (e *Engine) view(item Trigger) View {
	now := e.now().UTC()
	if e.refreshLatest(&item, now) {
		latest := *item.LatestFiring()
		if saved, err := e.store.Update(item.ID, func(current *Trigger) (bool, bool, error) {
			if current := current.LatestFiring(); current != nil && current.Seq == latest.Seq {
				current.HandledAt, current.Lost = latest.HandledAt, latest.Lost
				return true, false, nil
			}
			return false, false, nil
		}); err == nil {
			item = saved
		}
	}
	return ViewOf(item, now)
}

func clip(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	return text[len(text)-limit:]
}
