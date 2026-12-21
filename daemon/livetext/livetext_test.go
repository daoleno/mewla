package livetext

import (
	"fmt"
	"math/rand"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Text shows as it comes, word by word (owner 12-04: 「不是打字机的那种流畅的流式输出效果，而是一段一段的」),
// held back only where it would change shape once the next characters come.
func TestShownGrowsByTheWordHoldingOnlyWhatWouldChangeShape(t *testing.T) {
	cases := []struct {
		name, text, want string
	}{
		{"unfinished word", "The bicycle began with a mach", "The bicycle began with a mach"},
		{"CJK", "自行车最早出现在德国。它没有踏", "自行车最早出现在德国。它没有踏"},
		{"open strong shows (drawn as if closed)", "This is **very. imp", "This is **very. imp"},
		{"strong not started", "This is **", "This is"},
		{"code span not started", "Run `", "Run"},
		{"link not started", "See [", "See"},
		{"open code fence shows", "Here:\n\n```go\nfunc main() {", "Here:\n\n```go\nfunc main() {"},
		{"fence line not whole", "Here:\n\n```g", "Here:"},
		{"mermaid even closed", "Flow:\n\n```mermaid\ngraph TD\n```\n\nDone.\n", "Flow:"},
		{"table still writing shows", "Compare:\n\n| A | B |\n|---|---|\n| 1 | 2", "Compare:\n\n| A | B |\n|---|---|\n| 1 | 2"},
		{"table separator being written holds the header too", "Compare:\n\n| A | B |\n|--", "Compare:"},
		{"table header alone", "Compare:\n\n| A | B |", "Compare:"},
		{"table header line ended", "Compare:\n\n| A | B |\n", "Compare:"},
		{"delimiter row without its line break", "Compare:\n\n| A | B |\n| --- | --- |", "Compare:"},
		{"delimiter row whole", "Compare:\n\n| A | B |\n| --- | --- |\n", "Compare:\n\n| A | B |\n| --- | --- |"},
		{"delimiter row with too few cells", "Compare:\n\n| A | B |\n| --- |\n", "Compare:"},
		{"a line of pipes that is no table, ended by a paragraph", "Compare:\n\n| not a table\nAfter", "Compare:\n\n| not a table\nAfter"},
		{"pipes inside a code fence show as they come", "```\n| a | b |", "```\n| a | b |"},
		{"lone dash under a paragraph (a setext heading)", "Intro:\n-", "Intro:"},
		{"list item started", "Intro:\n- a", "Intro:\n- a"},
		{"number alone", "Steps:\n12.", "Steps:"},
		{"heading marker alone", "Text\n\n##", "Text"},
		{"heading in progress", "## Inst", "## Inst"},
	}
	for _, c := range cases {
		if got := Shown(c.text, false); got != c.want {
			t.Errorf("%s: Shown(%q) = %q, want %q", c.name, c.text, got, c.want)
		}
	}
	if got := Shown("Done. Half\n-", true); got != "Done. Half\n-" {
		t.Errorf("a finished reply shows whole, got %q", got)
	}
}

// Whatever the text and wherever it is cut, Shown is a prefix of it, and
// grows only by more text arriving: what showed never goes.
func TestShownIsAGrowingPrefix(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	pieces := []string{"Hello", " world", ".", " ", "\n", "\n\n", "**", "`", "| a |", "|---|", "```", "```go", "```mermaid", "。", "中文", "[x](y)", "- ", "-", "1. ", "#", "e.g.", "3.14", "=", "~~"}
	for round := 0; round < 3000; round++ {
		var b strings.Builder
		for n := rng.Intn(40); n > 0; n-- {
			b.WriteString(pieces[rng.Intn(len(pieces))])
		}
		text := b.String()
		previous := ""
		for cut := 0; cut <= len(text); cut++ {
			got := Shown(text[:cut], false)
			if !strings.HasPrefix(text, got) {
				t.Fatalf("Shown(%q) = %q is not a prefix", text[:cut], got)
			}
			if !strings.HasPrefix(got, previous) {
				t.Fatalf("Shown(%q) = %q took back %q", text[:cut], got, previous)
			}
			previous = got
		}
	}
}

func sse(events ...string) string {
	var b strings.Builder
	for _, e := range events {
		fmt.Fprintf(&b, "event: x\ndata: %s\n\n", e)
	}
	return b.String()
}

func newTestHub(t *testing.T, on bool) (*Hub, *time.Time) {
	t.Helper()
	dir := t.TempDir()
	if !on {
		if err := os.WriteFile(filepath.Join(dir, FlagFile), []byte("off\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	h := NewHub(dir)
	h.SetHost(func() string { return "mh-1" })
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	h.now = func() time.Time { return now }
	return h, &now
}

const mainRequest = `{"stream":true,"tools":[{"name":"Bash"}],"system":[{"type":"text","text":"x-anthropic-billing-header: cc_version=2.1.335; cc_entrypoint=cli;"}],"messages":[{"role":"user","content":[{"type":"text","text":"<system-reminder>r</system-reminder>"},{"type":"text","text":"Write about bicycles"}]}]}`

func TestOpenReplyReadsOnlyMainThreadCandidates(t *testing.T) {
	off, _ := newTestHub(t, false)
	if off.OpenReply("mh-1", http.Header{}, []byte(mainRequest)) != nil {
		t.Fatal("off: a reply was read")
	}
	h, _ := newTestHub(t, true)
	agent := http.Header{}
	agent.Set("X-Claude-Code-Agent-Id", "a9b63726d73bf0ec8")
	cases := map[string]struct {
		header http.Header
		body   string
	}{
		"subagent header":  {agent, mainRequest},
		"subagent billing": {http.Header{}, strings.Replace(mainRequest, "cc_entrypoint=cli;", "cc_entrypoint=cli; cc_is_subagent=true;", 1)},
		"title call":       {http.Header{}, `{"stream":true,"messages":[{"role":"user","content":"Write about bicycles"}]}`},
		"not streamed":     {http.Header{}, strings.Replace(mainRequest, `"stream":true`, `"stream":false`, 1)},
		"no session":       {http.Header{}, mainRequest},
		"a Worker":         {http.Header{}, mainRequest},
	}
	for name, c := range cases {
		session := "mh-1"
		switch name {
		case "no session":
			session = ""
		case "a Worker":
			session = "mh-worker"
		}
		if h.OpenReply(session, c.header, []byte(c.body)) != nil {
			t.Errorf("%s: read", name)
		}
	}
	w := h.OpenReply("mh-1", http.Header{}, []byte(mainRequest))
	if w == nil {
		t.Fatal("main thread request not read")
	}
	hostless := NewHub(filepath.Dir(h.flagPath))
	if hostless.OpenReply("mh-1", http.Header{}, []byte(mainRequest)) != nil {
		t.Fatal("a hub with no Brain host read a reply")
	}
	// While cards are on (SetWorkers), a Worker's main-thread reply is read as well, and only its main thread's.
	cards := false
	h.SetWorkers(func(string) bool { return cards })
	if h.OpenReply("mh-worker", http.Header{}, []byte(mainRequest)) != nil {
		t.Fatal("a Worker's reply was read with cards off")
	}
	cards = true
	if h.OpenReply("mh-worker", agent, []byte(mainRequest)) != nil {
		t.Fatal("a Worker's subagent was read")
	}
	if h.OpenReply("mh-worker", http.Header{}, []byte(mainRequest)) == nil || len(h.Replies("mh-worker")) != 1 {
		t.Fatal("a Worker's main thread was not read with cards on")
	}
	replies := h.Replies("mh-1")
	if len(replies) != 1 || len(replies[0].LastUser.TextSHA256) != 2 || replies[0].LastUser.TextSHA256[1] != digest("Write about bicycles") {
		t.Fatalf("last user = %+v", replies)
	}
}

func TestReplyTextHeldBackThenFrozenAtTheCut(t *testing.T) {
	h, now := newTestHub(t, true)
	w := h.OpenReply("mh-1", http.Header{}, []byte(mainRequest))
	stream := sse(
		`{"type":"message_start","message":{"id":"msg_1"}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"thinking"}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"hmm"}}`,
		`{"type":"content_block_start","index":1,"content_block":{"type":"text"}}`,
		`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"First sentence. Sec"}}`,
	)
	// Split anywhere: the events are read the same.
	for i := 0; i < len(stream); i += 7 {
		end := min(i+7, len(stream))
		_, _ = w.Write([]byte(stream[i:end]))
	}
	r := h.Replies("mh-1")[0]
	if r.MessageID != "msg_1" || len(r.Blocks) != 1 || r.Blocks[0].Ordinal != 1 {
		t.Fatalf("reply = %+v", r)
	}
	if r.Blocks[0].Text != "" {
		t.Fatalf("text shown before it is %s old: %q", HoldBack, r.Blocks[0].Text)
	}
	*now = now.Add(HoldBack)
	if got := h.Replies("mh-1")[0].Blocks[0].Text; got != "First sentence. Sec" {
		t.Fatalf("shown = %q", got)
	}
	_, _ = w.Write([]byte(sse(`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"ond sentence. Third"}}`)))
	// Esc: the reply is cut off right away; what came in the last
	// HoldBack never shows.
	_ = w.Close()
	*now = now.Add(time.Hour / 120)
	r = h.Replies("mh-1")[0]
	if got := r.Blocks[0].Text; got != "First sentence. Sec" || !r.Ended || r.Complete {
		t.Fatalf("after the cut shown = %q ended=%v complete=%v", got, r.Ended, r.Complete)
	}
	*now = now.Add(keep + time.Second)
	if h.Replies("mh-1") != nil {
		t.Fatal("an ended reply outlived keep")
	}
}

func TestCompleteReplyShowsWhole(t *testing.T) {
	h, _ := newTestHub(t, true)
	w := h.OpenReply("mh-1", http.Header{}, []byte(mainRequest))
	_, _ = w.Write([]byte(sse(
		`{"type":"message_start","message":{"id":"msg_2"}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text"}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"| a |\n|---|\n| 1 |"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use"}}`,
		`{"type":"content_block_start","index":2,"content_block":{"type":"text"}}`,
		`{"type":"content_block_delta","index":2,"delta":{"type":"text_delta","text":"Done"}}`,
		`{"type":"message_stop"}`,
	)))
	_ = w.Close()
	r := h.Replies("mh-1")[0]
	if !r.Complete || len(r.Blocks) != 2 || r.Blocks[0].Text != "| a |\n|---|\n| 1 |" || r.Blocks[1].Ordinal != 2 || r.Blocks[1].Text != "Done" {
		t.Fatalf("reply = %+v", r)
	}
}

func TestFlagIsReadWithoutRestart(t *testing.T) {
	h, now := newTestHub(t, true)
	if !h.Enabled() {
		t.Fatal("off without a flag file: live text is on by default")
	}
	if err := os.WriteFile(h.flagPath, []byte("off\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(2 * time.Second)
	if h.Enabled() {
		t.Fatal("off flag not seen")
	}
	if err := os.WriteFile(h.flagPath, []byte("on\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(2 * time.Second)
	if !h.Enabled() {
		t.Fatal("on flag not seen")
	}
	if NewHub("").Enabled() {
		t.Fatal("a hub with no state directory is on")
	}
	var nilHub *Hub
	if nilHub.Enabled() || nilHub.OpenReply("mh-1", http.Header{}, []byte(mainRequest)) != nil || nilHub.Replies("mh-1") != nil {
		t.Fatal("a nil hub did something")
	}
}

// A compaction request (Claude Code 2.1.337's instructions appended after the
// latest tool results) is read only for when it runs: its summary text is
// never kept. A turn is not taken for one.
func TestCompactionKeepsNoText(t *testing.T) {
	h, _ := newTestHub(t, true)
	compaction := `{"stream":true,"tools":[{"name":"Bash"}],"messages":[{"role":"user","content":[{"tool_use_id":"toolu_1","type":"tool_result","content":"done"},{"type":"text","text":"CRITICAL: Respond with TEXT ONLY. Do NOT call any tools.\n\nYour task is to create a detailed summary of the conversation so far, paying close attention to the user's explicit requests and your previous actions."}]}]}`
	w := h.OpenReply("mh-1", http.Header{}, []byte(compaction))
	_, _ = w.Write([]byte(sse(
		`{"type":"message_start","message":{"id":"msg_c"}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text"}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"<analysis>summary"}}`,
	)))
	r := h.Replies("mh-1")[0]
	if !r.Compaction || len(r.Blocks) != 0 || r.Ended {
		t.Fatalf("compaction = %+v", r)
	}
	turn := h.OpenReply("mh-1", http.Header{}, []byte(mainRequest))
	_ = turn.Close()
	if replies := h.Replies("mh-1"); replies[1].Compaction {
		t.Fatalf("a turn taken for a compaction: %+v", replies[1])
	}
}

// Claude Code ends some requests with its own system messages after the user
// message (seen after a compaction): the user message is still the last one.
func TestTrailingSystemMessagesAreNotTheLastMessage(t *testing.T) {
	h, _ := newTestHub(t, true)
	turn := strings.Replace(mainRequest, `]}]}`, `]},{"role":"system","content":[{"type":"text","text":"The following deferred tools are now available"}]}]}`, 1)
	if h.OpenReply("mh-1", http.Header{}, []byte(turn)) == nil {
		t.Fatal("a turn ending in a system message not read")
	}
	if r := h.Replies("mh-1"); len(r) != 1 || len(r[0].LastUser.TextSHA256) != 2 || r[0].LastUser.TextSHA256[1] != digest("Write about bicycles") {
		t.Fatalf("last user = %+v", r)
	}
	onlySystem := `{"stream":true,"tools":[{"name":"Bash"}],"messages":[{"role":"system","content":[{"type":"text","text":"x"}]}]}`
	if h.OpenReply("mh-1", http.Header{}, []byte(onlySystem)) != nil {
		t.Fatal("a request with no user message read")
	}
}

func TestStreamedReplyIsTheSessionsOwnAndShowsAllAtOnce(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	hub := NewHub(t.TempDir())
	hub.SetClock(func() time.Time { return now })
	// The hub names no host: any Session's agent may report its replies.
	s := hub.OpenStream("worker-1", "pi", "pi:100")
	if s == nil {
		t.Fatal("no stream with live text on")
	}
	s.Text(0, "")
	s.Text(0, "Hello **wor")
	replies := hub.Replies("worker-1")
	if len(replies) != 1 {
		t.Fatalf("replies = %+v", replies)
	}
	r := replies[0]
	if !r.Trusted || r.Source != "pi" || r.MessageID != "pi:100" || r.Ended || len(r.Blocks) != 1 {
		t.Fatalf("reply = %+v", r)
	}
	// No hold-back: the text came from the agent, not a wire an Esc may cut.
	if r.Blocks[0].Text != "Hello **wor" || r.Blocks[0].Ordinal != 1 {
		t.Fatalf("block = %+v", r.Blocks[0])
	}
	s.Text(3, "Second.")
	s.Close(true)
	s.Text(0, "late")
	r = hub.Replies("worker-1")[0]
	if !r.Ended || !r.Complete || len(r.Blocks) != 2 || r.Blocks[0].Text != "Hello **wor" || r.Blocks[1].Ordinal != 2 || r.Blocks[1].Text != "Second." {
		t.Fatalf("closed reply = %+v", r)
	}
	if hub.Replies("worker-2") != nil {
		t.Fatal("another Session sees the reply")
	}
	// Ended replies go a minute after, with nobody reading, as new ones open.
	now = now.Add(2 * time.Minute)
	hub.OpenStream("worker-2", "pi", "pi:200")
	hub.mu.Lock()
	_, held := hub.sessions["worker-1"]
	hub.mu.Unlock()
	if held {
		t.Fatal("an ended reply outlived its minute")
	}
}

func TestStreamCutOffKeepsWhatCameAndOffMeansNone(t *testing.T) {
	hub := NewHub(t.TempDir())
	s := hub.OpenStream("w", "pi", "pi:1")
	s.Text(0, "Half a thou")
	s.Close(false)
	r := hub.Replies("w")[0]
	if !r.Ended || r.Complete || r.Blocks[0].Text != "Half a thou" {
		t.Fatalf("cut-off reply = %+v", r)
	}
	off := t.TempDir()
	if err := os.WriteFile(filepath.Join(off, FlagFile), []byte("off\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if NewHub(off).OpenStream("w", "pi", "pi:1") != nil {
		t.Fatal("a stream opened with the flag off")
	}
	var none *Hub
	none.OpenStream("w", "pi", "pi:1").Text(0, "x") // nil is safe all the way
}

// A discarded reply goes at once, its row with it, and nothing more is read
// into it; the Session's other replies stay.
func TestStreamDiscardDropsTheReplyAtOnce(t *testing.T) {
	hub := NewHub(t.TempDir())
	kept := hub.OpenStream("mh-codex", "codex", "codex:msg_0")
	kept.Text(0, "kept")
	kept.Close(true)
	cut := hub.OpenStream("mh-codex", "codex", "codex:msg_1")
	cut.Text(0, "cut off")
	before := hub.Version()
	cut.Discard()
	if hub.Version() == before {
		t.Fatal("a discard did not move the version")
	}
	cut.Text(0, " more")
	replies := hub.Replies("mh-codex")
	if len(replies) != 1 || replies[0].MessageID != "codex:msg_0" {
		t.Fatalf("replies = %+v", replies)
	}
	kept.Discard()
	if replies := hub.Replies("mh-codex"); len(replies) != 0 {
		t.Fatalf("replies = %+v", replies)
	}
	var none *Stream
	none.Discard()
}
