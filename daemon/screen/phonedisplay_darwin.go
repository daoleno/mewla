//go:build darwin && !screenfake

package screen

import (
	"context"
	"errors"
	"fmt"
	"sync"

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
}

const (
	// configureForAppOnly: the change lasts until this process ends.
	configureForAppOnly = 0
	// nullDisplay (kCGNullDirectDisplay) as a master ends a display's mirroring.
	nullDisplay = 0
	// phoneDisplayScale is desktop points per point of the phone's view.
	phoneDisplayScale = 2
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

// phoneDisplay is the phone-shaped display and the mirroring that makes it
// the desktop, until Close.
type phoneDisplay struct {
	vd *virtualDisplay
	// mirrors are the displays made to mirror it.
	mirrors []uint32
	once    sync.Once
}

// newPhoneDisplay makes the desktop w x h points of the phone's view (each
// doubled) and every other display a mirror of it.
func newPhoneDisplay(w, h int) (*phoneDisplay, error) {
	if w <= 0 || h <= 0 {
		return nil, errors.New("the phone's view has no size")
	}
	if err := loadPhoneDisplay(); err != nil {
		return nil, err
	}
	others, err := activeDisplays()
	if err != nil {
		return nil, err
	}
	vd, err := newVirtualDisplay("Mewla Phone", w*phoneDisplayScale, h*phoneDisplayScale, 60, false)
	if err != nil {
		return nil, err
	}
	p := &phoneDisplay{vd: vd}
	var config uintptr
	if code := pdLib.begin(&config); code != 0 {
		vd.Close()
		return nil, fmt.Errorf("couldn't change the display layout (%d)", code)
	}
	for _, d := range others {
		if d.ID == vd.ID {
			continue
		}
		if code := pdLib.mirror(config, d.ID, vd.ID); code != 0 {
			pdLib.cancel(config)
			vd.Close()
			return nil, fmt.Errorf("couldn't mirror display %d (%d)", d.ID, code)
		}
		p.mirrors = append(p.mirrors, d.ID)
	}
	if code := pdLib.complete(config, configureForAppOnly); code != 0 {
		vd.Close()
		return nil, fmt.Errorf("couldn't apply the display layout (%d)", code)
	}
	return p, nil
}

// ID is the phone-shaped display's number, the one to capture.
func (p *phoneDisplay) ID() uint32 { return p.vd.ID }

// Close ends the mirroring and removes the display; windows go back.
func (p *phoneDisplay) Close() {
	p.once.Do(func() {
		var config uintptr
		if len(p.mirrors) > 0 && pdLib.begin(&config) == 0 {
			for _, id := range p.mirrors {
				pdLib.mirror(config, id, nullDisplay)
			}
			if pdLib.complete(config, configureForAppOnly) != 0 {
				pdLib.cancel(config)
			}
		}
		p.vd.Close()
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
