package server

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/computers"
	"github.com/daoleno/mewla/daemon/terminal"
)

// The terminal of a Worker elsewhere: the view opened for it on the computer
// that runs it (lent_terminal.go), read by the number of the last event drawn
// here. A link that drops leaves the view where it was; one given up there is
// opened again and redrawn.

// remoteTerminalCaller asks the computer that runs one Worker.
type remoteTerminalCaller func(ctx context.Context, method string, args, reply any) error

const (
	remoteTerminalCall = 30 * time.Second
	// remoteTerminalAsk is how long a keystroke is asked again before it is
	// given up, with what was typed behind it, and the person is told.
	remoteTerminalAsk = 45 * time.Second
	// remoteTerminalLeave is the same once the person left the terminal.
	remoteTerminalLeave = 10 * time.Second
	// remoteTypingPause is how long nothing may be typed, once the view
	// answers again, before typing is taken again (pauseLocked).
	remoteTypingPause = time.Second
	fullTerminalReset = "\x1bc"
)

type liveRemoteTerminal struct {
	id     string
	target string
	call   remoteTerminalCaller
	events chan terminal.Event
	notes  chan string
	asks   time.Duration // remoteTerminalAsk; a test gives its own

	mu     sync.Mutex
	ctx    context.Context
	cancel context.CancelFunc
	size   terminal.Size
	view   string
	typed  []typedRemote
	resize bool
	wake   chan struct{}
	away   bool // the view did not answer last: nothing is typed until it does
	// broken is set while typing has a hole: something of it was refused or
	// given up. lost says it was given up, so may have arrived.
	broken bool
	lost   bool
	pause  *time.Timer
	closed bool
}

type typedRemote struct {
	data   string
	scroll bool
}

func newLiveRemoteTerminal(id, target string, size terminal.Size, call remoteTerminalCaller) *liveRemoteTerminal {
	return &liveRemoteTerminal{id: id, target: target, call: call, size: size, events: make(chan terminal.Event, 64), notes: make(chan string, 4), asks: remoteTerminalAsk, wake: make(chan struct{}, 1)}
}

func (t *liveRemoteTerminal) ID() string                    { return t.id }
func (t *liveRemoteTerminal) Events() <-chan terminal.Event { return t.events }
func (t *liveRemoteTerminal) Size() terminal.Size {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.size
}

func (t *liveRemoteTerminal) Start(ctx context.Context) error {
	t.mu.Lock()
	t.ctx, t.cancel = context.WithCancel(ctx)
	ctx = t.ctx
	t.mu.Unlock()
	go t.follow(ctx)
	return nil
}

func (t *liveRemoteTerminal) ask(ctx context.Context, method string, args lentTerminalArgs, reply *lentTerminalReply) error {
	ctx, cancel := context.WithTimeout(ctx, remoteTerminalCall+time.Duration(args.WaitMS)*time.Millisecond)
	defer cancel()
	return t.call(ctx, method, args, reply)
}

func (t *liveRemoteTerminal) emit(ctx context.Context, event terminal.Event) bool {
	select {
	case t.events <- event:
		return true
	case <-ctx.Done():
		return false
	}
}

// tell shows the viewer a line, while there is one: the reader of events may
// have left already (follow closes them), so it goes through notes.
func (t *liveRemoteTerminal) tell(ctx context.Context, line string) {
	select {
	case t.notes <- line:
	case <-ctx.Done():
	default:
	}
}

