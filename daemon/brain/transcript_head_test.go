package brain

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/work"
)

// A late-bound Codex Host transcript: the chat held another conversation's
// rollout while its own grew, and was bound to its own only when that file
// was past the tail read's bounds. All content is synthetic.

const (
	headTurns     = 120
	headTurnBatch = 10
	headSameText  = "synthetic same question"
)

// headRollout is one synthetic Brain chat as Codex writes it: session_meta, a
// pair from before the chat, the private activation turn, then turns that
// each hold an echo, the person's message, reasoning, a tool call with its
// output, a progress line and the answer in both forms. Two turns carry the
// same words; one is a Work event delivered to Brain.
type headRollout struct {
	start time.Time
	id    string
	cwd   string
	pad   int
}

type headTurn struct {
	at       time.Time
	question string
	person   bool
	lines    [][]byte
}

func headStamp(at time.Time) string { return at.UTC().Format("2006-01-02T15:04:05.000Z") }

func headLine(t *testing.T, at time.Time, kind string, payload map[string]any) []byte {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"timestamp": headStamp(at), "type": kind, "payload": payload})
	if err != nil {
		t.Fatal(err)
	}
	return append(raw, '\n')
}

func headAnswer(i int) string { return fmt.Sprintf("synthetic answer %03d", i) }

func (h headRollout) preamble(t *testing.T) [][]byte {
	earlier := h.start.Add(-time.Hour)
	activation := h.start.Add(time.Second)
	return [][]byte{
		headLine(t, h.start, "session_meta", map[string]any{"id": h.id, "cwd": h.cwd, "originator": "codex_cli_rs", "timestamp": headStamp(h.start)}),
		headLine(t, earlier, "event_msg", map[string]any{"type": "user_message", "message": "synthetic earlier question"}),
		headLine(t, earlier.Add(time.Second), "event_msg", map[string]any{"type": "agent_message", "message": "synthetic earlier answer", "phase": "final_answer"}),
		headLine(t, activation, "event_msg", map[string]any{"type": "user_message", "message": "Brain Host activation contract: synthetic"}),
		headLine(t, activation.Add(time.Second), "event_msg", map[string]any{"type": "agent_message", "message": "synthetic activation ack", "phase": "final_answer"}),
	}
}

func (h headRollout) turn(t *testing.T, i int) headTurn {
	at := h.start.Add(10*time.Second + time.Duration(i)*300*time.Millisecond)
	step := func(n int) time.Time { return at.Add(time.Duration(n) * 10 * time.Millisecond) }
	turn := headTurn{at: at, question: fmt.Sprintf("synthetic question %03d", i), person: true}
	switch i {
	case 3, 7:
		turn.question = headSameText
	case 5:
		turn.person = false
		turn.question = work.FormatDirectWorkEventInput(work.DirectWorkEventInput{
			EventID: "evt-synthetic", WorkID: "work-synthetic", WorkRevision: 1, HandlingID: "handling-synthetic",
			ProviderTurnID: "turn-synthetic", WorkTitle: "synthetic work", Kind: "progress", Source: "worker",
			Summary: "synthetic work event", NextAction: "synthetic next action",
			ContextRef: "work:work-synthetic", PayloadRef: "event:evt-synthetic",
		})
		if !work.IsDirectWorkEventPresentationInput(turn.question) {
			t.Fatalf("synthetic Work event input is not the internal shape")
		}
	}
	output := fmt.Sprintf("synthetic tool output %03d ", i) + strings.Repeat("x", h.pad)
	answer := headAnswer(i)
	turn.lines = [][]byte{
		headLine(t, at, "response_item", map[string]any{"type": "message", "role": "user", "content": []any{map[string]any{"type": "input_text", "text": turn.question}}}),
		headLine(t, at, "event_msg", map[string]any{"type": "user_message", "message": turn.question}),
		headLine(t, step(1), "event_msg", map[string]any{"type": "agent_reasoning", "text": fmt.Sprintf("synthetic reasoning %03d", i)}),
		headLine(t, step(2), "response_item", map[string]any{"type": "function_call", "name": "exec_command", "arguments": `{"cmd":"true"}`, "call_id": fmt.Sprintf("call_%03d", i)}),
		headLine(t, step(3), "response_item", map[string]any{"type": "function_call_output", "call_id": fmt.Sprintf("call_%03d", i), "output": output}),
		headLine(t, step(4), "event_msg", map[string]any{"type": "agent_message", "message": fmt.Sprintf("synthetic progress %03d", i), "phase": "commentary"}),
		headLine(t, step(5), "response_item", map[string]any{"type": "message", "role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": answer}}}),
		headLine(t, step(5), "event_msg", map[string]any{"type": "agent_message", "message": answer, "phase": "final_answer"}),
	}
	return turn
}

