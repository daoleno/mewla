package trigger

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"pgregory.net/rapid"
)

// trgCrashWindow lets the model's crash land while the Work takes events, so a
// crashed check can wake Brain before its row is committed. Off by default:
// that window loses a change (TestCounterexampleTriggerChangeLostWhenTheCommitFailsAfterTheWake).
var trgCrashWindow = flag.Bool("trigger.crashwindow", false, "trigger model: crash between the Work event and the Trigger's commit")

// trgCrashBudget is the crash window with what it is known to break
// (TRIG-ONCE, TRIG-NO-LOSS, a notice reaching Brain once) logged instead of
// failed, so TRIG-BUDGET, TRIG-EDGE and the failing counters are checked
// across crashes after a wake.
var trgCrashBudget = flag.Bool("trigger.crashbudget", false, "trigger model: crash window, known TRIG-ONCE/TRIG-NO-LOSS breaks logged only")

func trgWindow() bool { return *trgCrashWindow || *trgCrashBudget }

// known fails, or only logs under -trigger.crashbudget, an invariant the
// crash window is known to break.
func known(rt *rapid.T, format string, args ...any) {
	if *trgCrashBudget {
		rt.Logf("known: "+format, args...)
		return
	}
	rt.Fatalf(format, args...)
}

// TestTriggerInvariantsHoldOverRandomHistories drives the real Engine on a
// real Store (t.TempDir) with a fake check runner whose result each step
// chooses, a fake Work (one Review at a time, dedupe as brain.raiseWorkEvent
// does it), Brain handling the open Review, the Work busy or down, pause and
// resume, the run loop's paused-notice retry, clean restarts (a new Store and
// Engine over the same root) and crashes (the check's commit fails, then the
// daemon restarts), on a fake clock. After every step it checks:
//
//   - TRIG-EDGE: a committed check writes its output into exactly one payload
//     block (a firing's file or Pending) when it is a change (non-empty and
//     unlike the last committed successful check) and into none otherwise; a
//     failing check never moves the edge. Every block names a check that
//     printed that text; every wake carries at least one block.
//   - TRIG-ONCE: no episode of an output (successive checks printing the same
//     thing) reaches Brain in two wakes; nothing Brain was woken with changes
//     under it (the payload file at wake time is the payload for good).
//   - TRIG-BUDGET: at most WakesPerHour fired wakes in any rolling hour since
//     the latest Resume (Resume starts the hour's budget over, by design),
//     across restarts, crashes and failures.
//   - TRIG-FAIL: Failures/FailingSince/Failing/FailingNotifiedAt/NoticeSeq
//     follow the rule exactly: a failing check counts one more in a row; at
//     FailAfterChecks in a row spanning FailAfter it is Failing and raises one
//     actionable notice, again every FailReminder while failing; a success
//     resets all of it. The Trigger never pauses itself and keeps checking.
//     Each notice reaches Brain at most once.
//   - TRIG-LOAD: a clean restart reloads the same Trigger.
//
// At the end Brain handles everything and time passes: every change a
// committed check saw has reached Brain in a wake (TRIG-NO-LOSS), and the
// latest failing notice raised has reached Brain (TRIG-FAIL).
//
// The crash makes the check's own commit fail, then restarts. By default it
// only crashes a check that writes no payload, with the Work down for it, so
// nothing the lost check did survives it; that covers lost failure counts,
// lost notices and lost edges. With -trigger.crashwindow any check may crash
// with the Work up, which finds the two counterexamples below.
//
//	go test ./trigger -run TestTriggerInvariants -rapid.checks=2000 -rapid.steps=100
//	go test ./trigger -run TestTriggerInvariants -trigger.crashwindow   # the known counterexamples
//	go test ./trigger -run TestTriggerInvariants -trigger.crashbudget -rapid.checks=2000 -rapid.steps=100
func TestTriggerInvariantsHoldOverRandomHistories(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		m := newTrgModel(t, rt)
		defer m.close()
		rt.Repeat(m.actions())
		m.drain()
	})
}

type trgEvent struct {
	Event
	id       string
	opened   bool // it opened the Work's Review (a wake when fired)
	handled  bool
	snapshot string // the payload as Brain got it (fired wakes)
	at       time.Time
}