// follow opens the view there and draws what it says, until this one closes
// or the program ends.
func (t *liveRemoteTerminal) follow(ctx context.Context) {
	defer close(t.events)
	retry, drawn := time.Duration(0), false
	// troubled says once, until it is over, why nothing is drawn.
	troubled := func(err error) bool {
		t.mu.Lock()
		first := !t.away
		t.away = true
		t.mu.Unlock()
		if first && !t.emit(ctx, terminal.Event{Type: terminal.EventError, Err: errors.New(computers.OfflineReason(err))}) {
			return false
		}
		retry = min(max(2*retry, 250*time.Millisecond), remoteRetryLongest)
		select {
		case <-ctx.Done():
			return false
		case <-time.After(retry):
			return true
		}
	}
	well := func() {
		retry = 0
		t.mu.Lock()
		if t.away && t.broken {
			t.pauseLocked()
		}
		t.away = false
		t.mu.Unlock()
	}
	for ctx.Err() == nil {
		size := t.Size()
		var opened lentTerminalReply
		if err := t.ask(ctx, computers.MethodTerminal, lentTerminalArgs{Op: "open", Cols: size.Cols, Rows: size.Rows}, &opened); err != nil {
			if ctx.Err() != nil {
				return
			}
			if !computers.IsOffline(err) {
				// That computer answered: the Session has no terminal there.
				t.emit(ctx, terminal.Event{Type: terminal.EventError, Err: errors.New(computers.OfflineReason(err))})
				t.emit(ctx, terminal.Event{Type: terminal.EventExit, ExitCode: 1})
				return
			}
			if !troubled(err) {
				return
			}
			continue
		}
		well()
		viewCtx, stop := context.WithCancel(ctx)
		t.mu.Lock()
		t.view = opened.View
		t.resize = t.size != size
		t.mu.Unlock()
		sender := make(chan struct{})
		go func() {
			defer close(sender)
			t.sendTyped(viewCtx, opened.View)
		}()
		ended := t.draw(viewCtx, opened.View, drawn, troubled, well)
		stop()
		if ended {
			// What was typed just before leaving still goes, then the view.
			go func() {
				<-sender
				_ = t.ask(context.Background(), computers.MethodTerminal, lentTerminalArgs{Op: "close", View: opened.View}, nil)
			}()
			return
		}
		<-sender
		t.mu.Lock()
		t.view = ""
		t.mu.Unlock()
		drawn = true
	}
}

// draw reads one view until it is gone (false) or the program ended (true).
func (t *liveRemoteTerminal) draw(ctx context.Context, view string, again bool, troubled func(error) bool, well func()) bool {
	after, reset := uint64(0), again
	for {
		select {
		case line := <-t.notes:
			if !t.emit(ctx, terminal.Event{Type: terminal.EventError, Err: errors.New(line)}) {
				return true
			}
		default:
		}
		wait := int(lentThreadWait / time.Millisecond)
		t.mu.Lock()
		if t.away {
			wait = 0 // is it back? A quiet screen would say so only at the end of the wait.
		} else if t.broken {
			wait = 250 // what is told when typing is taken again waits for this read
		}
		t.mu.Unlock()
		var reply lentTerminalReply
		err := t.ask(ctx, computers.MethodTerminalRead, lentTerminalArgs{View: view, After: after, WaitMS: wait}, &reply)
		if ctx.Err() != nil {
			return true
		}
		if err != nil {
			if computers.ErrorCode(err) != "" {
				return false // the view is gone there: open another
			}
			if !troubled(err) {
				return true
			}
			continue
		}
		well()
		for _, event := range reply.Events {
			out := terminal.Event{Type: terminal.EventOutput, Data: event.Output}
			switch {
			case event.Exit != nil:
				t.emit(ctx, terminal.Event{Type: terminal.EventExit, ExitCode: *event.Exit})
				return true
			case event.Error != "":
				out = terminal.Event{Type: terminal.EventError, Err: errors.New(event.Error)}
			case event.Cols > 0:
				out = terminal.Event{Type: terminal.EventSize, Size: terminal.Size{Cols: event.Cols, Rows: event.Rows}}
			case reset:
				// A new view repaints: nothing of the old one stays under it.
				out.Data, reset = fullTerminalReset+out.Data, false
			}
			if !t.emit(ctx, out) {
				return true
			}
		}
		after = reply.Last
	}
}

// sendTyped types into view what was typed here, in order, one request at a
// time: what is typed meanwhile goes together in the next.
func (t *liveRemoteTerminal) sendTyped(ctx context.Context, view string) {
	seq := uint64(0)
	for {
		t.mu.Lock()
		args := lentTerminalArgs{View: view}
		switch {
		case t.resize:
			t.resize = false
			args.Op, args.Cols, args.Rows = "resize", t.size.Cols, t.size.Rows
		case len(t.typed) > 0:
			args.Op, args.Scroll = "type", t.typed[0].scroll
			for len(t.typed) > 0 && t.typed[0].scroll == args.Scroll && len(args.Data) < lentTerminalPiece {
				args.Data += t.typed[0].data
				t.typed = t.typed[1:]
			}
			seq++
			args.Seq = seq
		}
		t.mu.Unlock()
		if args.Op == "" {
			if ctx.Err() != nil {
				return
			}
			select {
			case <-t.wake:
			case <-ctx.Done():
			}
			continue
		}
		// Asked again as it is until it is answered: its number keeps it from
		// being typed twice.
		for since := time.Now(); ; {
			err := t.ask(context.Background(), computers.MethodTerminal, args, nil)
			if err == nil {
				break
			}
			limit := t.asks
			if ctx.Err() != nil {
				limit = remoteTerminalLeave
			}
			if computers.IsOffline(err) && time.Since(since) < limit {
				time.Sleep(300 * time.Millisecond)
				continue
			}
			if args.Op != "type" {
				break
			}
			if t.dropTyped(args.Scroll) {
				logger.Warn("what was typed for a Worker elsewhere is not known to have arrived", applog.Session(t.target), applog.Err(err))
				t.tell(ctx, "What you typed last may not have arrived. Check what is there before typing on.")
			}
			break
		}
	}
}

