package brain

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/asks"
)

// The person's words on a Work are ones about that Work, or none (12-25: a
// design a colleague had asked for held the messages the person sent that hour,
// all about something else, and every line of it was written from them).

const (
	answerBilling = `{"subject":"Plans for the shop","asked":%s,"misread":%t,"measurable":true,"reason":"","reopened":[],"dropped":[],
		"title":"Shop plans","line":"The pages are drawn; the owner reads them next.","word":"In review","next":"Read the pages","project":"Shop",
		"step":{"kind":"delivered","text":"The pages are drawn","note":""},"leftovers":["Turn the plans on"],
		"outcomes":[{"id":"pages","text":"The plan pages are drawn","weight":2,"state":"done"},{"id":"questions","text":"The open questions are listed","weight":1,"state":"todo"}]}`
	answerKite = `{"asked":[1],"measurable":true,"reason":"","reopened":[],"dropped":[],"title":"A kite for Sunday","line":"The kite is not started yet, plans come first.","word":"Not started","next":"Cut the paper","project":"Garden",
		"step":{"kind":"delivered","text":"No kite came back yet","note":""},
		"outcomes":[{"id":"o1","text":"The kite is built","weight":3,"state":"todo"},{"id":"o2","text":"It flies","weight":2,"state":"todo"}]}`
)

func billingAnswer(asked string, misread bool) string {
	return fmt.Sprintf(answerBilling, asked, misread)
}

func (f *parkedFixture) says(id string, at time.Time, body string) {
	f.t.Helper()
	if _, err := f.store.AppendTimelineItem(TimelineItem{ID: id, ThreadID: "t", SessionID: "s", Role: "user", Kind: timelineKindUserMessage, Body: body, CreatedAt: at}); err != nil {
		f.t.Fatal(err)
	}
}

func words(shown *WorkShown) []string {
	var out []string
	for _, word := range shown.Asked {
		out = append(out, word.Text)
	}
	return out
}

// edit changes what is stored of the Work, as an earlier daemon left it.
func (f *parkedFixture) edit(change func(*Work)) {
	f.t.Helper()
	if err := f.store.updateWorkProgressLocked(f.id, func(item *Work) (*WorkEvent, bool) {
		item.Shown = cloneWorkShown(item.Shown)
		change(item)
		return nil, true
	}); err != nil {
		f.t.Fatal(err)
	}
}

func TestTheJudgeReadsTheWorksOwnTitleAndTheBriefInItsContextFolder(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	service := newTestService(t, store, nil, nil)
	folder := filepath.Join(store.WorklogPath(), "shop-plans")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "BRIEF.md"), []byte("# Plans for the shop\nDraw the plan pages."), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{folder, "worklog/shop-plans", folder + "/"} {
		item := Work{ID: "w", Title: "Shop: plans", Objective: "Read BRIEF.md in the context folder and do it.", ContextRef: ref, CreatedAt: time.Now()}
		brief, _, _, _, _ := service.progressBrief(item, nil)
		if !strings.Contains(brief, "## Brain's title for the Work\nShop: plans\n") || !strings.Contains(brief, "Draw the plan pages.") {
			t.Fatalf("context %q: the judge does not see what the Work is:\n%s", ref, brief)
		}
		// The acceptance read goes by the same title and brief.
		if files := service.acceptanceFiles(item, time.Now()); len(files) != 1 {
			t.Fatalf("context %q: the acceptance read got %d files", ref, len(files))
		}
	}
	// A context that is no folder of the workspace names nothing.
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "BRIEF.md"), []byte("elsewhere"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{outside, "calendar:a:b", "merged; wait for the release", ""} {
		if files := service.briefFiles("Read BRIEF.md in the context folder.", ref, ""); len(files) != 0 {
			t.Fatalf("context %q: read %v", ref, files)
		}
	}
}

