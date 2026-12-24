package server

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/daoleno/mewla/daemon/computers"
	"github.com/daoleno/mewla/daemon/terminal"
)

// A lent Session's terminal, opened here for a viewer at its owner: the same
// view a local app opens. Its output waits here, numbered, until the viewer
// says it has it, so a read that got no answer is asked again and nothing is
// missing or drawn twice. What the viewer types is numbered too: one sent
// again is typed once.

const (
	// lentTerminalAhead is how much output may wait for the viewer before
	// the view stops reading; the session host then starts it over with a
	// redraw, as for any viewer that fell behind.
	lentTerminalAhead = 256 << 10
	// lentTerminalRead is about how much one read answers.
	lentTerminalRead = 64 << 10
	// lentTerminalPiece bounds one entry, so a read never outgrows a frame.
	lentTerminalPiece = 32 << 10
	// lentHistoryPart is one part of a packed history.
	lentHistoryPart = 256 << 10
)

// lentTerminalIdle is how long a viewer may say nothing before its view is
// closed: it opens a new one when it is back.
var lentTerminalIdle = time.Minute

const codeNoView = "no_view"

type lentTerminals struct {
	mu    sync.Mutex
	seq   uint64
	views map[string]*lentView
}

type lentView struct {
	id, session, peer string
	view              terminal.Session
	stop              context.CancelFunc
	idle              *time.Timer

	mu     sync.Mutex
	news   chan struct{} // closed when an event was added
	room   chan struct{} // closed when events were taken
	events []lentTerminalEvent
	bytes  int
	first  uint64 // number of events[0]
	ended  bool

	writeMu sync.Mutex
	wrote   uint64

	historyMu sync.Mutex
	history   []byte
}

// lentTerminalEvent is one event of a view on its way to the viewer.
type lentTerminalEvent struct {
	Output string `json:"output,omitempty"`
	Cols   int    `json:"cols,omitempty"`
	Rows   int    `json:"rows,omitempty"`
	Error  string `json:"error,omitempty"`
	Exit   *int   `json:"exit,omitempty"`
}

type lentTerminalArgs struct {
	Op   string `json:"op,omitempty"` // open, type, resize, close, history, history_part
	View string `json:"view,omitempty"`
	Cols int    `json:"cols,omitempty"`
	Rows int    `json:"rows,omitempty"`
	// Seq numbers what is typed.
	Seq    uint64                  `json:"seq,omitempty"`
	Data   string                  `json:"data,omitempty"`
	Scroll bool                    `json:"scroll,omitempty"`
	Since  *terminal.HistoryCursor `json:"since,omitempty"`
	Offset int                     `json:"offset,omitempty"`
	// After is the last event the viewer has; WaitMS how long to wait for one
	// after it (terminal_read).
	After  uint64 `json:"after,omitempty"`
	WaitMS int    `json:"wait_ms,omitempty"`
}

type lentTerminalReply struct {
	View string `json:"view,omitempty"`
	Cols int    `json:"cols,omitempty"`
	Rows int    `json:"rows,omitempty"`
	// Events are those after the read's After, up to number Last.
	Events []lentTerminalEvent `json:"events,omitempty"`
	Last   uint64              `json:"last,omitempty"`
	// Part is one part of a history of Size bytes (gzip of the JSON).
	Part []byte `json:"part,omitempty"`
	Size int    `json:"size,omitempty"`
}

func (s *Server) serveLentTerminal(_ context.Context, call computers.LentCall) (any, error) {
	var in lentTerminalArgs
	if err := json.Unmarshal(call.Args, &in); err != nil {
		return nil, err
	}
	if in.Op == "open" {
		return s.openLentTerminal(call, in)
	}
	view, err := s.lentTerminals.find(call, in.View)
	if err != nil {
		return nil, err
	}
	switch in.Op {
	case "type":
		view.writeMu.Lock()
		defer view.writeMu.Unlock()
		if in.Seq <= view.wrote {
			return nil, nil // asked again: it was typed
		}
		view.wrote = in.Seq
		if scroll, ok := view.view.(terminal.ScrollWriter); ok && in.Scroll {
			return nil, scroll.WriteScroll(in.Data)
		}
		return nil, view.view.Write(in.Data)
	case "resize":
		return nil, view.view.Resize(in.Cols, in.Rows)
	case "close":
		s.lentTerminals.close(view)
		return nil, nil
	case "history":
		return view.packHistory(in.Since)
	case "history_part":
		view.historyMu.Lock()
		defer view.historyMu.Unlock()
		if in.Offset < 0 || in.Offset > len(view.history) {
			return nil, fmt.Errorf("no such part of the history")
		}
		return view.historyPart(in.Offset), nil
	}
	return nil, fmt.Errorf("unknown terminal request %q", in.Op)
}