// trgSink is one Work: it holds one Review at a time, and a repeated dedupe
// key is the same event (opened again when it is handled or is the Review).
type trgSink struct {
	mu     sync.Mutex
	events []*trgEvent
	open   *trgEvent
	busy   bool // a typed wait or an owner: nothing actionable opens
	down   bool // every call fails
	now    func() time.Time
}

func (s *trgSink) Append(event Event) (Recorded, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.down {
		return Recorded{}, fmt.Errorf("work down")
	}
	for _, existing := range s.events {
		if existing.WorkID != event.WorkID || existing.DedupeKey != event.DedupeKey {
			continue
		}
		switch {
		case !event.Actionable:
			return Recorded{ID: existing.id}, nil
		case existing.handled, s.open == existing:
			return Recorded{ID: existing.id, Actionable: true}, nil
		}
		return Recorded{ID: existing.id}, nil
	}
	ev := &trgEvent{Event: event, id: fmt.Sprintf("ev-%d", len(s.events)+1), at: s.now()}
	if event.Actionable && !s.busy && (s.open == nil || s.open.handled) {
		ev.opened = true
		s.open = ev
		if event.Kind == KindFired {
			raw, _ := os.ReadFile(event.PayloadRef)
			ev.snapshot = string(raw)
		}
	}
	s.events = append(s.events, ev)
	return Recorded{ID: ev.id, Actionable: ev.opened}, nil
}

func (s *trgSink) EventHandled(_, id string) (bool, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.down {
		return false, false, fmt.Errorf("work down")
	}
	for _, ev := range s.events {
		if ev.id == id {
			return ev.handled, true, nil
		}
	}
	return false, false, nil
}

func (s *trgSink) handleOpen() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.open != nil {
		s.open.handled = true
	}
}

func (s *trgSink) wakes() []*trgEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []*trgEvent
	for _, ev := range s.events {
		if ev.Kind == KindFired && ev.opened {
			out = append(out, ev)
		}
	}
	return out
}

// trgCheck is one successful check the model saw: its output and the
// episode it belongs to (successive successful checks printing the same).
type trgCheck struct {
	text      string
	episode   int
	committed bool
	change    bool // a change by the engine's rule (committed checks)
}

type trgModel struct {
	t      *testing.T
	rt     *rapid.T
	root   string
	store  *Store
	engine *Engine
	sink   *trgSink
	now    time.Time
	id     string
	next   Result

	used      []string
	lastOut   string // the last successful check's output, committed or not
	committed string // the last committed successful check's output (the edge)
	episode   int
	checks    map[time.Time]trgCheck
	changes   []time.Time // committed changes, in order
	paused    bool
	broken    bool
	budget    []time.Time // fired wakes since the latest Resume
	seenWakes int

	failures   int
	failSince  *time.Time
	failing    bool
	notifiedAt *time.Time
	notices    int
}

var trgStart = time.Date(2026, 6, 1, 8, 0, 0, 0, time.UTC)

func newTrgModel(t *testing.T, rt *rapid.T) *trgModel {
	m := &trgModel{t: t, rt: rt, root: t.TempDir(), now: trgStart, checks: map[time.Time]trgCheck{}}
	m.sink = &trgSink{now: func() time.Time { return m.now }}
	m.open()
	item, err := m.store.Create(Trigger{Title: "watch", Check: "./poll.sh", IntervalSeconds: 60, WorkID: "work-1"})
	if err != nil {
		rt.Fatalf("create: %v", err)
	}
	m.id = item.ID
	return m
}

func (m *trgModel) open() {
	store, err := OpenStore(m.root)
	if err != nil {
		m.rt.Fatalf("TRIG-LOAD: reopen: %v", err)
	}
	// The test's crashes are failed commits, not lost power: skip the fsync
	// so the default run stays fast (one connection keeps the pragma).
	store.db.SetMaxOpenConns(1)
	if _, err := store.db.Exec(`PRAGMA synchronous=OFF`); err != nil {
		m.rt.Fatalf("pragma: %v", err)
	}
	m.store = store
	m.engine = NewEngine(store, m.sink, func(context.Context, Trigger) Result { return m.next })
	m.engine.SetClock(func() time.Time { return m.now })
}

func (m *trgModel) close() { _ = m.store.Close() }