// Words an earlier reading took from another matter leave, with the title,
// checklist, lines and steps written from them; a later message that is about
// the Work comes in; and nothing asks the model twice.
func TestAWorkHoldingWordsAboutSomethingElseBecomesRight(t *testing.T) {
	f := newParkedFixture(t, answerKite, billingAnswer("[2]", true))
	began := f.now()
	f.says("kite", began.Add(-5*time.Minute), "Can you build a kite?")
	f.scan()
	if got := f.work(t); !slices.Equal(words(got.Shown), []string{"Can you build a kite?"}) || got.Shown.Title != "A kite for Sunday" {
		t.Fatalf("shown = %#v", got.Shown)
	}
	f.says("plans", f.now(), "Start on the shop plans as you suggest.")
	f.edit(func(item *Work) { item.Shown.Format, item.Shown.AskedRead = lineFormat, 0 })
	if ran := f.scan(); ran != 1 {
		t.Fatalf("read again %d times, want once", ran)
	}
	prompt := f.model.prompts[len(f.model.prompts)-1]
	if !strings.Contains(prompt, "(unsure): Can you build a kite?") {
		t.Fatalf("what an earlier reading took is not put to the judge again:\n%s", prompt)
	}
	got := f.work(t)
	if !slices.Equal(words(got.Shown), []string{"Start on the shop plans as you suggest."}) {
		t.Fatalf("words = %q", words(got.Shown))
	}
	if got.Shown.Title != "Shop plans" || got.Shown.Project != "Shop" || len(got.Shown.SoFar) != 1 || len(got.Shown.Steps) != 1 || got.Shown.Steps[0].Text != "The pages are drawn" {
		t.Fatalf("what was written from the wrong words stayed: %#v", got.Shown)
	}
	if o := got.Progress.Outcomes; len(o) != 2 || o[0].ID != "pages" || got.Progress.Percent != 67 || got.Progress.Stage != ProgressMoving {
		t.Fatalf("checklist = %#v", got.Progress)
	}
	if ran := f.scan(); ran != 0 {
		t.Fatalf("read %d times more with nothing new", ran)
	}
}

