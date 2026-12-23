package screencast

import (
	"bytes"
	"context"
	"encoding/binary"
	"testing"
	"time"
)

type fakeClipboard struct{ set []Clip }

func (f *fakeClipboard) Set(c Clip) error { f.set = append(f.set, c); return nil }
func (f *fakeClipboard) Watch(context.Context, func(func() (Clip, bool))) {
}

func clipSession(t *testing.T) (*Session, *fakeClipboard, *[]string) {
	t.Helper()
	var order []string
	board := &fakeClipboard{}
	s := &Session{cfg: Config{Clipboard: board, Input: func(msg []byte) error {
		if msg[0] == clipboardMessage {
			t.Fatal("a clipboard message was passed on as RFB")
		}
		order = append(order, string(rune(msg[len(msg)-1])))
		return nil
	}}}
	return s, board, &order
}

func reliable(seq uint32, msgs ...[]byte) []byte {
	return append(binary.BigEndian.AppendUint32(nil, seq), bytes.Join(msgs, nil)...)
}

func keyMsg(keysym uint32, down bool) []byte {
	msg := []byte{4, 0, 0, 0}
	if down {
		msg[1] = 1
	}
	return binary.BigEndian.AppendUint32(msg, keysym)
}

// What the person pastes is this computer's clipboard, whole and in any
// language, before the paste key that follows it reaches the screen.
func TestPasteSetsTheClipboardBeforeItsKey(t *testing.T) {
	s, board, order := clipSession(t)
	s.reliable(append(reliable(1), clipPieces(Clip{Text: "你好 hi"})[0]...))
	if len(board.set) != 1 || board.set[0].Text != "你好 hi" || len(*order) != 0 {
		t.Fatalf("set %v, keys %v", board.set, *order)
	}
	s.reliable(reliable(2, keyMsg('v', true)))
	if len(*order) != 1 {
		t.Fatalf("the paste key didn't follow: %v", *order)
	}
	picture := bytes.Repeat([]byte("png!"), 20_000)
	pieces := clipPieces(Clip{PNG: picture})
	if len(pieces) != 5 {
		t.Fatalf("%d pieces", len(pieces))
	}
	for i, piece := range pieces {
		s.reliable(reliable(uint32(3+i), piece))
	}
	if len(board.set) != 2 || !bytes.Equal(board.set[1].PNG, picture) {
		t.Fatal("the picture didn't arrive whole")
	}
}

func TestBrokenClipboardPiecesSetNothing(t *testing.T) {
	s, board, order := clipSession(t)
	pieces := clipPieces(Clip{Text: string(bytes.Repeat([]byte("x"), 40_000))})
	s.reliable(reliable(1, pieces[1]))                                                  // no first piece
	s.reliable(reliable(2, pieces[0][:100]))                                            // cut short
	s.reliable(reliable(3, []byte{clipboardMessage, 3, clipText, 0, 0, 0, 0, 1, 0xff})) // not UTF-8
	s.reliable(reliable(4, []byte{clipboardMessage, 3, clipHello, 0, 0, 0, 0, 0}, keyMsg('a', true)))
	if len(board.set) != 0 || len(*order) != 1 {
		t.Fatalf("set %d, keys %v", len(board.set), *order)
	}
}

// Only what the person themselves copied leaves this computer: not an
// agent's copy while they watch, nor one while they merely type.
func TestOnlyThePersonsOwnCopyIsRead(t *testing.T) {
	acts := []struct {
		name  string
		hello bool
		act   [][]byte
		after time.Duration
		read  bool
	}{
		{"Control+C", true, [][]byte{keyMsg(0xffe3, true), keyMsg('c', true)}, 0, true},
		{"Command+X", true, [][]byte{keyMsg(0xffeb, true), keyMsg('x', true)}, 0, true},
		{"a click on Copy", true, [][]byte{{5, 1, 0, 1, 0, 1}}, 0, true},
		{"typing a c", true, [][]byte{keyMsg('c', true)}, 0, false},
		{"Control+C with Control let go first", true, [][]byte{keyMsg(0xffe3, true), keyMsg(0xffe3, false), keyMsg('c', true)}, 0, false},
		{"only a scroll", true, [][]byte{{5, 8, 0, 1, 0, 1}}, 0, false},
		{"watching", true, nil, 0, false},
		{"long after", true, [][]byte{{5, 1, 0, 1, 0, 1}}, 2 * copyWithin, false},
		{"a viewer that takes no clipboard", false, [][]byte{{5, 1, 0, 1, 0, 1}}, 0, false},
	}
	for _, c := range acts {
		s, _, _ := clipSession(t)
		if c.hello {
			s.reliable(reliable(1, []byte{clipboardMessage, 3, clipHello, 0, 0, 0, 0, 0}))
		}
		s.reliable(reliable(2, c.act...))
		s.clip.acted = s.clip.acted.Add(-c.after)
		if s.clip.acted.Before(time.Time{}) {
			s.clip.acted = time.Time{}
		}
		read := false
		s.copied(func() (Clip, bool) { read = true; return Clip{}, false })
		if read != c.read {
			t.Errorf("%s: read %v, want %v", c.name, read, c.read)
		}
	}
}