func (m *trgModel) get() Trigger {
	item, err := m.store.Get(m.id)
	if err != nil {
		m.rt.Fatalf("get: %v", err)
	}
	return item
}

// draw picks the next check's result: nothing, the same again, a new output,
// an earlier output coming back, or a failure. A broken check fails most
// times, so failures come in runs long enough to reach FailAfter.
func (m *trgModel) draw(rt *rapid.T) Result {
	if m.broken && rapid.IntRange(0, 5).Draw(rt, "still-broken") > 0 {
		if rapid.Bool().Draw(rt, "timeout") {
			return Result{Err: "timed out after 30s", Exit: -1}
		}
		return Result{Exit: 1, StderrTail: "gh: HTTP 502"}
	}
	switch rapid.IntRange(0, 8).Draw(rt, "result") {
	case 0, 1:
		return Result{}
	case 2, 3:
		return Result{Stdout: m.lastOut + "\n"}
	case 4, 5, 6:
		text := fmt.Sprintf("out-%d", len(m.used))
		m.used = append(m.used, text)
		return Result{Stdout: text + "\n"}
	case 7:
		if len(m.used) > 0 {
			return Result{Stdout: rapid.SampledFrom(m.used).Draw(rt, "earlier") + "\n"}
		}
		return Result{}
	default:
		return Result{Exit: 1, StderrTail: "gh: HTTP 502"}
	}
}

// saw records a successful check in the episode bookkeeping.
func (m *trgModel) saw(at time.Time, out string, committed bool) {
	if out != m.lastOut || m.episode == 0 {
		m.episode++
	}
	m.lastOut = out
	c := trgCheck{text: out, episode: m.episode, committed: committed}
	if committed {
		c.change = out != "" && out != m.committed
		m.committed = out
		if c.change {
			m.changes = append(m.changes, at)
		}
	}
	m.checks[at] = c
}

// commitFailure is the model's failing rule for a committed failing check.
func (m *trgModel) commitFailure(at time.Time) {
	if m.failures == 0 || m.failSince == nil {
		since := at
		m.failSince = &since
	}
	m.failures++
	if m.failures >= FailAfterChecks && at.Sub(*m.failSince) >= FailAfter &&
		(m.notifiedAt == nil || at.Sub(*m.notifiedAt) >= FailReminder) {
		m.failing = true
		when := at
		m.notifiedAt = &when
		m.notices++
	}
}

func (m *trgModel) commitSuccess() {
	m.failures, m.failSince, m.failing, m.notifiedAt = 0, nil, false, nil
}

func (m *trgModel) check(rt *rapid.T, result Result, pace int) {
	m.now = m.now.Add(time.Duration(rapid.IntRange(1, pace).Draw(rt, "minutes")) * time.Minute)
	m.next = result
	got, _, err := m.engine.CheckNow(context.Background(), m.id)
	if err != nil {
		rt.Fatalf("check at %s: %v", m.now.Format(time.RFC3339), err)
	}
	if got.Paused {
		rt.Fatalf("TRIG-FAIL: the Trigger paused itself at %s", m.now.Format(time.RFC3339))
	}
	if result.Failed() {
		m.commitFailure(m.now.UTC())
	} else {
		m.commitSuccess()
		m.saw(m.now.UTC(), strings.TrimSpace(result.Stdout), true)
	}
	m.collectWakes()
	m.checkEdge(rt, m.now.UTC())
}

// collectWakes adds new fired wakes to the hour's budget.
func (m *trgModel) collectWakes() {
	wakes := m.sink.wakes()
	for _, ev := range wakes[m.seenWakes:] {
		m.budget = append(m.budget, ev.at)
	}
	m.seenWakes = len(wakes)
}

var blockRE = regexp.MustCompile(`(?m)^# checked (\S+)\n(.*)$`)

type trgBlock struct {
	at   time.Time
	text string
}

func blocks(payload string) []trgBlock {
	var out []trgBlock
	for _, match := range blockRE.FindAllStringSubmatch(payload, -1) {
		at, err := time.Parse(time.RFC3339, match[1])
		if err == nil {
			out = append(out, trgBlock{at: at.UTC(), text: match[2]})
		}
	}
	return out
}

