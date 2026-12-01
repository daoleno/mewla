//go:build darwin && !screenfake

package screen

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/ebitengine/purego"
)

// A phone-shaped desktop: while a phone views and controls this Mac's own
// screen, the Mac lays itself out for the phone instead of the phone
// shrinking a 16:10 desktop. A virtual display of the phone's shape (two
// desktop points per point of the phone's view, so text is twice the size it
// is at fit) becomes the main display, every other display mirrors it, and
// that display is what the phone sees. Someone at the Mac sees the same
// desktop, letterboxed. The view ending puts it all back; so does this
// process ending, since the change is made for this app only
// (kCGConfigureForAppOnly) and the virtual display goes with it.

// The display configuration calls (CoreGraphics' Quartz Display Services).
var pdLib struct {
	once     sync.Once
	err      error
	begin    func(config *uintptr) int32
	mirror   func(config uintptr, display, master uint32) int32
	complete func(config uintptr, option uint32) int32
	cancel   func(config uintptr) int32
	restore  func()
}

const (
	// configureForAppOnly: the change lasts until this process ends.
	configureForAppOnly = 0
	// nullDisplay (kCGNullDirectDisplay) as a master ends a display's mirroring.
	nullDisplay = 0
	// phoneDisplayScale is desktop points per point of the phone's view.
	phoneDisplayScale = 2
	// phoneSettle is how long the window server takes to move the windows
	// onto a new main display.
	phoneSettle = 300 * time.Millisecond
)

func loadPhoneDisplay() error {
	pdLib.once.Do(func() {
		if err := loadVDisplay(); err != nil {
			pdLib.err = err
			return
		}
		cg, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			pdLib.err = err
			return
		}
		for _, fn := range []struct {
			ptr  any
			name string
		}{
			{&pdLib.begin, "CGBeginDisplayConfiguration"},
			{&pdLib.mirror, "CGConfigureDisplayMirrorOfDisplay"},
			{&pdLib.complete, "CGCompleteDisplayConfiguration"},
			{&pdLib.cancel, "CGCancelDisplayConfiguration"},
			{&pdLib.restore, "CGRestorePermanentDisplayConfiguration"},
		} {
			if _, err := purego.Dlsym(cg, fn.name); err != nil {
				pdLib.err = fmt.Errorf("no %s", fn.name)
				return
			}
			purego.RegisterLibFunc(fn.ptr, cg, fn.name)
		}
	})
	return pdLib.err
}

// phoneLayout is the phone-shaped display and the mirroring that makes it
// the desktop, until Close. It lives in the process that made it (see phoneDisplay).
type phoneLayout struct {
	vd *virtualDisplay
	// mirrors are the displays made to mirror it.
	mirrors []uint32
	// windows are every window with its frame before, put back on Close;
	// fitted is how many of them were shrunk to fit it.
	windows []placed
	fitted  int
	once    sync.Once
}

// layOutPhone makes the desktop w x h points of the phone's view (each
// doubled) and every other display a mirror of it.
func layOutPhone(w, h int) (*phoneLayout, error) {
	if w <= 0 || h <= 0 {
		return nil, errors.New("the phone's view has no size")
	}
	if err := loadPhoneDisplay(); err != nil {
		return nil, err
	}
	// A sleeping built-in display is not in the active list: the phone's display would be laid out beside it, not as
	// the desktop, and, closed, would stay online until the display woke, so the next layout was refused (reproduced
	// on a MacBook, 11-30). The display is woken first; one that stays off (a closed lid with no external display)
	// is no desktop to lay out.
	if !awakenDisplay(displayWakeWait) {
		return nil, ErrShapeDisplayAsleep
	}
	others, err := activeDisplays()
	if err != nil {
		return nil, err
	}
	windows := rememberWindows()
	vd, err := newVirtualDisplay("Mewla Phone", w*phoneDisplayScale, h*phoneDisplayScale, 60, false)
	if err != nil {
		putBackWindows(windows)
		return nil, err
	}
	p := &phoneLayout{vd: vd, windows: windows}
	fail := func(err error) (*phoneLayout, error) {
		// What the window server showed, for the next time a layout is refused (11-30: 1001, three times, on a
		// MacBook, each after the first layout of the process).
		log.Printf("screen: phone layout %dx%d refused: %v; %s", w, h, err, describeDisplays())
		vd.Close()
		putBackWindows(p.windows)
		return nil, err
	}
	var config uintptr
	if code := pdLib.begin(&config); code != 0 {
		return fail(fmt.Errorf("couldn't change the display layout (%d)", code))
	}
	for _, d := range others {
		if d.ID == vd.ID {
			continue
		}
		if code := pdLib.mirror(config, d.ID, vd.ID); code != 0 {
			pdLib.cancel(config)
			return fail(fmt.Errorf("couldn't mirror display %d (%d)", d.ID, code))
		}
		p.mirrors = append(p.mirrors, d.ID)
	}
	if code := pdLib.complete(config, configureForAppOnly); code != 0 {
		return fail(fmt.Errorf("couldn't apply the display layout (%d)", code))
	}
	// The window server moves the windows onto the new desktop a moment
	// later; then those too large for it are fitted.
	time.Sleep(phoneSettle)
	if displays, err := activeDisplays(); err == nil {
		for _, d := range displays {
			if d.ID == vd.ID {
				p.fitted = fitWindows(p.windows, d.Bounds)
			}
		}
	}
	return p, nil
}

// describeDisplays says what the window server shows, for a log line when a layout is refused.
func describeDisplays() string {
	out := "displays:"
	displays, err := activeDisplays()
	if err != nil {
		return out + " unknown"
	}
	for _, d := range displays {
		out += fmt.Sprintf(" %d(main=%t %v)", d.ID, d.Main, d.Bounds)
	}
	asleep := false
	if loadMac() == nil {
		asleep = mac.CGDisplayIsAsleep(mac.CGMainDisplayID())
	}
	return fmt.Sprintf("%s; main asleep %t", out, asleep)
}

// ID is the phone-shaped display's number, the one to capture.
func (p *phoneLayout) ID() uint32 { return p.vd.ID }

// Close puts the person's own display layout back (their saved one: ending
// the mirroring alone leaves the built-in display in the mode the mirror set
// chose) and removes the display; once the window server has moved the
// windows back, each is put where it was, at its size.
func (p *phoneLayout) Close() {
	p.once.Do(func() {
		pdLib.restore()
		p.vd.Close()
		if len(p.windows) > 0 {
			time.Sleep(phoneSettle)
		}
		putBackWindows(p.windows)
	})
}

// shapedSession is a capture of the phone-shaped display; closing it puts the
// desktop back.
type shapedSession struct {
	Session
	display *phoneDisplay
}

func (s *shapedSession) Close() error {
	err := s.Session.Close()
	s.display.Close()
	return err
}

// Settle waits, after Close, until the displays are back as they were before the phone-shaped desktop (a desktop
// whose helper died is put back by the system, part way for a moment).
func (s *shapedSession) Settle() {
	settleDisplays(s.display.before, displaysSettleWait)
}

// StartShaped captures this Mac's screen laid out as a phone's view of w x h
// points (phoneDisplay). An error leaves the desktop as it was.
func (b *macBackend) StartShaped(ctx context.Context, w, h int) (Session, error) {
	display, err := newPhoneDisplay(w, h)
	if err != nil {
		return nil, err
	}
	session, err := b.startOn(ctx, display.ID())
	if err != nil {
		display.Close()
		return nil, err
	}
	return &shapedSession{Session: session, display: display}, nil
}
