package server

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/terminal"
)

type fakePane struct {
	mu     sync.Mutex
	screen string
	sent   []string
}

func (p *fakePane) CapturePaneContent(string) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.screen, nil
}
func (p *fakePane) SendInput(_, text string) error { p.note("input:" + text); return nil }
func (p *fakePane) SendKey(_, key string) error    { p.note("key:" + key); return nil }
func (p *fakePane) note(s string)                  { p.mu.Lock(); p.sent = append(p.sent, s); p.mu.Unlock() }
func (p *fakePane) got() string                    { p.mu.Lock(); defer p.mu.Unlock(); return strings.Join(p.sent, "|") }

// A remote Worker's Terminal view paints its pane as the other computer
// captures it, again when it changes, and types into it as Brain's calls do.
func TestARemoteWorkersTerminalShowsItsPaneAndTypesIntoIt(t *testing.T) {
	saved := remoteTerminalEvery
	remoteTerminalEvery = 20 * time.Millisecond
	t.Cleanup(func() { remoteTerminalEvery = saved })
	pane := &fakePane{screen: "❯ hello\n"}
	session, err := (&remoteTerminalBackend{pane: pane}).Open("rw-0123456789abcdef01", terminal.OpenOptions{Cols: 100, Rows: 30})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(session.ID(), "rw-0123456789abcdef01#r") || session.Size().Cols != 100 {
		t.Fatalf("session %q size %+v", session.ID(), session.Size())
	}
	if err := session.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	next := func() terminal.Event {
		select {
		case ev := <-session.Events():
			return ev
		case <-time.After(2 * time.Second):
			t.Fatal("no output")
		}
		return terminal.Event{}
	}
	if ev := next(); ev.Type != terminal.EventOutput || ev.Data != "\x1b[H\x1b[2J❯ hello" {
		t.Fatalf("first paint %+v", ev)
	}
	pane.mu.Lock()
	pane.screen = "❯ hello\n⏺ done\n"
	pane.mu.Unlock()
	if ev := next(); ev.Data != "\x1b[H\x1b[2J❯ hello\r\n⏺ done" {
		t.Fatalf("second paint %q", ev.Data)
	}
	for _, key := range []string{"o", "k", "\r", "\x1b", "\x1b[A"} {
		if err := session.Write(key); err != nil {
			t.Fatal(err)
		}
	}
	if got := pane.got(); got != "input:ok\r|key:Escape|key:Up" {
		t.Fatalf("typed %q", got)
	}
	if delta, err := session.(interface {
		HistoryFrom(terminal.HistoryCursor) (terminal.HistoryDelta, error)
	}).HistoryFrom(terminal.HistoryCursor{}); err != nil || delta.Lines == nil || !delta.Reset {
		t.Fatalf("history = %+v, %v; want an empty delta, never an error", delta, err)
	}
	_ = session.Close()
	for range session.Events() {
	}
}
