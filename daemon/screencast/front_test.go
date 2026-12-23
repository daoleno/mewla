package screencast

import (
	"bytes"
	"context"
	"encoding/binary"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
)

// The viewer hears when a terminal comes to the front and when it goes, and
// nothing before it says that it listens.
func TestTheViewerHearsOfATerminalInFront(t *testing.T) {
	if _, _, err := findEncoder(); err != nil {
		t.Skip(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var front atomic.Bool
	front.Store(true)
	var asked atomic.Int32
	session, viewer, _, channels, _, _, _ := startViewer(ctx, t, webrtc.Configuration{}, nil, func(c *Config) {
		c.Terminal = func() bool { asked.Add(1); return front.Load() }
	})
	defer session.Close()
	defer viewer.Close()
	var input *webrtc.DataChannel
	for input == nil {
		select {
		case dc := <-channels:
			if dc.Label() == "input" {
				input = dc
			}
		case <-ctx.Done():
			t.Fatal("the input channel did not open")
		}
	}
	heard := make(chan []byte, 4)
	input.OnMessage(func(m webrtc.DataChannelMessage) { heard <- m.Data })
	time.Sleep(3 * terminalEvery)
	if n := asked.Load(); n != 0 || len(heard) != 0 {
		t.Fatalf("asked %d times for a viewer that doesn't listen", n)
	}
	_ = input.Send(append(binary.BigEndian.AppendUint32(nil, 1), clipboardMessage, 3, clipHello, 0, 0, 0, 0, 0))
	for _, now := range []bool{true, false, true} {
		front.Store(now)
		want := []byte{terminalMessage, 0}
		if now {
			want[1] = 1
		}
		select {
		case got := <-heard:
			if !bytes.Equal(got, want) {
				t.Fatalf("heard %v, want %v", got, want)
			}
		case <-ctx.Done():
			t.Fatalf("never heard %v", want)
		}
	}
	time.Sleep(3 * terminalEvery)
	if len(heard) != 0 {
		t.Fatal("said again with no change")
	}
}