func TestTheWordsStayUntilTheJudgeSaysTheyAreUnrelated(t *testing.T) {
	at := time.Now()
	message := func(seq int64) personMessage { return personMessage{Seq: seq, At: at, Text: fmt.Sprint(seq)} }
	// Held from before the judge knew the Work's title and brief: it checks each,
	// and one it calls unrelated leaves at once; one it cannot tell stays.
	old := &WorkShown{Title: "Shop plans", Line: "The pages are drawn.", Format: lineFormat, Asked: []ShownAsked{{Seq: 3, Text: "3"}, {Seq: 5, Text: "5"}}}
	got, changed := applyShownVerdict(old, shownVerdict{Asked: []personMessage{message(8), message(5)}, Unrelated: []personMessage{message(3)}, ReadTo: 9}, at)
	if !changed || !slices.Equal(words(&got), []string{"5", "8"}) || got.AskedRead != 9 {
		t.Fatalf("words = %q, read to %d", words(&got), got.AskedRead)
	}
	// From then on one it does not speak of stays, and one it calls unrelated
	// twice without picking it between, or as it starts the Work over, leaves.
	if got, changed = applyShownVerdict(&got, shownVerdict{ReadTo: 4}, at); changed || !slices.Equal(words(&got), []string{"5", "8"}) || got.AskedRead != 9 {
		t.Fatalf("words = %q, read to %d", words(&got), got.AskedRead)
	}
	both := shownVerdict{Unrelated: []personMessage{message(5), message(8)}}
	again := shownVerdict{Asked: both.Unrelated}
	for _, verdict := range []shownVerdict{both, again, both, {}} {
		if got, _ = applyShownVerdict(&got, verdict, at); !slices.Equal(words(&got), []string{"5", "8"}) {
			t.Fatalf("words = %q after one doubt", words(&got))
		}
	}
	over := both
	over.Misread = true
	if anew, _ := applyShownVerdict(&WorkShown{Format: shownFormat, Asked: []ShownAsked{{Seq: 5, Text: "5"}, {Seq: 8, Text: "8"}}}, over, at); len(anew.Asked) != 0 {
		t.Fatalf("words = %q", words(&anew))
	}
	if got, changed = applyShownVerdict(&got, both, at); !changed || len(got.Asked) != 0 {
		t.Fatalf("words = %q", words(&got))
	}
	if got.Title != "Shop plans" || got.Line != "The pages are drawn." {
		t.Fatalf("losing a message rewrote the row: %#v", got)
	}
	if got, _ = applyShownVerdict(old, shownVerdict{ReadTo: 9}, at); !slices.Equal(words(&got), []string{"3", "5"}) || got.AskedRead != 9 {
		t.Fatalf("words = %q, read to %d", words(&got), got.AskedRead)
	}
	if quiet, _ := applyShownVerdict(old, shownVerdict{NoAsked: true, Misread: true, Unrelated: both.Unrelated}, at); !slices.Equal(words(&quiet), []string{"3", "5"}) {
		t.Fatalf("words = %q after an answer without them", words(&quiet))
	}
	// It is asked about that one again until it places it.
	if !got.Asked[0].Doubted || !got.Asked[1].Doubted {
		t.Fatalf("words nobody placed count as chosen: %#v", got.Asked)
	}
	if got, _ = applyShownVerdict(&got, shownVerdict{Asked: []personMessage{message(5)}, Unrelated: []personMessage{message(3)}}, at); !slices.Equal(words(&got), []string{"5"}) || got.Asked[0].Doubted {
		t.Fatalf("words = %#v", got.Asked)
	}
	// When the whole row came from another matter, only what it picks again stays.
	if got, _ = applyShownVerdict(old, shownVerdict{Asked: []personMessage{message(5)}, Misread: true}, at); !slices.Equal(words(&got), []string{"5"}) {
		t.Fatalf("words = %q", words(&got))
	}
	// What the person never wrote goes, whatever the judge says.
	if got, _ = applyShownVerdict(old, shownVerdict{NotTheirs: []int64{3}}, at); !slices.Equal(words(&got), []string{"5"}) {
		t.Fatalf("words = %q", words(&got))
	}
	// Too many: the ones that name the Work and the newest.
	var many []personMessage
	for seq := int64(1); seq <= 9; seq++ {
		many = append(many, message(seq))
	}
	crowded := &WorkShown{Format: shownFormat, Asked: []ShownAsked{{Seq: 1, Text: "1", Doubted: true}, {Seq: 2, Text: "2"}, {Seq: 3, Text: "3"}, {Seq: 4, Text: "4"}, {Seq: 5, Text: "5"}, {Seq: 6, Text: "6"}}}
	if got, _ = applyShownVerdict(crowded, shownVerdict{Asked: many[6:7]}, at); !slices.Equal(words(&got), []string{"2", "3", "4", "5", "6", "7"}) {
		t.Fatalf("words = %q", words(&got))
	}
	if got, _ = applyShownVerdict(nil, shownVerdict{Asked: many}, at); !slices.Equal(words(&got), []string{"1", "2", "3", "7", "8", "9"}) {
		t.Fatalf("words = %q", words(&got))
	}
}

// Starting over loses the Work's story, so a row the judge wrote by the Work's
// title and brief starts over only when every message it holds is a wrong one.
func TestARowInThePresentFormatStartsOverOnlyWithAWrongMessage(t *testing.T) {
	f := newParkedFixture(t, billingAnswer("[1]", false), billingAnswer("[]", true), strings.Replace(billingAnswer("[]", true), `"misread"`, `"unrelated":[1],"misread"`, 1))
	f.says("plans", f.now().Add(-5*time.Minute), "Start on the shop plans as you suggest.")
	f.scan()
	f.edit(func(item *Work) { item.Shown.Title = "A kite for Sunday" })
	park := func(note string) {
		waiting := WorkWaiting
		if _, err := f.store.UpdateWork(f.id, WorkUpdate{Status: &waiting, WaitFor: &note}); err != nil {
			t.Fatal(err)
		}
	}
	park("The printer")
	judged := f.work(t).Progress.Judgments
	steps := func() time.Time { return f.work(t).Shown.Steps[0].At }
	first := steps()
	if ran := f.scan(); ran != 1 || !steps().Equal(first) || f.work(t).Progress.Judgments != judged+1 || len(f.work(t).Shown.Asked) != 1 {
		t.Fatalf("judged %d times; started over with nothing wrong held: %#v", ran, f.work(t).Shown)
	}
	park("The paper")
	if ran := f.scan(); ran != 1 || steps().Equal(first) || len(f.work(t).Shown.Asked) != 0 {
		t.Fatalf("judged %d times; did not start over: %#v", ran, f.work(t).Shown)
	}
}

