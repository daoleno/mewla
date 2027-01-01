package brain

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/watcher"
)

func noMentions(string, time.Time, string, string, string, bool) {}

func threadKinds(items []WorkThreadItem) string {
	var kinds []string
	for _, item := range items {
		kinds = append(kinds, item.Kind)
	}
	return strings.Join(kinds, ",")
}

// The Work page reads as one thread: the person's ask, one dispatch for the
// Work's first Worker carrying the brief, the Worker's words (its full report,
// never a lifecycle placeholder), the question with its choices and answer,
// state lines, and routine lines folded between them.
func TestWorkThreadLaysOutTheWorkInTimeOrder(t *testing.T) {
	base := time.Date(2026, 12, 8, 1, 0, 0, 0, time.UTC)
	at := func(minutes int) time.Time { return base.Add(time.Duration(minutes) * time.Minute) }
	reply, _ := json.Marshal(replyDetails{Question: "Layout only?", Choices: []string{"Layout only", "Wait"}, Recommended: "Layout only"})
	src := workThreadSources{
		work: Work{ID: "w1", Title: "Window", Objective: "Make the window full-screen.\n\n" + WorkerProtocolHeading + "\nsecret", CreatedAt: at(0)},
		ids:  map[string]bool{"w1": true},
		workers: []WorkWorkerRecord{
			{WorkID: "w1", SessionID: "mh-a", Name: "window-mobile", ExecutorID: "claude", JoinedAt: at(0).Add(20 * time.Second)},
			{WorkID: "w1", SessionID: "mh-b", Name: "window-layout", ExecutorID: "claude", JoinedAt: at(40)},
		},
		asked: []ShownAsked{{Seq: 1, At: at(-1), Text: "The window is too small on my phone."}, {Seq: 2, At: at(36), Text: "Re: Window (work w1)\n> Layout only?\nLayout only"}},
		soFar: []ShownMoment{{At: at(10), Text: "Phone layout done; desktop next."}, {At: at(50), Text: "Layout merged; release queued."}, {At: at(55), Text: "Release running."}},
		events: []WorkEvent{
			{ID: "e1", WorkID: "w1", Kind: "session.running", PayloadRef: "session:mh-a", Summary: "Delegated provider activity running", CreatedAt: at(1)},
			{ID: "e2", WorkID: "w1", Kind: "session.done", PayloadRef: "session:mh-a", Summary: "Delegated provider reported done; awaiting the Worker's progress report", CreatedAt: at(20)},
			{ID: "e3", WorkID: "w1", Kind: "session.stale", PayloadRef: "session:mh-a", Summary: "Worker stalled: provider error (invalid_request). Last output: …garbage", CreatedAt: at(25)},
			{ID: "e4", WorkID: "w1", Kind: "user.replied", Summary: "Layout only", DetailsJSON: string(reply), CreatedAt: at(36)},
			{ID: "e5", WorkID: "w1", Kind: "session.done", PayloadRef: "session:mh-b", Summary: "#459 live (v2026.12.08.12); conn…", Result: "#459 live (v2026.12.08.12); connected 21=21; RESULT.md written", CreatedAt: at(60)},
			{ID: "e6", WorkID: "w1", Kind: "brain.work_closed", DedupeKey: "brain:work-close:done:9", CreatedAt: at(61)},
		},
		brain: []TimelineItem{{ID: "b1", Kind: timelineKindAssistantMessage, Body: "The redesign stopped; one question on the card.", CreatedAt: at(26)}},
	}
	src.brain = append(src.brain, TimelineItem{ID: "b2", Kind: timelineKindAssistantMessage, Body: "Sent back for the desktop.", CreatedAt: at(27), Progress: true})
	if thread, _ := buildWorkThread(src, noMentions); thread[4].State != "" || thread[5].Text != "Sent back for the desktop." || thread[5].State != WorkThreadProgress {
		t.Fatalf("what Chat leaves out is not told apart: %+v", thread[4:6])
	}
	src.brain = src.brain[:1]
	thread, earlier := buildWorkThread(src, noMentions)
	if earlier != 0 {
		t.Fatalf("earlier = %d", earlier)
	}
	if got, want := threadKinds(thread), "person,dispatch,updates,system,brain,question,dispatch,updates,worker,system"; got != want {
		t.Fatalf("thread kinds\n got %s\nwant %s\n%+v", got, want, thread)
	}
	dispatch := thread[1]
	if dispatch.Name != "window-mobile" || dispatch.Text != "Make the window full-screen." {
		t.Fatalf("the first dispatch carries the Worker and the person's brief: %+v", dispatch)
	}
	if stalled := thread[3]; stalled.State != "stopped" || stalled.Text != "Worker stalled: provider error (invalid_request)." || stalled.Name != "window-mobile" {
		t.Fatalf("stalled line: %+v", stalled)
	}
	if q := thread[5]; q.Text != "Layout only?" || q.Answer != "Layout only" || strings.Join(q.Choices, "|") != "Layout only|Wait" {
		t.Fatalf("question: %+v", q)
	}
	if later := thread[6]; later.Name != "window-layout" || later.Text != "" {
		t.Fatalf("a later Worker's dispatch names it without the brief: %+v", later)
	}
	if updates := thread[7]; len(updates.Lines) != 2 || updates.Lines[1].Text != "Release running." {
		t.Fatalf("routine lines fold between the items that matter: %+v", updates)
	}
	if result := thread[8]; result.Text != "#459 live (v2026.12.08.12); connected 21=21; RESULT.md written" || result.State != "done" || result.ExecutorID != "claude" {
		t.Fatalf("the Worker's result reads in full: %+v", result)
	}
	if closed := thread[9]; closed.State != "done" {
		t.Fatalf("closed line: %+v", closed)
	}
}

