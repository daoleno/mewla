package server

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	codexadapter "github.com/daoleno/mewla/daemon/agentevents/codex"
	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/livetext"
	"github.com/daoleno/mewla/daemon/work"
)

const liveTestHost = "mh-host"

type liveRig struct {
	srv   *Server
	store *brain.Store
	hub   *livetext.Hub
	now   time.Time
	scope string
}

func newLiveRig(t *testing.T, on bool) *liveRig {
	t.Helper()
	store, err := brain.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const threadID = "brain-thread-live"
	if err := store.SetChatState(brain.ChatState{ThreadID: threadID}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetHostSession(liveTestHost, "claude"); err != nil {
		t.Fatal(err)
	}
	rig := &liveRig{store: store, scope: "brain-thread:" + threadID, now: time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)}
	rig.srv = &Server{brain: brain.NewService(store, nil, nil)}
	if on {
		rig.hub = livetext.NewHub(t.TempDir())
		rig.hub.SetHost(rig.srv.brain.CurrentHostSessionID)
		rig.hub.SetClock(func() time.Time { return rig.now })
		rig.srv.SetLiveText(rig.hub)
	}
	return rig
}

// tick is one subscription projection: the Brain merge, then the live rows.
func (r *liveRig) tick(provider work.CodexConversation) []work.CodexConversationEvent {
	merged, host := r.srv.brainScopedConversationWithHost(r.scope, projectProviderConversation(provider, true), r.now)
	return withLiveRows(merged.Events, r.srv.brainLiveRows(host))
}

func sum(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }

func sseEvent(data string) []byte { return []byte("event: x\ndata: " + data + "\n\n") }

func textDelta(index int, text string) []byte {
	encoded, _ := json.Marshal(text)
	return sseEvent(fmt.Sprintf(`{"type":"content_block_delta","index":%d,"delta":{"type":"text_delta","text":%s}}`, index, encoded))
}

func mainTurnRequest(lastUser string) []byte {
	encoded, _ := json.Marshal(lastUser)
	return []byte(`{"stream":true,"tools":[{"name":"Bash"}],"messages":[{"role":"user","content":[{"type":"text","text":` + string(encoded) + `}]}]}`)
}

// clientModel applies deltas the way client/core does: body_from resolves
// against the events held before the delta, then deletes, then upserts.
type clientModel map[string]work.CodexConversationEvent

func (c clientModel) apply(t *testing.T, upserts []work.CodexConversationEvent, deletes []string) {
	t.Helper()
	resolved := make([]work.CodexConversationEvent, len(upserts))
	for i, event := range upserts {
		if event.BodyFrom != "" {
			held, ok := c[event.BodyFrom]
			if !ok {
				t.Fatalf("body_from %q not held", event.BodyFrom)
			}
			event.Body = held.Body + event.BodyAppend
			event.BodyFrom, event.BodyAppend = "", ""
		}
		resolved[i] = event
	}
	for _, id := range deletes {
		delete(c, id)
	}
	for _, event := range resolved {
		c[event.ID] = event
	}
}