// A doubt waits for the next judgment that has news; it never asks for one.
func TestADoubtAsksForNoJudgment(t *testing.T) {
	doubt := strings.Replace(billingAnswer("[]", false), `"misread"`, `"unrelated":[1],"misread"`, 1)
	f := newParkedFixture(t, billingAnswer("[1]", false), doubt)
	f.says("plans", f.now().Add(-5*time.Minute), "Start on the shop plans as you suggest.")
	f.scan()
	waiting, note := WorkWaiting, "The printer"
	if _, err := f.store.UpdateWork(f.id, WorkUpdate{Status: &waiting, WaitFor: &note}); err != nil {
		t.Fatal(err)
	}
	if ran := f.scan(); ran != 1 || len(f.work(t).Shown.Asked) != 1 || !f.work(t).Shown.Asked[0].Doubted {
		t.Fatalf("judged %d times: %#v", ran, f.work(t).Shown.Asked)
	}
	if ran := f.scan() + f.scan(); ran != 0 {
		t.Fatalf("judged %d times more with nothing new", ran)
	}
}

func TestARightMessageKeepsTheStory(t *testing.T) {
	f := newParkedFixture(t, billingAnswer("[1,2]", false), strings.Replace(billingAnswer("[2]", true), `"misread"`, `"unrelated":[1],"misread"`, 1))
	f.says("kite", f.now().Add(-6*time.Minute), "Can you build a kite?")
	f.says("plans", f.now().Add(-5*time.Minute), "Start on the shop plans as you suggest.")
	f.scan()
	first := f.work(t).Shown.Steps[0].At
	waiting, note := WorkWaiting, "The printer"
	if _, err := f.store.UpdateWork(f.id, WorkUpdate{Status: &waiting, WaitFor: &note}); err != nil {
		t.Fatal(err)
	}
	if ran := f.scan(); ran != 1 || !f.work(t).Shown.Steps[0].At.Equal(first) || len(f.work(t).Shown.Asked) != 2 {
		t.Fatalf("judged %d times; one wrong message started the Work over: %#v", ran, f.work(t).Shown)
	}
	if allHeldUnrelated([]personMessage{{Seq: 1}}, []int{1}) {
		t.Fatal("a Work that holds nothing has nothing wrong to start over from")
	}
}

func TestAMisreadKeepsWhatThePersonSet(t *testing.T) {
	prior := &WorkShown{Title: "My name for it", Project: "Garden", Line: "No kite yet, plans come first.", ByPerson: []string{"title"}}
	got, _ := applyShownVerdict(prior, shownVerdict{Misread: true, Same: true, Title: "Shop plans", Project: "Shop", Line: "The pages are drawn."}, time.Now())
	if got.Title != "My name for it" || got.Project != "Shop" || got.Line != "The pages are drawn." {
		t.Fatalf("shown = %#v", got)
	}
}

// Each message is put to the judge once it is settled, then only the chosen
// ones come back; what the provider wrote itself is nobody's words.
func TestAMessageIsReadForAWorkOnce(t *testing.T) {
	f := newParkedFixture(t, billingAnswer("[]", false))
	began := f.now()
	f.says("before", began.Add(-time.Hour), "Can you build a kite?")
	f.says("just", began.Add(-time.Minute), "And the shop needs plans.")
	if _, err := f.store.AppendTimelineItem(TimelineItem{ID: "summary", ThreadID: "t", SessionID: "s", Role: "user", Kind: timelineKindUserMessage,
		Body: "This session is being continued from a previous conversation.", CreatedAt: began, Origin: TimelineOriginProvider}); err != nil {
		t.Fatal(err)
	}
	texts := func(messages []personMessage) (out []string) {
		for _, message := range messages {
			out = append(out, message.Text)
		}
		return out
	}
	item := f.work(t)
	first, readTo := f.store.personMessagesFor(item, began.Add(time.Minute))
	if !slices.Equal(texts(first), []string{"Can you build a kite?", "And the shop needs plans."}) || readTo != first[0].Seq {
		t.Fatalf("read %q up to %d", texts(first), readTo)
	}
	// An earlier reading may have taken the summary for the person's words.
	held := item
	held.Shown = &WorkShown{Format: lineFormat, Asked: []ShownAsked{{Seq: first[1].Seq + 1, At: began, Text: "This session is being continued"}, {Seq: first[0].Seq, At: first[0].At, Text: first[0].Text}}}
	if again, _ := f.store.personMessagesFor(held, began.Add(time.Minute)); !slices.Equal(texts(again), texts(first)) {
		t.Fatalf("read %q", texts(again))
	}
	// Brain may not have acted on the second yet: it comes back, the first does not.
	shown, _ := applyShownVerdict(nil, shownVerdict{Title: "Shop plans", ReadTo: readTo}, began)
	item.Shown = &shown
	f.says("later", began.Add(2*time.Hour), "How is the weather?")
	second, readTo := f.store.personMessagesFor(item, began.Add(3*time.Hour))
	if !slices.Equal(texts(second), []string{"And the shop needs plans.", "How is the weather?"}) {
		t.Fatalf("read %q", texts(second))
	}
	shown, _ = applyShownVerdict(&shown, shownVerdict{Asked: second[:1], ReadTo: readTo}, began)
	item.Shown = &shown
	third, _ := f.store.personMessagesFor(item, began.Add(4*time.Hour))
	if !slices.Equal(texts(third), []string{"And the shop needs plans."}) || !third[0].Held {
		t.Fatalf("read %#v", third)
	}
}