func (s *Server) openLentTerminal(call computers.LentCall, in lentTerminalArgs) (any, error) {
	target, err := s.terminalTarget(call.Session)
	if err != nil {
		return nil, err
	}
	view, err := s.lentBackend().Open(call.Session, terminal.OpenOptions{Cols: in.Cols, Rows: in.Rows, Socket: target.Socket})
	if err != nil {
		return nil, err
	}
	ctx, stop := context.WithCancel(context.Background())
	if err := view.Start(ctx); err != nil {
		stop()
		_ = view.Close()
		return nil, err
	}
	l := &s.lentTerminals
	l.mu.Lock()
	l.seq++
	held := &lentView{
		id: fmt.Sprintf("%s#%d-%d", call.ID, time.Now().UnixMilli(), l.seq), session: call.Session, peer: call.Peer.Key,
		view: view, stop: stop, news: make(chan struct{}), room: make(chan struct{}), first: 1,
	}
	held.idle = time.AfterFunc(lentTerminalIdle, func() { l.close(held) })
	if l.views == nil {
		l.views = map[string]*lentView{}
	}
	l.views[held.id] = held
	l.mu.Unlock()
	go held.pump(ctx)
	size := view.Size()
	return lentTerminalReply{View: held.id, Cols: size.Cols, Rows: size.Rows}, nil
}

// lentBackend opens the views; a test gives its own.
func (s *Server) lentBackend() terminal.Backend {
	if s.lentTerminalBackend != nil {
		return s.lentTerminalBackend
	}
	return s.hostTerminal
}

// find is the caller's view of the Session it names, and nobody else's.
func (l *lentTerminals) find(call computers.LentCall, id string) (*lentView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	view := l.views[id]
	if view == nil || view.peer != call.Peer.Key || view.session != call.Session {
		return nil, computers.CodedError(codeNoView, "this terminal view is closed")
	}
	view.idle.Reset(lentTerminalIdle)
	return view, nil
}

func (l *lentTerminals) close(view *lentView) {
	l.mu.Lock()
	delete(l.views, view.id)
	l.mu.Unlock()
	view.idle.Stop()
	view.stop()
	_ = view.view.Close()
}

// closeSession closes every view of a Session whose owner lost it.
func (l *lentTerminals) closeSession(session string) {
	l.mu.Lock()
	var held []*lentView
	for _, view := range l.views {
		if view.session == session {
			held = append(held, view)
		}
	}
	l.mu.Unlock()
	for _, view := range held {
		l.close(view)
	}
}

// pump takes the view's events, and waits while too much is unread.
func (v *lentView) pump(ctx context.Context) {
	defer func() {
		v.mu.Lock()
		v.ended = true
		close(v.news)
		v.news = make(chan struct{})
		v.mu.Unlock()
	}()
	for event := range v.view.Events() {
		switch event.Type {
		case terminal.EventOutput:
			for data := event.Data; ; {
				piece := data
				if len(piece) > lentTerminalPiece {
					cut := lentTerminalPiece
					for cut > lentTerminalPiece-utf8.UTFMax && !utf8.RuneStart(piece[cut]) {
						cut--
					}
					piece = piece[:cut]
				}
				if !v.add(ctx, lentTerminalEvent{Output: piece}) {
					return
				}
				if data = data[len(piece):]; data == "" {
					break
				}
			}
		case terminal.EventSize:
			v.add(ctx, lentTerminalEvent{Cols: event.Size.Cols, Rows: event.Size.Rows})
		case terminal.EventExit:
			code := event.ExitCode
			v.add(ctx, lentTerminalEvent{Exit: &code})
		case terminal.EventError:
			message := "terminal session error"
			if event.Err != nil {
				message = event.Err.Error()
			}
			v.add(ctx, lentTerminalEvent{Error: message})
		}
	}
}

