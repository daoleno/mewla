//go:build linux

package vdisplay

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/screencast"
	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xfixes"
	"github.com/jezek/xgb/xproto"
)

// clipboard is the agent screen's clipboard as the person's: what they paste
// in Screen is owned here for the programs on it (CLIPBOARD, and PRIMARY for
// a terminal's Shift+Insert), and what one of those programs copies can be
// read. X keeps no clipboard of its own: the owner answers each paste, so
// this lives as long as the screen, not as long as a view.
type clipboard struct {
	conn  *xgb.Conn
	win   xproto.Window
	atoms map[string]xproto.Atom
	names map[xproto.Atom]string

	mu       sync.Mutex
	clip     screencast.Clip
	watchers map[int]func()
	next     int
	sending  map[xproto.Window]*incrSend // long answers under way, a piece each time the asker takes one

	readMu   sync.Mutex // one read at a time
	notified chan xproto.SelectionNotifyEvent
	arrived  chan struct{}
	gone     chan struct{}
}

type incrSend struct {
	property, target xproto.Atom
	rest             []byte
}

var clipAtoms = []string{"CLIPBOARD", "TARGETS", "INCR", "UTF8_STRING", "TEXT", "STRING", "text/plain", "text/plain;charset=utf-8", "image/png", "MEWLA_CLIP"}

// clipPiece is the most one property change carries: well under X's request limit.
const clipPiece = 128 << 10

func startClipboard(d *Display) (*clipboard, error) {
	nc, err := net.Dial("unix", fmt.Sprintf("/tmp/.X11-unix/X%d", d.Number))
	if err != nil {
		return nil, err
	}
	conn, err := xgb.NewConnNetWithCookieHex(nc, d.cookie)
	if err != nil {
		_ = nc.Close()
		return nil, err
	}
	c := &clipboard{conn: conn, atoms: map[string]xproto.Atom{}, names: map[xproto.Atom]string{}, watchers: map[int]func(){}, sending: map[xproto.Window]*incrSend{},
		notified: make(chan xproto.SelectionNotifyEvent, 4), arrived: make(chan struct{}, 1), gone: make(chan struct{})}
	if err := c.setup(); err != nil {
		conn.Close()
		return nil, err
	}
	go c.serve()
	return c, nil
}

func (c *clipboard) setup() error {
	for _, name := range clipAtoms {
		r, err := xproto.InternAtom(c.conn, false, uint16(len(name)), name).Reply()
		if err != nil {
			return err
		}
		c.atoms[name], c.names[r.Atom] = r.Atom, name
	}
	c.atoms["PRIMARY"] = xproto.AtomPrimary
	screen := xproto.Setup(c.conn).DefaultScreen(c.conn)
	win, err := xproto.NewWindowId(c.conn)
	if err != nil {
		return err
	}
	c.win = win
	if err := xproto.CreateWindowChecked(c.conn, 0, win, screen.Root, -10, -10, 1, 1, 0, xproto.WindowClassInputOnly, 0, xproto.CwEventMask, []uint32{xproto.EventMaskPropertyChange}).Check(); err != nil {
		return err
	}
	if err := xfixes.Init(c.conn); err != nil {
		return err
	}
	if _, err := xfixes.QueryVersion(c.conn, 5, 0).Reply(); err != nil {
		return err
	}
	return xfixes.SelectSelectionInputChecked(c.conn, win, c.atoms["CLIPBOARD"], xfixes.SelectionEventMaskSetSelectionOwner).Check()
}

func (c *clipboard) close() {
	if c != nil {
		c.conn.Close()
	}
}

// Set makes clip the clipboard; the programs see it once this returns.
func (c *clipboard) Set(clip screencast.Clip) error {
	if clip.Empty() {
		return nil
	}
	c.mu.Lock()
	c.clip = clip
	c.mu.Unlock()
	for _, selection := range []string{"CLIPBOARD", "PRIMARY"} {
		if err := xproto.SetSelectionOwnerChecked(c.conn, c.win, c.atoms[selection], xproto.TimeCurrentTime).Check(); err != nil {
			return err
		}
	}
	owner, err := xproto.GetSelectionOwner(c.conn, c.atoms["CLIPBOARD"]).Reply()
	if err != nil {
		return err
	}
	if owner.Owner != c.win {
		return errors.New("another program kept the clipboard")
	}
	return nil
}