func TestWorkThreadKeepsTheNewestItems(t *testing.T) {
	base := time.Date(2026, 12, 8, 1, 0, 0, 0, time.UTC)
	src := workThreadSources{work: Work{ID: "w", CreatedAt: base}, ids: map[string]bool{"w": true}}
	for i := 0; i < workThreadItemLimit+10; i++ {
		src.brain = append(src.brain, TimelineItem{ID: "b" + string(rune('a'+i%26)) + time.Duration(i).String(), Body: "reply", CreatedAt: base.Add(time.Duration(i+1) * time.Minute)})
	}
	thread, earlier := buildWorkThread(src, noMentions)
	if len(thread) != workThreadItemLimit || earlier != 11 {
		t.Fatalf("len=%d earlier=%d", len(thread), earlier)
	}
	// What the chat left to the page is never left out of it.
	src.brain[0].Progress = true
	thread, earlier = buildWorkThread(src, noMentions)
	if len(thread) != workThreadItemLimit+1 || earlier != 10 || thread[0].State != WorkThreadProgress {
		t.Fatalf("len=%d earlier=%d first=%+v", len(thread), earlier, thread[0])
	}
	long, clipped := clipThreadText(strings.Repeat("字", workThreadTextLimit+5))
	if !clipped || !strings.HasSuffix(long, "…") {
		t.Fatalf("a long text is clipped")
	}
}

