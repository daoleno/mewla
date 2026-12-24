package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/attachment"
	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/computers"
	"github.com/daoleno/mewla/daemon/sharedthread"
	"github.com/daoleno/mewla/daemon/terminal"
	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/daoleno/mewla/daemon/work"
)

const (
	testRemoteID = "rw-0123456789abcdef01"
	testLentID   = "mh-0123456789abcdef01234567"
)

// lossyLink carries calls to the running computer's handlers and loses some:
// the request on its way there, or the answer on its way back.
type lossyLink struct {
	mu   sync.Mutex
	r    *rand.Rand
	lose int // of 100
	down bool
}

func (l *lossyLink) call(ctx context.Context, serve func(context.Context, computers.LentCall) (any, error), args, reply any) error {
	fate := func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		return l.down || l.r.Intn(100) < l.lose
	}
	offline := &computers.OfflineError{Name: "Mini", Sent: true}
	if fate() {
		return offline
	}
	raw, _ := json.Marshal(args)
	got, err := serve(ctx, computers.LentCall{Peer: computers.Peer{Key: "in:owner"}, Session: testLentID, ID: testRemoteID, Args: raw})
	if fate() {
		return offline
	}
	if err != nil || reply == nil || got == nil {
		return err
	}
	raw, _ = json.Marshal(got)
	return json.Unmarshal(raw, reply)
}

func (l *lossyLink) set(lose int, down bool) {
	l.mu.Lock()
	l.lose, l.down = lose, down
	l.mu.Unlock()
}

func within(t *testing.T, what string, limit time.Duration, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(limit); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("not within %s: %s", limit, what)
		}
	}
}

// The owner's copy follows a thread over a link that loses a third of what
// crosses it, keeps what it holds while the other computer is away, reads it
// from disk after a restart, and goes on from there.
func TestAWorkersThreadIsFollowedOverABadLink(t *testing.T) {
	var mu sync.Mutex
	conversation := work.CodexConversation{Available: true, Source: "claude_transcript", SessionID: "s", Path: "/there/s.jsonl"}
	say := func(id, body string) {
		mu.Lock()
		defer mu.Unlock()
		events := append([]work.CodexConversationEvent(nil), conversation.Events...)
		if n := len(events); n > 0 && events[n-1].ID == id {
			events[n-1].Body = body
		} else {
			events = append(events, work.CodexConversationEvent{ID: id, Seq: n + 1, Kind: "assistant_message", Role: "assistant", Body: body})
		}
		conversation.Events = events
	}
	there := &Server{watcher: watcher.New(time.Second), providerConversationLoader: func(*work.ProviderConversationReader, string) (work.CodexConversation, error) {
		mu.Lock()
		defer mu.Unlock()
		return conversation, nil
	}}
	link := &lossyLink{r: rand.New(rand.NewSource(1)), lose: 30}
	// The Session is not in this watcher; its thread is read by identity.
	serve := func(ctx context.Context, call computers.LentCall) (any, error) {
		var in lentThreadArgs
		_ = json.Unmarshal(call.Args, &in)
		thread := there.lentThreads.of(call.Session, time.Now())
		for end := time.Now().Add(time.Duration(in.WaitMS) * time.Millisecond); ; time.Sleep(5 * time.Millisecond) {
			mu.Lock()
			now := conversation
			mu.Unlock()
			thread.log.Update(now)
			if thread.log.Behind(in.Request) || time.Now().After(end) || ctx.Err() != nil {
				return thread.log.Answer(in.Request), nil
			}
		}
	}
	dir := filepath.Join(t.TempDir(), "threads")
	open := func() *remoteThreads {
		return newRemoteThreads(dir, func(ctx context.Context, _ string, args lentThreadArgs, reply *sharedthread.Reply) error {
			return link.call(ctx, serve, args, reply)
		})
	}
	shows := func(thread *remoteThread, want string) func() bool {
		return func() bool {
			got, _ := thread.now()
			var lines []string
			for _, event := range got.Events {
				lines = append(lines, event.Body)
			}
			return strings.Join(lines, "|") == want
		}
	}

	say("a", "你好")
	thread := open().of(testRemoteID)
	release := thread.read()
	within(t, "the first row", 10*time.Second, shows(thread, "你好"))
	for _, body := range []string{"我", "我在", "我在看", "我在看这个文件"} {
		say("b", body)
		time.Sleep(10 * time.Millisecond)
	}
	within(t, "the row as written", 10*time.Second, shows(thread, "你好|我在看这个文件"))

	link.set(0, true) // away
	say("c", "写于断线时")
	time.Sleep(50 * time.Millisecond)
	if !shows(thread, "你好|我在看这个文件")() {
		t.Fatal("what was held did not stay while the computer was away")
	}
	thread.mu.Lock()
	thread.saveLocked()
	thread.mu.Unlock()
	again := open().of(testRemoteID) // this daemon restarted meanwhile
	if !again.heard() || !shows(again, "你好|我在看这个文件")() {
		t.Fatal("the thread was not there at once after a restart")
	}
	if info, err := os.Stat(filepath.Join(dir, testRemoteID+".json")); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the kept thread: %v %v", info, err)
	}
	defer again.read()()
	link.set(30, false)
	within(t, "what was missed", 20*time.Second, shows(again, "你好|我在看这个文件|写于断线时"))
	release()
}

