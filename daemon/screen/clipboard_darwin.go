//go:build darwin && !screenfake

package screen

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"github.com/daoleno/mewla/daemon/screencast"
	"github.com/ebitengine/purego/objc"
)

// clipboardEvery is how often the pasteboard is asked whether it changed
// while a view is open: macOS tells nobody, and its count is all it takes.
const clipboardEvery = 200 * time.Millisecond

const pasteboardPNG = "public.png"

// macClipboard is the Mac's general pasteboard, as its apps copy and paste.
type macClipboard struct {
	mu   sync.Mutex
	ours int64 // the change count of the last Set
}

var theMacClipboard = &macClipboard{}

func systemClipboard() screencast.Clipboard {
	if loadMac() != nil {
		return nil
	}
	return theMacClipboard
}

func generalPasteboard() objc.ID {
	return objc.ID(objc.GetClass("NSPasteboard")).Send(objc.RegisterName("generalPasteboard"))
}

// Set replaces what the pasteboard holds, as a copy on the Mac does.
func (m *macClipboard) Set(clip screencast.Clip) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	ok := false
	withPool(func() {
		board := generalPasteboard()
		if board == 0 {
			return
		}
		board.Send(objc.RegisterName("clearContents"))
		if clip.Text != "" {
			ok = objc.Send[bool](board, objc.RegisterName("setString:forType:"), nsString(clip.Text), nsString(pasteboardText))
		} else if len(clip.PNG) > 0 {
			data := objc.ID(objc.GetClass("NSData")).Send(objc.RegisterName("dataWithBytes:length:"), unsafe.Pointer(&clip.PNG[0]), uint64(len(clip.PNG)))
			ok = objc.Send[bool](board, objc.RegisterName("setData:forType:"), data, nsString(pasteboardPNG))
			runtime.KeepAlive(clip.PNG)
		}
		m.ours = objc.Send[int64](board, objc.RegisterName("changeCount"))
	})
	if !ok {
		return errors.New("the pasteboard didn't take it")
	}
	return nil
}

// Watch hears each copy made on the Mac.
func (m *macClipboard) Watch(ctx context.Context, changed func(read func() (screencast.Clip, bool))) {
	last := m.count()
	tick := time.NewTicker(clipboardEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		now := m.count()
		if now == last {
			continue
		}
		last = now
		m.mu.Lock()
		mine := now == m.ours
		m.mu.Unlock()
		if !mine {
			changed(m.read)
		}
	}
}

func (m *macClipboard) count() (n int64) {
	withPool(func() { n = objc.Send[int64](generalPasteboard(), objc.RegisterName("changeCount")) })
	return n
}

// read is the pasteboard's text, or its picture as PNG (a Mac app copies one
// as TIFF as often).
func (m *macClipboard) read() (clip screencast.Clip, ok bool) {
	withPool(func() {
		board := generalPasteboard()
		if text := board.Send(objc.RegisterName("stringForType:"), nsString(pasteboardText)); text != 0 {
			clip.Text = objc.Send[string](text, objc.RegisterName("UTF8String"))
			if clip.Text != "" {
				ok = true
				return
			}
		}
		data := board.Send(objc.RegisterName("dataForType:"), nsString(pasteboardPNG))
		if data == 0 {
			tiff := board.Send(objc.RegisterName("dataForType:"), nsString("public.tiff"))
			if tiff == 0 {
				return
			}
			rep := objc.ID(objc.GetClass("NSBitmapImageRep")).Send(objc.RegisterName("imageRepWithData:"), tiff)
			if rep == 0 {
				return
			}
			const png = 4 // NSBitmapImageFileTypePNG
			data = rep.Send(objc.RegisterName("representationUsingType:properties:"), uint64(png), objc.ID(objc.GetClass("NSDictionary")).Send(objc.RegisterName("dictionary")))
		}
		if data == 0 {
			return
		}
		n := objc.Send[uint64](data, objc.RegisterName("length"))
		if n == 0 || n > screencast.ClipboardMax {
			return
		}
		clip.PNG = make([]byte, n)
		data.Send(objc.RegisterName("getBytes:length:"), unsafe.Pointer(&clip.PNG[0]), n)
		ok = true
	})
	return clip, ok
}