// Brain's replies about a Work are the ones its Host turns for that Work
// wrote (the settled time is the reply's own), the turn that created it and
// any reply linking it; never another Work's turn, nor the row that happens to
// follow the person's message.
func TestBrainRowsAboutWorkFollowStructure(t *testing.T) {
	base := time.Date(2026, 12, 8, 8, 0, 0, 0, time.UTC)
	at := func(seconds int) time.Time { return base.Add(time.Duration(seconds) * time.Second) }
	settled := func(seconds int) *time.Time { t := at(seconds); return &t }
	item := Work{ID: "w1", SourceThreadID: "brain_1", CreatedAt: at(10)}
	turns := []TurnRecord{
		{WorkID: "no-owner:1", HostHandling: true, AcceptedAt: at(5), SettledAt: settled(30)}, // created w1 at 10
		{WorkID: "w1", HostHandling: true, AcceptedAt: at(100), SettledAt: settled(150)},      // handled w1
		{WorkID: "other", HostHandling: true, AcceptedAt: at(200), SettledAt: settled(250)},   // another Work
		{WorkID: "w1", HostHandling: false, AcceptedAt: at(300), SettledAt: settled(350)},     // a Worker's turn
		{WorkID: "stuck", HostHandling: true, AcceptedAt: at(8), UpdatedAt: at(900)},          // never settled: no window
	}
	row := func(id, kind string, seconds int, body string) TimelineItem {
		return TimelineItem{ID: id, ThreadID: "brain_1", Kind: kind, Role: "assistant", Body: body, CreatedAt: at(seconds)}
	}
	rows := []TimelineItem{
		row("before", timelineKindAssistantMessage, 2, "older reply"),
		row("created", timelineKindAssistantMessage, 30, "I opened a card for you."),
		row("handled", timelineKindAssistantMessage, 150, "Its Worker is done."),
		row("other", timelineKindAssistantMessage, 240, "Unrelated."),
		row("worker-turn", timelineKindAssistantMessage, 320, "Also unrelated."),
		{ID: "work-reply:w1:r1", ThreadID: "brain_1", Kind: timelineKindUserMessage, Role: "user", Body: "Re: …", CreatedAt: at(400)},
		row("answer", timelineKindAssistantMessage, 410, "Got it."),
		{ID: "u2", ThreadID: "brain_1", Kind: timelineKindUserMessage, Role: "user", Body: "something else", CreatedAt: at(420)},
		row("after-other", timelineKindAssistantMessage, 430, "Something else answered."),
		row("linked", timelineKindAssistantMessage, 500, "See [card](mewla://brain/work/w1)."),
		{ID: "elsewhere", ThreadID: "brain_2", Kind: timelineKindAssistantMessage, Body: "mewla://brain/work/w1", CreatedAt: at(510)},
	}
	got := brainRowsAboutWork(rows, (&Store{presentation: presentationDatabase{BrainTurns: turns}}).hostTurnsLocked().list, item, map[string]bool{"w1": true})
	var ids []string
	for _, row := range got {
		ids = append(ids, row.ID)
	}
	if strings.Join(ids, ",") != "created,handled,linked" {
		t.Fatalf("rows about the Work: %v", ids)
	}
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Deliverables are what exists: files of a kind a person opens (with a
// document's heading), folders of pictures, pull requests (a bare #N from the
// Worker's repository) and pages; one per path or URL, newest first.
func TestDeliverablesResolveWhatExists(t *testing.T) {
	root := t.TempDir()
	workspace := filepath.Join(root, "workspace")
	repo := filepath.Join(root, "repo")
	writeFile(t, filepath.Join(workspace, "worklog", "x", "RESULT.md"), "\n# Play setup done\nbody")
	writeFile(t, filepath.Join(workspace, "worklog", "x", "shot.png"), "png")
	writeFile(t, filepath.Join(workspace, "worklog", "x", "shots", "a.png"), "png")
	writeFile(t, filepath.Join(workspace, "worklog", "x", "shots", "b.png"), "png")
	writeFile(t, filepath.Join(workspace, "worklog", "x", "page", "index.html"), "<html><title>Eight &amp; more</title></html>")
	writeFile(t, filepath.Join(repo, ".git", "HEAD"), "ref")
	writeFile(t, filepath.Join(repo, "notes.md"), "# Notes")
	writeFile(t, filepath.Join(repo, "main.go"), "package main")
	base := time.Date(2026, 12, 8, 1, 0, 0, 0, time.UTC)
	resolver := deliverableResolver{
		home: root, workspace: workspace,
		repoOf: func(cwd string) string {
			if cwd == repo {
				return "acme/perpetuo"
			}
			return ""
		},
		prState: func(urls []string) map[string]pullRequestView {
			return map[string]pullRequestView{"https://github.com/acme/perpetuo/pull/489": {State: "merged", Title: "Parser handles crossed tags"}}
		},
	}
	got := resolver.resolve([]deliverableMention{
		{itemID: "e1", at: base, cwd: repo, texts: []string{"#489 live; perpetuo#492 merged; other#7; see notes.md and main.go and " + repo}},
		{itemID: "b1", at: base.Add(time.Minute), fromBrain: true, texts: []string{
			"Screens in `" + filepath.Join(workspace, "worklog", "x", "shots") + "/` and " + filepath.Join(workspace, "worklog", "x", "shot.png") + ".",
			"Report: " + filepath.Join(workspace, "worklog", "x", "RESULT.md") + "，page " + filepath.Join(workspace, "worklog", "x", "page") + " https://freeride.ai/delete-account.",
			"https://github.com/acme/perpetuo/pull/489 and /nowhere/missing.png",
		}},
	}, []string{"acme/perpetuo"})
	byKey := map[string]WorkDeliverable{}
	for _, d := range got {
		byKey[d.Key] = d
	}
	pr := byKey["https://github.com/acme/perpetuo/pull/489"]
	if pr.Kind != DeliverablePullRequest || pr.Number != 489 || pr.Repo != "acme/perpetuo" || pr.State != "merged" || pr.Title != "Parser handles crossed tags" || pr.From != "b1" {
		t.Fatalf("pull request: %+v", pr)
	}
	if _, ok := byKey["https://github.com/acme/perpetuo/pull/492"]; !ok {
		t.Fatalf("perpetuo#492 completes from the Worker's repository: %v", keys(byKey))
	}
	if _, ok := byKey["https://github.com/acme/perpetuo/pull/7"]; ok {
		t.Fatalf("another repository's #7 is not this one's")
	}
	if doc := byKey[filepath.Join(workspace, "worklog", "x", "RESULT.md")]; doc.Kind != DeliverableDocument || doc.Title != "Play setup done" || doc.WorkspacePath != "worklog/x/RESULT.md" {
		t.Fatalf("document: %+v", doc)
	}
	if folder := byKey[filepath.Join(workspace, "worklog", "x", "shots")]; folder.Kind != DeliverableFolder || folder.Count != 2 || len(folder.Images) != 2 {
		t.Fatalf("folder of pictures: %+v", folder)
	}
	if page := byKey[filepath.Join(workspace, "worklog", "x", "page")]; !page.Index || page.Title != "Eight & more" {
		t.Fatalf("folder page: %+v", page)
	}
	if img := byKey[filepath.Join(workspace, "worklog", "x", "shot.png")]; img.Kind != DeliverableImage {
		t.Fatalf("picture: %+v", img)
	}
	if web := byKey["https://freeride.ai/delete-account"]; web.Kind != DeliverablePage || web.Name != "freeride.ai/delete-account" {
		t.Fatalf("page: %+v", web)
	}
	if notes := byKey[filepath.Join(repo, "notes.md")]; notes.Kind != DeliverableDocument {
		t.Fatalf("a document the Worker named in its project: %v", keys(byKey))
	}
	for _, unwanted := range []string{filepath.Join(repo, "main.go"), repo, "/nowhere/missing.png"} {
		if _, ok := byKey[unwanted]; ok {
			t.Fatalf("%s is not a deliverable", unwanted)
		}
	}
}

func keys(m map[string]WorkDeliverable) []string {
	var out []string
	for key := range m {
		out = append(out, key)
	}
	return out
}

// A Worker's whole report survives its one-line summary, and every artifact
// report is its own Work event: not actionable, not moving the revision.
func TestProgressKeepsTheFullReportAndEachArtifact(t *testing.T) {
	long := strings.Repeat("full report ", 40)
	progress, err := classifier.ValidateProgress(classifier.WorkerProgress{Status: "running", Phase: "working", Attention: "none", Summary: long})
	if err != nil {
		t.Fatal(err)
	}
	if len(progress.Summary) > 160 || progress.Result != strings.TrimSpace(long) {
		t.Fatalf("summary %d bytes, result %q", len(progress.Summary), progress.Result)
	}
	short, _ := classifier.ValidateProgress(classifier.WorkerProgress{Status: "running", Phase: "working", Attention: "none", Summary: "short"})
	if short.Result != "" {
		t.Fatalf("a whole summary keeps no second copy")
	}

	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	base := time.Now().UTC()
	store.now = func() time.Time { return base }
	item := createSignalTestWork(t, store, "store art", "worker")
	if _, created, err := store.PrepareInputAdmission(watcher.InputAdmission{
		WorkID: item.ID, SessionID: "worker", ProposedTurnID: "turn-1", Receipt: "turn-1",
		PayloadSHA256: pendingSubmissionDigest("brief"), ProcessIdentity: "proc", PaneGeneration: "pane",
		AcceptedAt: base, Mode: watcher.InputAdmissionFresh, SignalProtocol: true,
	}); err != nil || !created {
		t.Fatalf("prepare created=%v err=%v", created, err)
	}
	report := func(source, summary, result string, at time.Duration) {
		t.Helper()
		if _, err := store.ApplyDelegatedTurnProgress(watcher.TurnFact{
			SessionID: "worker", TurnID: "turn-1", Class: watcher.EvidenceControl, Kind: "running", SourceID: source,
			Summary: summary, Result: result, EventKind: "artifact", DetailsJSON: `{"path":"/tmp/x.png"}`, At: base.Add(at),
		}); err != nil {
			t.Fatal(err)
		}
	}
	report("control\x00a1", "Eight directions on variants/index.html", "", time.Second)
	before, _ := store.Work(item.ID)
	report("control\x00a2", "Hero recaptured: step2/hero-vs-device.png", "Hero recaptured: step2/hero-vs-device.png, side by side with the device shot", 2*time.Second)
	report("control\x00a2-retry", "Hero recaptured: step2/hero-vs-device.png", "Hero recaptured: step2/hero-vs-device.png, side by side with the device shot", 3*time.Second)
	events, err := store.ListWorkEvents(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	var artifacts []WorkEvent
	for _, event := range events {
		if event.Kind == workerArtifactEventKind {
			artifacts = append(artifacts, event)
		}
	}
	if len(artifacts) != 2 {
		t.Fatalf("each artifact report once: %d (%+v)", len(artifacts), artifacts)
	}
	for _, artifact := range artifacts {
		long := strings.HasPrefix(artifact.Summary, "Hero")
		if artifact.Actionable || long == (artifact.Result == "") {
			t.Fatalf("artifact events: %+v", artifacts)
		}
	}
	if isResultEvent(workerArtifactEventKind) || isProjectedWorkResultEvent(workerArtifactEventKind) {
		t.Fatalf("an artifact is not a result")
	}
	after, _ := store.Work(item.ID)
	if after.Status != before.Status {
		t.Fatalf("an artifact moved the Work: %s → %s", before.Status, after.Status)
	}
}

// A report kept only as its cut line says so; one kept whole, or a short line,
// does not.
func TestAWorkerReportKeptOnlyAsItsLineIsMarkedCut(t *testing.T) {
	base := time.Date(2026, 12, 14, 1, 0, 0, 0, time.UTC)
	long, err := classifier.ValidateProgress(classifier.WorkerProgress{TurnID: "turn:x", Status: "done", Phase: "reporting", Attention: "done",
		Summary: strings.Repeat("Suites ran and most were green. ", 6) + "Marker CUT-END."})
	if err != nil {
		t.Fatal(err)
	}
	src := workThreadSources{
		work:    Work{ID: "w1", Title: "Gate", Objective: "Run the gate.", CreatedAt: base},
		ids:     map[string]bool{"w1": true},
		workers: []WorkWorkerRecord{{WorkID: "w1", SessionID: "rw-a", Name: "gate-a"}, {WorkID: "w1", SessionID: "rw-b", Name: "gate-b"}, {WorkID: "w1", SessionID: "rw-c", Name: "gate-c"}},
		events: []WorkEvent{
			{ID: "lost", WorkID: "w1", Kind: "session.done", PayloadRef: "session:rw-a", Summary: long.Summary, CreatedAt: base.Add(time.Minute)},
			{ID: "kept", WorkID: "w1", Kind: "session.done", PayloadRef: "session:rw-b", Summary: long.Summary, Result: long.Result, CreatedAt: base.Add(2 * time.Minute)},
			{ID: "short", WorkID: "w1", Kind: "session.done", PayloadRef: "session:rw-c", Summary: "All green.", CreatedAt: base.Add(3 * time.Minute)},
		},
	}
	thread, _ := buildWorkThread(src, noMentions)
	cut := map[string]bool{}
	for _, item := range thread {
		if item.Kind == WorkThreadWorker {
			cut[item.ID] = item.Cut
		}
	}
	if !cut["lost"] || cut["kept"] || cut["short"] || len(cut) != 3 {
		t.Fatalf("cut = %v", cut)
	}
}

// A Worker on another computer names files there: they are that computer's,
// keyed by its pinned id, never looked up here, even where this computer has
// a file at the same path (computers round 3: a same path opened the local
// file). Relative names join its cwd there; a tail of a relative path is not
// taken for an absolute one.
func TestARemoteWorkersFilesAreThatComputersNeverThisOnes(t *testing.T) {
	root := t.TempDir()
	local := filepath.Join(root, "lab", "RESULT.md")
	writeFile(t, local, "# This computer's own file")
	base := time.Date(2026, 12, 14, 1, 0, 0, 0, time.UTC)
	const mini = "7f3a000000000000000000000000000000000000000000000000000000000001"
	resolver := deliverableResolver{home: root, workspace: filepath.Join(root, "workspace"), repoOf: func(string) string { return "acme/local" }}
	got := resolver.resolve([]deliverableMention{
		{itemID: "r1", at: base, cwd: "/srv/rig", computer: mini, computerName: "Lab-Mini", texts: []string{
			"Report in " + local + " and docs/NOTES.md; shots at ~/shots/a.png; PR #12; https://example.com/x; GATE.md; build.log, main.go, " + filepath.Join(root, "lab") + ".",
		}},
	}, []string{"acme/local"})
	byKey := map[string]WorkDeliverable{}
	for _, d := range got {
		byKey[d.Key] = d
	}
	want := map[string]string{
		"computer:" + mini + ":" + local:               DeliverableDocument,
		"computer:" + mini + ":/srv/rig/docs/NOTES.md": DeliverableDocument,
		"computer:" + mini + ":~/shots/a.png":          DeliverableImage,
		"computer:" + mini + ":/srv/rig/GATE.md":       DeliverableDocument,
		"computer:" + mini + ":/srv/rig/build.log":     DeliverableDocument,
		"https://example.com/x":                        DeliverablePage,
	}
	if len(byKey) != len(want) {
		t.Fatalf("deliverables %v, want %v", keys(byKey), want)
	}
	for key, kind := range want {
		d, ok := byKey[key]
		if !ok || d.Kind != kind {
			t.Fatalf("%s: %+v (all %v)", key, d, keys(byKey))
		}
		if d.Kind == DeliverablePage {
			continue
		}
		// Nothing read here: no title from the local file, no local time, no
		// workspace path; the computer by id and by name.
		if d.Computer != mini || d.ComputerName != "Lab-Mini" || d.Title != "" || d.ModifiedAt != nil || d.WorkspacePath != "" || d.From != "r1" {
			t.Fatalf("remote file carries what was read here or lacks its computer: %+v", d)
		}
	}
	if d := byKey["computer:"+mini+":"+local]; d.RemotePath != local || d.Path != "" {
		t.Fatalf("path is that computer's own, never this one's: %+v", d)
	}
	for _, d := range got {
		if d.Key == local || d.Key == "/NOTES.md" || d.Kind == DeliverablePullRequest || d.Kind == DeliverableFolder {
			t.Fatalf("read on this computer, a cut path, or this computer's repository: %+v", d)
		}
	}
}

// On the wire a file on another computer has no "path": an app from before
// (0.4.75) opens a "path" on this computer and reads an image's "path" as a
// picture here, so it leaves out what it cannot tell is elsewhere, and its
// proof key, which names nothing it kept, is skipped. A file here keeps its
// "path" (REVIEW-2577cbc20: an old app opened the other computer's report and
// picture here).
func TestAFileOnAnotherComputerHasNoPathOnTheWire(t *testing.T) {
	root := t.TempDir()
	doc, picture := filepath.Join(root, "lab", "GATE.md"), filepath.Join(root, "lab", "photo.png")
	writeFile(t, doc, "# here")
	writeFile(t, picture, "png")
	base := time.Date(2026, 12, 14, 1, 0, 0, 0, time.UTC)
	const mini = "7f3a000000000000000000000000000000000000000000000000000000000001"
	resolver := deliverableResolver{home: root, workspace: filepath.Join(root, "workspace")}
	got := resolver.resolve([]deliverableMention{
		{itemID: "here", at: base, cwd: root, texts: []string{"Wrote " + doc + " and " + picture}},
		{itemID: "mini", at: base.Add(time.Minute), cwd: "/srv/rig", computer: mini, computerName: "Lab-Mini", texts: []string{"Wrote " + doc + " and " + picture}},
		{itemID: "old", at: base.Add(2 * time.Minute), cwd: "/srv/rig", computerName: "Lab-Mini", texts: []string{"Wrote " + doc + " and " + picture}},
	}, nil)
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var wire []map[string]any
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	keys := map[string]map[string]any{}
	for _, d := range wire {
		keys[d["key"].(string)] = d
		_, hasPath := d["path"]
		_, elsewhere := d["computer"]
		_, named := d["computer_name"]
		if elsewhere || named {
			if hasPath || d["remote_path"] == nil {
				t.Fatalf("a file on another computer carries a path an app from before opens here: %s", raw)
			}
		} else if !hasPath {
			t.Fatalf("a file here lost its path: %s", raw)
		}
	}
	for _, key := range []string{doc, picture, "computer:" + mini + ":" + doc, "computer:" + mini + ":" + picture,
		"computer:name:Lab-Mini:" + doc, "computer:name:Lab-Mini:" + picture} {
		if keys[key] == nil {
			t.Fatalf("missing %s in %s", key, raw)
		}
	}
	if keys[doc]["path"] != doc || keys[picture]["kind"] != DeliverableImage || keys["computer:"+mini+":"+picture]["remote_path"] != picture {
		t.Fatalf("wire = %s", raw)
	}
}

// A remote Worker's result offers no action read on this computer: no git
// probe of its cwd here, no file that only shares its path.
func TestARemoteWorkersResultOffersNothingReadHere(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "RESULT.md"), "# here")
	s := &Service{}
	actions := s.workResultActions(workResultSource{sessionID: "rw-1", summary: "Wrote " + filepath.Join(root, "RESULT.md") + " and https://github.com/acme/x/pull/3",
		current: true, cwd: root, remote: true})
	if len(actions) != 1 || actions[0].Kind != ResultActionPullRequest {
		t.Fatalf("actions = %+v", actions)
	}
}