func (v *lentView) add(ctx context.Context, event lentTerminalEvent) bool {
	for {
		v.mu.Lock()
		if v.bytes < lentTerminalAhead {
			v.events = append(v.events, event)
			v.bytes += len(event.Output)
			close(v.news)
			v.news = make(chan struct{})
			v.mu.Unlock()
			return true
		}
		room := v.room
		v.mu.Unlock()
		select {
		case <-room:
		case <-ctx.Done():
			return false
		}
	}
}

// after is what follows event number after, which the viewer has and is
// forgotten here with those before it.
func (v *lentView) after(after uint64) (reply lentTerminalReply, news <-chan struct{}, ended bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if after >= v.first {
		drop := min(int(after-v.first)+1, len(v.events))
		for _, event := range v.events[:drop] {
			v.bytes -= len(event.Output)
		}
		v.events = append([]lentTerminalEvent(nil), v.events[drop:]...)
		v.first += uint64(drop)
		close(v.room)
		v.room = make(chan struct{})
	}
	reply.Last = v.first - 1
	size := 0
	for _, event := range v.events {
		if size > 0 && size+len(event.Output) > lentTerminalRead {
			break
		}
		size += len(event.Output)
		if last := len(reply.Events) - 1; last >= 0 && event.Output != "" && reply.Events[last].Output != "" {
			reply.Events[last].Output += event.Output
		} else {
			reply.Events = append(reply.Events, event)
		}
		reply.Last++
	}
	return reply, v.news, v.ended
}

// serveLentTerminalRead answers the events after the one the viewer names,
// waiting for one when there is none.
func (s *Server) serveLentTerminalRead(ctx context.Context, call computers.LentCall) (any, error) {
	var in lentTerminalArgs
	if err := json.Unmarshal(call.Args, &in); err != nil {
		return nil, err
	}
	view, err := s.lentTerminals.find(call, in.View)
	if err != nil {
		return nil, err
	}
	wait := time.NewTimer(min(time.Duration(in.WaitMS)*time.Millisecond, lentThreadWait))
	defer wait.Stop()
	for {
		reply, news, ended := view.after(in.After)
		if len(reply.Events) > 0 {
			return reply, nil
		}
		if ended {
			s.lentTerminals.close(view)
			return nil, computers.CodedError(codeNoView, "this terminal view is closed")
		}
		select {
		case <-news:
		case <-wait.C:
			return reply, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// packHistory reads the rows after since and answers their first part.
func (v *lentView) packHistory(since *terminal.HistoryCursor) (any, error) {
	source, ok := v.view.(interface {
		HistoryFrom(terminal.HistoryCursor) (terminal.HistoryDelta, error)
	})
	if !ok || since == nil {
		return nil, fmt.Errorf("session has no scrollback")
	}
	delta, err := source.HistoryFrom(*since)
	if err != nil {
		return nil, err
	}
	var packed bytes.Buffer
	writer := gzip.NewWriter(&packed)
	if err := json.NewEncoder(writer).Encode(delta); err != nil {
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	v.historyMu.Lock()
	defer v.historyMu.Unlock()
	v.history = packed.Bytes()
	return v.historyPart(0), nil
}

func (v *lentView) historyPart(offset int) lentTerminalReply {
	return lentTerminalReply{Part: v.history[offset:min(offset+lentHistoryPart, len(v.history))], Size: len(v.history)}
}

func unpackHistory(packed []byte) (terminal.HistoryDelta, error) {
	var delta terminal.HistoryDelta
	reader, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return delta, err
	}
	// A pane's history is 4 MiB at most; its JSON a few times that.
	err = json.NewDecoder(io.LimitReader(reader, 64<<20)).Decode(&delta)
	return delta, err
}