// Watch hears each time a program on the screen copies.
func (c *clipboard) Watch(ctx context.Context, changed func(read func() (screencast.Clip, bool))) {
	copies := make(chan struct{}, 1)
	c.mu.Lock()
	c.next++
	id := c.next
	c.watchers[id] = func() {
		select {
		case copies <- struct{}{}:
		default:
		}
	}
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.watchers, id)
		c.mu.Unlock()
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.gone:
			return
		case <-copies:
			changed(c.read)
		}
	}
}

func (c *clipboard) serve() {
	defer close(c.gone)
	for {
		event, err := c.conn.WaitForEvent()
		if event == nil && err == nil {
			return // the connection ended
		}
		switch e := event.(type) {
		case xproto.SelectionRequestEvent:
			c.answer(e)
		case xproto.SelectionNotifyEvent:
			select {
			case c.notified <- e:
			default:
			}
		case xfixes.SelectionNotifyEvent:
			if e.Owner == c.win || e.Owner == xproto.WindowNone {
				continue
			}
			c.mu.Lock()
			for _, tell := range c.watchers {
				tell()
			}
			c.mu.Unlock()
		case xproto.PropertyNotifyEvent:
			switch {
			case e.Window == c.win && e.State == xproto.PropertyNewValue:
				select {
				case c.arrived <- struct{}{}:
				default:
				}
			case e.Window != c.win && e.State == xproto.PropertyDelete:
				c.sendNext(e.Window, e.Atom)
			}
		}
	}
}

// answer gives a program that pastes what it asked for, or says there is none.
func (c *clipboard) answer(e xproto.SelectionRequestEvent) {
	property := e.Property
	if property == xproto.AtomNone {
		property = e.Target // an old program
	}
	c.mu.Lock()
	clip := c.clip
	c.mu.Unlock()
	done := property
	switch name := c.names[e.Target]; {
	case name == "TARGETS":
		targets := []string{"TARGETS", "UTF8_STRING", "text/plain;charset=utf-8", "text/plain", "STRING", "TEXT"}
		if clip.Text == "" {
			targets = []string{"TARGETS", "image/png"}
		}
		var data []byte
		for _, t := range targets {
			data = binary.LittleEndian.AppendUint32(data, uint32(c.atoms[t]))
		}
		xproto.ChangeProperty(c.conn, xproto.PropModeReplace, e.Requestor, property, xproto.AtomAtom, 32, uint32(len(targets)), data)
	case name == "image/png" && len(clip.PNG) > 0:
		c.put(e.Requestor, property, e.Target, clip.PNG)
	case clip.Text != "" && (name == "UTF8_STRING" || name == "TEXT" || name == "text/plain" || name == "text/plain;charset=utf-8"):
		c.put(e.Requestor, property, e.Target, []byte(clip.Text))
	case clip.Text != "" && e.Target == xproto.AtomString:
		c.put(e.Requestor, property, e.Target, latin1(clip.Text))
	default:
		done = xproto.AtomNone
	}
	reply := xproto.SelectionNotifyEvent{Time: e.Time, Requestor: e.Requestor, Selection: e.Selection, Target: e.Target, Property: done}
	xproto.SendEvent(c.conn, false, e.Requestor, 0, string(reply.Bytes()))
}

// put writes data where the asker wants it: whole, or in pieces it takes one
// by one (INCR) when it is long.
func (c *clipboard) put(to xproto.Window, property, target xproto.Atom, data []byte) {
	if len(data) <= clipPiece {
		xproto.ChangeProperty(c.conn, xproto.PropModeReplace, to, property, target, 8, uint32(len(data)), data)
		return
	}
	xproto.ChangeWindowAttributes(c.conn, to, xproto.CwEventMask, []uint32{xproto.EventMaskPropertyChange})
	c.sending[to] = &incrSend{property: property, target: target, rest: data}
	xproto.ChangeProperty(c.conn, xproto.PropModeReplace, to, property, c.atoms["INCR"], 32, 1, binary.LittleEndian.AppendUint32(nil, uint32(len(data))))
}