func appendRollout(t *testing.T, path string, lines [][]byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	for _, line := range lines {
		if _, err := file.Write(line); err != nil {
			t.Fatal(err)
		}
	}
}

// headRig is a newChatRolloutRig whose Host announced its own thread, with
// one capture loop's reader and checkpoint.
type headRig struct {
	*newChatRolloutRig
	rollout headRollout
	reader  *work.ProviderConversationReader
	state   *hostTranscriptCaptureState
	told    int
}

func newHeadRig(t *testing.T, pad int) *headRig {
	r := &headRig{newChatRolloutRig: newNewChatRolloutRig(t), reader: work.NewProviderConversationReader(), state: &hostTranscriptCaptureState{}}
	r.rollout = headRollout{start: r.start, id: r.newID, cwd: r.store.WorkspacePath(), pad: pad}
	r.store.OnHostReply(func(HostReply) { r.told++ })
	r.announceNewThread()
	return r
}

func (r *headRig) admit(turn headTurn, receipt string) {
	r.t.Helper()
	if !turn.person {
		return
	}
	r.store.now = func() time.Time { return turn.at.Add(-100 * time.Millisecond) }
	defer func() { r.store.now = nil }()
	prepared, created, err := r.service.PrepareHostUserInput(r.hostID, receipt, turn.question, "brain-thread:"+r.thread)
	if err != nil || !created {
		r.t.Fatalf("prepare %s: created=%v err=%v", receipt, created, err)
	}
	if err := r.service.AdmitHostUserInput(prepared); err != nil {
		r.t.Fatal(err)
	}
}

func (r *headRig) captureLoop(passes int) {
	r.t.Helper()
	for i := 0; i < passes; i++ {
		if _, err := r.service.captureHostTranscript(r.reader, r.state); err != nil {
			r.t.Fatal(err)
		}
	}
}

// grow writes turns [from, to) and lets the capture loop see them, as a
// correctly bound chat sees its transcript grow.
func (r *headRig) grow(from, to int) {
	for i := from; i < to; i++ {
		turn := r.rollout.turn(r.t, i)
		r.admit(turn, fmt.Sprintf("receipt-%03d", i))
		appendRollout(r.t, r.newPath, turn.lines)
	}
	r.captureLoop(2)
}

func (r *headRig) rows() []headRow {
	r.t.Helper()
	items, err := r.store.ThreadTimeline(r.thread, 1<<20)
	if err != nil {
		r.t.Fatal(err)
	}
	out := make([]headRow, 0, len(items))
	for _, item := range items {
		out = append(out, headRow{ID: item.ID, Kind: item.Kind, Role: item.Role, Body: item.Body, Echo: item.AdmissionEchoEventID, At: item.CreatedAt.Sub(r.start)})
	}
	return out
}

func countBody(rows []headRow, body string) int {
	n := 0
	for _, row := range rows {
		if row.Body == body {
			n++
		}
	}
	return n
}

// lateRig writes the whole rollout before the chat is bound to it, admits
// every person message as it was sent, and captures once bound: the tail read
// alone.
func lateRig(t *testing.T, pad int) *headRig {
	r := newHeadRig(t, pad)
	appendRollout(t, r.newPath, r.rollout.preamble(t))
	for i := 0; i < headTurns; i++ {
		turn := r.rollout.turn(t, i)
		r.admit(turn, fmt.Sprintf("receipt-%03d", i))
		appendRollout(t, r.newPath, turn.lines)
	}
	r.captureLoop(2)
	if host := r.host(); host.ProviderSessionID != r.newID || host.TranscriptPath != r.newPath {
		t.Fatalf("late rig not bound to its own rollout: %+v", host)
	}
	return r
}

func equalHeadRows(left, right []headRow) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

func diffHeadRows(t *testing.T, got, want []headRow) {
	t.Helper()
	for i := 0; i < len(got) || i < len(want); i++ {
		var g, w headRow
		if i < len(got) {
			g = got[i]
		}
		if i < len(want) {
			w = want[i]
		}
		if g != w {
			t.Fatalf("row %d (of %d, want %d):\n got  %+v\n want %+v", i, len(got), len(want), g, w)
		}
	}
}

