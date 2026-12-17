package screencast

import (
	"encoding/binary"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// A pixel scroll (message 250) goes to Scroll, whole and signed, and never to
// Input as an RFB message; the messages around it still reach Input in order.
func TestPixelScrollGoesToScrollNotInput(t *testing.T) {
	var inputs [][]byte
	var scrolls [][4]int
	s := &Session{cfg: Config{
		Input:  func(msg []byte) error { inputs = append(inputs, append([]byte(nil), msg...)); return nil },
		Scroll: func(x, y, dx, dy int) error { scrolls = append(scrolls, [4]int{x, y, dx, dy}); return nil },
	}}
	scroll := make([]byte, 10)
	scroll[0] = 250
	binary.BigEndian.PutUint16(scroll[2:], 640)
	binary.BigEndian.PutUint16(scroll[4:], 400)
	dx, dy := int16(-3), int16(57)
	binary.BigEndian.PutUint16(scroll[6:], uint16(dx))
	binary.BigEndian.PutUint16(scroll[8:], uint16(dy))
	data := append([]byte{0, 0, 0, 1}, []byte{5, 0, 2, 128, 1, 144}...)
	data = append(data, scroll...)
	data = append(data, 4, 1, 0, 0, 0, 0, 0, 0x61)
	s.reliable(data)
	if len(scrolls) != 1 || scrolls[0] != [4]int{640, 400, -3, 57} {
		t.Fatalf("scrolls = %v", scrolls)
	}
	if len(inputs) != 2 || inputs[0][0] != 5 || inputs[1][0] != 4 {
		t.Fatalf("inputs = %v", inputs)
	}
}

// Without Scroll (a computer that only has notches) a stray 250 is dropped,
// and what follows it still arrives.
func TestPixelScrollWithoutScrollIsDropped(t *testing.T) {
	var inputs [][]byte
	s := &Session{cfg: Config{Input: func(msg []byte) error { inputs = append(inputs, msg); return nil }}}
	data := append([]byte{0, 0, 0, 1}, append(make([]byte, 10), 4, 1, 0, 0, 0, 0, 0, 0x61)...)
	data[4] = 250
	s.reliable(data)
	if len(inputs) != 1 || inputs[0][0] != 4 {
		t.Fatalf("inputs = %v", inputs)
	}
}

// The offer tells the viewer what the computer can do.
func TestOfferSaysFineScrollAndCursor(t *testing.T) {
	yes, no := true, false
	b, _ := json.Marshal(Signal{Type: "rtc", SDPType: "offer", FineScroll: true, Cursor: &yes})
	if !strings.Contains(string(b), `"fine_scroll":true`) || !strings.Contains(string(b), `"cursor":true`) {
		t.Fatalf("offer = %s", b)
	}
	b, _ = json.Marshal(Signal{Type: "rtc", SDPType: "offer", Cursor: &no})
	if strings.Contains(string(b), "fine_scroll") || !strings.Contains(string(b), `"cursor":false`) {
		t.Fatalf("offer = %s", b)
	}
}

// stamped is a press stamped at ms on the viewer, then its release, in one reliable message.
func stamped(seq uint32, ms uint32) []byte {
	data := binary.BigEndian.AppendUint32(nil, seq)
	data = append(data, 249, 0, 0, 0)
	data = binary.BigEndian.AppendUint32(data, ms)
	return append(data, 5, 1, 0, 10, 0, 20, 5, 0, 0, 10, 0, 20)
}

// 12-01, the owner's phone: taps made a second apart arrived 4–12 ms apart
// after the link stalled, and a Mac counted them as one triple click. Presses
// the person made apart are passed on as far apart (up to apartUpTo); a
// double tap stays a double tap; the stamp never reaches Input.
func TestBunchedTapsArriveAsFarApartAsTheyWereMade(t *testing.T) {
	var at []time.Time
	var kinds []byte
	s := &Session{cfg: Config{Input: func(msg []byte) error {
		kinds = append(kinds, msg[0])
		if msg[0] == 5 && msg[1] == 1 {
			at = append(at, time.Now())
		}
		return nil
	}}}
	start := time.Now()
	s.reliable(stamped(1, 1_000))
	s.reliable(stamped(2, 2_000)) // a second later on the phone: kept apartUpTo apart
	s.reliable(stamped(3, 2_150)) // a double tap's second press: at once
	s.reliable(stamped(4, 2_450)) // 300 ms after it: 300 ms
	if len(at) != 4 {
		t.Fatalf("presses %d, inputs %v", len(at), kinds)
	}
	for _, k := range kinds {
		if k != 5 {
			t.Fatalf("a stamp reached Input: %v", kinds)
		}
	}
	gaps := []time.Duration{at[1].Sub(at[0]), at[2].Sub(at[1]), at[3].Sub(at[2])}
	if gaps[0] < apartUpTo-20*time.Millisecond || gaps[1] < 130*time.Millisecond || gaps[1] > 250*time.Millisecond || gaps[2] < 280*time.Millisecond || gaps[2] > 400*time.Millisecond {
		t.Fatalf("gaps %v (from %v)", gaps, at[0].Sub(start))
	}
	// A press without a stamp (an older viewer) goes at once.
	before := time.Now()
	s.reliable(append([]byte{0, 0, 0, 5}, 5, 1, 0, 1, 0, 1, 5, 0, 0, 1, 0, 1))
	if d := time.Since(before); d > 50*time.Millisecond {
		t.Fatalf("an unstamped press waited %v", d)
	}
}

// A finger's second tap on the same button lands a few pixels from the first: it is still kept apart.
func TestABunchedTapAFewPixelsOffIsKeptApart(t *testing.T) {
	var at []time.Time
	s := &Session{cfg: Config{Input: func(msg []byte) error {
		if msg[0] == 5 && msg[1] == 1 {
			at = append(at, time.Now())
		}
		return nil
	}}}
	tap := func(seq, ms uint32, x, y uint16) []byte {
		data := binary.BigEndian.AppendUint32(nil, seq)
		data = append(data, 249, 0, 0, 0)
		data = binary.BigEndian.AppendUint32(data, ms)
		data = append(data, 5, 1)
		data = binary.BigEndian.AppendUint16(data, x)
		data = binary.BigEndian.AppendUint16(data, y)
		data = append(data, 5, 0)
		data = binary.BigEndian.AppendUint16(data, x)
		data = binary.BigEndian.AppendUint16(data, y)
		return data
	}
	s.reliable(tap(1, 1_000, 500, 300))
	s.reliable(tap(2, 1_300, 509, 306)) // the same button, 300 ms later on the phone, arriving at once
	s.reliable(tap(3, 1_600, 900, 600)) // another button: at once
	if len(at) != 3 {
		t.Fatalf("presses %d", len(at))
	}
	if gap := at[1].Sub(at[0]); gap < 280*time.Millisecond {
		t.Fatalf("a second tap on the same button came %v after the first", gap)
	}
	if gap := at[2].Sub(at[1]); gap > 60*time.Millisecond {
		t.Fatalf("a tap elsewhere waited %v", gap)
	}
}

func TestOfferSaysStamps(t *testing.T) {
	b, _ := json.Marshal(Signal{Type: "rtc", SDPType: "offer", Stamps: true})
	if !strings.Contains(string(b), `"stamps":true`) {
		t.Fatalf("offer = %s", b)
	}
}
