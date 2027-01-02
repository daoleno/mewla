package live

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/asks"
	"github.com/daoleno/mewla/daemon/brain"
)

// A running pane needs both a Work membership and a current observation.
func observed(ids ...string) []brain.WorkerRef {
	var refs []brain.WorkerRef
	for _, id := range ids {
		refs = append(refs, brain.WorkerRef{ID: id, Status: "running", Updated: t0})
	}
	return refs
}

func withWork(ids ...string) brain.Snapshot {
	snap := brain.Snapshot{Workers: observed(ids...)}
	for _, id := range ids {
		snap.CurrentWork = append(snap.CurrentWork, liveWork(id))
	}
	return snap
}

func TestItemsWorkRowCarriesItsSessionAgentAndRing(t *testing.T) {
	joined := t0.Add(-12 * time.Minute)
	in := Input{
		Snapshot: brain.Snapshot{Workers: observed("s1"), CurrentWork: []brain.CurrentWork{{
			ID: "w1", Title: "Quickstart rewrite", Status: brain.WorkRunning, AttemptSessionID: "s1",
			Progress:       &brain.WorkProgress{Stage: brain.ProgressMoving, Percent: 43},
			WorkerSessions: []brain.WorkWorkerSession{{SessionID: "s1", Provider: "claude", Live: true, JoinedAt: joined}},
		}}},
		Sessions: []Session{{ID: "s1", Title: "main:4", Provider: "claude", Line: "Editing docs/quickstart.md", Delegated: true, Running: true, StartedAt: joined}},
	}
	state := ProjectInput(in, t0)
	if state.Kind != KindRunning || state.Running != 1 || len(state.Items) != 1 {
		t.Fatalf("a Work and its own Session are one running row: %+v", state)
	}
	item := state.Items[0]
	if item.Key != "work:w1" || item.Open != OpenSession || item.ID != "s1" || item.Agent != "claude" || item.Title != "Quickstart rewrite" || item.Line != "Editing docs/quickstart.md" {
		t.Fatalf("item = %+v", item)
	}
	if item.Ring == nil || item.Ring.Stage != brain.ProgressMoving || item.Ring.Percent != 45 {
		t.Fatalf("ring rounds to 5: %+v", item.Ring)
	}
	if item.StartedAt != joined.UnixMilli() || item.Needs != "" {
		t.Fatalf("item = %+v", item)
	}
}