// flowing is a terminal whose output and input a test holds.
type flowing struct {
	events chan terminal.Event
	mu     sync.Mutex
	typed  strings.Builder
	size   terminal.Size
	once   sync.Once
}

func (f *flowing) Name() string { return "test" }
func (f *flowing) Open(_ string, opts terminal.OpenOptions) (terminal.Session, error) {
	f.size = terminal.Size{Cols: opts.Cols, Rows: opts.Rows}
	return f, nil
}
func (f *flowing) ID() string                    { return "v" }
func (f *flowing) Start(context.Context) error   { return nil }
func (f *flowing) Events() <-chan terminal.Event { return f.events }
func (f *flowing) Write(data string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.typed.WriteString(data)
	return nil
}
func (f *flowing) Resize(cols, rows int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.size = terminal.Size{Cols: cols, Rows: rows}
	return nil
}
func (f *flowing) Size() terminal.Size { f.mu.Lock(); defer f.mu.Unlock(); return f.size }
func (f *flowing) Close() error        { f.once.Do(func() { close(f.events) }); return nil }
func (f *flowing) HistoryFrom(terminal.HistoryCursor) (terminal.HistoryDelta, error) {
	var lines []string
	r := rand.New(rand.NewSource(3))
	for i := 0; i < 20000; i++ { // does not pack below one part
		lines = append(lines, fmt.Sprintf("%d %x", i, r.Int63()))
	}
	return terminal.HistoryDelta{PaneID: "p", Lines: lines, Next: uint64(len(lines))}, nil
}

// The terminal of a Worker elsewhere draws every byte once and in order,
// however many requests and answers the link loses.
func TestAWorkersTerminalOverABadLink(t *testing.T) {
	pane := &flowing{events: make(chan terminal.Event)}
	there := &Server{lentTerminalBackend: pane, terminalTarget: func(string) (watcher.TerminalTarget, error) { return watcher.TerminalTarget{}, nil }}
	link := &lossyLink{r: rand.New(rand.NewSource(2)), lose: 30}
	backend := &remoteTerminalBackend{live: func(string) remoteTerminalCaller {
		return func(ctx context.Context, method string, args, reply any) error {
			if method == computers.MethodTerminalRead {
				return link.call(ctx, there.serveLentTerminalRead, args, reply)
			}
			if args.(lentTerminalArgs).Op == "open" {
				// Losing the answer to an open would leave a second view on the
				// one test pane.
				raw, _ := json.Marshal(args)
				got, err := there.serveLentTerminal(ctx, computers.LentCall{Peer: computers.Peer{Key: "in:owner"}, Session: testLentID, ID: testRemoteID, Args: raw})
				if err == nil {
					*reply.(*lentTerminalReply) = got.(lentTerminalReply)
				}
				return err
			}
			return link.call(ctx, there.serveLentTerminal, args, reply)
		}
	}}
	view, err := backend.Open(testRemoteID, terminal.OpenOptions{Cols: 48, Rows: 30})
	if err != nil {
		t.Fatal(err)
	}
	if err := view.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	var want strings.Builder
	go func() {
		for i := 0; i < 400; i++ {
			text := fmt.Sprintf("第%d行\r\n", i)
			if i == 200 {
				text = strings.Repeat("字", lentTerminalPiece) // cut into pieces
			}
			want.WriteString(text)
			pane.events <- terminal.Event{Type: terminal.EventOutput, Data: text}
		}
		pane.events <- terminal.Event{Type: terminal.EventExit}
	}()
	var got strings.Builder
	limit := time.After(50 * time.Second)
	for done := false; !done; {
		select {
		case event := <-view.Events():
			switch event.Type {
			case terminal.EventOutput:
				got.WriteString(event.Data)
			case terminal.EventExit:
				done = true
			}
		case <-limit:
			t.Fatalf("only %d of %d bytes came", got.Len(), want.Len())
		}
		if done {
			break
		}
	}
	if got.String() != want.String() {
		t.Fatalf("%d bytes drawn, %d said", got.Len(), want.Len())
	}
}