// dropTyped forgets what was typed behind a piece that was given up, and
// takes no more until the view answers again: typed after the hole, the rest
// of a line is another line. scrolled says the piece was a scroll; it reports
// whether any of it was the person's text.
func (t *liveRemoteTerminal) dropTyped(scrolled bool) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	text := false
	for _, piece := range t.typed {
		text = text || !piece.scroll
	}
	t.typed, t.away = nil, true
	if text = text || !scrolled; text {
		t.broken, t.lost = true, true
	}
	return text
}

// pauseLocked waits for the pause after which typing is taken again: once a
// key was refused, those after it are too, until the view answers and the
// person stopped for a moment. Taken at once, the rest of a word or of a
// command would arrive without its beginning.
func (t *liveRemoteTerminal) pauseLocked() {
	if t.pause != nil {
		t.pause.Stop()
	}
	var timer *time.Timer
	timer = time.AfterFunc(remoteTypingPause, func() {
		t.mu.Lock()
		if t.pause != timer || t.away || t.closed || !t.broken {
			t.mu.Unlock()
			return // the view's next answer starts the pause again
		}
		line := "Connected again. What you typed meanwhile was not typed there."
		if t.lost {
			line = "Connected again. What you typed last may not have arrived: check what is there before typing on."
		}
		t.broken, t.lost = false, false
		ctx := t.ctx
		t.mu.Unlock()
		t.tell(ctx, line)
	})
	t.pause = timer
}

func (t *liveRemoteTerminal) Write(data string) error       { return t.write(data, false) }
func (t *liveRemoteTerminal) WriteScroll(data string) error { return t.write(data, true) }

func (t *liveRemoteTerminal) write(data string, scroll bool) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return fmt.Errorf("this terminal view is closed")
	}
	if t.away {
		// Kept, it would be typed whenever the link is back, into whatever is
		// on the screen then.
		if !scroll {
			t.broken = true
		}
		return fmt.Errorf("not connected to the computer this runs on; nothing was typed")
	}
	if t.broken && !scroll {
		t.pauseLocked()
		return fmt.Errorf("just connected again; nothing was typed. Stop for a moment, then type it again")
	}
	t.typed = append(t.typed, typedRemote{data: data, scroll: scroll})
	t.wakeLocked()
	return nil
}

func (t *liveRemoteTerminal) wakeLocked() {
	select {
	case t.wake <- struct{}{}:
	default:
	}
}

func (t *liveRemoteTerminal) Resize(cols, rows int) error {
	if cols <= 0 || rows <= 0 {
		return fmt.Errorf("invalid terminal size %dx%d", cols, rows)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	// The same size is said again too: it takes the Session's size back from
	// another viewer, as on a local one.
	t.size, t.resize = terminal.Size{Cols: cols, Rows: rows}, true
	t.wakeLocked()
	return nil
}

func (t *liveRemoteTerminal) Close() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return nil
	}
	t.closed = true
	if t.pause != nil {
		t.pause.Stop()
	}
	if t.cancel != nil {
		t.cancel()
	}
	return nil
}

func (t *liveRemoteTerminal) HistoryFrom(cursor terminal.HistoryCursor) (terminal.HistoryDelta, error) {
	t.mu.Lock()
	view, ctx := t.view, t.ctx
	t.mu.Unlock()
	if view == "" || ctx == nil {
		return terminal.HistoryDelta{}, fmt.Errorf("the terminal is not open yet")
	}
	var packed []byte
	args := lentTerminalArgs{Op: "history", View: view, Since: &cursor}
	for {
		var reply lentTerminalReply
		if err := t.ask(ctx, computers.MethodTerminal, args, &reply); err != nil {
			return terminal.HistoryDelta{}, errors.New(computers.OfflineReason(err))
		}
		packed = append(packed, reply.Part...)
		if len(packed) >= reply.Size {
			break
		}
		if len(reply.Part) == 0 {
			return terminal.HistoryDelta{}, fmt.Errorf("the history came incomplete")
		}
		args = lentTerminalArgs{Op: "history_part", View: view, Offset: len(packed)}
	}
	return unpackHistory(packed)
}
