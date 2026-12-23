//go:build darwin && !screenfake

package screen

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/screencast"
)

// The Mac's pasteboard as the person's clipboard, against the Mac's own
// pbcopy and pbpaste. What it held is put back.
func TestMacClipboardBothWays(t *testing.T) {
	board, ok := systemClipboard().(*macClipboard)
	if !ok {
		t.Skip("no pasteboard here")
	}
	if held, ok := board.read(); ok {
		t.Cleanup(func() { _ = board.Set(held) })
	}
	utf8 := append(os.Environ(), "LC_CTYPE=UTF-8")
	if err := board.Set(screencast.Clip{Text: "你好 hi 👋"}); err != nil {
		t.Fatal(err)
	}
	paste := exec.Command("pbpaste")
	paste.Env = utf8
	if out, err := paste.Output(); err != nil || string(out) != "你好 hi 👋" {
		t.Skipf("no pasteboard server for this process: pbpaste said %q, %v", out, err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	copied := make(chan screencast.Clip, 4)
	go board.Watch(ctx, func(read func() (screencast.Clip, bool)) {
		if clip, ok := read(); ok {
			copied <- clip
		}
	})
	time.Sleep(2 * clipboardEvery)
	if err := board.Set(screencast.Clip{Text: "the person's own paste"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * clipboardEvery)
	pbcopy := exec.Command("pbcopy")
	pbcopy.Env, pbcopy.Stdin = utf8, strings.NewReader("从远端")
	if err := pbcopy.Run(); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-copied:
		if got.Text != "从远端" {
			t.Fatalf("heard %q, want what pbcopy copied", got.Text)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a copy on the Mac was not heard")
	}

	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 9, 7))); err != nil {
		t.Fatal(err)
	}
	if err := board.Set(screencast.Clip{PNG: picture.Bytes()}); err != nil {
		t.Fatal(err)
	}
	if got, ok := board.read(); !ok || !bytes.Equal(got.PNG, picture.Bytes()) {
		t.Fatalf("the picture came back as %d bytes, want %d", len(got.PNG), picture.Len())
	}
}
