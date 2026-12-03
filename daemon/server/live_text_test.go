package server

import (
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
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, livetext.FlagFile), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		rig.hub = livetext.NewHub(dir)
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
		at := func(_ *liveRig, s int) string { return start.Add(time.Duration(s) * time.Second).Format(time.RFC3339Nano) }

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
	if len(rows) != 1 || rows[0].ID != "live:msg_main:1" || rows[0].Body != "Here is what changed." {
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
}