// checkEdge is TRIG-EDGE for the committed check at at.
func (m *trgModel) checkEdge(rt *rapid.T, at time.Time) {
	item := m.get()
	count := 0
	files, _ := filepath.Glob(filepath.Join(m.store.Dir(m.id), "fires", "*.txt"))
	for _, file := range files {
		raw, _ := os.ReadFile(file)
		for _, b := range blocks(string(raw)) {
			if b.at.Equal(at) {
				count++
			}
		}
	}
	if item.Pending != nil {
		for _, output := range item.Pending.Outputs {
			if output.At.UTC().Equal(at) {
				count++
			}
		}
	}
	want := 0
	if c, ok := m.checks[at]; ok && c.change {
		want = 1
	}
	if count != want {
		rt.Fatalf("TRIG-EDGE: the check at %s (%+v) left %d payload blocks, want %d", at.Format(time.RFC3339), m.checks[at], count, want)
	}
}

func (m *trgModel) actions() map[string]func(*rapid.T) {
	return map[string]func(*rapid.T){
		"": func(rt *rapid.T) { m.invariants(rt) },
		"check": func(rt *rapid.T) {
			// A burst of checks (some a minute or so apart, as a runaway
			// check's), Brain handling some of the firings between.
			pace := rapid.SampledFrom([]int{2, 15}).Draw(rt, "pace")
			for n := rapid.IntRange(1, 8).Draw(rt, "burst"); n > 0 && !m.paused; n-- {
				m.check(rt, m.draw(rt), pace)
				if rapid.Bool().Draw(rt, "brain-handles-between") {
					m.sink.handleOpen()
				}
			}
		},
		"check-breaks":  func(rt *rapid.T) { m.broken = rapid.Bool().Draw(rt, "broken") },
		"brain-handles": func(rt *rapid.T) { m.sink.handleOpen() },
		"work-busy": func(rt *rapid.T) {
			m.sink.mu.Lock()
			m.sink.busy = rapid.Bool().Draw(rt, "busy")
			m.sink.mu.Unlock()
		},
		"work-down": func(rt *rapid.T) {
			m.sink.mu.Lock()
			m.sink.down = rapid.IntRange(0, 2).Draw(rt, "down") == 0
			m.sink.mu.Unlock()
		},
		"advance": func(rt *rapid.T) {
			m.now = m.now.Add(time.Duration(rapid.IntRange(30, 26*60).Draw(rt, "advance-minutes")) * time.Minute)
		},
		"view": func(rt *rapid.T) {
			if _, err := m.engine.View(m.id); err != nil {
				rt.Fatalf("view: %v", err)
			}
		},
		"pause": func(rt *rapid.T) {
			if _, err := m.engine.Pause(m.id); err != nil {
				rt.Fatalf("pause: %v", err)
			}
			m.paused = true
		},
		"resume": func(rt *rapid.T) {
			m.resume(rt)
		},
		"run-loop-tick": func(rt *rapid.T) {
			// What Run does for a paused Trigger holding a notice.
			if item := m.get(); item.Paused && item.HeldNotice != nil {
				m.engine.retryPausedNotice(m.id, m.now)
			}
		},
		"restart": func(rt *rapid.T) {
			before, _ := json.Marshal(m.get())
			_ = m.store.Close()
			m.open()
			after, _ := json.Marshal(m.get())
			if string(before) != string(after) {
				rt.Fatalf("TRIG-LOAD: restart changed the Trigger\nbefore %s\nafter  %s", before, after)
			}
		},
		"crash": func(rt *rapid.T) {
			if m.paused {
				return
			}
			result := m.draw(rt)
			if !trgWindow() {
				// Only a crash whose check writes no payload and reaches no
				// Work: a payload write or a Work event before the failed
				// commit is the known window (TestCounterexampleTrigger…).
				item := m.get()
				latest := item.LatestFiring()
				out := strings.TrimSpace(result.Stdout)
				change := !result.Failed() && out != "" && out != m.committed
				if change || item.Pending != nil || (latest.open() && latest.EventID == "") {
					return
				}
			}
			m.now = m.now.Add(time.Duration(rapid.IntRange(1, 15).Draw(rt, "minutes")) * time.Minute)
			m.sink.mu.Lock()
			wasDown := m.sink.down
			if !trgWindow() {
				m.sink.down = true
			}
			m.sink.mu.Unlock()
			failCommits(rt, m.store)
			m.next = result
			_, _, err := m.engine.CheckNow(context.Background(), m.id)
			allowCommits(rt, m.store)
			m.sink.mu.Lock()
			m.sink.down = wasDown
			m.sink.mu.Unlock()
			if err == nil {
				rt.Fatalf("crash: the check's commit did not fail")
			}
			if !result.Failed() {
				m.saw(m.now.UTC(), strings.TrimSpace(result.Stdout), false)
			}
			m.collectWakes()
			_ = m.store.Close()
			m.open()
		},
	}
}

