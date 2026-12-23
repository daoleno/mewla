//go:build linux

package vdisplay

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/screencast"
)

// The person's clipboard on a real agent screen: what they paste reaches a
// program there, and what a program there copies can be read, text in any
// language and a picture too long for one X request.
func TestClipboardBothWaysOnTheAgentScreen(t *testing.T) {
	d := startDisplay(t)
	person, err := startClipboard(d)
	if err != nil {
		t.Fatal(err)
	}
	defer person.close()
	program, err := startClipboard(d)
	if err != nil {
		t.Fatal(err)
	}
	defer program.close()

	picture := bytes.Repeat([]byte("0123456789abcdef"), 40_000) // 640 KB
	for _, clip := range []screencast.Clip{{Text: "你好 hi 👋"}, {Text: strings.Repeat("长", 200_000)}, {PNG: picture}} {
		if err := person.Set(clip); err != nil {
			t.Fatal(err)
		}
		got, ok := program.read()
		if !ok || got.Text != clip.Text || !bytes.Equal(got.PNG, clip.PNG) {
			t.Fatalf("a program pasted %d bytes of text and %d of a picture (ok %v), want %d and %d", len(got.Text), len(got.PNG), ok, len(clip.Text), len(clip.PNG))
		}
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	copied := make(chan screencast.Clip, 4)
	go person.Watch(ctx, func(read func() (screencast.Clip, bool)) {
		if clip, ok := read(); ok {
			copied <- clip
		}
	})
	for range 100 { // the watch is on
		person.mu.Lock()
		n := len(person.watchers)
		person.mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := person.Set(screencast.Clip{Text: "the person's own paste"}); err != nil {
		t.Fatal(err)
	}
	for _, clip := range []screencast.Clip{{Text: "从远端"}, {PNG: picture}} {
		if err := program.Set(clip); err != nil {
			t.Fatal(err)
		}
		select {
		case got := <-copied:
			if got.Text != clip.Text || !bytes.Equal(got.PNG, clip.PNG) {
				t.Fatalf("read %q and %d bytes of a picture, want %q and %d", got.Text, len(got.PNG), clip.Text, len(clip.PNG))
			}
		case <-time.After(10 * time.Second):
			t.Fatal("a program's copy was not heard")
		}
	}
	if len(copied) != 0 {
		t.Fatal("a paste of the person's was heard as a copy")
	}
}
