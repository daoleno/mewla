package screencast

import (
	"context"
	"encoding/binary"
	"time"
	"unicode/utf8"
)

// The clipboard goes both ways on the "input" channel as Mewla's own client
// message, beside the RFB ones (client/core/screen/clipboardWire.ts is the
// viewer's end):
//
//	248, flags (1: the first piece, 2: the last), kind, 0, length (uint32,
//	big-endian), bytes
//
// In order with the keys, so what the person pastes is this computer's
// clipboard before the paste key arrives. Kind 0, with no bytes, is a viewer
// saying it takes this computer's clipboard. A viewer sends any of it only
// when the offer says clipboard.
const (
	clipboardMessage = 248
	clipFirst        = 1
	clipLast         = 2
	clipHello        = 0
	clipText         = 1
	clipPNG          = 2
	clipHead         = 8
	clipPiece        = 16 << 10
	// ClipboardMax is the most one clipboard holds.
	ClipboardMax = 16 << 20
)

// Clip is what a clipboard holds: text, or a PNG picture.
type Clip struct {
	Text string
	PNG  []byte
}

// Empty says whether it holds nothing.
func (c Clip) Empty() bool { return c.Text == "" && len(c.PNG) == 0 }

// Clipboard is the clipboard of the screen a session shows.
type Clipboard interface {
	// Set puts what the person pasted on it; it is there when Set returns.
	Set(Clip) error
	// Watch calls changed whenever anything but Set put something on it,
	// until ctx ends. read reads it, and is called only when it is wanted.
	Watch(ctx context.Context, changed func(read func() (Clip, bool)))
}

// copyWithin is how long after the person's own copy key or click a change of
// this computer's clipboard is what they copied. An agent, and whoever sits
// at the computer, copy too: that is never sent, nor read.
const copyWithin = 3 * time.Second

// clipState is a session's part of the clipboard.
type clipState struct {
	kind  byte
	parts []byte
	open  bool
	// wanted: the viewer takes this computer's clipboard.
	wanted bool
	// control: Control or Command is down; acted: the person's last copy key
	// or click (of the button's press and of its release).
	control int
	acted   time.Time
}

// clipboardPiece takes one 248 message; the caller holds inMu.
func (s *Session) clipboardPiece(msg []byte) {
	c := &s.clip
	flags, kind, body := msg[1], msg[2], msg[clipHead:]
	if kind == clipHello {
		c.wanted = true
		return
	}
	if flags&clipFirst != 0 {
		c.parts, c.kind, c.open = nil, kind, true
	}
	if !c.open || kind != c.kind || len(c.parts)+len(body) > ClipboardMax {
		c.parts, c.open = nil, false
		return
	}
	c.parts = append(c.parts, body...)
	if flags&clipLast == 0 {
		return
	}
	whole := c.parts
	c.parts, c.open = nil, false
	var clip Clip
	switch {
	case kind == clipText && utf8.Valid(whole):
		clip.Text = string(whole)
	case kind == clipPNG:
		clip.PNG = whole
	}
	dst := s.cfg.Clipboard
	if g := s.cfg.Standby; g != nil {
		a := g.active.Load()
		if a == nil || a.ctx.Err() != nil {
			return
		}
		dst = a.clipboard
	}
	if clip.Empty() || dst == nil {
		return
	}
	if err := dst.Set(clip); err != nil {
		logger.Warn("couldn't set the clipboard for a Screen paste", "error", err.Error())
	}
}

// clipboardActs notes the person's own copying: C, X or Insert with Control
// or Command down, and clicks (a menu's Copy, a page's Copy button). The
// caller holds inMu.
func (s *Session) clipboardActs(msg []byte) {
	c := &s.clip
	switch {
	case msg[0] == 4 && len(msg) == 8:
		keysym, down := binary.BigEndian.Uint32(msg[4:]), msg[1] != 0
		switch keysym {
		case 0xffe3, 0xffe4, 0xffeb, 0xffec:
			if down {
				c.control++
			} else if c.control > 0 {
				c.control--
			}
		case 'c', 'C', 'x', 'X', 0xff63:
			if down && c.control > 0 {
				c.acted = time.Now()
			}
		}
	case msg[0] == 5 && len(msg) == 6 && (msg[1]^s.mask)&0b111 != 0:
		c.acted = time.Now()
	}
}

// copied hears this computer's clipboard change and sends it to the viewer
// when the person just copied it.
func (s *Session) copied(read func() (Clip, bool)) {
	s.copiedWhile(context.Background(), read)
}

func (s *Session) copiedWhile(ctx context.Context, read func() (Clip, bool)) {
	if ctx.Err() != nil {
		return
	}
	s.inMu.Lock()
	theirs := s.clip.wanted && !s.clip.acted.IsZero() && time.Since(s.clip.acted) <= copyWithin
	s.inMu.Unlock()
	if !theirs {
		return
	}
	clip, ok := read()
	if !ok || clip.Empty() || s.input == nil {
		return
	}
	for _, piece := range clipPieces(clip) {
		if ctx.Err() != nil || s.input.Send(piece) != nil {
			return
		}
	}
}

func clipPieces(clip Clip) [][]byte {
	kind, body := byte(clipText), []byte(clip.Text)
	if clip.Text == "" {
		kind, body = clipPNG, clip.PNG
	}
	if len(body) > ClipboardMax {
		return nil
	}
	var out [][]byte
	for at := 0; at < len(body); at += clipPiece {
		end := min(len(body), at+clipPiece)
		piece := make([]byte, clipHead, clipHead+end-at)
		piece[0], piece[2] = clipboardMessage, kind
		if at == 0 {
			piece[1] |= clipFirst
		}
		if end == len(body) {
			piece[1] |= clipLast
		}
		binary.BigEndian.PutUint32(piece[4:], uint32(end-at))
		out = append(out, append(piece, body[at:end]...))
	}
	return out
}