func (m *trgModel) resume(rt *rapid.T) {
	if _, err := m.engine.Resume(m.id); err != nil {
		rt.Fatalf("resume: %v", err)
	}
	if m.paused {
		m.budget = nil
	}
	m.paused = false
}

// failCommits makes every write of trg_item fail, as a crash before the
// commit (or a full disk) would.
func failCommits(rt *rapid.T, store *Store) {
	for _, op := range []string{"INSERT", "UPDATE"} {
		if _, err := store.db.Exec(fmt.Sprintf(`CREATE TRIGGER trg_model_fail_%s BEFORE %s ON trg_item BEGIN SELECT RAISE(ABORT, 'injected'); END`, strings.ToLower(op), op)); err != nil {
			rt.Fatalf("inject: %v", err)
		}
	}
}

func allowCommits(rt *rapid.T, store *Store) {
	for _, op := range []string{"insert", "update"} {
		if _, err := store.db.Exec(`DROP TRIGGER trg_model_fail_` + op); err != nil {
			rt.Fatalf("uninject: %v", err)
		}
	}
}

func (m *trgModel) invariants(rt *rapid.T) {
	item := m.get()
	// TRIG-FAIL: the stored failing state is the rule's.
	if item.Paused != m.paused {
		rt.Fatalf("TRIG-FAIL: paused=%v, the person's last word was paused=%v", item.Paused, m.paused)
	}
	if item.Failures != m.failures || item.Failing != m.failing || item.NoticeSeq != m.notices ||
		!sameTime(item.FailingSince, m.failSince) || !sameTime(item.FailingNotifiedAt, m.notifiedAt) {
		rt.Fatalf("TRIG-FAIL: stored failures=%d since=%v failing=%v notified=%v notices=%d; rule says %d %v %v %v %d",
			item.Failures, item.FailingSince, item.Failing, item.FailingNotifiedAt, item.NoticeSeq,
			m.failures, m.failSince, m.failing, m.notifiedAt, m.notices)
	}
	// TRIG-FAIL: each failing notice reaches Brain at most once.
	opened := map[string]int{}
	m.sink.mu.Lock()
	for _, ev := range m.sink.events {
		if ev.Kind == KindFailing && ev.opened {
			key := ev.DedupeKey
			if i := strings.Index(key, ":try:"); i >= 0 {
				key = key[:i]
			}
			opened[key]++
		}
	}
	m.sink.mu.Unlock()
	for key, n := range opened {
		if n > 1 {
			known(rt, "TRIG-FAIL: notice %s reached Brain %d times\n%s", key, n, m.trace())
		}
	}
	// TRIG-BUDGET.
	if len(item.Wakes) > WakesPerHour {
		rt.Fatalf("TRIG-BUDGET: the Trigger holds %d wakes in the hour", len(item.Wakes))
	}
	for i, at := range m.budget {
		n := 0
		for _, other := range m.budget[i:] {
			if other.Sub(at) < time.Hour {
				n++
			}
		}
		if n > WakesPerHour {
			rt.Fatalf("TRIG-BUDGET: %d wakes in the hour from %s (%v)", n, at.Format(time.RFC3339), m.budget)
		}
	}
	// TRIG-EDGE / TRIG-ONCE over what Brain was woken with.
	episodes := map[int]string{}
	for _, ev := range m.sink.wakes() {
		bs := blocks(ev.snapshot)
		if len(bs) == 0 {
			rt.Fatalf("TRIG-EDGE: wake %s carries no output: %q", ev.id, ev.snapshot)
		}
		for _, b := range bs {
			c, ok := m.checks[b.at]
			if !ok || c.text != b.text {
				rt.Fatalf("TRIG-EDGE: wake %s carries %q checked %s, which no check printed", ev.id, b.text, b.at.Format(time.RFC3339))
			}
			if other, ok := episodes[c.episode]; ok && other != ev.id {
				known(rt, "TRIG-ONCE: output %q (episode %d) woke Brain twice: %s and %s\n%s", c.text, c.episode, other, ev.id, m.trace())
			}
			episodes[c.episode] = ev.id
		}
		if raw, err := os.ReadFile(ev.PayloadRef); err == nil && string(raw) != ev.snapshot {
			known(rt, "TRIG-ONCE: the payload of wake %s changed under Brain\nwoken with %q\nnow        %q", ev.id, ev.snapshot, raw)
		}
	}
}

