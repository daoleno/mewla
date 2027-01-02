package brain

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/asks"
	"github.com/daoleno/mewla/daemon/lifecycle"
)

var updateWorkList = flag.Bool("update", false, "write the lists of work-list.json anew")

const workListTable = "../../client/core/tray/testdata/work-list.json"

type workListCase struct {
	Name  string `json:"name"`
	Works []struct {
		Work  json.RawMessage `json:"work"`
		Facts struct {
			Created     time.Time  `json:"created"`
			Mentioned   time.Time  `json:"mentioned,omitzero"`
			ReviewSince *time.Time `json:"review_since,omitempty"`
			Trigger     bool       `json:"trigger,omitempty"`
		} `json:"facts"`
	} `json:"works"`
	Workers []WorkerRef `json:"workers"`
	Asks    []asks.Ask  `json:"asks"`
	// LeftOpen: the last closed Work of a thing with none open.
	Things   []Thing           `json:"things"`
	LeftOpen map[string]string `json:"left_open"`
	Told     map[string][]Told `json:"told"`
	Closed   []endedWork       `json:"closed"`
	Pill     string            `json:"pill"`
	List     WorkList          `json:"list"`
}

// The table the app's test reads too (client/core/tray/workList.test.ts): what
// the daemon sends for each case is what the app is shown to draw and count.
func TestWorkListTable(t *testing.T) {
	raw, err := os.ReadFile(workListTable)
	if err != nil {
		t.Fatal(err)
	}
	var table struct {
		Now        time.Time      `json:"now"`
		HeardUntil time.Time      `json:"heard_until"`
		Cases      []workListCase `json:"cases"`
	}
	if err := json.Unmarshal(raw, &table); err != nil {
		t.Fatal(err)
	}
	lists := make([]WorkList, len(table.Cases))
	for index, c := range table.Cases {
		snapshot := Snapshot{Workers: c.Workers, Asks: c.Asks, Things: c.Things, LeftOpen: c.LeftOpen, Told: c.Told, Closed: c.Closed, HeardUntil: table.HeardUntil}
		for _, item := range c.Works {
			var work CurrentWork
			if err := json.Unmarshal(item.Work, &work); err != nil {
				t.Fatalf("%s: %v", c.Name, err)
			}
			f := item.Facts
			work.List = WorkListFacts{CreatedAt: f.Created, MentionedAt: f.Mentioned, ReviewSince: f.ReviewSince, Trigger: f.Trigger}
			snapshot.CurrentWork = append(snapshot.CurrentWork, work)
		}
		lists[index] = NewWorkList(snapshot, table.Now)
		got, _ := json.Marshal(lists[index])
		want, _ := json.Marshal(c.List)
		if !*updateWorkList && !bytes.Equal(got, want) {
			t.Errorf("%s:\n got %s\nwant %s", c.Name, got, want)
		}
	}
	if !*updateWorkList {
		return
	}
	// Only `list` is written; the cases stay as a person wrote them.
	var file map[string]any
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	for index, item := range file["cases"].([]any) {
		item.(map[string]any)["list"] = lists[index]
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", " ")
	if err := enc.Encode(file); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(workListTable, out.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestHeardUntil(t *testing.T) {
	now := time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC)
	began := now.Add(-10 * time.Minute)
	if got := heardUntil(false, nil, now); !got.Equal(now.Add(-time.Minute)) {
		t.Errorf("an idle Host has read everything but the last minute: %s", got)
	}
	if got := heardUntil(true, &began, now); !got.Equal(began.Add(-time.Minute)) {
		t.Errorf("a working one what came before its turn: %s", got)
	}
	if got := heardUntil(true, nil, now); !got.IsZero() {
		t.Errorf("one that began nobody knows when has read nothing for sure: %s", got)
	}
}

func TestStateWord(t *testing.T) {
	for in, want := range map[string]string{
		"等审核": "等审核", " In  review. ": "In review", "Brain 在审": "Brain 在审", "": "",
		"Waiting for the second reviewer": "", "等第二位评审者把意见写完": "",
	} {
		if got := stateWord(in); got != want {
			t.Errorf("stateWord(%q) = %q, want %q", in, got, want)
		}
	}
}

// A row written before rows had a state word is written once more, with no new
// evidence, and then left alone.
func TestARowInAnOlderFormatIsWrittenOnceMore(t *testing.T) {
	f := newProgressJudgeFixture(t, answerShownZh)
	f.reportVia(t, "running", "working", "fix deployed")
	f.advance(progressQuietGap + time.Second)
	if !f.judgeDue(t) || len(f.model.prompts) != 1 {
		t.Fatal("not judged")
	}
	if got := f.work(t).Shown.Format; got != shownFormat {
		t.Fatalf("format = %d", got)
	}
	// The sweep reads Brain's own state once; from then on nothing is new.
	f.service.requestChanged()
	f.advance(progressMinGap + time.Hour)
	f.judgeDue(t)
	judged := len(f.model.prompts)
	f.service.requestChanged()
	f.advance(progressMinGap + time.Hour)
	if f.judgeDue(t) {
		t.Fatal("a row in the present format was written again")
	}
	if err := f.store.updateWorkProgressLocked(f.workID, func(work *Work) (*WorkEvent, bool) {
		work.Shown = cloneWorkShown(work.Shown)
		work.Shown.Format = 0
		return nil, true
	}); err != nil {
		t.Fatal(err)
	}
	f.service.requestChanged()
	f.advance(progressMinGap + time.Second)
	if !f.judgeDue(t) || len(f.model.prompts) != judged+1 {
		t.Fatal("an older row was not written again")
	}
	f.service.requestChanged()
	f.advance(progressMinGap + time.Hour)
	if f.judgeDue(t) {
		t.Fatal("written more than once")
	}
}

// What Brain asks in a reply is the Work's question for its row's short words.
func TestAnAskInAReplyIsItsWorksQuestion(t *testing.T) {
	store, _, _, threadID := newUserActionService(t)
	item, err := store.CreateWork(Work{Title: "clip", Objective: "make it", CompletionPolicy: CompletionBounded})
	if err != nil {
		t.Fatal(err)
	}
	brainSays(t, store, threadID, "r1", strings.Replace(nemoAsk, "mewla-ask", "mewla-ask work="+item.ID, 1))
	if ask := openAsk(t, store); ask.WorkID != item.ID {
		t.Fatalf("ask = %+v", ask)
	}
	if got := store.withAsk(item).Question; got != "Post the Little Nemo clip to X?" {
		t.Errorf("question = %q", got)
	}
	item.Question = "Which cut?"
	if got := store.withAsk(item).Question; got != "Which cut?" {
		t.Errorf("the Work's own question comes first: %q", got)
	}
}

// Brain read an event and set what the Work waits for: that settles it for the
// list, though the lifecycle keeps the event open. Eight Triggers Brain had
// told to keep watching would have read as stuck.
func TestAWaitBrainSetSettlesTheEventBeforeIt(t *testing.T) {
	store, service, _, _ := newUserActionService(t)
	item, err := store.CreateWork(Work{Title: "Watch the page", Objective: "say when it changes", CompletionPolicy: CompletionBounded})
	if err != nil {
		t.Fatal(err)
	}
	if _, opened, err := service.RaiseWorkEvent(WorkEvent{WorkID: item.ID, Kind: "trigger.fired", DedupeKey: "f1", Summary: "changed", SourceName: "check", Actionable: true}); err != nil || !opened {
		t.Fatalf("event opened = %v, %v", opened, err)
	}
	item, _ = store.Work(item.ID)
	if facts := store.workListFacts(item); facts.ReviewSince == nil {
		t.Fatal("an event nobody settled is not on the list")
	}
	waiting, next := WorkWaiting, "the next change"
	if _, err := store.UpdateWork(item.ID, WorkUpdate{Status: &waiting, WaitFor: &next}); err != nil {
		t.Fatal(err)
	}
	snapshot, err := service.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	place := func() string {
		list := NewWorkList(snapshot, time.Now().Add(48*time.Hour))
		for name, rows := range map[string][]WorkRow{"progress": list.Progress, "stuck": list.Stuck, "waiting": list.Waiting} {
			for _, row := range rows {
				if row.ID == item.ID {
					return name
				}
			}
		}
		return ""
	}
	if got := place(); got != "waiting" {
		t.Fatalf("Brain said what it waits for, yet two days on it is %q", got)
	}
	for index := range snapshot.CurrentWork {
		snapshot.CurrentWork[index].List.Trigger = true
	}
	for index := range snapshot.OpenWork {
		snapshot.OpenWork[index].List.Trigger = true
	}
	if got := place(); got != "" {
		t.Fatalf("a Trigger back at its watch is on the page as %q", got)
	}
}

func TestExecutionOrWait(t *testing.T) {
	now := time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC)
	last := now.Add(-time.Minute)
	next := now.Add(time.Hour)
	session := WorkWorkerSession{SessionID: "s", Live: true, State: WorkWorkerRunning, UpdatedAt: last}
	for _, tc := range []struct {
		name string
		ref  WorkerRef
		work CurrentWork
		want workPlace
	}{
		{"unread handoff", WorkerRef{Status: "running", Updated: last, Handed: "waiting"}, CurrentWork{}, placeWaiting},
		{"provider", WorkerRef{Status: "running", Updated: last, relaunch: "waiting"}, CurrentWork{}, placeWaiting},
		{"sleep", WorkerRef{Status: "running", Updated: last, asleepUntil: &next}, CurrentWork{}, placeWaiting},
		{"awaiting acceptance", WorkerRef{}, CurrentWork{Status: WorkNeedsInput, AttentionSince: &last}, placeWaiting},
		{"routine trigger review", WorkerRef{}, CurrentWork{List: WorkListFacts{ReviewSince: &last, Trigger: true}}, placeNone},
		{"stopped", WorkerRef{relaunch: "stopped"}, CurrentWork{}, placeStuck},
		{"failure", WorkerRef{}, CurrentWork{AttentionReason: "turn_failed", AttentionSince: &last}, placeStuck},
		{"retry", WorkerRef{}, CurrentWork{AttentionReason: "turn_failed", Wake: &WorkWake{Kind: WorkWakeDueRetry, NextAttemptAt: &next}}, placeWaiting},
		{"parked", WorkerRef{}, CurrentWork{AttentionReason: "turn_failed", List: WorkListFacts{Parked: true}}, placeWaiting},
		{"retrying delivery", WorkerRef{}, CurrentWork{ReviewDelivery: &lifecycle.ReviewDeliveryFailure{RetryAt: next}}, placeWaiting},
		{"exhausted", WorkerRef{}, CurrentWork{ReviewDelivery: &lifecycle.ReviewDeliveryFailure{Exhausted: true, LastFailedAt: last}}, placeStuck},
		{"only an open pane", WorkerRef{Status: "unknown"}, CurrentWork{Status: WorkRunning}, placeWaiting},
		{"another step executes", WorkerRef{Status: "running", Updated: last}, CurrentWork{AttentionReason: "turn_failed"}, placeProgress},
		{"a real question first", WorkerRef{Status: "running", Updated: last}, CurrentWork{Question: "Which?"}, placeNeeds},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.ref.ID = "s"
			tc.work.WorkerSessions = []WorkWorkerSession{session}
			got := placeWork(tc.work, map[string]WorkerRef{"s": tc.ref}, false, time.Time{}, time.Time{}, now)
			if got.place != tc.want {
				t.Fatalf("got %d want %d", got.place, tc.want)
			}
		})
	}
}

