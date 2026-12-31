package main

import (
	"errors"
	"image"

	"github.com/daoleno/mewla/daemon/agentuse"
	"github.com/daoleno/mewla/daemon/browser"
	"github.com/daoleno/mewla/daemon/vdisplay"
)

// windowReflower lays an agent's browser window on the agent screen out for a
// phone, through the Mewla extension in the agent browser.
type windowReflower struct {
	bridge  *agentuse.Bridge
	browser *browser.Manager
}

var errNoWindow = errors.New("the agent has no browser window")

func (r windowReflower) Reflow(worker string, at image.Point, width, height int, zoom float64) (image.Rectangle, string, error) {
	key := r.browser.WindowKey(worker)
	if key == "" {
		return image.Rectangle{}, "", errNoWindow
	}
	return reflowPage(r.bridge, key, image.Rect(at.X, at.Y, at.X+width, at.Y+height), zoom)
}

// reflowPage asks the extension to give the page of window key the area content, zoomed by zoom. An extension too old
// for a zoomed page says vdisplay.ErrNoPageZoom.
func reflowPage(bridge *agentuse.Bridge, key string, content image.Rectangle, zoom float64) (image.Rectangle, string, error) {
	got, err := bridge.Reflow(key, agentuse.WindowBounds{Left: content.Min.X, Top: content.Min.Y, Width: content.Dx(), Height: content.Dy()}, zoom)
	if errors.Is(err, agentuse.ErrNoZoom) {
		return image.Rectangle{}, "", vdisplay.ErrNoPageZoom
	}
	if err != nil {
		return image.Rectangle{}, "", err
	}
	c := got.Content
	return image.Rect(c.Left, c.Top, c.Left+c.Width, c.Top+c.Height), got.Host, nil
}

// Page is where the page is on the screen while the window is laid out for nobody.
func (r windowReflower) Page(worker string) (image.Rectangle, error) {
	key := r.browser.WindowKey(worker)
	if key == "" {
		return image.Rectangle{}, errNoWindow
	}
	c, err := r.bridge.Page(key)
	return image.Rect(c.Left, c.Top, c.Left+c.Width, c.Top+c.Height), err
}

// PinAside sets the page size the agent pinned aside for the person's view, or puts it back.
func (r windowReflower) PinAside(worker string, aside bool) error {
	key := r.browser.WindowKey(worker)
	if key == "" {
		return errNoWindow
	}
	return r.bridge.PinAside(key, aside)
}

func (r windowReflower) Restore(worker string) error {
	key := r.browser.WindowKey(worker)
	if key == "" {
		return nil // the window is gone: nothing to put back
	}
	_, err := r.bridge.Reflow(key, agentuse.WindowBounds{}, 0)
	return err
}
