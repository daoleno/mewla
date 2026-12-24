package server

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/daoleno/mewla/daemon/terminal"
)

// A Worker this computer's Brain runs on another computer ("rw-…") has its
// pane there. Its Terminal view here shows that pane as the other computer
// captures it, read again while someone looks, and types into it with the
// same calls Brain uses (send_input, send_key). That is for a computer whose
// Mewla is too old for more: the others give the real terminal
// (remote_live_terminal.go).

const remoteTerminalBackendName = "remote"

// remoteTerminalEvery is how often a watched remote pane is captured; one
// capture is in flight at a time, and none once the last viewer has left.
var remoteTerminalEvery = time.Second

type remotePane interface {
	CapturePaneContent(sessionID string) (string, error)
	SendInput(sessionID, text string) error
	SendKey(sessionID, key string) error
}

type remoteTerminalBackend struct {
	pane remotePane
	// live is how the computer running a Worker is asked for its terminal,
	// nil when it cannot give it.
	live func(id string) remoteTerminalCaller
	seq  atomic.Uint64
}

func (b *remoteTerminalBackend) Name() string { return remoteTerminalBackendName }

func (b *remoteTerminalBackend) Open(targetID string, opts terminal.OpenOptions) (terminal.Session, error) {
	size := terminal.Size{Cols: opts.Cols, Rows: opts.Rows}
	if size.Cols <= 0 {
		size.Cols = 80
	}
	if size.Rows <= 0 {
		size.Rows = 24
	}
	id := fmt.Sprintf("%s#r%d", targetID, b.seq.Add(1))
	if b.live != nil {
		if call := b.live(targetID); call != nil {
			return newLiveRemoteTerminal(id, targetID, size, call), nil
		}
	}
	if b.pane == nil {
		return nil, fmt.Errorf("no computers here")
	}
	return &remoteTerminal{
		id: id, target: targetID, pane: b.pane, size: size,
		events: make(chan terminal.Event, 8),
	}, nil
}

type remoteTerminal struct {
	id, target string
	pane       remotePane
	events     chan terminal.Event

	mu     sync.Mutex
	size   terminal.Size
	typed  strings.Builder
	flush  *time.Timer
	cancel context.CancelFunc
	closed bool
}

func (t *remoteTerminal) ID() string                    { return t.id }
func (t *remoteTerminal) Events() <-chan terminal.Event { return t.events }

func (t *remoteTerminal) Size() terminal.Size {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.size
}

func (t *remoteTerminal) Start(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	t.mu.Lock()
	t.cancel = cancel
	t.mu.Unlock()
	go t.watch(ctx)
	return nil
}

// watch paints the captured pane whenever it changed: home, clear, then the
// captured lines, so the view is the other computer's screen as it is now.
func (t *remoteTerminal) watch(ctx context.Context) {
	defer close(t.events)
	last, failing := "", false
	for {
		text, err := t.pane.CapturePaneContent(t.target)
		switch {
		case err != nil && !failing:
			failing = true
			t.emit(ctx, terminal.Event{Type: terminal.EventError, Err: fmt.Errorf("cannot read the screen there: %w", err)})
		case err == nil && text != last:
			failing = false
			last = text
			t.emit(ctx, terminal.Event{Type: terminal.EventOutput, Data: paintScreen(text)})
		case err == nil:
			failing = false
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(remoteTerminalEvery):
		}
	}
}

func (t *remoteTerminal) emit(ctx context.Context, ev terminal.Event) {
	select {
	case t.events <- ev:
	case <-ctx.Done():
	}
}

// paintScreen is the VT text that shows text from the top-left of a cleared
// screen; a capture's lines end in \n, a terminal's in \r\n.
func paintScreen(text string) string {
	text = strings.TrimRight(text, "\n")
	return "\x1b[H\x1b[2J" + strings.ReplaceAll(text, "\n", "\r\n")
}

// remoteKeys are the keys a terminal sends as escape bytes, by the names
// send_key takes.
var remoteKeys = map[string]string{
	"\r": "Enter", "\n": "Enter", "\x1b": "Escape", "\t": "Tab", "\x7f": "BSpace", "\b": "BSpace", "\x03": "C-c",
	"\x1b[A": "Up", "\x1b[B": "Down", "\x1b[C": "Right", "\x1b[D": "Left", "\x1bOA": "Up", "\x1bOB": "Down", "\x1bOC": "Right", "\x1bOD": "Left",
	"\x1b[Z": "BTab",
}

// Write types what the person typed: text gathers for a moment and goes as
// one input (submitted when it ends in Enter); a key goes by its name after
// the text before it.
func (t *remoteTerminal) Write(data string) error {
	if key, ok := remoteKeys[data]; ok {
		text := t.takeTyped()
		if key == "Enter" {
			return t.pane.SendInput(t.target, text+"\r")
		}
		if text != "" {
			if err := t.pane.SendInput(t.target, text); err != nil {
				return err
			}
		}
		return t.pane.SendKey(t.target, key)
	}
	if strings.ContainsAny(data, "\x1b\x00") {
		return fmt.Errorf("that key cannot be sent to a Worker on another computer")
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.typed.WriteString(data)
	if t.flush == nil {
		t.flush = time.AfterFunc(300*time.Millisecond, func() {
			if text := t.takeTyped(); text != "" {
				_ = t.pane.SendInput(t.target, text)
			}
		})
	} else {
		t.flush.Reset(300 * time.Millisecond)
	}
	return nil
}

func (t *remoteTerminal) takeTyped() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.flush != nil {
		t.flush.Stop()
		t.flush = nil
	}
	text := t.typed.String()
	t.typed.Reset()
	return text
}

// Resize keeps the viewer's size; the pane there keeps its own.
func (t *remoteTerminal) Resize(cols, rows int) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if cols > 0 && rows > 0 {
		t.size = terminal.Size{Cols: cols, Rows: rows}
	}
	return nil
}

func (t *remoteTerminal) Close() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return nil
	}
	t.closed = true
	if t.cancel != nil {
		t.cancel()
	}
	if t.flush != nil {
		t.flush.Stop()
	}
	return nil
}

// HistoryFrom: the pane there keeps its own scrollback; the view holds the
// screen it was painted, so there are no rows to add.
func (t *remoteTerminal) HistoryFrom(cursor terminal.HistoryCursor) (terminal.HistoryDelta, error) {
	size := t.Size()
	return terminal.HistoryDelta{PaneID: t.id, Cols: size.Cols, Rows: size.Rows, Epoch: 1, Reset: cursor.Epoch != 1, Lines: []string{}}, nil
}