// It types every key once and in order, those typed just before leaving too;
// its size and its history are the real ones.
func TestAWorkersTerminalTakesEveryKeyOnceAndItsHistory(t *testing.T) {
	pane := &flowing{events: make(chan terminal.Event)}
	there := &Server{lentTerminalBackend: pane, terminalTarget: func(string) (watcher.TerminalTarget, error) { return watcher.TerminalTarget{}, nil }}
	link := &lossyLink{r: rand.New(rand.NewSource(4)), lose: 0}
	backend := &remoteTerminalBackend{live: func(string) remoteTerminalCaller {
		return func(ctx context.Context, method string, args, reply any) error {
			if method == computers.MethodTerminalRead {
				return link.call(ctx, there.serveLentTerminalRead, args, reply)
			}
			var into any
			if out, ok := reply.(*lentTerminalReply); ok && out != nil {
				into = out
			}
			return link.call(ctx, there.serveLentTerminal, args, into)
		}
	}}
	view, _ := backend.Open(testRemoteID, terminal.OpenOptions{Cols: 48, Rows: 30})
	if err := view.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	live := view.(*liveRemoteTerminal)
	within(t, "open", 5*time.Second, func() bool { live.mu.Lock(); defer live.mu.Unlock(); return live.view != "" })
	go func() {
		for range view.Events() {
		}
	}()
	link.set(30, false)
	var typed strings.Builder
	for i := 0; i < 60; i++ {
		key := string(rune('一' + i))
		for view.Write(key) != nil {
			time.Sleep(5 * time.Millisecond)
		}
		typed.WriteString(key)
	}
	_ = view.Resize(52, 31)
	there0 := func() string { pane.mu.Lock(); defer pane.mu.Unlock(); return pane.typed.String() }
	within(t, "every key", 30*time.Second, func() bool { return there0() == typed.String() })
	within(t, "the size", 30*time.Second, func() bool { return pane.Size() == terminal.Size{Cols: 52, Rows: 31} })
	link.set(0, false)
	history, err := live.HistoryFrom(terminal.HistoryCursor{})
	if err != nil || len(history.Lines) != 20000 || !strings.HasPrefix(history.Lines[19999], "19999 ") {
		t.Fatalf("history: %d rows, %v", len(history.Lines), err)
	}

	// Another computer that learned the view's name has no view.
	raw, _ := json.Marshal(lentTerminalArgs{Op: "type", View: live.view, Seq: 999, Data: "x"})
	_, err = there.serveLentTerminal(context.Background(), computers.LentCall{Peer: computers.Peer{Key: "in:other"}, Session: testLentID, ID: testRemoteID, Args: raw})
	if computers.ErrorCode(err) != codeNoView {
		t.Fatalf("another computer typed into it: %v", err)
	}
	link.set(30, false)
	_ = view.Write("最后")
	typed.WriteString("最后")
	_ = view.Close()
	within(t, "what was typed on leaving", 10*time.Second, func() bool { return there0() == typed.String() })
	link.set(0, false)
	within(t, "closed there", 5*time.Second, func() bool {
		there.lentTerminals.mu.Lock()
		defer there.lentTerminals.mu.Unlock()
		return len(there.lentTerminals.views) == 0
	})
}