func (r *headRig) plan() HeadRepair {
	r.t.Helper()
	result, err := r.service.RepairTranscriptHead(context.Background(), r.thread, "", false)
	if err != nil {
		r.t.Fatal(err)
	}
	return result
}

func (r *headRig) apply(plan string) (HeadRepair, error) {
	return r.service.RepairTranscriptHead(context.Background(), r.thread, plan, true)
}

func (r *headRig) mustApply(plan string) HeadRepair {
	r.t.Helper()
	result, err := r.apply(plan)
	if err != nil || !result.Applied {
		r.t.Fatalf("apply %s: %+v %v", plan, result, err)
	}
	return result
}

// grownRig is the chat as a correct binding captures it while it grows.
func grownRig(t *testing.T, pad int) (*headRig, []headRow) {
	grown := newHeadRig(t, pad)
	appendRollout(t, grown.newPath, grown.rollout.preamble(t))
	for from := 0; from < headTurns; from += headTurnBatch {
		grown.grow(from, from+headTurnBatch)
	}
	return grown, grown.rows()
}

func checkHeadCase(t *testing.T, pad int, wantLarge bool) {
	grown, want := grownRig(t, pad)
	info, err := os.Stat(grown.newPath)
	if err != nil {
		t.Fatal(err)
	}
	if large := info.Size() > 4<<20; large != wantLarge {
		t.Fatalf("rollout size %d: large=%v, want %v", info.Size(), large, wantLarge)
	}
	for i := 0; i < headTurns; i++ {
		if countBody(want, headAnswer(i)) != 1 {
			t.Fatalf("oracle shows answer %d %d times", i, countBody(want, headAnswer(i)))
		}
	}
	for _, hidden := range []string{"synthetic earlier answer", "synthetic activation ack", "synthetic reasoning", "synthetic tool output", "synthetic work event", "Brain Host activation contract"} {
		for _, row := range want {
			if strings.Contains(row.Body, hidden) {
				t.Fatalf("oracle shows %q: %+v", hidden, row)
			}
		}
	}
	// A chat bound from the start, however large its transcript, has
	// nothing to repair.
	if result := grown.plan(); result.Outcome != HeadRepairNothing || result.Plan != "" {
		t.Fatalf("plan of a chat bound from the start: %+v", result)
	}

	late := lateRig(t, pad)
	before := late.rows()
	if countBody(before, headAnswer(0)) != 0 {
		t.Fatalf("the tail read reached the start: the case does not reproduce")
	}
	open := 0
	for _, row := range before {
		if row.Kind == timelineKindUserMessage && row.Echo == "" {
			open++
		}
	}
	if open == 0 {
		t.Fatalf("no person message waits for its echo before the repair")
	}

	plan := late.plan()
	t.Logf("oracle rows %d; tail-only rows %d (answer 0 missing, %d person messages without echo); plan %+v", len(want), len(before), open, plan)
	if plan.Outcome != HeadRepairPlanned || plan.Applied || plan.Replies == 0 || plan.Credits != open || plan.Plan == "" {
		t.Fatalf("plan = %+v, want replies and %d credits", plan, open)
	}
	if again := late.plan(); again.Plan != plan.Plan {
		t.Fatalf("the same chat planned twice: %s then %s", plan.Plan, again.Plan)
	}
	if got := late.rows(); !equalHeadRows(got, before) {
		t.Fatalf("a plan changed the chat")
	}
	// An apply that does not name the plan writes nothing.
	if result, err := late.apply("head-0000000000000000"); err != nil || result.Applied || result.Outcome != HeadRepairPlanMismatch {
		t.Fatalf("apply of another plan: %+v %v", result, err)
	}
	if got := late.rows(); !equalHeadRows(got, before) {
		t.Fatalf("a refused apply changed the chat")
	}

	told := late.told
	applied := late.mustApply(plan.Plan)
	if applied.Replies != plan.Replies || applied.Others != plan.Others || applied.Credits != plan.Credits || applied.Plan != plan.Plan {
		t.Fatalf("applied %+v, planned %+v", applied, plan)
	}
	if late.told != told {
		t.Fatalf("repaired rows were told as new replies: %d", late.told-told)
	}
	if got := late.rows(); !equalHeadRows(got, want) {
		diffHeadRows(t, got, want)
	}

	// Again, after the next captures, and after a restart's first captures:
	// nothing more, and the same plan id applies nothing.
	late.captureLoop(2)
	if again := late.plan(); again.Outcome != HeadRepairNothing {
		t.Fatalf("plan after apply: %+v", again)
	}
	if result, err := late.apply(plan.Plan); err != nil || result.Applied {
		t.Fatalf("second apply: %+v %v", result, err)
	}
	late.state = &hostTranscriptCaptureState{}
	late.reader = work.NewProviderConversationReader()
	late.captureLoop(2)
	if again := late.plan(); again.Outcome != HeadRepairNothing {
		t.Fatalf("plan after a restart: %+v", again)
	}
	if got := late.rows(); !equalHeadRows(got, want) {
		diffHeadRows(t, got, want)
	}
}

