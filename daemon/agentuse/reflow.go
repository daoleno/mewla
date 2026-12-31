package agentuse

import (
	"errors"
	"fmt"
	"time"
)

// Reflow: while the person views an agent's window from a phone, the window is
// laid out for the phone. The extension makes it the phone's shape (a real
// window, content bounds in the screen's pixels) and draws its page larger, so the
// page lays itself out at the phone's width and is drawn sharp; restoring puts back the window's bounds and scale.
// The page sees what a person zooming a desktop window would make it see. While the agent's tools hold the tab the
// scale is DevTools' own, which holds over navigations; any other tab is zoomed (extension/background.js, _fit).

// reflowVersion is the first extension version that reflows a window.
const reflowVersion = "0.4.0"

// frontVersion is the first extension version that brings a window onto the
// person's screen and leaves it the focus there.
const frontVersion = "0.4.6"

// zoomVersion is the first extension version whose agent takes whole screenshots of a zoomed page.
const zoomVersion = "0.4.11"

// asideVersion is the first extension version that says where the page is in its window (Page) and sets a page size the
// agent pinned aside (PinAside).
const asideVersion = "0.4.15"

// ErrNoAside means the extension in Chrome predates Page and PinAside.
var ErrNoAside = errors.New("the Mewla extension in Chrome is too old to say where a page is or to set its pinned size aside")

// ErrNoZoom means the extension in Chrome predates a page zoomed for a view while its agent works on it: the agent's
// screenshots would be a corner of the page. The page is laid out at its own size until the extension reloads.
var ErrNoZoom = errors.New("the Mewla extension in Chrome is too old to zoom a page its agent works on")

// ErrNoFront means the extension in Chrome predates Front.
var ErrNoFront = errors.New("the Mewla extension in Chrome is too old to bring a window onto this screen: reload it in Chrome")

// ErrNoReflow means the extension in Chrome predates reflow.
var ErrNoReflow = errors.New("the Mewla extension in Chrome is too old to lay a window out for the phone")

// reflowTimeout bounds one reflow: a window change and a zoom.
const reflowTimeout = 6 * time.Second

// Reflowed is the window as the extension left it.
type Reflowed struct {
	// Content is the page's area in the screen's pixels, the part the person sees.
	Content WindowBounds
	// Host is the host name of the page in the window's active tab.
	Host string
}

// Reflow lays the window with connection id out for a screen: its page's
// content takes content (the screen's pixels), zoomed by zoom. zoom 0 restores
// the window to its place and its zoom to the page's own.
func (b *Bridge) Reflow(id string, content WindowBounds, zoom float64) (Reflowed, error) {
	return b.reflow(id, content, zoom, false)
}

// Front brings the window with connection id onto the person's own screen at
// content (the screen's pixels), at its page's own zoom, in front and with the
// focus: a page left for the person, who is at this computer. Reflow with zoom
// 0 puts it back.
func (b *Bridge) Front(id string, content WindowBounds) (Reflowed, error) {
	return b.reflow(id, content, 1, true)
}

func (b *Bridge) reflow(id string, content WindowBounds, zoom float64, front bool) (Reflowed, error) {
	b.mu.Lock()
	host := b.host
	if _, agent := b.open[id]; agent {
		host = b.agentHost
	}
	if host == nil {
		b.mu.Unlock()
		return Reflowed{}, ErrNoExtensionHost
	}
	if versionOlder(host.version, reflowVersion) {
		b.mu.Unlock()
		return Reflowed{}, ErrNoReflow
	}
	if zoom > 1 && versionOlder(host.version, zoomVersion) {
		b.mu.Unlock()
		return Reflowed{}, ErrNoZoom
	}
	if front && versionOlder(host.version, frontVersion) {
		b.mu.Unlock()
		return Reflowed{}, ErrNoFront
	}
	b.mu.Unlock()
	msg := hostMessage{Type: "reflow", ID: id, Zoom: zoom, Front: front}
	if zoom > 0 {
		bounds := content
		msg.Bounds = &bounds
	}
	return b.askWindow(host, msg)
}

// Page says where the page of the window with connection id is, in the screen's pixels: the window without its tabs and address.
func (b *Bridge) Page(id string) (WindowBounds, error) {
	host, err := b.asideHost(id)
	if err != nil {
		return WindowBounds{}, err
	}
	got, err := b.askWindow(host, hostMessage{Type: "where", ID: id})
	return got.Content, err
}

// PinAside sets the page size the agent pinned in the window with connection id aside, so the page takes its window's
// size again, or puts it back.
func (b *Bridge) PinAside(id string, aside bool) error {
	host, err := b.asideHost(id)
	if err != nil {
		return err
	}
	_, err = b.askWindow(host, hostMessage{Type: "aside", ID: id, Aside: aside})
	return err
}

func (b *Bridge) asideHost(id string) (*bridgeHost, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	host := b.host
	if _, agent := b.open[id]; agent {
		host = b.agentHost
	}
	if host == nil {
		return nil, ErrNoExtensionHost
	}
	if versionOlder(host.version, asideVersion) {
		return nil, ErrNoAside
	}
	return host, nil
}

// askWindow asks the extension something of a window, and waits for its answer.
func (b *Bridge) askWindow(host *bridgeHost, msg hostMessage) (Reflowed, error) {
	b.mu.Lock()
	b.nextID++
	msg.Req = fmt.Sprintf("r%s-%d", b.run, b.nextID)
	ch := make(chan hostMessage, 1)
	if b.replies == nil {
		b.replies = map[string]chan hostMessage{}
	}
	b.replies[msg.Req] = ch
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		delete(b.replies, msg.Req)
		b.mu.Unlock()
	}()
	if err := host.send(msg); err != nil {
		return Reflowed{}, err
	}
	select {
	case m := <-ch:
		if m.Message != "" {
			return Reflowed{}, errors.New(m.Message)
		}
		out := Reflowed{Host: m.Host}
		if m.Bounds != nil {
			out.Content = *m.Bounds
		}
		return out, nil
	case <-time.After(reflowTimeout):
		return Reflowed{}, errors.New("the Mewla extension did not lay the window out in time")
	}
}

// reflowReply hands an extension's reflowed answer to the Reflow waiting for it.
func (b *Bridge) reflowReply(m hostMessage) {
	b.mu.Lock()
	ch := b.replies[m.Req]
	b.mu.Unlock()
	if ch == nil {
		return
	}
	select {
	case ch <- m:
	default:
	}
}

// pageHost hears a reflowed window's page change host.
func (b *Bridge) pageHost(m hostMessage) {
	if b.PageHost != nil {
		b.PageHost(m.ID, m.Host)
	}
}