// trace is the model's checks and the Work's events, for a failure.
func (m *trgModel) trace() string {
	var times []time.Time
	for at := range m.checks {
		times = append(times, at)
	}
	sort.Slice(times, func(i, j int) bool { return times[i].Before(times[j]) })
	var b strings.Builder
	for _, at := range times {
		c := m.checks[at]
		fmt.Fprintf(&b, "check %s %q episode=%d committed=%v change=%v\n", at.Format("01-02T15:04"), c.text, c.episode, c.committed, c.change)
	}
	m.sink.mu.Lock()
	defer m.sink.mu.Unlock()
	for _, ev := range m.sink.events {
		fmt.Fprintf(&b, "event %s %s at=%s opened=%v handled=%v %q\n", ev.id+" "+ev.Kind, strings.TrimPrefix(ev.DedupeKey, "trigger:"+m.id+":"), ev.at.Format("01-02T15:04"), ev.opened, ev.handled, ev.snapshot)
	}
	return b.String()
}

func sameTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Equal(*b)
}

// drain is Brain handling everything while time passes and the world stays
// as it is; then nothing a committed check saw is missing from Brain.
func (m *trgModel) drain() {
	rt := m.rt
	m.sink.mu.Lock()
	m.sink.busy, m.sink.down = false, false
	m.sink.mu.Unlock()
	if m.paused {
		m.resume(rt)
	}
	for round := 0; round < 8; round++ {
		m.sink.handleOpen()
		m.now = m.now.Add(61 * time.Minute)
		m.next = Result{Stdout: m.lastOut + "\n"}
		if _, _, err := m.engine.CheckNow(context.Background(), m.id); err != nil {
			rt.Fatalf("drain check: %v", err)
		}
		m.commitSuccess()
		m.saw(m.now.UTC(), m.lastOut, true)
		m.collectWakes()
		m.invariants(rt)
		item := m.get()
		latest := item.LatestFiring()
		if item.Pending == nil && item.HeldNotice == nil && (latest == nil || latest.EventID != "") {
			break
		}
	}
	item := m.get()
	if item.Pending != nil || item.HeldNotice != nil {
		rt.Fatalf("TRIG-NO-LOSS: after the drain pending=%+v held notice=%+v", item.Pending, item.HeldNotice)
	}
	delivered := map[int]bool{}
	for _, ev := range m.sink.wakes() {
		for _, b := range blocks(ev.snapshot) {
			delivered[m.checks[b.at].episode] = true
		}
	}
	for _, at := range m.changes {
		c := m.checks[at]
		if !delivered[c.episode] {
			known(rt, "TRIG-NO-LOSS: the change to %q checked %s never woke Brain", c.text, at.Format(time.RFC3339))
		}
	}
	if m.notices > 0 {
		key := fmt.Sprintf("trigger:%s:failing:%d", m.id, m.notices)
		found := false
		m.sink.mu.Lock()
		for _, ev := range m.sink.events {
			if ev.opened && strings.HasPrefix(ev.DedupeKey+":", key+":") {
				found = true
			}
		}
		m.sink.mu.Unlock()
		if !found {
			rt.Fatalf("TRIG-FAIL: failing notice %d never reached Brain", m.notices)
		}
	}
}