func TestItemsRingRules(t *testing.T) {
	cases := []struct {
		name string
		work brain.CurrentWork
		want *Ring
	}{
		{"capped at 95", brain.CurrentWork{Status: brain.WorkRunning, Progress: &brain.WorkProgress{Stage: brain.ProgressMoving, Percent: 99}}, &Ring{Stage: brain.ProgressMoving, Percent: 95}},
		{"back", brain.CurrentWork{Status: brain.WorkRunning, Progress: &brain.WorkProgress{Stage: brain.ProgressBack, Percent: 61}}, &Ring{Stage: brain.ProgressBack, Percent: 60}},
		{"last stretch", brain.CurrentWork{Status: brain.WorkWaiting, Progress: &brain.WorkProgress{Stage: brain.ProgressLast, Percent: 99}}, &Ring{Stage: brain.ProgressLast}},
		{"unmeasured", brain.CurrentWork{Status: brain.WorkRunning, Progress: &brain.WorkProgress{Stage: brain.ProgressUnmeasured}}, nil},
		{"not judged", brain.CurrentWork{Status: brain.WorkRunning}, nil},
		{"a question hides it", brain.CurrentWork{Status: brain.WorkRunning, Question: "go?", Progress: &brain.WorkProgress{Stage: brain.ProgressMoving, Percent: 40}}, nil},
		{"parked on a named wait", brain.CurrentWork{Status: brain.WorkWaiting, WaitFor: "the owner's key", Progress: &brain.WorkProgress{Stage: brain.ProgressMoving, Percent: 40}}, nil},
		{"closed", brain.CurrentWork{Status: brain.WorkDone, Progress: &brain.WorkProgress{Stage: brain.ProgressLast}}, nil},
	}
	for _, tc := range cases {
		got := ringOf(tc.work)
		if (got == nil) != (tc.want == nil) || got != nil && *got != *tc.want {
			t.Errorf("%s: ring = %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestItemsNeedsFirstAndCountsAsTheHeader(t *testing.T) {
	since := t0.Add(-time.Minute)
	in := Input{
		Snapshot: brain.Snapshot{Workers: observed("a", "b"),
			CurrentWork: []brain.CurrentWork{
				{ID: "q", Title: "Pricing page", Status: brain.WorkRunning, Question: "14-day or\n 7-day trial?", Choices: []string{"14-day", "7-day"}, AttentionSince: &since,
					Progress: &brain.WorkProgress{Stage: brain.ProgressMoving, Percent: 50}},
				{ID: "r", Title: "Release notes", Status: brain.WorkRunning, WorkerSessions: []brain.WorkWorkerSession{
					{SessionID: "a", Provider: "codex", Live: true, JoinedAt: t0.Add(-30 * time.Minute)},
					{SessionID: "b", Provider: "claude", Live: true, JoinedAt: t0.Add(-20 * time.Minute)},
				}},
				{ID: "wait", Title: "Waits", Status: brain.WorkWaiting},
			},
			OpenWork: []brain.OpenWork{{ID: "later", Title: "Later", Status: brain.WorkOpen}},
		},
		Sessions: []Session{
			{ID: "a", Delegated: true, Running: true},
			{ID: "b", Delegated: true, Running: true},
			{ID: "mine", Title: "mewla-site", Provider: "opencode", Line: "Run bun run build", Running: true, StartedAt: t0.Add(-4 * time.Minute)},
			{ID: "ask", Title: "infra", Provider: "codex", Asks: NeedsApprove, Ask: "Run git push origin main", Requests: 2, AskSince: t0.Add(-2 * time.Minute)},
		},
	}
	state := ProjectInput(in, t0)
	if state.Kind != KindNeedsYou || state.NeedsCount != 3 || state.Running != 1 || state.Waiting != 2 {
		t.Fatalf("counts: kind=%s needs=%d running=%d waiting=%d", state.Kind, state.NeedsCount, state.Running, state.Waiting)
	}
	if len(state.Items) != 3 {
		t.Fatalf("every request and running row up to maxItems, got %d", len(state.Items))
	}
	first, second, third := state.Items[0], state.Items[1], state.Items[2]
	if first.Key != "work:q" || first.Needs != NeedsAnswer || first.Line != "14-day or 7-day trial?" || first.Ring != nil {
		t.Fatalf("the newest request first, its ask as the line, no ring: %+v", first)
	}
	if second.Key != "session:ask" || second.Needs != NeedsApprove || second.Agent != "codex" || second.Open != OpenSession {
		t.Fatalf("second = %+v", second)
	}
	if third.Key != "work:r" {
		t.Fatalf("then the running row that started last: %+v", third)
	}
	if state.Question == nil || state.RunKey != "ask:"+state.Question.ID {
		t.Fatalf("the Work question keeps its answer path: %+v", state.Question)
	}
	data, _ := json.Marshal(state)
	if len(data) > 3000 {
		t.Fatalf("payload %d bytes: too big for a push", len(data))
	}
}

func TestItemsSeveralWorkersAreOneRowWithBrainsMark(t *testing.T) {
	in := Input{Snapshot: brain.Snapshot{Workers: observed("a", "b"), CurrentWork: []brain.CurrentWork{{ID: "r", Title: "Release", Status: brain.WorkRunning, WorkerSessions: []brain.WorkWorkerSession{
		{SessionID: "a", Provider: "codex", Live: true, Summary: "Writing notes", JoinedAt: t0.Add(-3 * time.Minute)},
		{SessionID: "b", Provider: "claude", Live: true, JoinedAt: t0.Add(-time.Minute)},
	}}}}}
	state := ProjectInput(in, t0)
	if state.Running != 1 || len(state.Items) != 1 {
		t.Fatalf("state = %+v", state)
	}
	item := state.Items[0]
	if item.Agent != AgentBrain || item.Open != OpenWork || item.ID != "r" || item.Line != "Writing notes" {
		t.Fatalf("item = %+v", item)
	}
}

func TestItemsSessionThatAsksHidesItsWorkRow(t *testing.T) {
	in := Input{
		Snapshot: brain.Snapshot{CurrentWork: []brain.CurrentWork{{ID: "w", Title: "Deploy", Status: brain.WorkRunning, AttemptSessionID: "s",
			WorkerSessions: []brain.WorkWorkerSession{{SessionID: "s", Provider: "claude", Live: true}}}}},
		Sessions: []Session{{ID: "s", Title: "main:2", Provider: "claude", Delegated: true, Running: true, Asks: NeedsAnswer, Ask: "Sign in to npm"}},
	}
	state := ProjectInput(in, t0)
	if state.Running != 0 || state.NeedsCount != 1 || len(state.Items) != 1 || state.Items[0].Key != "session:s" {
		t.Fatalf("state = %+v", state)
	}
	if state.Kind != KindNeedsYou || state.Question != nil || state.RunKey == "" {
		t.Fatalf("a Session's request is needs you without a Work question: %+v", state)
	}
}

func TestItemsBrainsOwnPrompt(t *testing.T) {
	state := ProjectInput(Input{HostAsk: "Allow Bash: rm -rf build?", HostAskSince: t0}, t0)
	if state.Kind != KindNeedsYou || state.NeedsCount != 1 || len(state.Items) != 1 {
		t.Fatalf("state = %+v", state)
	}
	if item := state.Items[0]; item.Open != OpenBrain || item.Agent != AgentBrain || item.Needs != NeedsAnswer {
		t.Fatalf("item = %+v", item)
	}
}

func TestItemsQuietIsIdleWithCounts(t *testing.T) {
	in := Input{Snapshot: brain.Snapshot{OpenWork: []brain.OpenWork{
		{ID: "a", Status: brain.WorkOpen},
		{ID: "b", Status: brain.WorkWaiting},
	}}}
	state := ProjectInput(in, t0)
	if state.Kind != KindIdle || state.Waiting != 2 || len(state.Items) != 0 {
		t.Fatalf("state = %+v", state)
	}
}

func TestItemClockIsNotANewState(t *testing.T) {
	var got []State
	p := NewProjector(1, 0, func(state State) { got = append(got, state) })
	p.now = func() time.Time { return t0 }
	in := func(started time.Time) Input {
		return Input{Snapshot: withWork("new", "s"), Sessions: []Session{
			{ID: "new", Title: "x", Running: true, StartedAt: t0.Add(time.Hour)},
			{ID: "s", Title: "y", Running: true, StartedAt: started},
		}}
	}
	p.Observe(in(t0))
	p.Observe(in(t0.Add(time.Second)))
	if len(got) != 1 {
		t.Fatalf("a moved clock anchor must not report again, got %d states", len(got))
	}
	if p.Current().Items[1].StartedAt != t0.Add(time.Second).UnixMilli() {
		t.Fatalf("but the current state keeps the newest anchor")
	}
}

func TestItemRunningLineIsNotANewStateButAnAskIs(t *testing.T) {
	var got []State
	p := NewProjector(1, 0, func(state State) { got = append(got, state) })
	p.now = func() time.Time { return t0 }
	running := func(line string) Input {
		return Input{Snapshot: withWork("s"), Sessions: []Session{{ID: "s", Title: "x", Line: line, Running: true, StartedAt: t0}}}
	}
	p.Observe(running("Reading the brief"))
	p.Observe(running("Editing main.go"))
	if len(got) != 1 {
		t.Fatalf("a running row's new line must not push again, got %d states", len(got))
	}
	if p.Current().Items[0].Line != "Editing main.go" {
		t.Fatalf("but the current state (fetches, live_state_get) carries the newest line")
	}
	asking := func(ask string) Input {
		return Input{Snapshot: withWork("s"), Sessions: []Session{{ID: "s", Title: "x", Asks: NeedsAnswer, Ask: ask, AskSince: t0}}}
	}
	p.Observe(asking("Allow npm publish?"))
	p.Observe(asking("Allow git push?"))
	if len(got) != 3 {
		t.Fatalf("what a request asks is news, got %d states", len(got))
	}
}

// Only Brain's question puts a Work in Needs you (owner 2026-11-19, client
// core/work/surface.ts): a Work parked on a user_input wake with nothing
// asked, as Brain's `work update -status waiting` leaves it, is a quiet wait
// on the notification and widgets too.
func TestItemsAWaitWithNothingAskedIsNotNeedsYou(t *testing.T) {
	since := t0.Add(-time.Hour)
	in := Input{Snapshot: brain.Snapshot{CurrentWork: []brain.CurrentWork{
		{ID: "parked", Title: "MewlaScreenVideo", Status: brain.WorkWaiting, ProgressMode: brain.WorkProgressWaiting, WaitFor: "brain-thread:b1",
			Wake: &brain.WorkWake{Kind: brain.WorkWakeUserInput, Ref: "brain-thread:b1"}, AttentionSince: &since},
		{ID: "named", Title: "CiSessionStoreReview", Status: brain.WorkWaiting, WaitFor: "new heads of freeride-aws#108 to re-check",
			Wake: &brain.WorkWake{Kind: brain.WorkWakeUserInput, Ref: "new heads of freeride-aws#108 to re-check"}},
	}}}
	state := ProjectInput(in, t0)
	if state.Kind == KindNeedsYou || state.NeedsCount != 0 || state.Waiting != 2 || len(state.Items) != 0 {
		t.Fatalf("a wait with nothing asked is not Needs you: kind=%s needs=%d waiting=%d items=%+v", state.Kind, state.NeedsCount, state.Waiting, state.Items)
	}
	in.Snapshot.CurrentWork[0].Question = "Ship the H.264 path now?"
	in.Snapshot.CurrentWork[0].Choices = []string{"Ship", "Wait"}
	state = ProjectInput(in, t0)
	if state.Kind != KindNeedsYou || state.NeedsCount != 1 || len(state.Items) != 1 || state.Items[0].Line != "Ship the H.264 path now?" {
		t.Fatalf("Brain's question is Needs you, its line the question: %+v", state)
	}
}

// A Work's row reads as its card does (owner 2026-12-03): the judge's title
// and line, in the language the card already has; the Work's own name and
// the Worker's words only until the judge has written them.
func TestItemsWorkRowReadsAsItsCard(t *testing.T) {
	work := brain.CurrentWork{
		ID: "w", Title: "review-p421-r4", Status: brain.WorkRunning, AttemptSessionID: "s",
		WorkerSessions: []brain.WorkWorkerSession{{SessionID: "s", Provider: "claude", Live: true, Summary: "#421 merged c6bfd7d0; watching release", JoinedAt: t0.Add(-time.Hour)}},
	}
	in := Input{
		Snapshot: brain.Snapshot{Workers: observed("s"), CurrentWork: []brain.CurrentWork{work}},
		Sessions: []Session{{ID: "s", Title: "review-p421-r4", Provider: "claude", Line: "#421 merged c6bfd7d0; watching release", Delegated: true, Running: true, StartedAt: t0.Add(-time.Hour), ProgressAt: t0}},
	}
	item := ProjectInput(in, t0).Items[0]
	if item.Title != "review-p421-r4" || item.Line != "#421 merged c6bfd7d0; watching release" {
		t.Fatalf("before the judge wrote the card, the Work's name and the Worker's words: %+v", item)
	}
	in.Snapshot.CurrentWork[0].Shown = &brain.WorkShown{Title: "Perpetuo 引文标记修复评审", Line: "修复已合并，等发布上线后冒烟测试。"}
	item = ProjectInput(in, t0).Items[0]
	if item.Title != "Perpetuo 引文标记修复评审" || item.Line != "修复已合并，等发布上线后冒烟测试。" {
		t.Fatalf("the card's title and line: %+v", item)
	}
}

// Time shows only when something is stalled (owner 2026-12-03): a running
// row whose delegated Worker has not reported for StallAfter carries when it
// last did; a fresh one, and the person's own Session, carry nothing.
func TestItemsStalledRowCarriesItsLastReport(t *testing.T) {
	quiet := t0.Add(-StallAfter - time.Minute)
	in := Input{
		Snapshot: brain.Snapshot{Workers: observed("a", "b", "c"), CurrentWork: []brain.CurrentWork{
			{ID: "stuck", Title: "Stuck", Status: brain.WorkRunning, AttemptSessionID: "a", WorkerSessions: []brain.WorkWorkerSession{{SessionID: "a", Provider: "claude", Live: true, JoinedAt: t0.Add(-2 * time.Hour)}}},
			{ID: "fresh", Title: "Fresh", Status: brain.WorkRunning, AttemptSessionID: "b", WorkerSessions: []brain.WorkWorkerSession{{SessionID: "b", Provider: "claude", Live: true, JoinedAt: t0.Add(-3 * time.Hour)}}},
			{ID: "silent", Title: "Never reported", Status: brain.WorkRunning, AttemptSessionID: "c", WorkerSessions: []brain.WorkWorkerSession{{SessionID: "c", Provider: "claude", Live: true, JoinedAt: t0.Add(-time.Hour)}}},
		}},
		Sessions: []Session{
			{ID: "a", Delegated: true, Running: true, StartedAt: t0.Add(-2 * time.Hour), ProgressAt: quiet},
			{ID: "b", Delegated: true, Running: true, StartedAt: t0.Add(-3 * time.Hour), ProgressAt: t0.Add(-5 * time.Minute)},
			{ID: "c", Delegated: true, Running: true, StartedAt: t0.Add(-time.Hour)},
			{ID: "mine", Title: "mewla", Running: true, StartedAt: t0.Add(-4 * time.Hour)},
		},
	}
	state := ProjectInput(in, t0)
	quietOf := map[string]int64{}
	for _, item := range state.Items {
		quietOf[item.Key] = item.QuietSince
	}
	if len(quietOf) != 3 {
		t.Fatalf("the person's own Session never stalls: %+v", state.Items)
	}
	if quietOf["work:stuck"] != quiet.UnixMilli() {
		t.Fatalf("a Worker quiet past StallAfter carries its last report: %+v", state.Items)
	}
	if quietOf["work:silent"] != t0.Add(-time.Hour).UnixMilli() {
		t.Fatalf("one that never reported is quiet since it started: %+v", state.Items)
	}
	if quietOf["work:fresh"] != 0 {
		t.Fatalf("a fresh report carries no time: %+v", state.Items)
	}
}

func TestItemStallingIsANewState(t *testing.T) {
	var got []State
	p := NewProjector(1, 0, func(state State) { got = append(got, state) })
	p.now = func() time.Time { return t0 }
	in := Input{Snapshot: withWork("s"), Sessions: []Session{{ID: "s", Title: "x", Delegated: true, Running: true, StartedAt: t0, ProgressAt: t0}}}
	p.now = func() time.Time { return t0.Add(time.Minute) }
	p.Observe(in)
	p.now = func() time.Time { return t0.Add(StallAfter + time.Minute) }
	p.Observe(in)
	p.now = func() time.Time { return t0.Add(StallAfter + 5*time.Minute) }
	p.Observe(in)
	if len(got) != 2 || got[1].Items[0].QuietSince != t0.UnixMilli() {
		t.Fatalf("going quiet is news once, not every tick: %d states %+v", len(got), got)
	}
}

// Brain's question comes first among what waits for you (bbe504c36): a
// Session's later approval does not push it down.
func TestItemsBrainsQuestionBeforeASessionsRequest(t *testing.T) {
	asked := t0.Add(-10 * time.Minute)
	in := Input{
		Snapshot: brain.Snapshot{CurrentWork: []brain.CurrentWork{{ID: "q", Title: "Pricing", Status: brain.WorkRunning, Question: "Ship it?", Choices: []string{"Ship", "Wait"}, AttentionSince: &asked}}},
		Sessions: []Session{{ID: "ask", Title: "infra", Provider: "codex", Asks: NeedsApprove, Ask: "Run git push", AskSince: t0.Add(-time.Minute)}},
	}
	state := ProjectInput(in, t0)
	if len(state.Items) != 2 || state.Items[0].Key != "work:q" || state.Items[1].Key != "session:ask" {
		t.Fatalf("Brain's question first: %+v", state.Items)
	}
}

// A Worker inside the quiet it declared (its --lease, waiting on CI) is not
// stalled; past it, the 20-minute rule holds.
func TestItemsAWorkerInsideItsLeaseIsNotStalled(t *testing.T) {
	quiet := t0.Add(-StallAfter - 10*time.Minute)
	in := Input{Snapshot: withWork("s"), Sessions: []Session{{ID: "s", Title: "ci", Delegated: true, Running: true, StartedAt: t0.Add(-time.Hour), ProgressAt: quiet, CheckBy: t0.Add(5 * time.Minute)}}}
	if got := ProjectInput(in, t0).Items[0].QuietSince; got != 0 {
		t.Fatalf("inside its lease: quiet_since = %d", got)
	}
	if got := ProjectInput(in, t0.Add(6*time.Minute)).Items[0].QuietSince; got != quiet.UnixMilli() {
		t.Fatalf("past its lease: quiet_since = %d", got)
	}
}

// Five rows in CJK, every text at its longest, and a Work question with its
// choices still fit one push (FCM data is at most 4 KB, sent as the JSON string).
func TestFiveLongCJKRowsFitAPush(t *testing.T) {
	long := strings.Repeat("长", 300)
	asked := t0.Add(-time.Minute)
	var refs []brain.WorkerRef
	var works []brain.CurrentWork
	var sessions []Session
	for i := 0; i < 8; i++ {
		id := fmt.Sprintf("w%d-0123456789abcdef0123456789abcdef", i)
		sid := fmt.Sprintf("mh-%024d", i)
		refs = append(refs, observed(sid)...)
		works = append(works, brain.CurrentWork{
			ID: id, Title: long, Status: brain.WorkRunning, AttemptSessionID: sid,
			Shown:          &brain.WorkShown{Title: long, Line: long},
			Progress:       &brain.WorkProgress{Stage: brain.ProgressMoving, Percent: 40},
			WorkerSessions: []brain.WorkWorkerSession{{SessionID: sid, Provider: "claude", Live: true, JoinedAt: t0.Add(-time.Duration(i) * time.Minute)}},
		})
		sessions = append(sessions, Session{ID: sid, Title: long, Provider: "claude", Line: long, Delegated: true, Running: true, StartedAt: t0.Add(-time.Hour), ProgressAt: t0.Add(-time.Hour)})
	}
	works[0].Question, works[0].Choices, works[0].AttentionSince = long, []string{long, long, long}, &asked
	works[1].Question, works[1].AttentionSince = long, &asked
	state := ProjectInput(Input{Snapshot: brain.Snapshot{Workers: refs, CurrentWork: works}, Sessions: sessions, HostAsk: long, HostAskSince: t0}, t0)
	if len(state.Items) != maxItems {
		t.Fatalf("items = %d, want %d", len(state.Items), maxItems)
	}
	payload, _ := json.Marshal(state)
	wire, _ := json.Marshal(map[string]string{"payload": string(payload), "epoch": "1796300000000", "seq": "123", "mewla_live": "1", "server_ref": "srv-0123456789abcdef"})
	if len(wire) > 3800 {
		t.Fatalf("a push of %d bytes is too close to FCM's 4 KB", len(wire))
	}
}

// What Brain asked in a reply waits for the person as a Work's question does,
// and the newer of the two is the one a surface answers.
func TestItemsWhatBrainAskedInAReply(t *testing.T) {
	now := time.Date(2026, 3, 4, 9, 0, 0, 0, time.UTC)
	ask := func(id, question string, at time.Time, state asks.State, choices ...string) asks.Ask {
		return asks.Ask{ID: id, Question: question, Choices: choices, Todo: len(choices) == 0, AskedAt: at, State: state}
	}
	snapshot := brain.Snapshot{
		CurrentWork: []brain.CurrentWork{{ID: "w1", Title: "Sync", Status: brain.WorkWaiting, Question: "Keep both?", Choices: []string{"Yes"}, UpdatedAt: now.Add(-time.Hour)}},
		Asks: []asks.Ask{
			ask("a1", "Post the clip?", now.Add(-2*time.Minute), asks.Open, "Post it", "Not yet"),
			ask("a2", "Old one?", now, asks.Answered, "Yes"),
		},
	}
	state := Project(snapshot, now)
	if state.NeedsCount != 2 || state.Question == nil || state.Question.Kind != QuestionAsk || state.Question.AskID != "a1" || state.Title != "Brain" {
		t.Fatalf("%+v question=%+v", state, state.Question)
	}
	if choice, ok := state.Question.FullChoice(1); !ok || choice != "Not yet" {
		t.Fatalf("choice = %q", choice)
	}
	if len(state.Items) != 2 || state.Items[0].Key != "ask:a1" || state.Items[0].Open != OpenBrain || state.Items[0].Line != "Post the clip?" {
		t.Fatalf("items = %+v", state.Items)
	}
	snapshot.CurrentWork[0].UpdatedAt = now
	if got := Project(snapshot, now).Question; got.Kind != QuestionWork {
		t.Fatalf("the newer question is the Work's: %+v", got)
	}
	snapshot.Asks = []asks.Ask{ask("a3", "Sign in to the test account", now.Add(time.Minute), asks.Open)}
	if got := Project(snapshot, now).Question; got.AskID != "a3" || len(got.Choices) != 1 || got.Choices[0] != asks.Done {
		t.Fatalf("something to do: %+v", got)
	}
}

// The widget's counts are the Work page's rows, whatever the Works are.
func TestCountsAreTheWorkPagesRows(t *testing.T) {
	review := t0.Add(-48 * time.Hour)
	snapshot := brain.Snapshot{
		Things:  []brain.Thing{{ID: "t-1", Name: "One thing", Works: []brain.ThingWork{{ID: "b"}, {ID: "c"}}}},
		Workers: []brain.WorkerRef{{ID: "s1", Status: "running", Updated: t0}},
		CurrentWork: []brain.CurrentWork{
			{ID: "a", Status: brain.WorkWaiting, WorkerSessions: []brain.WorkWorkerSession{{SessionID: "s1", Live: true}}},
			{ID: "b", Status: brain.WorkRunning},
			{ID: "c", Status: brain.WorkRunning},
			{ID: "d", Status: brain.WorkWaiting, List: brain.WorkListFacts{ReviewSince: &review}},
			{ID: "e", Status: brain.WorkWaiting},
		},
	}
	list := brain.NewWorkList(snapshot, t0)
	state := ProjectInput(Input{Snapshot: snapshot, Sessions: []Session{{ID: "s1", Running: true, Delegated: true}}}, t0)
	if state.Running != 1 || state.Running != len(list.Progress) || state.Waiting != 2 || state.Waiting != len(list.Waiting) || len(list.Stuck) != 1 {
		t.Fatalf("running=%d waiting=%d list=%+v", state.Running, state.Waiting, list)
	}
}

// The old list could say "21 in progress": three rows of Work (one
// genuinely executing), plus eighteen panes with no Work on the page.
func TestTwentyOneInProgress(t *testing.T) {
	snapshot := withWork("a", "b")
	snapshot.Things = []brain.Thing{{ID: "thing", Works: []brain.ThingWork{{ID: "work-a"}, {ID: "work-b"}, {ID: "review"}}}}
	review := t0.Add(-time.Minute)
	snapshot.Told = map[string][]brain.Told{"work-a": {{MessageID: "note", At: review}}}
	snapshot.CurrentWork = append(snapshot.CurrentWork,
		brain.CurrentWork{ID: "review", List: brain.WorkListFacts{ReviewSince: &review}},
		brain.CurrentWork{ID: "returned", List: brain.WorkListFacts{ReviewSince: &review}},
		brain.CurrentWork{ID: "stale", Status: brain.WorkRunning},
		brain.CurrentWork{ID: "trigger", List: brain.WorkListFacts{Trigger: true}},
		brain.CurrentWork{ID: "waiting", Wake: &brain.WorkWake{Kind: brain.WorkWakeNamed}},
	)
	in := Input{Snapshot: snapshot}
	for i := range 18 {
		id := fmt.Sprintf("standalone-%d", i)
		in.Sessions = append(in.Sessions, Session{ID: id, Running: true, Delegated: i%2 == 0})
		in.Snapshot.Workers = append(in.Snapshot.Workers, worker(id, id, "running", "", t0))
	}
	state := ProjectInput(in, t0)
	if state.Running != 1 || state.Waiting != 3 || len(state.Items) != 1 || state.Items[0].ID != "work-a" {
		t.Fatalf("rows: %+v", state)
	}
	in.Snapshot.CurrentWork = nil
	state = ProjectInput(in, t0)
	if state.Running != 0 || state.Kind != KindIdle || len(state.Items) != 0 {
		t.Fatalf("standalone panes woke the widget: %+v", state)
	}
}

func TestOneThingAsksThroughTwoSessions(t *testing.T) {
	in := Input{Snapshot: withWork("a", "b"), Sessions: []Session{{ID: "a", Asks: NeedsAnswer}, {ID: "b", Asks: NeedsApprove, Requests: 2}}}
	in.Snapshot.Things = []brain.Thing{{ID: "t", Works: []brain.ThingWork{{ID: "work-a"}, {ID: "work-b"}}}}
	got := ProjectInput(in, t0)
	if got.NeedsCount != 1 || got.Running != 0 || len(got.Items) != 1 {
		t.Fatalf("same thing counted twice: %+v", got)
	}
}