// A rollout past 4 MiB, bound late: the replies at its start come back once,
// in place, as a chat bound from the start shows them, and quietly.
func TestLateBoundLargeRolloutRecoversItsStart(t *testing.T) {
	checkHeadCase(t, 128<<10, true)
}

// A rollout under 4 MiB with more events than the tail read keeps.
func TestLateBoundBusyRolloutRecoversItsStart(t *testing.T) {
	checkHeadCase(t, 200, false)
}

// The capture loop never writes a transcript's start on its own: only the
// operator's repair does.
func TestCaptureLoopLeavesTheHeadAlone(t *testing.T) {
	r := lateRig(t, 200)
	before := r.rows()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.service.RunHostTranscriptCapture(ctx); close(done) }()
	time.Sleep(1500 * time.Millisecond)
	cancel()
	<-done
	if !equalHeadRows(r.rows(), before) {
		t.Fatalf("the capture loop changed the chat")
	}
}

// Records the tail read appends after a plan leave the plan as it was: it
// applies, and the new records enter once through the tail read.
func TestHeadPlanSurvivesTailAppends(t *testing.T) {
	r := lateRig(t, 200)
	plan := r.plan()
	for i := headTurns; i < headTurns+3; i++ {
		turn := r.rollout.turn(t, i)
		r.admit(turn, fmt.Sprintf("receipt-%03d", i))
		appendRollout(t, r.newPath, turn.lines)
	}
	r.captureLoop(2)
	if again := r.plan(); again.Plan != plan.Plan {
		t.Fatalf("tail records changed the plan: %s -> %s", plan.Plan, again.Plan)
	}
	r.mustApply(plan.Plan)
	r.captureLoop(2)
	rows := r.rows()
	for i := 0; i < headTurns+3; i++ {
		if n := countBody(rows, headAnswer(i)); n != 1 {
			t.Fatalf("answer %d shown %d times", i, n)
		}
	}
	for i := 1; i < len(rows); i++ {
		if rows[i].At < rows[i-1].At {
			t.Fatalf("rows out of time order at %d: %+v after %+v", i, rows[i], rows[i-1])
		}
	}
}

// A write that fails part way leaves nothing behind: no credit, no row, the
// anchor where it was. The same plan applies once the fault is gone.
func TestHeadApplyIsOneTransaction(t *testing.T) {
	_, want := grownRig(t, 200)
	r := lateRig(t, 200)
	before := r.rows()
	plan := r.plan()
	held := map[string]bool{}
	for _, row := range before {
		held[row.ID] = true
	}
	last := ""
	for _, row := range want {
		if !held[row.ID] {
			last = row.ID
		}
	}
	if last == "" {
		t.Fatal("no planned row")
	}
	// A fault on the plan's last row, after the credits and the rows before
	// it were written in the transaction (test-only: a trigger on this
	// store's copy).
	if _, err := r.store.db.Exec(`CREATE TRIGGER head_fault BEFORE INSERT ON timeline WHEN NEW.id = '` + last + `' BEGIN SELECT RAISE(ABORT, 'injected fault'); END`); err != nil {
		t.Fatal(err)
	}
	if result, err := r.apply(plan.Plan); err == nil || result.Applied {
		t.Fatalf("apply through a fault: %+v %v", result, err)
	}
	if got := r.rows(); !equalHeadRows(got, before) {
		diffHeadRows(t, got, before)
	}
	if again := r.plan(); again.Plan != plan.Plan {
		t.Fatalf("a failed apply moved the plan: %+v", again)
	}
	if _, err := r.store.db.Exec(`DROP TRIGGER head_fault`); err != nil {
		t.Fatal(err)
	}
	r.mustApply(plan.Plan)
	if got := r.rows(); !equalHeadRows(got, want) {
		diffHeadRows(t, got, want)
	}
}