// A file sent again, or in pieces that were lost, is the same file under the
// same path, and one that arrived damaged is refused.
func TestAFileForALentSessionArrivesOnce(t *testing.T) {
	manager, err := auth.NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	there := &Server{auth: manager, uploadStore: &attachment.Store{Dir: filepath.Join(manager.StorageDir(), "uploads")}}
	data := []byte(strings.Repeat("picture", 1000))
	sum := sha256.Sum256(data)
	put := func(args lentFileArgs) (lentFileReply, error) {
		raw, _ := json.Marshal(args)
		got, err := there.serveLentAttach(context.Background(), computers.LentCall{Session: testLentID, Args: raw})
		if err != nil {
			return lentFileReply{}, err
		}
		return got.(lentFileReply), nil
	}
	args := lentFileArgs{Name: "../../etc/照片.png", Hash: hex.EncodeToString(sum[:]), Size: int64(len(data))}
	var paths []string
	for round := 0; round < 2; round++ {
		reply, err := put(args)
		for err == nil && reply.Path == "" {
			next := args
			next.Offset, next.Data = reply.Have, data[reply.Have:min(int(reply.Have)+1500, len(data))]
			_, _ = put(next) // its answer is lost, and it is sent again
			reply, err = put(next)
		}
		if err != nil {
			t.Fatal(err)
		}
		paths = append(paths, reply.Path)
	}
	stored, err := os.ReadFile(paths[0])
	if err != nil || string(stored) != string(data) || paths[0] != paths[1] || filepath.Dir(paths[0]) != there.uploadStore.Dir {
		t.Fatalf("stored %d bytes at %v, %v", len(stored), paths, err)
	}
	args.Hash = strings.Repeat("ab", 32)
	args.Data = data
	if _, err := put(args); err == nil {
		t.Fatal("a file that is not what its hash says was kept")
	}
}

// What was typed for a Worker while its link is cut: a piece that is given up
// takes with it what was typed behind it, or half a line would be typed later
// (#175's review: "FIRST SECOND THIRD" arrived as "IRST SECOND THIRD"). Once
// the view answers, typing goes on, and the person was told.
func TestWhatFollowsAPieceGivenUpIsNotTyped(t *testing.T) {
	pane := &flowing{events: make(chan terminal.Event)}
	there := &Server{lentTerminalBackend: pane, terminalTarget: func(string) (watcher.TerminalTarget, error) { return watcher.TerminalTarget{}, nil }}
	link := &lossyLink{r: rand.New(rand.NewSource(5))}
	asked := make(chan string, 100)
	backend := &remoteTerminalBackend{live: func(string) remoteTerminalCaller {
		return func(ctx context.Context, method string, args, reply any) error {
			if method == computers.MethodTerminalRead {
				return link.call(ctx, there.serveLentTerminalRead, args, reply)
			}
			if in := args.(lentTerminalArgs); in.Op == "type" {
				asked <- in.Data
			}
			var into any
			if out, ok := reply.(*lentTerminalReply); ok && out != nil {
				into = out
			}
			return link.call(ctx, there.serveLentTerminal, args, into)
		}
	}}
	view, _ := backend.Open(testRemoteID, terminal.OpenOptions{Cols: 48, Rows: 30})
	live := view.(*liveRemoteTerminal)
	live.asks = 900 * time.Millisecond
	if err := view.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer view.Close()
	within(t, "open", 5*time.Second, func() bool { live.mu.Lock(); defer live.mu.Unlock(); return live.view != "" })
	var said sync.Map
	go func() {
		for event := range view.Events() {
			if event.Err != nil {
				said.Store(event.Err.Error(), true)
			}
		}
	}()

	// The read under way does not notice the cut: only typing does.
	link.set(0, true)
	if err := view.Write("echo do not run this: "); err != nil {
		t.Fatal(err)
	}
	if got := <-asked; got != "echo do not run this: " {
		t.Fatalf("asked %q", got)
	}
	if err := view.Write("rm -r build\r"); err != nil {
		t.Fatal(err)
	}
	within(t, "given up", 10*time.Second, func() bool { live.mu.Lock(); defer live.mu.Unlock(); return len(live.typed) == 0 && live.away })
	if view.Write("more of the line\r") == nil {
		t.Fatal("typing went on behind the hole")
	}
	link.set(0, false)
	pane.events <- terminal.Event{Type: terminal.EventOutput, Data: "$ "} // ends the read under way
	within(t, "the pause after the refused key", 10*time.Second, func() bool { live.mu.Lock(); defer live.mu.Unlock(); return !live.away && !live.broken })
	if err := view.Write("ls\r"); err != nil {
		t.Fatal(err)
	}
	typed := func() string { pane.mu.Lock(); defer pane.mu.Unlock(); return pane.typed.String() }
	within(t, "what is typed after it", 10*time.Second, func() bool { return strings.HasSuffix(typed(), "ls\r") })
	if typed() != "ls\r" {
		t.Fatalf("typed %q", typed())
	}
	within(t, "the person is told", 10*time.Second, func() bool {
		_, ok := said.Load("What you typed last may not have arrived. Check what is there before typing on.")
		return ok
	})
}