// The Trigger's commit comes after the Work event it caused. When the commit
// fails (a crash, a full disk, a busy database) after the event woke Brain,
// the Trigger keeps its old edge and FireSeq: the next change reuses the
// firing's number, its payload is appended to the file Brain was already
// woken with, and the Work's dedupe answers with the event Brain handled. The
// change never wakes Brain.
func TestCounterexampleTriggerChangeLostWhenTheCommitFailsAfterTheWake(t *testing.T) {
	t.Skip("open counterexample, spec/INVARIANTS.md TRIG-NO-LOSS: the wake is appended before the commit")
	for _, restart := range []bool{true, false} {
		t.Run(map[bool]string{true: "crash and restart", false: "failed commit, same engine"}[restart], func(t *testing.T) {
			m := &trgModel{t: t, root: t.TempDir(), now: trgStart, checks: map[time.Time]trgCheck{}}
			m.sink = &trgSink{now: func() time.Time { return m.now }}
			store, err := OpenStore(m.root)
			if err != nil {
				t.Fatal(err)
			}
			m.store = store
			m.engine = NewEngine(store, m.sink, func(context.Context, Trigger) Result { return m.next })
			m.engine.SetClock(func() time.Time { return m.now })
			defer func() { _ = m.store.Close() }()
			item, err := store.Create(Trigger{Title: "watch", Check: "./poll.sh", IntervalSeconds: 60, WorkID: "work-1"})
			if err != nil {
				t.Fatal(err)
			}
			check := func(out string) error {
				m.now = m.now.Add(time.Minute)
				m.next = Result{Stdout: out + "\n"}
				_, _, err := m.engine.CheckNow(context.Background(), item.ID)
				return err
			}
			// 1. The check prints X: Brain is woken, then the commit fails.
			for _, op := range []string{"INSERT", "UPDATE"} {
				if _, err := m.store.db.Exec(fmt.Sprintf(`CREATE TRIGGER f_%s BEFORE %s ON trg_item BEGIN SELECT RAISE(ABORT, 'x'); END`, op, op)); err != nil {
					t.Fatal(err)
				}
			}
			if err := check("X"); err == nil {
				t.Fatal("the commit did not fail")
			}
			for _, op := range []string{"INSERT", "UPDATE"} {
				if _, err := m.store.db.Exec(`DROP TRIGGER f_` + op); err != nil {
					t.Fatal(err)
				}
			}
			if restart {
				_ = m.store.Close()
				if m.store, err = OpenStore(m.root); err != nil {
					t.Fatal(err)
				}
				m.engine = NewEngine(m.store, m.sink, func(context.Context, Trigger) Result { return m.next })
				m.engine.SetClock(func() time.Time { return m.now })
			}
			// 2. Brain handles X. 3. The check prints Y.
			m.sink.handleOpen()
			if err := check("Y"); err != nil {
				t.Fatal(err)
			}
			for round := 0; round < 3; round++ {
				m.sink.handleOpen()
				m.now = m.now.Add(61 * time.Minute)
				if err := check("Y"); err != nil {
					t.Fatal(err)
				}
			}
			for _, ev := range m.sink.wakes() {
				if strings.Contains(ev.snapshot, "\nY\n") {
					return
				}
			}
			var woken []string
			for _, ev := range m.sink.wakes() {
				woken = append(woken, fmt.Sprintf("%s %s %q", ev.id, ev.DedupeKey, ev.snapshot))
			}
			raw, _ := os.ReadFile(filepath.Join(m.store.Dir(item.ID), "fires", "1.txt"))
			t.Fatalf("TRIG-NO-LOSS: Y never woke Brain; wakes %v; fires/1.txt now %q", woken, raw)
		})
	}
}