func TestWorkListKeepsQuestionsAndFailuresButNotRoutineChecks(t *testing.T) {
	now := time.Date(2026, 12, 9, 13, 0, 0, 0, time.UTC)
	recent := now.Add(-time.Minute)
	overdue := now.Add(-2 * StuckAfter)
	for _, prefix := range []string{noOwnerWorkPrefix, overdueWorkPrefix, grantAnswersWorkPrefix, unsortedWorkPrefix,
		resourcePressureWorkPrefix, noteCompactionPrefix, tReviewPrefix, daemonOutageWorkPrefix, "watch:"} {
		t.Run(prefix, func(t *testing.T) {
			check := CurrentWork{ID: prefix + "a", Title: "Check", Status: WorkRunning, UpdatedAt: recent,
				List: WorkListFacts{Trigger: prefix == "watch:", ReviewSince: &recent}}
			snapshot := Snapshot{CurrentWork: []CurrentWork{check, {ID: "user", Title: "Works with no owner", Status: WorkWaiting}}}
			list := NewWorkList(snapshot, now)
			if len(list.Waiting) != 1 || list.Waiting[0].ID != "user" {
				t.Fatalf("routine work or a missing personal row: %+v", list)
			}
			item := &snapshot.CurrentWork[0]
			item.WorkerSessions = []WorkWorkerSession{{SessionID: "s", Live: true, State: WorkWorkerRunning}}
			snapshot.Workers = []WorkerRef{{ID: "s", Status: "running", Updated: recent}}
			if list = NewWorkList(snapshot, now); len(list.Progress) != 0 {
				t.Fatalf("routine execution counted: %+v", list)
			}
			item.Question = "Keep these files?"
			if list = NewWorkList(snapshot, now); len(list.Needs) != 1 {
				t.Fatalf("question lost: %+v", list)
			}
			item.Question, item.WorkerSessions = "", nil
			item.List.ReviewSince = &overdue
			if list = NewWorkList(snapshot, now); len(list.Stuck) != 1 {
				t.Fatalf("overdue handoff lost: %+v", list)
			}
			item.List.ReviewSince, item.AttentionReason = &recent, "turn_failed"
			if list = NewWorkList(snapshot, now); len(list.Stuck) != 1 {
				t.Fatalf("failure lost: %+v", list)
			}
		})
	}
}