// What is on record of a message is told to the judge, which decides.
func TestTheJudgeIsToldWhichWorkAMessageAnswers(t *testing.T) {
	f := newParkedFixture(t, billingAnswer("[]", false))
	other, _, err := f.store.EnsureWork(Work{ID: "w-kite", Title: "A kite for Sunday", Objective: "Build it.", CompletionPolicy: CompletionBounded})
	if err != nil {
		t.Fatal(err)
	}
	item := f.work(t)
	at := item.CreatedAt.Add(time.Hour)
	brainSays(t, f.store, "t", "reply", "```mewla-ask work="+item.ID+"\nStart on the four pages?\n+ Start\n- Wait\n```\n\n```mewla-ask work="+other.ID+"\nRed or blue?\n- Red\n- Blue\n```")
	heads := map[string]asks.Ask{}
	for _, ask := range f.store.asks.All() {
		heads[ask.WorkID] = ask
	}
	if len(heads) != 2 {
		t.Fatalf("asks = %#v", heads)
	}
	f.says("yes", at, answerHead(heads[item.ID])+"Start")
	f.says("red", at.Add(time.Minute), answerHead(heads[other.ID])+"Red")
	f.says("page", at.Add(2*time.Minute), "Re: Plans (work "+item.ID+")\n> The pages\nLarger type")
	f.says("other page", at.Add(150*time.Second), workReplyHead(other)+"\n> The tail\nLonger")
	f.says("free", at.Add(3*time.Minute), "How is the weather?")
	messages, _ := f.store.personMessagesFor(item, at.Add(time.Hour))
	context := buildShownContext(item, messages, nil, at.Add(time.Hour), "")
	for _, want := range []string{
		"(answers what Brain asked about this Work): Re: Start on the four pages?",
		`(answers what Brain asked about another Work, "A kite for Sunday"): Re: Red or blue?`,
		"(sent on this Work): Re: Plans",
		`(sent on another Work, "A kite for Sunday"): Re: A kite`,
		": How is the weather?\n    Brain had said: ",
	} {
		if !strings.Contains(context, want) {
			t.Fatalf("missing %q in\n%s", want, context)
		}
	}
	// A chosen one is told so too when it comes back.
	last := messages[len(messages)-2]
	item.Shown = &WorkShown{Format: shownFormat, AskedRead: messages[len(messages)-1].Seq, Asked: []ShownAsked{{Seq: last.Seq, Text: last.Text}}}
	if held, _ := f.store.personMessagesFor(item, at.Add(time.Hour)); len(held) != 1 || !held[0].Held || held[0].On != `sent on another Work, "A kite for Sunday"` {
		t.Fatalf("held = %#v", held)
	}
	for _, text := range []string{"Re: Plans", "Look (work w-kite)", "Re: Plans (work of w-kite)", "Re: Plans\n(work w-kite)", ""} {
		if id := workRepliedOn(text); id != "" {
			t.Fatalf("%q was sent on %q", text, id)
		}
	}
}