func (c *clipboard) sendNext(to xproto.Window, property xproto.Atom) {
	send := c.sending[to]
	if send == nil || send.property != property {
		return
	}
	n := min(len(send.rest), clipPiece)
	xproto.ChangeProperty(c.conn, xproto.PropModeReplace, to, property, send.target, 8, uint32(n), send.rest[:n])
	send.rest = send.rest[n:]
	if n == 0 { // the empty piece ends it
		delete(c.sending, to)
		xproto.ChangeWindowAttributes(c.conn, to, xproto.CwEventMask, []uint32{0})
	}
}

// read asks the program that copied last for its text, or its picture.
func (c *clipboard) read() (screencast.Clip, bool) {
	c.readMu.Lock()
	defer c.readMu.Unlock()
	offered, ok := c.ask("TARGETS")
	if !ok {
		return screencast.Clip{}, false
	}
	has := map[string]bool{}
	for i := 0; i+4 <= len(offered); i += 4 {
		has[c.names[xproto.Atom(binary.LittleEndian.Uint32(offered[i:]))]] = true
	}
	if has["UTF8_STRING"] || has["text/plain;charset=utf-8"] {
		target := "UTF8_STRING"
		if !has[target] {
			target = "text/plain;charset=utf-8"
		}
		if text, ok := c.ask(target); ok && len(text) > 0 {
			return screencast.Clip{Text: string(text)}, true
		}
	}
	if has["image/png"] {
		if png, ok := c.ask("image/png"); ok && len(png) > 0 {
			return screencast.Clip{PNG: png}, true
		}
	}
	return screencast.Clip{}, false
}

// ask converts the clipboard to a target and takes the answer, in pieces if
// it comes so.
func (c *clipboard) ask(target string) ([]byte, bool) {
	property := c.atoms["MEWLA_CLIP"]
	drain(c.notified)
	drain(c.arrived)
	xproto.ConvertSelection(c.conn, c.win, c.atoms["CLIPBOARD"], c.atoms[target], property, xproto.TimeCurrentTime)
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	for {
		select {
		case e := <-c.notified:
			if e.Target != c.atoms[target] {
				continue
			}
			if e.Property == xproto.AtomNone {
				return nil, false
			}
		case <-deadline.C:
			return nil, false
		case <-c.gone:
			return nil, false
		}
		break
	}
	drain(c.arrived)
	data, kind, ok := c.takeProperty(property)
	if !ok || kind != c.atoms["INCR"] {
		return data, ok
	}
	var whole []byte
	for {
		select {
		case <-c.arrived:
		case <-deadline.C:
			return nil, false
		case <-c.gone:
			return nil, false
		}
		piece, _, ok := c.takeProperty(property)
		if !ok {
			continue // the notice of a piece already taken
		}
		if len(piece) == 0 {
			return whole, true
		}
		if whole = append(whole, piece...); len(whole) > screencast.ClipboardMax {
			return nil, false
		}
		deadline.Reset(3 * time.Second)
	}
}

// takeProperty reads a property of the window and deletes it, which asks for
// the next piece; false when there is none.
func (c *clipboard) takeProperty(property xproto.Atom) ([]byte, xproto.Atom, bool) {
	r, err := xproto.GetProperty(c.conn, true, c.win, property, xproto.GetPropertyTypeAny, 0, screencast.ClipboardMax/4).Reply()
	if err != nil || r.Type == xproto.AtomNone {
		return nil, 0, false
	}
	return r.Value, r.Type, true
}

func latin1(text string) []byte {
	out := make([]byte, 0, len(text))
	for _, r := range text {
		if r > 0xff {
			r = '?'
		}
		out = append(out, byte(r))
	}
	return out
}

func drain[T any](ch chan T) {
	for {
		select {
		case <-ch:
		default:
			return
		}
	}
}

// clipboardOf is the screen's clipboard, made when the first view needs it;
// nil when it can't be (a paste is typed then).
func (scr *sharedScreen) clipboardOf() *clipboard {
	scr.clipMu.Lock()
	defer scr.clipMu.Unlock()
	if scr.clip != nil {
		select {
		case <-scr.clip.gone:
			scr.clip = nil
		default:
			return scr.clip
		}
	}
	c, err := startClipboard(scr.display)
	if err != nil {
		logger.Warn("the agent screen's clipboard isn't there", "error", err.Error())
		return nil
	}
	scr.clip = c
	return c
}

func (scr *sharedScreen) closeClipboard() {
	scr.clipMu.Lock()
	defer scr.clipMu.Unlock()
	scr.clip.close()
	scr.clip = nil
}