// A Session its owner lost closes the terminal views held for it, and only
// those.
func TestALostSessionClosesItsViews(t *testing.T) {
	there := &Server{terminalTarget: func(string) (watcher.TerminalTarget, error) { return watcher.TerminalTarget{}, nil }}
	open := func(session string) *flowing {
		pane := &flowing{events: make(chan terminal.Event)}
		there.lentTerminalBackend = pane
		raw, _ := json.Marshal(lentTerminalArgs{Op: "open", Cols: 80, Rows: 24})
		if _, err := there.serveLentTerminal(context.Background(), computers.LentCall{Peer: computers.Peer{Key: "in:owner"}, Session: session, ID: testRemoteID, Args: raw}); err != nil {
			t.Fatal(err)
		}
		return pane
	}
	lost, kept := open(testLentID), open("mh-other")
	defer kept.Close()
	there.lentTerminals.closeSession(testLentID)
	if _, on := <-lost.events; on {
		t.Fatal("the lost Session's view stays open")
	}
	if len(there.lentTerminals.views) != 1 {
		t.Fatalf("%d views left, want the other Session's", len(there.lentTerminals.views))
	}
}

// Typing while the view comes back: once a key was refused, so are the ones
// right behind it, or a word arrives without its beginning ("AFTER" came as
// "TER"). After a pause it is taken again, and the person is told.
func TestTypingGoesOnAfterAPauseOnly(t *testing.T) {
	live := newLiveRemoteTerminal("v", testRemoteID, terminal.Size{Cols: 48, Rows: 30}, nil)
	var cancel context.CancelFunc
	live.ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	live.away = true
	if live.Write("A") == nil {
		t.Fatal("typed while away")
	}
	live.mu.Lock() // the view answers, as well() in follow
	live.pauseLocked()
	live.away = false
	live.mu.Unlock()
	for i, key := range "FTER" {
		if live.Write(string(key)) == nil {
			t.Fatalf("%q was taken right behind a refused key", key)
		}
		if i < 3 {
			time.Sleep(remoteTypingPause * 2 / 5) // together longer than the pause
		}
	}
	if err := live.WriteScroll("\x1b[<64;1;1M"); err != nil {
		t.Fatalf("a scroll waits for no pause: %v", err)
	}
	select {
	case line := <-live.notes:
		if !strings.HasPrefix(line, "Connected again.") {
			t.Fatalf("told %q", line)
		}
	case <-time.After(5 * remoteTypingPause):
		t.Fatal("not told that it is back")
	}
	if err := live.Write("ls"); err != nil {
		t.Fatalf("after the pause: %v", err)
	}
}