// What the plan is read from must be the transcript the chat holds rows of:
// a rewritten boundary record, a shorter file, or an id stored elsewhere
// writes nothing.
func TestHeadRepairRefusesWhatItCannotMatch(t *testing.T) {
	r := lateRig(t, 200)
	before := r.rows()
	original, err := os.ReadFile(r.newPath)
	if err != nil {
		t.Fatal(err)
	}
	end, err := r.store.hostTranscriptHeadEnd(r.thread, r.newID)
	if err != nil || end <= 1 {
		t.Fatalf("anchor: %d %v", end, err)
	}
	restore := func() {
		if err := os.WriteFile(r.newPath, original, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// The boundary record rewritten in place (same length).
	rewritten := append([]byte(nil), original...)
	at := end - 1 + strings.Index(string(original[end-1:]), "synthetic")
	rewritten[at] = 'S'
	if err := os.WriteFile(r.newPath, rewritten, 0o600); err != nil {
		t.Fatal(err)
	}
	if result := r.plan(); result.Outcome != HeadRepairBoundary || result.Plan != "" {
		t.Fatalf("rewritten boundary: %+v", result)
	}
	// The file cut before the boundary record ends.
	if err := os.WriteFile(r.newPath, original[:end+10], 0o600); err != nil {
		t.Fatal(err)
	}
	if result := r.plan(); result.Outcome != work.CodexHeadBoundaryMissing {
		t.Fatalf("cut file: %+v", result)
	}
	restore()

	// A planned id already stored in another thread.
	plan := r.plan()
	_, want := grownRig(t, 200)
	held := map[string]bool{}
	for _, row := range before {
		held[row.ID] = true
	}
	for _, row := range want {
		if !held[row.ID] {
			if _, err := r.store.AppendTimelineItem(TimelineItem{ID: row.ID, ThreadID: "brain_1", SessionID: "other", Role: "assistant", Kind: timelineKindAssistantMessage, Body: "synthetic other"}); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	if result := r.plan(); result.Outcome != HeadRepairIDElsewhere {
		t.Fatalf("id stored elsewhere: %+v", result)
	}
	if result, err := r.apply(plan.Plan); err != nil || result.Applied {
		t.Fatalf("apply over an id stored elsewhere: %+v %v", result, err)
	}
	if got := r.rows(); !equalHeadRows(got, before) {
		t.Fatalf("a refused repair changed the chat")
	}
}

// Only the current chat, by its id, with its start named, is repaired.
func TestHeadRepairOnlyTheCurrentChat(t *testing.T) {
	r := lateRig(t, 200)
	before := r.rows()
	plan := r.plan()
	next := fmt.Sprintf("brain_%d", time.Now().UnixNano())
	if err := r.store.SetChatState(ChatState{ThreadID: next}); err != nil {
		t.Fatal(err)
	}
	if result, err := r.apply(plan.Plan); err != nil || result.Applied || result.Outcome != HeadRepairNotCurrent {
		t.Fatalf("apply after NewChat: %+v %v", result, err)
	}
	if !equalHeadRows(r.rows(), before) {
		t.Fatalf("the old chat changed")
	}
	if rows, err := r.store.ThreadTimeline(next, 1<<20); err != nil || len(rows) != 0 {
		t.Fatalf("new chat rows: %d %v", len(rows), err)
	}
	if err := r.store.SetChatState(ChatState{ThreadID: "thread-legacy"}); err != nil {
		t.Fatal(err)
	}
	result, err := r.service.RepairTranscriptHead(context.Background(), "thread-legacy", "", false)
	if err != nil || result.Outcome != HeadRepairChatWithoutStart {
		t.Fatalf("legacy chat: %+v %v", result, err)
	}
}

// A row a repair archived stays out.
func TestHeadRepairKeepsArchivedRowsOut(t *testing.T) {
	_, want := grownRig(t, 200)
	r := lateRig(t, 200)
	archived := ""
	for _, row := range want {
		if row.Body == headAnswer(1) {
			archived = row.ID
		}
	}
	if _, err := r.store.db.Exec(`INSERT INTO timeline_archive(origin, id, body) VALUES('repair', ?, '{}')`, archived); err != nil {
		t.Fatal(err)
	}
	r.mustApply(r.plan().Plan)
	rows := r.rows()
	if countBody(rows, headAnswer(1)) != 0 {
		t.Fatalf("an archived row came back")
	}
	if countBody(rows, headAnswer(0)) != 1 || countBody(rows, headAnswer(2)) != 1 {
		t.Fatalf("its neighbours did not")
	}
}

// A user record no admission claims (typed in the Host's own terminal, or
// any input of unknown origin) is not brought back: written now it would be
// the newest person message every reader of the chat sees.
func TestHeadRepairLeavesUnclaimedUserRecords(t *testing.T) {
	r := newHeadRig(t, 200)
	appendRollout(t, r.newPath, r.rollout.preamble(t))
	for i := 0; i < headTurns; i++ {
		turn := r.rollout.turn(t, i)
		if i != 2 {
			r.admit(turn, fmt.Sprintf("receipt-%03d", i))
		}
		appendRollout(t, r.newPath, turn.lines)
	}
	r.captureLoop(2)
	r.mustApply(r.plan().Plan)
	rows := r.rows()
	if n := countBody(rows, "synthetic question 002"); n != 0 {
		t.Fatalf("an unclaimed user record entered: %d", n)
	}
	if n := countBody(rows, headAnswer(2)); n != 1 {
		t.Fatalf("its answer shown %d times", n)
	}
	for _, message := range r.store.personRecent(3, time.Now()) {
		if strings.Contains(message.Text, "002") {
			t.Fatalf("an old record reads as a recent person message: %+v", message)
		}
	}
}

// headRow is a chat row as a client is sent it, with times relative to the
// chat's start (the rigs start at different moments).
type headRow struct {
	ID, Kind, Role, Body, Echo string
	At                         time.Duration
}

// A record before the anchor rewritten after the plan was shown, to the same
// length (same offsets, ids, times and counts): the old plan no longer names
// what would be written, so it writes nothing; the plan read again differs.
func TestHeadPlanNamesTheContentItWrites(t *testing.T) {
	r := lateRig(t, 200)
	before := r.rows()
	plan := r.plan()
	original, err := os.ReadFile(r.newPath)
	if err != nil {
		t.Fatal(err)
	}
	// Answer 0, in both its forms (the reply and its mirror), well before
	// the anchor.
	end, err := r.store.hostTranscriptHeadEnd(r.thread, r.newID)
	if err != nil {
		t.Fatal(err)
	}
	head := string(original[:end-1])
	if strings.Count(head, `"`+headAnswer(0)+`"`) != 2 {
		t.Fatalf("answer 0 forms before the anchor: %d", strings.Count(head, `"`+headAnswer(0)+`"`))
	}
	rewritten := append([]byte(strings.ReplaceAll(head, `"`+headAnswer(0)+`"`, `"SYNTHETIC answer 000"`)), original[end-1:]...)
	if len(rewritten) != len(original) {
		t.Fatal("the rewrite changed the length")
	}
	if err := os.WriteFile(r.newPath, rewritten, 0o600); err != nil {
		t.Fatal(err)
	}
	changed := r.plan()
	if changed.Outcome != HeadRepairPlanned || changed.Replies != plan.Replies || changed.Credits != plan.Credits || changed.First != plan.First || changed.Last != plan.Last {
		t.Fatalf("the rewrite should keep the plan's shape: %+v vs %+v", changed, plan)
	}
	if changed.Plan == plan.Plan {
		t.Fatalf("a rewritten record kept plan %s", plan.Plan)
	}
	if result, err := r.apply(plan.Plan); err != nil || result.Applied || result.Outcome != HeadRepairPlanMismatch {
		t.Fatalf("the old plan over a rewritten record: %+v %v", result, err)
	}
	if got := r.rows(); !equalHeadRows(got, before) {
		t.Fatalf("a refused apply changed the chat")
	}
	// The tail goes on; the plan of what is there now applies.
	for i := headTurns; i < headTurns+2; i++ {
		turn := r.rollout.turn(t, i)
		r.admit(turn, fmt.Sprintf("receipt-%03d", i))
		appendRollout(t, r.newPath, turn.lines)
	}
	r.captureLoop(2)
	if again := r.plan(); again.Plan != changed.Plan {
		t.Fatalf("tail records changed the plan: %s -> %s", changed.Plan, again.Plan)
	}
	r.mustApply(changed.Plan)
	rows := r.rows()
	if countBody(rows, headAnswer(0)) != 0 || countBody(rows, "SYNTHETIC answer 000") != 1 {
		t.Fatalf("the applied plan did not write what it named")
	}
}