// The same window with nothing reaching Brain: a check whose commit fails
// still appended its output to the held firing's payload file. The Trigger
// comes back without that check, so the output later reaches Brain twice:
// once from the file (the held firing goes out at the next check, here a
// failing one) and once as the change the next committed check sees.
func TestCounterexampleTriggerCrashedCheckOutputWakesBrainTwice(t *testing.T) {
	t.Skip("open counterexample, spec/INVARIANTS.md TRIG-ONCE: an uncommitted output stays in the held payload")
	root := t.TempDir()
	now := trgStart
	sink := &trgSink{now: func() time.Time { return now }}
	var next Result
	open := func() (*Store, *Engine) {
		store, err := OpenStore(root)
		if err != nil {
			t.Fatal(err)
		}
		engine := NewEngine(store, sink, func(context.Context, Trigger) Result { return next })
		engine.SetClock(func() time.Time { return now })
		return store, engine
	}
	store, engine := open()
	defer func() { _ = store.Close() }()
	item, err := store.Create(Trigger{Title: "watch", Check: "./poll.sh", IntervalSeconds: 60, WorkID: "work-1"})
	if err != nil {
		t.Fatal(err)
	}
	check := func(result Result) error {
		now = now.Add(time.Minute)
		next = result
		_, _, err := engine.CheckNow(context.Background(), item.ID)
		return err
	}
	// 1. The Work is busy: X fires but the firing is held.
	sink.busy = true
	if err := check(Result{Stdout: "X\n"}); err != nil {
		t.Fatal(err)
	}
	// 2. The next check prints Y; its commit fails (the Work is down too),
	// and the daemon restarts.
	sink.down = true
	for _, op := range []string{"INSERT", "UPDATE"} {
		if _, err := store.db.Exec(fmt.Sprintf(`CREATE TRIGGER f_%s BEFORE %s ON trg_item BEGIN SELECT RAISE(ABORT, 'x'); END`, op, op)); err != nil {
			t.Fatal(err)
		}
	}
	if err := check(Result{Stdout: "Y\n"}); err == nil {
		t.Fatal("the commit did not fail")
	}
	for _, op := range []string{"INSERT", "UPDATE"} {
		if _, err := store.db.Exec(`DROP TRIGGER f_` + op); err != nil {
			t.Fatal(err)
		}
	}
	_ = store.Close()
	store, engine = open()
	sink.down, sink.busy = false, false
	// 3. A failing check delivers the held firing; Brain handles it.
	if err := check(Result{Exit: 1}); err != nil {
		t.Fatal(err)
	}
	sink.handleOpen()
	// 4. The check prints Y, as before the crash.
	if err := check(Result{Stdout: "Y\n"}); err != nil {
		t.Fatal(err)
	}
	var withY []string
	for _, ev := range sink.wakes() {
		if strings.Contains(ev.snapshot, "\nY\n") {
			withY = append(withY, fmt.Sprintf("%s %s %q", ev.id, strings.TrimPrefix(ev.DedupeKey, "trigger:"+item.ID+":"), ev.snapshot))
		}
	}
	if len(withY) > 1 {
		t.Fatalf("TRIG-ONCE: the unchanged output Y woke Brain %d times:\n%s", len(withY), strings.Join(withY, "\n"))
	}
}

// A failing notice raised while a firing is with Brain is held; a success
// that follows sends "checks again" but leaves the held notice, so once
// Brain handles the firing it is woken with "keeps failing" for a Trigger
// that recovered.
func TestCounterexampleTriggerFailingNoticeWakesBrainAfterRecovery(t *testing.T) {
	t.Skip("open, spec/INVARIANTS.md TRIG-FAIL: a held failing notice outlives recovery (may be intended)")
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	now := trgStart
	sink := &trgSink{now: func() time.Time { return now }}
	var next Result
	engine := NewEngine(store, sink, func(context.Context, Trigger) Result { return next })
	engine.SetClock(func() time.Time { return now })
	item, err := store.Create(Trigger{Title: "watch", Check: "./poll.sh", IntervalSeconds: 60, WorkID: "work-1"})
	if err != nil {
		t.Fatal(err)
	}
	check := func(result Result) {
		now = now.Add(15 * time.Minute)
		next = result
		if _, _, err := engine.CheckNow(context.Background(), item.ID); err != nil {
			t.Fatal(err)
		}
	}
	check(Result{Stdout: "X\n"}) // a firing Brain has not handled
	for range 4 {
		check(Result{Exit: 1}) // failing after 45 min: the notice is held
	}
	check(Result{Stdout: "X\n"}) // recovered
	sink.handleOpen()
	check(Result{Stdout: "X\n"})
	recovered := false
	for _, ev := range sink.events {
		switch {
		case ev.Kind == KindRecovered:
			recovered = true
		case ev.Kind == KindFailing && ev.opened && recovered:
			t.Fatalf("TRIG-FAIL: %s %q woke Brain after the Trigger recovered", ev.id, ev.Summary)
		}
	}
}
