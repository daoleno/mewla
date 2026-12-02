//go:build darwin && !screenfake

package screen

import (
	"context"
	"errors"
	"fmt"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

var glanceLib struct {
	once  sync.Once
	ok    bool
	urlOf func(url uintptr) uintptr // CFURLGetString: not the caller's to release
	attrs map[string]uintptr
	// secure is Carbon's IsSecureEventInputEnabled; nil where it can't load.
	secure func() bool
}

var selSubstringFromIndex = objc.RegisterName("substringFromIndex:")

func loadGlance() bool {
	if !loadApps() {
		return false
	}
	glanceLib.once.Do(func() {
		cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			return
		}
		purego.RegisterLibFunc(&glanceLib.urlOf, cf, "CFURLGetString")
		if carbon, err := purego.Dlopen("/System/Library/Frameworks/Carbon.framework/Carbon", purego.RTLD_NOW|purego.RTLD_GLOBAL); err == nil {
			if _, err := purego.Dlsym(carbon, "IsSecureEventInputEnabled"); err == nil {
				purego.RegisterLibFunc(&glanceLib.secure, carbon, "IsSecureEventInputEnabled")
			}
		}
		glanceLib.attrs = map[string]uintptr{}
		for _, name := range []string{"AXMainWindow", "AXDocument", "AXURL", "AXSelectedText"} {
			ref := axLib.createString(0, name, cfStringEncodingUTF8)
			if ref == 0 {
				return
			}
			glanceLib.attrs[name] = ref
		}
		glanceLib.ok = true
	})
	return glanceLib.ok
}

func glanceCopy(element uintptr, attribute string) uintptr {
	var value uintptr
	if axLib.copyAttribute(element, glanceLib.attrs[attribute], &value) != 0 {
		return 0
	}
	return value
}

// GlanceWindow reads the app's window at bounds (its focused or main window
// when none matches): its title, its page's address, the selected text and
// its elements, with long text kept whole up to glanceFieldMax.
func (b *macBackend) GlanceWindow(ctx context.Context, pid int, bounds image.Rectangle) (glanceRead, error) {
	if !loadGlance() {
		return glanceRead{}, ErrNoElements
	}
	var read glanceRead
	var err error
	withPool(func() { read, err = glanceWindow(ctx, pid, bounds) })
	return read, err
}

func glanceWindow(ctx context.Context, pid int, bounds image.Rectangle) (glanceRead, error) {
	app := appsLib.createApplication(int32(pid))
	if app == 0 {
		return glanceRead{}, fmt.Errorf("couldn't reach the app with pid %d", pid)
	}
	defer axLib.release(app)
	axLib.setTimeout(app, 1)
	window, err := glanceWindowOf(app, bounds)
	if err != nil {
		return glanceRead{}, err
	}
	defer axLib.release(window)
	read := glanceRead{Window: axString(window, "AXTitle"), URL: glanceURL(window)}
	tree := ElementTree{}
	keep := func(element uintptr, e *Element) bool {
		// cfString stops at axLongString: a longer field (a terminal's
		// scrollback, a long message) is read again, keeping its end.
		if !e.secureField() && len(e.Value) >= axLongString {
			if value, code := axCopy(element, "AXValue"); code == 0 && value != 0 {
				e.Value = cfStringEnd(value, glanceFieldMax)
				axLib.release(value)
			}
		}
		if read.URL == "" && e.Role == "AXWebArea" {
			read.URL = glanceURL(element)
		}
		return true
	}
	walkElements(ctx, &tree, window, elementsRead, time.Now().Add(axBudget), keep)
	read.Elements, read.Truncated = tree.Elements, tree.Truncated
	if focusedEl, code := axCopy(app, "AXFocusedUIElement"); code == 0 && focusedEl != 0 {
		role := axString(focusedEl, "AXRole")
		sub := axString(focusedEl, "AXSubrole")
		if role != "AXSecureTextField" && sub != "AXSecureTextField" {
			if value := glanceCopy(focusedEl, "AXSelectedText"); value != 0 {
				if axLib.typeID(value) == axLib.stringTypeID() {
					read.Selected = cfStringEnd(value, glanceFieldMax)
				}
				axLib.release(value)
			}
		}
		axLib.release(focusedEl)
	}
	return read, nil
}

// glanceWindowOf is the app's window with these bounds, else its focused or
// main window; the caller releases it.
func glanceWindowOf(app uintptr, bounds image.Rectangle) (uintptr, error) {
	windows, code := axCopy(app, "AXWindows")
	if code == axErrorAPIDisabled {
		return 0, ErrPermissions
	}
	if code == 0 && windows != 0 {
		defer axLib.release(windows)
		if axLib.typeID(windows) == axLib.arrayTypeID() {
			for i, n := int64(0), axLib.arrayCount(windows); i < n; i++ {
				w := axLib.arrayAt(windows, i)
				slots, done := axReadMany(w, axLib.walkSet)
				frame := cfFrame(slots[3], slots[4])
				done()
				if !bounds.Empty() && frame == bounds {
					return appsLib.retain(w), nil
				}
			}
		}
	}
	if w, code := axCopy(app, "AXFocusedWindow"); code == 0 && w != 0 {
		return w, nil
	}
	if w := glanceCopy(app, "AXMainWindow"); w != 0 {
		return w, nil
	}
	return 0, errors.New("it has no window to read")
}

// glanceURL is an element's address: AXURL (a web area), else AXDocument (a
// window's document or page), as text.
func glanceURL(element uintptr) string {
	for _, name := range []string{"AXURL", "AXDocument"} {
		value := glanceCopy(element, name)
		if value == 0 {
			continue
		}
		text := ""
		if axLib.typeID(value) == axLib.stringTypeID() {
			text = cfString(value)
		} else if s := glanceLib.urlOf(value); s != 0 {
			text = cfString(s)
		}
		axLib.release(value)
		if text != "" {
			return text
		}
	}
	return ""
}

// cfStringEnd is a string's text, its last max characters when longer.
func cfStringEnd(ref uintptr, max int) string {
	if axLib.typeID(ref) != axLib.stringTypeID() {
		return ""
	}
	str := objc.ID(ref)
	prefix := ""
	if n := axLib.stringLength(ref); n > int64(max) {
		str = str.Send(selSubstringFromIndex, uint64(n-int64(max)))
		prefix = "…"
	}
	return prefix + objc.Send[string](str, selUTF8String)
}

// WindowPNG is a picture of one window alone, as screencapture takes it
// (Mewla's Screen Recording grant covers its child); the window's shadow is
// left out.
func (b *macBackend) WindowPNG(ctx context.Context, window uint32) ([]byte, error) {
	if window == 0 {
		return nil, errors.New("no window")
	}
	if !b.captureAllowed(ctx) {
		return nil, ErrPermissions
	}
	dir, err := os.MkdirTemp("", "mewla-glance-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "window.png")
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/sbin/screencapture", "-x", "-o", "-t", "png", "-l", strconv.FormatUint(uint64(window), 10), path)
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("screencapture: %v: %s", err, out)
	}
	return os.ReadFile(path)
}

// SecureInput says whether secure input is on: a password field anywhere has
// the keyboard. Unknown reads as on, so nothing is read then.
func (b *macBackend) SecureInput() bool {
	if !loadGlance() || glanceLib.secure == nil {
		return true
	}
	return glanceLib.secure()
}

var _ glancer = (*macBackend)(nil)
var _ secureInputReader = (*macBackend)(nil)