// The acceptance read holds a result against words on this Work only: those an
// earlier reading took, not yet read again, are left out.
func TestTheAcceptanceReadTakesNoUnreadWords(t *testing.T) {
	item := Work{ID: "w", Title: "Shop: plans", Objective: "Draw the plan pages.", Shown: &WorkShown{Format: lineFormat, JudgedAt: time.Now(), Asked: []ShownAsked{{Seq: 1, Text: "Can you build a kite?"}}}}
	input := func() string {
		return buildAcceptanceInput(item, acceptanceClaim{}, acceptanceBars{}, "", nil, time.Now())
	}
	if strings.Contains(input(), "kite") {
		t.Fatal("the acceptance read got words not held against the Work")
	}
	item.Shown.Format, item.Shown.Asked[0].Text = shownFormat, "Start on the shop plans."
	if !strings.Contains(input(), "Start on the shop plans.") {
		t.Fatal("the acceptance read lost the person's words")
	}
	item.Shown.Asked[0].Doubted = true
	if strings.Contains(input(), "Start on the shop plans.") || len(item.shownDetail(time.Now()).Asked) != 1 {
		t.Fatal("a message in doubt stays on the page, and no result is held against it")
	}
}

// A closed Work still under Done is read once more too, after all with news,
// and tells Brain of nothing left over: that was read when it ended.
func TestAClosedWorkHoldingWordsIsReadAgainQuietly(t *testing.T) {
	f := newParkedFixture(t, answerKite, answerKite, billingAnswer("[]", true))
	f.says("kite", f.now().Add(-5*time.Minute), "Can you build a kite?")
	f.scan()
	done := WorkDone
	if _, err := f.store.UpdateWork(f.id, WorkUpdate{Status: &done}); err != nil {
		t.Fatal(err)
	}
	f.scan()
	f.edit(func(item *Work) { item.Shown.Format = lineFormat })
	f.service.requestChanged()
	fresh, _, err := f.store.EnsureWork(Work{ID: "w-new", Title: "New", Objective: "New.", CompletionPolicy: CompletionBounded})
	if err != nil {
		t.Fatal(err)
	}
	f.service.requestProgress(fresh.ID, "", true)
	f.advance(progressMinGap)
	if first := f.service.nextProgressDue(); first != fresh.ID {
		t.Fatalf("judged %s before the Work with news", first)
	}
	f.service.progress.inFlight = false
	if ran := f.scan(); ran == 0 {
		t.Fatal("not read again")
	}
	got := f.work(t)
	if len(got.Shown.Asked) != 0 || got.Shown.Title != "Shop plans" || got.Progress.Outcomes[0].ID != "pages" {
		t.Fatalf("shown = %#v", got.Shown)
	}
	if got.Unowned != nil && len(got.Unowned.Leftovers) > 0 {
		t.Fatalf("Brain is told of leftovers long after: %v", got.Unowned.Leftovers)
	}
	// Older than Done shows, it is let be.
	f.edit(func(item *Work) { item.Shown.Format, item.Shown.Asked = lineFormat, []ShownAsked{{Seq: 1, Text: "x"}} })
	f.advance(doneKept + time.Hour)
	if olderFormat(f.work(t), f.now()) {
		t.Fatal("a long closed Work is read again")
	}
	// So its words show as they always did; one still to be read shows none.
	if shown := f.work(t).shownDetail(f.now()); len(shown.Asked) != 1 {
		t.Fatalf("a long closed Work lost the person's words: %#v", shown.Asked)
	}
	if shown := f.work(t).shownDetail(f.now().Add(-2 * time.Hour)); len(shown.Asked) != 0 {
		t.Fatalf("words not read yet are shown: %#v", shown.Asked)
	}
}