func (c clientModel) json(t *testing.T) string {
	t.Helper()
	ids := make([]string, 0, len(c))
	for id := range c {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var out []work.CodexConversationEvent
	for _, id := range ids {
		out = append(out, c[id])
	}
	b, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The owner's bar, as a property over random replies, chunkings, ticks and
// interrupts: with live text on, Brain's durable timeline and what the client
// holds once the reply is final are byte-identical to live text off; every
// partial body sent is a prefix of its final body (nothing shown ever
// vanishes); the swap reuses the row's stream key; and the short-form deltas
// rebuild every body exactly.
func TestLiveTextLeavesTheFinalTimelineByteIdentical(t *testing.T) {
	pieces := []string{"The bicycle", " began", " in 1817.", " ", "\n", "\n\n", "**Drais**", " `code`", "中文句子。", "| a | b |\n|---|---|\n| 1 | 2 |\n", "```go\nx := 1\n```\n", "- item one.\n", " e.g. 3.14", " [link](https://example.com)."}
	rng := rand.New(rand.NewSource(7))
	shownRounds, swaps := 0, 0
	for round := 0; round < 40; round++ {
		var b strings.Builder
		for n := 3 + rng.Intn(25); n > 0; n-- {
			b.WriteString(pieces[rng.Intn(len(pieces))])
		}
		streamed := b.String()
		interrupt := rng.Intn(3) == 0
		prompt := fmt.Sprintf("Write round %d", round)
		start := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
		at := func(_ *liveRig, s int) string {
			return start.Add(time.Duration(s) * time.Second).Format(time.RFC3339Nano)
		}

		on, off := newLiveRig(t, true), newLiveRig(t, false)
		base := func(r *liveRig) []work.CodexConversationEvent {
			return []work.CodexConversationEvent{
				{ID: "s:u0", Kind: "user_message", Role: "user", Body: "Earlier question", Timestamp: at(r, -100), Seq: 100},
				{ID: "s:a0", Kind: "assistant_message", Role: "assistant", Body: "Earlier answer.", Timestamp: at(r, -99), Seq: 200, StreamKey: "msg_0:1"},
				{ID: "s:u1", Kind: "user_message", Role: "user", Body: prompt, Timestamp: at(r, 0), Seq: 300, AdmissionSHA256: sum(prompt)},
			}
		}
		convOf := func(events []work.CodexConversationEvent) work.CodexConversation {
			return work.CodexConversation{Available: true, SessionID: "claude-session", Events: events}
		}

		w := on.hub.OpenReply(liveTestHost, http.Header{}, mainTurnRequest(prompt))
		if w == nil {
			t.Fatal("reply not read")
		}
		_, _ = w.Write(sseEvent(`{"type":"message_start","message":{"id":"msg_1"}}`))
		_, _ = w.Write(sseEvent(`{"type":"content_block_start","index":0,"content_block":{"type":"text"}}`))

		client := clientModel{}
		var held map[string]work.CodexConversationEvent
		var sentPartials []work.CodexConversationEvent
		send := func(events []work.CodexConversationEvent) {
			upserts, deletes := codexConversationDelta(held, events)
			upserts = shortBodies(held, upserts, deletes)
			for _, event := range upserts {
				if strings.HasPrefix(event.BodyFrom, liveRowPrefix) && !strings.HasPrefix(event.ID, liveRowPrefix) {
					swaps++
				}
				if event.ID != "" && strings.HasPrefix(event.ID, liveRowPrefix) {
					if event.BodyFrom != "" {
						event.Body = client[event.BodyFrom].Body + event.BodyAppend
					}
					sentPartials = append(sentPartials, event)
				}
			}
			client.apply(t, upserts, deletes)
			held = codexConversationEventsByID(events)
		}
		send(on.tick(convOf(base(on))))
		off.tick(convOf(base(off)))

		cut := len(streamed)
		if interrupt {
			cut = rng.Intn(len(streamed) + 1)
		}
		for pos := 0; pos < cut; {
			step := 1 + rng.Intn(12)
			end := min(pos+step, cut)
			for end < cut && !utf8Boundary(streamed, end) {
				end++
			}
			_, _ = w.Write(textDelta(0, streamed[pos:end]))
			pos = end
			on.now = on.now.Add(time.Duration(rng.Intn(300)) * time.Millisecond)
			if rng.Intn(2) == 0 {
				send(on.tick(convOf(base(on))))
			}
		}
		final := streamed
		if interrupt {
			// Esc: Claude keeps what it received before the key.
			final = streamed[:cut]
		} else {
			_, _ = w.Write(sseEvent(`{"type":"message_stop"}`))
		}
		_ = w.Close()
		on.now = on.now.Add(time.Duration(rng.Intn(800)) * time.Millisecond)
		send(on.tick(convOf(base(on))))

		withFinal := func(r *liveRig) []work.CodexConversationEvent {
			events := base(r)
			if body := strings.TrimSpace(final); body != "" {
				events = append(events, work.CodexConversationEvent{ID: "s:a1", Kind: "assistant_message", Role: "assistant", Body: final, Timestamp: at(r, 30), Seq: 400, StreamKey: "msg_1:1"})
			}
			return events
		}
		lastOn := on.tick(convOf(withFinal(on)))
		send(lastOn)
		lastOff := off.tick(convOf(withFinal(off)))
		offClient := clientModel{}
		offClient.apply(t, lastOff, nil)

		if got, want := client.json(t), offClient.json(t); got != want {
			t.Fatalf("round %d: client events differ with live text\n on: %s\noff: %s", round, got, want)
		}
		timelineOn, _ := on.store.ThreadTimelineView(strings.TrimPrefix(on.scope, "brain-thread:"), 0)
		timelineOff, _ := off.store.ThreadTimelineView(strings.TrimPrefix(off.scope, "brain-thread:"), 0)
		if !reflect.DeepEqual(timelineJSON(t, timelineOn), timelineJSON(t, timelineOff)) {
			t.Fatalf("round %d: durable timeline differs\n on: %s\noff: %s", round, timelineJSON(t, timelineOn), timelineJSON(t, timelineOff))
		}
		finalBody := work.CleanCodexDisplayText(final)
		if len(sentPartials) > 0 {
			shownRounds++
		}
		for _, partial := range sentPartials {
			if !strings.HasPrefix(finalBody, partial.Body) {
				t.Fatalf("round %d (interrupt=%v): partial %q is not a prefix of the final %q", round, interrupt, partial.Body, finalBody)
			}
			if partial.StreamKey != "msg_1:1" || !partial.Partial {
				t.Fatalf("round %d: partial row %+v", round, partial)
			}
		}
	}
	if shownRounds < 20 || swaps < 10 {
		t.Fatalf("the property ran on too little: %d rounds showed a partial, %d swaps went short", shownRounds, swaps)
	}
	t.Logf("%d of 40 rounds showed a partial; %d final rows took over their partial in short form", shownRounds, swaps)
}

func timelineJSON(t *testing.T, items []brain.TimelineItem) string {
	t.Helper()
	for i := range items {
		items[i].CreatedAt = items[i].CreatedAt.UTC()
	}
	b, err := json.Marshal(items)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func utf8Boundary(s string, i int) bool { return i >= len(s) || s[i]&0xC0 != 0x80 }

// Only the main thread's reply shows: a fork whose last message is not the
// transcript's latest user record (Claude's suggestion fork) never does, and a
// reply once shown keeps showing when the transcript moves on.
func TestLiveRowsOnlyForTheMainThread(t *testing.T) {
	rig := newLiveRig(t, true)
	prompt := "What is new?"
	provider := []work.CodexConversationEvent{
		{ID: "s:u1", Kind: "user_message", Role: "user", Body: prompt, Timestamp: rig.now.Format(time.RFC3339Nano), AdmissionSHA256: sum(prompt)},
	}
	write := func(request []byte, id, text string) {
		w := rig.hub.OpenReply(liveTestHost, http.Header{}, request)
		_, _ = w.Write(sseEvent(`{"type":"message_start","message":{"id":"` + id + `"}}`))
		_, _ = w.Write(sseEvent(`{"type":"content_block_start","index":0,"content_block":{"type":"text"}}`))
		_, _ = w.Write(textDelta(0, text))
	}
	write(mainTurnRequest("[SUGGESTION MODE: Suggest what the user might naturally type next.]"), "msg_fork", "run the tests. ")
	write(mainTurnRequest(prompt), "msg_main", "Here is what changed. More")
	rig.now = rig.now.Add(time.Second)
	rows := rig.srv.brainLiveRows(provider)
	if len(rows) != 1 || rows[0].ID != "live:msg_main:1" || rows[0].Body != "Here is what changed. More" {
		t.Fatalf("rows = %+v", rows)
	}
	// A message the person sent meanwhile lands in the transcript: the row
	// that showed stays.
	provider = append(provider, work.CodexConversationEvent{ID: "s:u2", Kind: "user_message", Role: "user", Body: "and?", AdmissionSHA256: sum("and?")})
	if rows := rig.srv.brainLiveRows(provider); len(rows) != 1 {
		t.Fatalf("an admitted reply went away: %+v", rows)
	}
	// Its final row lands: the live row goes.
	provider = append(provider, work.CodexConversationEvent{ID: "s:a1", Kind: "assistant_message", Body: "Here is what changed. More text.", StreamKey: "msg_main:1"})
	if rows := rig.srv.brainLiveRows(provider); len(rows) != 0 {
		t.Fatalf("live row outlived its final: %+v", rows)
	}
}

// A turn's reply after tool calls continues the transcript by the calls its
// tool results answer.
func TestLiveRowsAfterToolResults(t *testing.T) {
	provider := []work.CodexConversationEvent{
		{ID: "s:u1", Kind: "user_message", AdmissionSHA256: sum("list files")},
		{ID: "claude-tool:toolu_1", Kind: "tool", CallID: "toolu_1", Status: "completed"},
	}
	if !continuesTranscript(livetext.LastUser{ToolResultIDs: []string{"toolu_1"}}, provider) {
		t.Fatal("tool-result turn not the main thread")
	}
	if continuesTranscript(livetext.LastUser{TextSHA256: []string{sum("list files")}}, provider) {
		t.Fatal("a request answering the prompt again after its tools ran is not the latest")
	}
	running := append([]work.CodexConversationEvent(nil), provider...)
	running[1].Status = "running"
	if !continuesTranscript(livetext.LastUser{TextSHA256: []string{sum("list files")}}, running) {
		t.Fatal("a tool still running has no result record yet")
	}
}

func TestShortBodies(t *testing.T) {
	held := map[string]work.CodexConversationEvent{
		"live:m:1": {ID: "live:m:1", Body: "Hello.", Partial: true, StreamKey: "m:1"},
		"s:old":    {ID: "s:old", Body: "Old."},
	}
	grown := shortBodies(held, []work.CodexConversationEvent{{ID: "live:m:1", Body: "Hello. World.", Partial: true, StreamKey: "m:1"}}, nil)
	if grown[0].Body != "" || grown[0].BodyFrom != "live:m:1" || grown[0].BodyAppend != " World." {
		t.Fatalf("growth = %+v", grown[0])
	}
	swap := shortBodies(held, []work.CodexConversationEvent{{ID: "s:a1", Body: "Hello. World!", StreamKey: "m:1"}}, []string{"live:m:1"})
	if swap[0].BodyFrom != "live:m:1" || swap[0].BodyAppend != " World!" {
		t.Fatalf("swap = %+v", swap[0])
	}
	whole := shortBodies(held, []work.CodexConversationEvent{{ID: "s:old", Body: "Old. New."}, {ID: "s:a2", Body: "Bye.", StreamKey: "m:2"}}, nil)
	if whole[0].BodyFrom != "" || whole[0].Body != "Old. New." || whole[1].Body != "Bye." {
		t.Fatalf("non-partial bodies must go whole: %+v", whole)
	}
	// A Codex, Grok or Pi Brain's own partial rows go as they always have.
	held["codex:p1"] = work.CodexConversationEvent{ID: "codex:p1", Body: "Thinking", Partial: true, StreamKey: "c:1"}
	codex := shortBodies(held, []work.CodexConversationEvent{{ID: "codex:p1", Body: "Thinking more", Partial: true, StreamKey: "c:1"}}, nil)
	if codex[0].BodyFrom != "" || codex[0].Body != "Thinking more" {
		t.Fatalf("a host partial was shortened: %+v", codex[0])
	}
	taken := shortBodies(held, []work.CodexConversationEvent{{ID: "codex:f1", Body: "Thinking more.", StreamKey: "c:1"}}, []string{"codex:p1"})
	if taken[0].BodyFrom != "" || taken[0].Body != "Thinking more." {
		t.Fatalf("a host final was shortened: %+v", taken[0])
	}
}

// A live-text subscriber's delta names only what changed of the conversation.
func TestCompactDeltaMetadataLeavesOutWhatTheClientHolds(t *testing.T) {
	at := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	held := work.CodexConversation{Available: true, Source: "brain_chat", Path: "/p", CWD: "/w", SessionID: "brain-thread:t", Updated: &at}
	same := at
	delta := map[string]any{"available": true, "reason": "", "source": "brain_chat", "path": "/p", "cwd": "/w", "session_id": "brain-thread:t",
		"updated_at": &same, "deletes": []string(nil), "upserts": []work.CodexConversationEvent{}, "conversation_id": "brain-thread:t", "revision": int64(3)}
	compactDeltaMetadata(delta, held)
	for _, key := range []string{"available", "reason", "source", "path", "cwd", "session_id", "updated_at", "deletes", "conversation_id"} {
		if _, ok := delta[key]; ok {
			t.Errorf("%s sent unchanged", key)
		}
	}
	for _, key := range []string{"upserts", "revision"} {
		if _, ok := delta[key]; !ok {
			t.Errorf("%s left out", key)
		}
	}
	moved := map[string]any{"path": "/q", "available": false, "deletes": []string{"x"}, "conversation_id": "brain-thread:other"}
	compactDeltaMetadata(moved, held)
	if moved["path"] != "/q" || moved["available"] != false || moved["deletes"] == nil || moved["conversation_id"] != "brain-thread:other" {
		t.Fatalf("a change was left out: %+v", moved)
	}
}

func TestGrowthOnlySendsTheNewTextOfAGrowingRow(t *testing.T) {
	out := growthOnly([]work.CodexConversationEvent{
		{ID: "live:m:1", Kind: "assistant_message", Partial: true, StreamKey: "m:1", Timestamp: "t", BodyFrom: "live:m:1", BodyAppend: " more."},
		{ID: "s:a1", Kind: "assistant_message", StreamKey: "m:1", BodyFrom: "live:m:1", BodyAppend: " end."},
		{ID: "codex:p1", Kind: "assistant_message", Partial: true, Timestamp: "t2", BodyFrom: "codex:p1", BodyAppend: " x"},
	})
	if host, ok := out[2].(work.CodexConversationEvent); !ok || host.Timestamp != "t2" {
		t.Fatalf("a row that is not live text must go whole: %#v", out[2])
	}
	grown, ok := out[0].(map[string]any)
	if !ok || len(grown) != 5 || grown["body_append"] != " more." || grown["kind"] != "assistant_message" {
		t.Fatalf("growth = %#v", out[0])
	}
	if final, ok := out[1].(work.CodexConversationEvent); !ok || final.StreamKey != "m:1" {
		t.Fatalf("the final row must go whole (with its short body): %#v", out[1])
	}
}

// With live text off (`mewla brain live-text off`) a client that asks for it gets, frame for
// frame, what a client that never asked gets: the same snapshot and the same
// deltas, through the real subscription tick and socket.
func TestLiveTextOffSendsWhatEveryClientGets(t *testing.T) {
	f := newBrainTickFixture(t)
	offDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(offDir, livetext.FlagFile), []byte("off\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.srv.SetLiveText(livetext.NewHub(offDir))
	const plainID, takerID = "plain", "taker"
	f.register(plainID, f.generation)
	f.register(takerID, f.generation)
	var plain, taker *codexConversationSubscriptionSnapshot
	frame := func(id string, liveText bool, previous **codexConversationSubscriptionSnapshot) string {
		t.Helper()
		request := f.request(id)
		request.LiveText = liveText
		before := int64(-1)
		if *previous != nil {
			before = (*previous).revision
		}
		f.srv.publishCodexConversationSubscription(context.Background(), f.serverConn, request, id, f.generation, f.reader, previous)
		f.takeTicks()
		if *previous == nil || (*previous).revision == before {
			return ""
		}
		message := f.nextMessage()
		// updated_at is the projection's wall clock, read twice.
		for _, key := range []string{"request_id", "subscription_id", "updated_at"} {
			delete(message, key)
		}
		if body, ok := message["conversation"]; ok {
			var conversation map[string]json.RawMessage
			if err := json.Unmarshal(body, &conversation); err != nil {
				t.Fatal(err)
			}
			delete(conversation, "updated_at")
			message["conversation"], _ = json.Marshal(conversation)
		}
		raw, _ := json.Marshal(message)
		return string(raw)
	}
	at := time.Now().UTC().Add(-time.Minute)
	steps := []func(){
		func() {},
		func() { f.appendLine("user", "how long is the bicycle's history?", at) },
		func() {
			f.appendLine("assistant", "About two hundred years. It began as the Laufmaschine in 1817.", at.Add(time.Second))
		},
		func() {},
		func() { f.appendLine("user", "和汽车比呢？", at.Add(2*time.Second)) },
		func() { f.appendLine("assistant", "自行车早了大约七十年。", at.Add(3*time.Second)) },
	}
	sent := 0
	for index, step := range steps {
		step()
		want := frame(plainID, false, &plain)
		got := frame(takerID, true, &taker)
		if got != want {
			t.Fatalf("step %d: a live_text client got\n%s\nwant\n%s", index, got, want)
		}
		if want != "" {
			sent++
		}
	}
	if sent < 4 {
		t.Fatalf("only %d frames compared", sent)
	}
}

// An admission goes once the hub can no longer hold its reply, and never for a
// reply newer than the ones a subscriber read.
func TestForgetAdmittedKeepsWhatCanStillShow(t *testing.T) {
	s := &Server{}
	for id := uint64(1); id <= 5; id++ {
		s.liveAdmitted.Store(id, true)
	}
	s.forgetAdmitted(nil)
	s.forgetAdmitted([]livetext.Reply{{ID: 4}, {ID: 3}})
	var kept []uint64
	s.liveAdmitted.Range(func(key, _ any) bool { kept = append(kept, key.(uint64)); return true })
	sort.Slice(kept, func(i, j int) bool { return kept[i] < kept[j] })
	if !reflect.DeepEqual(kept, []uint64{3, 4, 5}) {
		t.Fatalf("kept %v", kept)
	}
}

// A row whose text cannot be read as a prefix of the cleaned stream keeps
// what it showed: a row never goes away for a tick and comes back.
func TestLiveRowKeepsWhatItShowedWhenUnsure(t *testing.T) {
	rig := newLiveRig(t, true)
	prompt := "go on"
	provider := []work.CodexConversationEvent{
		{ID: "s:u1", Kind: "user_message", Role: "user", Body: prompt, Timestamp: rig.now.Format(time.RFC3339Nano), AdmissionSHA256: sum(prompt)},
	}
	w := rig.hub.OpenReply(liveTestHost, http.Header{}, mainTurnRequest(prompt))
	_, _ = w.Write(sseEvent(`{"type":"message_start","message":{"id":"msg_u"}}`))
	_, _ = w.Write(sseEvent(`{"type":"content_block_start","index":0,"content_block":{"type":"text"}}`))
	_, _ = w.Write(textDelta(0, "Hello there"))
	rig.now = rig.now.Add(time.Second)
	if rows := rig.srv.brainLiveRows(provider); len(rows) != 1 || rows[0].Body != "Hello there" {
		t.Fatalf("rows = %+v", rows)
	}
	// Text just arrived (not yet shown) makes the whole streamed text read as
	// an instruction fragment, which cleaning drops: what shows is no longer
	// a prefix of it.
	_, _ = w.Write(textDelta(0, ` AGENTS.md instructions for x`))
	if rows := rig.srv.brainLiveRows(provider); len(rows) != 1 || rows[0].Body != "Hello there" {
		t.Fatalf("the row went away or changed: %+v", rows)
	}
}

// compactionRequest is the shape of Claude Code 2.1.337's compaction request,
// captured through a proxy: the same tools, headers and system as a turn, the
// whole conversation, and its instructions appended to the last user message
// after the tool results of the latest call.
func compactionRequest(toolResultID string) []byte {
	instructions := "CRITICAL: Respond with TEXT ONLY. Do NOT call any tools.\n\n- Do NOT use Read, Bash, Grep, Glob, Edit, Write, or ANY other tool.\n\nYour task is to create a detailed summary of the conversation so far, paying close attention to the user's explicit requests and your previous actions."
	encoded, _ := json.Marshal(instructions)
	content := `{"type":"text","text":` + string(encoded) + `}`
	if toolResultID != "" {
		content = `{"tool_use_id":"` + toolResultID + `","type":"tool_result","content":"done","is_error":false},` + content
	}
	return []byte(`{"stream":true,"tools":[{"name":"Bash"}],"messages":[{"role":"user","content":[` + content + `]}]}`)
}

// A compaction's summary streams through the gateway like a reply, but it is
// the agent's own context (owner 12-06: 「正在进行的这个 compact 好像似乎又都全都展示出来了」):
// Brain Chat shows one "Compacting conversation…" row while it runs, never
// its text, whether it continues a tool call (auto-compact mid-turn) or not
// (/compact when idle).
func TestCompactionShowsAStatusRowNotTheSummary(t *testing.T) {
	for _, toolResult := range []string{"toolu_1", ""} {
		rig := newLiveRig(t, true)
		provider := []work.CodexConversationEvent{
			{ID: "s:u1", Kind: "user_message", AdmissionSHA256: sum("list files")},
			{ID: "claude-tool:toolu_1", Kind: "tool", CallID: "toolu_1", Status: "completed"},
		}
		w := rig.hub.OpenReply(liveTestHost, http.Header{}, compactionRequest(toolResult))
		if w == nil {
			t.Fatalf("tool result %q: compaction not read", toolResult)
		}
		_, _ = w.Write(sseEvent(`{"type":"message_start","message":{"id":"msg_compact"}}`))
		_, _ = w.Write(sseEvent(`{"type":"content_block_start","index":0,"content_block":{"type":"text"}}`))
		_, _ = w.Write(textDelta(0, "<analysis>\nThe user asked for a list of files. Secret summary text."))
		rig.now = rig.now.Add(time.Second)
		rows := rig.srv.brainLiveRows(provider)
		for _, row := range rows {
			if strings.Contains(row.Body, "Secret summary") || row.Kind == "assistant_message" {
				t.Fatalf("tool result %q: the summary showed: %+v", toolResult, row)
			}
		}
		if len(rows) != 1 || rows[0].Kind != "status" || rows[0].Title != "Compacting conversation…" || rows[0].Status != "running" || rows[0].Body != "" {
			t.Fatalf("tool result %q: rows = %+v", toolResult, rows)
		}
		_, _ = w.Write(sseEvent(`{"type":"message_stop"}`))
		_ = w.Close()
		if rows := rig.srv.brainLiveRows(provider); len(rows) != 0 {
			t.Fatalf("tool result %q: rows after the compaction ended = %+v", toolResult, rows)
		}
	}
}

// A Pi reply streams in the Session's own chat: its live row (the agent's own,
// no transcript match needed) grows with Pi's text, carries Pi as its source,
// and is gone once the transcript has the final row of the same stream key.
func TestSessionLiveRowsShowAPiReplyUntilItsFinalRowLands(t *testing.T) {
	srv := &Server{}
	hub := livetext.NewHub(t.TempDir())
	srv.SetLiveText(hub)
	const worker = "mh-pi-worker"
	user := []work.CodexConversationEvent{{ID: "u1", Kind: "user_message", Body: "hi"}}

	if rows := srv.sessionLiveRows(worker, user); len(rows) != 0 {
		t.Fatalf("rows before any reply: %+v", rows)
	}
	stream := hub.OpenStream(worker, "pi", "pi:1776612296307")
	stream.Text(0, "Streaming ")
	stream.Text(0, "answer")
	rows := srv.sessionLiveRows(worker, user)
	if len(rows) != 1 {
		t.Fatalf("rows = %+v", rows)
	}
	row := rows[0]
	if row.Body != "Streaming answer" || !row.Partial || row.Source != "pi" || row.Kind != "assistant_message" ||
		row.StreamKey != "pi:1776612296307:1" || row.ID != "live:pi:1776612296307:1" {
		t.Fatalf("live row = %+v", row)
	}
	// Another Session's chat shows none of it.
	if rows := srv.sessionLiveRows("mh-other", user); len(rows) != 0 {
		t.Fatalf("another Session's rows: %+v", rows)
	}
	stream.Close(true)
	if rows := srv.sessionLiveRows(worker, user); len(rows) != 1 || rows[0].Body != "Streaming answer" {
		t.Fatalf("a finished reply shows until its row lands: %+v", rows)
	}
	// Pi writes the message; the transcript's row has the key the live row had.
	final := append(user, work.CodexConversationEvent{
		ID: "a1-text", Kind: "assistant_message", Body: "Streaming answer", StreamKey: work.PiStreamKey(1776612296307, 1),
	})
	if rows := srv.sessionLiveRows(worker, final); len(rows) != 0 {
		t.Fatalf("live row outlived its final row: %+v", rows)
	}
	// withLiveRows then shortBodies: the final row takes the live row's place as its growth.
	held := map[string]work.CodexConversationEvent{row.ID: row}
	out := shortBodies(held, []work.CodexConversationEvent{final[1]}, []string{row.ID})
	if out[0].BodyFrom != row.ID || out[0].BodyAppend != "" {
		t.Fatalf("final row not sent as the live row's growth: %+v", out[0])
	}
}

// A Pi Worker's reply streams before its session file is found (no
// conversation yet): only a Codex reply needs one.
func TestSessionLiveRowsPiReplyNeedsNoTranscript(t *testing.T) {
	srv := &Server{}
	hub := livetext.NewHub(t.TempDir())
	srv.SetLiveText(hub)
	hub.OpenStream("mh-pi", "pi", "pi:1").Text(0, "first words")
	if rows := srv.sessionLiveRows("mh-pi", nil); len(rows) != 1 || rows[0].Body != "first words" {
		t.Fatalf("rows = %+v", rows)
	}
	hub.OpenStream("mh-codex", codexadapter.StreamSource, codexadapter.MessageKey("turn-1", "m")).Text(0, "codex words")
	if rows := srv.sessionLiveRows("mh-codex", nil); len(rows) != 0 {
		t.Fatalf("codex rows without a conversation = %+v", rows)
	}
}

// Reply ids are shared by every Session: reading one Session's replies keeps
// what another Session's older replies were admitted and shown as.
func TestReadingOneSessionKeepsAnotherSessionsAdmittedReplies(t *testing.T) {
	srv := &Server{}
	hub := livetext.NewHub(t.TempDir())
	srv.SetLiveText(hub)
	hub.OpenStream("host", "pi", "pi:1").Text(0, "old reply")   // id 1: the host's
	hub.OpenStream("worker", "pi", "pi:2").Text(0, "new reply") // id 2: a Worker's
	srv.liveAdmitted.Store(uint64(1), true)
	srv.liveShown.Store(liveShownKey{reply: 1, stream: "pi:1:1"}, liveShownBody{reply: 1, body: "old reply"})
	srv.forgetAdmitted(hub.Replies("worker")) // a Worker chat's tick: only reply 2 in hand
	if _, ok := srv.liveAdmitted.Load(uint64(1)); !ok {
		t.Fatal("another Session's admitted reply was forgotten")
	}
	if _, ok := srv.liveShown.Load(liveShownKey{reply: 1, stream: "pi:1:1"}); !ok {
		t.Fatal("another Session's shown row was forgotten")
	}
}

// A Codex Session's reply, streamed by its app-server, shows as one partial
// row until the rollout's row with the same item id lands; the final row takes
// its place as its growth.
func TestSessionLiveRowsShowACodexReplyUntilItsFinalRowLands(t *testing.T) {
	srv := &Server{}
	hub := livetext.NewHub(t.TempDir())
	srv.SetLiveText(hub)
	const worker = "mh-codex-worker"
	user := []work.CodexConversationEvent{{ID: "u1", Kind: "user_message", Body: "你好"}}
	stream := hub.OpenStream(worker, codexadapter.StreamSource, codexadapter.MessageKey("turn-1", "msg_9"))
	stream.Text(0, "第一段，")
	first := srv.sessionLiveRows(worker, user)
	stream.Text(0, "第二段。")
	rows := srv.sessionLiveRows(worker, user)
	if len(first) != 1 || first[0].Body != "第一段，" || len(rows) != 1 {
		t.Fatalf("rows = %+v then %+v", first, rows)
	}
	row := rows[0]
	if row.Body != "第一段，第二段。" || !row.Partial || row.Source != "codex" || row.StreamKey != work.CodexStreamKey("turn-1", "msg_9") || row.ID != "live:"+work.CodexStreamKey("turn-1", "msg_9") {
		t.Fatalf("live row = %+v", row)
	}
	if rows := srv.sessionLiveRows("mh-other", user); len(rows) != 0 {
		t.Fatalf("another Session's rows: %+v", rows)
	}
	stream.Close(true)
	final := append(append([]work.CodexConversationEvent(nil), user...), work.CodexConversationEvent{
		ID: "codex-rollout-7", Kind: "assistant_message", Body: "第一段，第二段。", StreamKey: work.CodexStreamKey("turn-1", "msg_9"),
	})
	if rows := srv.sessionLiveRows(worker, final); len(rows) != 0 {
		t.Fatalf("live row outlived its final row: %+v", rows)
	}
	held := map[string]work.CodexConversationEvent{row.ID: row}
	out := shortBodies(held, []work.CodexConversationEvent{final[1]}, []string{row.ID})
	if out[0].BodyFrom != row.ID || out[0].BodyAppend != "" {
		t.Fatalf("final row not sent as the live row's growth: %+v", out[0])
	}
}

// A finished Codex reply whose rollout row has no item id (a provider that
// sent none) yields to the row with its text; one still streaming does not.
func TestSessionLiveRowsCodexReplyYieldsToAKeylessFinalRow(t *testing.T) {
	srv := &Server{}
	hub := livetext.NewHub(t.TempDir())
	srv.SetLiveText(hub)
	const worker = "mh-codex-worker"
	final := []work.CodexConversationEvent{
		{ID: "u1", Kind: "user_message", Body: "go"},
		{ID: "codex-rollout-3", Kind: "assistant_message", Body: "Done."},
	}
	stream := hub.OpenStream(worker, codexadapter.StreamSource, codexadapter.MessageKey("turn-1", "generated-id"))
	stream.Text(0, "Done.")
	if rows := srv.sessionLiveRows(worker, final); len(rows) != 1 {
		t.Fatalf("a streaming reply hid early: %+v", rows)
	}
	stream.Close(true)
	if rows := srv.sessionLiveRows(worker, final); len(rows) != 0 {
		t.Fatalf("finished reply beside its keyless final row: %+v", rows)
	}
}

// Brain Chat on a Codex host: the host's streamed reply shows on the Brain
// thread as it grows, with no transcript match needed (the app-server names
// the Session), and is gone once the host's transcript row lands.
func TestBrainLiveRowsShowACodexHostReply(t *testing.T) {
	rig := newLiveRig(t, true)
	if err := rig.store.SetHostSession(liveTestHost, "codex"); err != nil {
		t.Fatal(err)
	}
	stream := rig.hub.OpenStream(liveTestHost, codexadapter.StreamSource, codexadapter.MessageKey("turn-1", "msg_h"))
	stream.Text(0, "Brain is ")
	// A thread that is not the current one reads no host transcript: none.
	if rows := rig.srv.brainLiveRows(nil); len(rows) != 0 {
		t.Fatalf("rows without the host's conversation = %+v", rows)
	}
	asked := []work.CodexConversationEvent{{ID: "u1", Kind: "user_message", Body: "hi Brain"}}
	rows := rig.srv.brainLiveRows(asked)
	if len(rows) != 1 || rows[0].Body != "Brain is" || rows[0].Source != "codex" {
		t.Fatalf("rows = %+v", rows)
	}
	// A Worker's Codex reply is not Brain's.
	rig.hub.OpenStream("mh-worker", codexadapter.StreamSource, codexadapter.MessageKey("turn-1", "msg_w")).Text(0, "worker words")
	stream.Text(0, "answering.")
	stream.Close(true)
	rows = rig.srv.brainLiveRows(asked)
	if len(rows) != 1 || rows[0].Body != "Brain is answering." {
		t.Fatalf("rows = %+v", rows)
	}
	host := append(asked, work.CodexConversationEvent{ID: "a1", Kind: "assistant_message", Body: "Brain is answering.", StreamKey: work.CodexStreamKey("turn-1", "msg_h")})
	if rows := rig.srv.brainLiveRows(host); len(rows) != 0 {
		t.Fatalf("rows after the final = %+v", rows)
	}
}

// A Codex live row sits after the transcript's newest row, a millisecond
// later, where its final row (stamped when the message completes) lands: a
// reasoning record Codex writes just after the first words never ends up below
// the reply while it streams and above it once final. A row that moves is sent
// whole, with its new time.
func TestCodexLiveRowSitsAfterTheNewestRow(t *testing.T) {
	srv := &Server{}
	hub := livetext.NewHub(t.TempDir())
	start := time.Date(2026, 12, 13, 17, 52, 45, 627218129, time.UTC)
	hub.SetClock(func() time.Time { return start })
	srv.SetLiveText(hub)
	const worker = "mh-codex-worker"
	stream := hub.OpenStream(worker, codexadapter.StreamSource, codexadapter.MessageKey("turn-1", "msg_1"))
	stream.Text(0, "Checking the")
	user := []work.CodexConversationEvent{{ID: "u1", Seq: 1, Kind: "user_message", Body: "go", Timestamp: "2026-12-13T17:52:45.611Z"}}
	first := srv.sessionLiveRows(worker, user)
	if len(first) != 1 || first[0].Timestamp != start.Format(time.RFC3339Nano) {
		t.Fatalf("rows = %+v", first)
	}
	// The reasoning record lands, stamped in the same millisecond as the first words.
	withReasoning := append(append([]work.CodexConversationEvent(nil), user...),
		work.CodexConversationEvent{ID: "r1", Seq: 2, Kind: "commentary", Body: "thinking", Timestamp: "2026-12-13T17:52:45.627Z"})
	moved := srv.sessionLiveRows(worker, withReasoning)
	if len(moved) != 1 || moved[0].Timestamp != "2026-12-13T17:52:45.628Z" {
		t.Fatalf("live row not after the reasoning row: %+v", moved)
	}
	ordered := withLiveRows(withReasoning, moved)
	if ordered[len(ordered)-1].ID != moved[0].ID {
		t.Fatalf("order = %+v", ordered)
	}
	out := shortBodies(map[string]work.CodexConversationEvent{first[0].ID: first[0]}, moved, nil)
	if out[0].BodyFrom != "" || out[0].Timestamp != moved[0].Timestamp {
		t.Fatalf("a moved row went in the short form: %+v", out[0])
	}
	// A Pi reply keeps its first words' time.
	pi := hub.OpenStream(worker, "pi", "pi:1")
	pi.Text(0, "pi words")
	for _, row := range srv.sessionLiveRows(worker, withReasoning) {
		if row.Source == "pi" && row.Timestamp != start.Format(time.RFC3339Nano) {
			t.Fatalf("pi row moved: %+v", row)
		}
	}
}

// Two Sessions whose providers give a message the same item id: the second
// never shows the first one's words, whether it has none yet, only
// whitespace, a tail still held back, or ended (finished, stopped, or read
// again by a new subscriber).
func TestLiveRowNeverBorrowsAnotherSessionsText(t *testing.T) {
	srv := &Server{}
	hub := livetext.NewHub(t.TempDir())
	srv.SetLiveText(hub)
	provider := []work.CodexConversationEvent{{ID: "u1", Kind: "user_message", Body: "go", Timestamp: "2026-12-13T17:00:00Z"}}
	a := hub.OpenStream("mh-a", codexadapter.StreamSource, codexadapter.MessageKey("turn-1", "msg_same"))
	a.Text(0, "SESSION A SECRET WORDS")
	if rows := srv.sessionLiveRows("mh-a", provider); len(rows) != 1 || rows[0].Body != "SESSION A SECRET WORDS" {
		t.Fatalf("A rows = %+v", rows)
	}
	b := hub.OpenStream("mh-b", codexadapter.StreamSource, codexadapter.MessageKey("turn-1", "msg_same"))
	check := func(stage string) {
		t.Helper()
		for _, row := range srv.sessionLiveRows("mh-b", provider) {
			if strings.Contains(row.Body, "SESSION A") {
				t.Fatalf("%s: B shows A's words: %+v", stage, row)
			}
		}
	}
	b.Text(0, "")
	check("before B's first word")
	b.Text(0, "   ")
	check("B has only whitespace")
	b.Text(0, "**")
	check("B's tail held back")
	b.Close(false)
	check("B cut off")
	b.Discard()
	check("B discarded")
	c := hub.OpenStream("mh-b", codexadapter.StreamSource, codexadapter.MessageKey("turn-1", "msg_same"))
	c.Text(0, "  ")
	c.Close(true)
	check("B finished with whitespace")
	// A reply keeps what it showed itself while its text is unsure.
	a.Text(0, " **")
	if rows := srv.sessionLiveRows("mh-a", provider); len(rows) != 1 || rows[0].Body != "SESSION A SECRET WORDS" {
		t.Fatalf("A lost what it showed: %+v", rows)
	}
}

// A later turn's reply whose provider reused an earlier reply's id is its own
// reply: keyed by its turn, it streams in a row of its own and never over the
// earlier one, and goes when its own final row lands (REVIEW-c8bbeef0e #3,
// REVIEW-9553f5496 #2).
func TestCodexReplyReusingAFinishedReplysIDStreamsInItsOwnRow(t *testing.T) {
	srv := &Server{}
	hub := livetext.NewHub(t.TempDir())
	srv.SetLiveText(hub)
	const worker = "mh-codex-worker"
	first := []work.CodexConversationEvent{
		{ID: "u1", Kind: "user_message", Body: "one"},
		{ID: "codex-rollout-3", Kind: "assistant_message", Body: "first answer", StreamKey: work.CodexStreamKey("turn-1", "msg_same")},
		{ID: "u2", Kind: "user_message", Body: "two"},
	}
	done := hub.OpenStream(worker, codexadapter.StreamSource, codexadapter.MessageKey("turn-1", "msg_same"))
	done.Text(0, "first answer")
	done.Close(true)
	stream := hub.OpenStream(worker, codexadapter.StreamSource, codexadapter.MessageKey("turn-2", "msg_same"))
	stream.Text(0, "second ")
	rows := srv.sessionLiveRows(worker, first)
	if len(rows) != 1 || rows[0].Body != "second" || rows[0].StreamKey != work.CodexStreamKey("turn-2", "msg_same") || rows[0].StreamKey == first[1].StreamKey {
		t.Fatalf("live rows = %+v", rows)
	}
	stream.Text(0, "answer")
	stream.Close(true)
	final := append(append([]work.CodexConversationEvent(nil), first...), work.CodexConversationEvent{ID: "codex-rollout-9", Kind: "assistant_message", Body: "second answer", StreamKey: work.CodexStreamKey("turn-2", "msg_same")})
	if rows := srv.sessionLiveRows(worker, final); len(rows) != 0 {
		t.Fatalf("rows beside both final rows: %+v", rows)
	}
}

// A reply whose turn the read could not name (its final row has no key, only
// its item id) holds back the live text of that item: it may be that row.
// Another item streams as usual.
func TestCodexLiveTextOfAnUnplacedReplyIsHeldBack(t *testing.T) {
	srv := &Server{}
	hub := livetext.NewHub(t.TempDir())
	srv.SetLiveText(hub)
	const worker = "mh-codex-worker"
	read := []work.CodexConversationEvent{
		{ID: "u1", Kind: "user_message", Body: "go"},
		{ID: "codex-rollout-3", Kind: "assistant_message", Body: "Done.", CodexItemID: "msg_x"},
	}
	hub.OpenStream(worker, codexadapter.StreamSource, codexadapter.MessageKey("turn-9", "msg_x")).Text(0, "Done.")
	hub.OpenStream(worker, codexadapter.StreamSource, codexadapter.MessageKey("turn-9", "msg_y")).Text(0, "Other.")
	rows := srv.sessionLiveRows(worker, read)
	if len(rows) != 1 || rows[0].Body != "Other." {
		t.Fatalf("live rows = %+v", rows)
	}
}

// A long rollout is read from its last 4 MiB: once a big turn moves the read
// past a finished reply, its final row is no longer in the read, and the hub,
// which keeps an ended reply a minute, must not bring it back as a live row.
// An ended reply whose final row is still to come (it began after the read's
// first row) shows until it lands.
func TestCodexEndedReplyBehindTheReadDoesNotComeBack(t *testing.T) {
	srv := &Server{}
	hub := livetext.NewHub(t.TempDir())
	srv.SetLiveText(hub)
	now := time.Date(2026, 12, 14, 7, 0, 0, 0, time.UTC)
	hub.SetClock(func() time.Time { return now })
	const worker = "mh-codex-worker"
	at := func(d time.Duration) string { return now.Add(d).Format(time.RFC3339Nano) }
	old := hub.OpenStream(worker, codexadapter.StreamSource, codexadapter.MessageKey("turn-1", "msg_a"))
	old.Text(0, "first answer")
	old.Close(true)
	moved := []work.CodexConversationEvent{
		{ID: "codex-rollout-900", Timestamp: at(10 * time.Second), Kind: "user_message", Body: "pad"},
		{ID: "codex-rollout-950", Timestamp: at(12 * time.Second), Kind: "assistant_message", Body: "padded", StreamKey: work.CodexStreamKey("turn-3", "msg_p")},
	}
	now = now.Add(20 * time.Second)
	if rows := srv.sessionLiveRows(worker, moved); len(rows) != 0 {
		t.Fatalf("a reply behind the read came back: %+v", rows)
	}
	// An answered request and a Stop line keep their own times, from before
	// the read: they do not stand for the read's start.
	overlaid := append([]work.CodexConversationEvent{
		{ID: "prompt:old", Timestamp: at(-time.Hour), Kind: answeredConversationKind, Source: answeredConversationKind},
		{ID: "stopped:old", Timestamp: at(-time.Hour), Kind: "status", Source: stoppedCommandsSource},
	}, moved...)
	if rows := srv.sessionLiveRows(worker, overlaid); len(rows) != 0 {
		t.Fatalf("a reply behind the read came back beside older overlay rows: %+v", rows)
	}
	pending := hub.OpenStream(worker, codexadapter.StreamSource, codexadapter.MessageKey("turn-4", "msg_b"))
	pending.Text(0, "next answer")
	pending.Close(true)
	rows := srv.sessionLiveRows(worker, moved)
	if len(rows) != 1 || rows[0].Body != "next answer" {
		t.Fatalf("an ended reply whose final is still to come: %+v", rows)
	}
}