// A short answer is about what Brain had asked: its reply's end, and its ask
// blocks, also when a note of Brain's own came between.
func TestTheJudgeSeesTheQuestionAShortAnswerAnswers(t *testing.T) {
	f := newParkedFixture(t, billingAnswer("[]", false))
	item := f.work(t)
	at := item.CreatedAt.Add(time.Hour)
	long := strings.Repeat("The release went out this morning and every check on it is green. ", 9)
	context := func() string {
		messages, _ := f.store.personMessagesFor(item, at.Add(time.Hour))
		return buildShownContext(item, messages, nil, at.Add(time.Hour), "")
	}
	replies := func(id, body string) {
		if _, err := f.store.AppendTimelineItem(TimelineItem{ID: id, ThreadID: "t", SessionID: "s", Role: "assistant", Kind: timelineKindAssistantMessage, Body: body, CreatedAt: at}); err != nil {
			t.Fatal(err)
		}
	}
	f.says("first", at.Add(-time.Minute), "Is the backup fine?")
	replies("reply", long+"Shall I draw the four plan pages of the shop?")
	replies("note", "Looking at the pictures first.")
	f.says("yes", at, "yes, do it")
	if got := context(); !strings.Contains(got, "yes, do it\n    Brain had said: The release went out") || !strings.Contains(got, "draw the four plan pages of the shop? / Looking at the pictures first.\n") {
		t.Fatalf("the judge cannot tell what the answer is about:\n%s", got)
	}
	replies("ask", "```mewla-ask work="+item.ID+"\nTurn the plans on?\n+ Yes\n- Wait\n```\n\n"+long)
	f.says("go", at.Add(time.Minute), "go ahead")
	got := context()
	if !strings.Contains(got, "[asks about this Work: Turn the plans on?]") || strings.Count(got, "draw the four plan pages") != 1 {
		t.Fatalf("the ask block is not quoted, or a reply is quoted twice:\n%s", got)
	}
}

// Every message is put to the judge before it counts as read, however many
// came; the newest and those on this Work do not wait for their turn.
func TestAMessageIsNotMarkedReadBeforeTheJudgeSawIt(t *testing.T) {
	f := newParkedFixture(t, billingAnswer("[]", false))
	item := f.work(t)
	at := item.CreatedAt.Add(time.Hour)
	item.Shown = &WorkShown{Format: shownFormat}
	count := 3 * personOldestMax
	for i := range count {
		text := fmt.Sprint("Message ", i, ".")
		if i == 2*personOldestMax {
			text = workReplyHead(item) + "\n" + text
		}
		f.says(fmt.Sprint("m", i), at.Add(time.Duration(i)*time.Second), text)
	}
	seen := map[int64]int{}
	for reading := range 4 {
		messages, readTo := f.store.personMessagesFor(item, at.Add(5*time.Hour))
		for _, message := range messages {
			seen[message.Seq]++
		}
		has := func(text string) bool {
			return slices.ContainsFunc(messages, func(message personMessage) bool { return strings.HasSuffix(message.Text, text) })
		}
		if reading == 0 && (!has(fmt.Sprint("Message ", count-1, ".")) || !has(fmt.Sprint("Message ", 2*personOldestMax, ".")) || len(messages) > personOldestMax+personNewestMax+1) {
			t.Fatalf("the first reading has %d messages, not the newest and the one on this Work", len(messages))
		}
		for seq := item.Shown.AskedRead + 1; seq <= readTo; seq++ {
			if seen[seq] == 0 {
				t.Fatalf("read up to %d, and %d was never put to the judge", readTo, seq)
			}
		}
		item.Shown.AskedRead = readTo
	}
	if messages, _ := f.store.personMessagesFor(item, at.Add(5*time.Hour)); len(seen) != count || len(messages) != 0 {
		t.Fatalf("%d of %d were read, %d are still put to it", len(seen), count, len(messages))
	}
}

// An answer that leaves the messages out says nothing about them.
func TestAnAnswerWithoutAskedLeavesTheWords(t *testing.T) {
	f := newParkedFixture(t, billingAnswer("[1]", false), `{"title":"Shop plans","line":"The pages are drawn and wait for the owner.","word":"Waiting","outcomes":[]}`)
	f.says("plans", f.now().Add(-5*time.Minute), "Start on the shop plans as you suggest.")
	f.scan()
	read := f.work(t).Shown.AskedRead
	f.says("more", f.now(), "A yearly price too.")
	f.edit(func(item *Work) { item.Shown.Format = lineFormat })
	f.advance(askedSettle)
	if ran := f.scan(); ran != 1 {
		t.Fatalf("judged %d times", ran)
	}
	if got := f.work(t).Shown; len(got.Asked) != 1 || got.AskedRead != read {
		t.Fatalf("words = %q, read to %d, was %d", words(got), got.AskedRead, read)
	}
}
