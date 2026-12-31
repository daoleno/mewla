package vdisplay

import (
	"bytes"
	"context"
	"image"
	"io"
	"time"

	"github.com/daoleno/mewla/daemon/agentstep"
	"github.com/daoleno/mewla/daemon/screencast"
)

// IdleClose is how long a monitor may go unused (by the agent, or by the
// person, who also keeps it by having it open in Screen) before it closes.
const IdleClose = time.Hour

// AwayKeep is how long a display keeps the layout of a view whose app went
// away (Viewer.Away): the person who comes back within it finds the page as
// they left it, and the agent's page is not laid out twice for a glance at
// another app. Past it the page is put back, as when the view ends.
const AwayKeep = 5 * time.Minute

// WhyIdle is why Mewla closed a window nobody used for IdleClose, in the words
// the person and the agent are told.
const WhyIdle = "nobody used it for an hour"

// WindowNote is what an agent hears once its browser window is open: who sees
// it, and how long it lasts.
const WindowNote = "The person sees this browser window in Mewla's Screen, under your name, and can click and type in it at any time, also while you work: you are told when they do, and you are never paused for it. It stays open after your turn ends: until your Session closes, the person closes it, or nobody uses it for an hour. To hand the person a page (a sign-in, a code, a captcha, a payment), call browser_leave_for_person and tell them: the window then stays on Screen after your Session closes too, under the page's name, until they close it or nobody uses it for an hour."

// WhyDone is why a window left for the person closed when they closed it:
// nobody needs to be told.
const WhyDone = "the person was done with it"

// Action is one thing an agent asks of its display.
type Action struct {
	// Action is open, screenshot, click, double_click, move, scroll, type, key
	// or close.
	Action  string   `json:"action"`
	Command []string `json:"command,omitempty"`
	X       int      `json:"x,omitempty"`
	Y       int      `json:"y,omitempty"`
	Button  string   `json:"button,omitempty"`
	Text    string   `json:"text,omitempty"`
	Key     string   `json:"key,omitempty"`
	// DX and DY are wheel notches: positive DY scrolls down.
	DX int `json:"dx,omitempty"`
	DY int `json:"dy,omitempty"`
}

// Result is what comes back to the agent: the picture after the action, and
// what it needs to know.
type Result struct {
	Image []byte `json:"image,omitempty"` // JPEG
	Text  string `json:"text,omitempty"`
}

// Info describes one agent's display for the list in Screen.
type Info struct {
	// ID is the Worker the display belongs to.
	ID string `json:"id"`
	// Name is the Worker's name, when the daemon knows it.
	Name    string `json:"name,omitempty"`
	Width   int    `json:"width"`
	Height  int    `json:"height"`
	Stopped bool   `json:"stopped,omitempty"`
	Apps    int    `json:"apps"`
	// Browser is how many of the agent's browser windows are on the display.
	Browser int `json:"browser,omitempty"`
	// IdleS is the seconds since the agent last used the display (0 while it acts).
	IdleS int `json:"idle_s"`
	// Handoff is a window its agent left for the person and then ended: no
	// agent works on it, Close ends it, and Name is the page's.
	// ID stays the Worker's.
	Handoff bool `json:"handoff,omitempty"`
	// Left says the agent left the window for the person (browser_leave_for_person):
	// it outlives the Worker.
	Left bool `json:"left,omitempty"`
	// Page is the host of the window's page, when the browser said it.
	Page string `json:"page,omitempty"`
	// Front: the person brought the window onto the computer's own screen, in
	// front (a Mac's agent window), until they put it back.
	Front bool `json:"front,omitempty"`
	// Step is what the agent does on it now, or did last (stills.Book).
	Step *agentstep.Step `json:"step,omitempty"`
	// Work is the Work its agent does, "" for none.
	Work string `json:"work,omitempty"`
	// Viewers is how many views of it are open now; Laid says its window is laid
	// out for one, or still is after it (AwayKeep). Both for the daemon itself.
	Viewers int  `json:"-"`
	Laid    bool `json:"-"`
	// Blank says the window's page has nothing on it (about:blank, once the agent closed its last page): the last
	// picture says more than the window does (stills.Book.Blank). Always said:
	// an app takes its absence for an older Mewla that does not know.
	Blank bool `json:"blank"`
}

// Reflow is how an agent's browser window is shown to the person viewing it:
// laid out for their view (On), with the page's host, or as the agent left it.
type Reflow struct {
	On   bool   `json:"on"`
	Host string `json:"host,omitempty"`
	// Front: the window is on the computer's own screen, in front, where the
	// person brought it (a Mac's agent window), not in the view.
	Front bool `json:"front,omitempty"`
}

// Reflower lays a Worker's browser window out for the person's view and
// back: the browser's side of a reflow (the extension in the agent browser).
// Reflow puts the window's top left at at, its page's content width x height
// pixels, zoomed by zoom, and answers where the page's content is on the
// screen and its host. Restore puts the window back on its monitor.
type Reflower interface {
	Reflow(worker string, at image.Point, width, height int, zoom float64) (content image.Rectangle, host string, err error)
	Restore(worker string) error
}

// PinSetter is a Reflower that can set a page size the agent pinned aside, so
// the page lays itself out for the person's view, and put it back (off).
type PinSetter interface {
	PinAside(worker string, aside bool) error
}

// PageFinder is a Reflower that can say where the page is in a Worker's window
// that is laid out for nobody: the views leave the browser's own bars out.
type PageFinder interface {
	Page(worker string) (image.Rectangle, error)
}

// Picture is one picture of a view: rows of 4 bytes a pixel, B G R X (or
// R G B X when RGB), Stride bytes apart, numbered in order.
type Picture struct {
	Pix           []byte
	Width, Height int
	Stride        int
	RGB           bool
	Seq           uint64
}

// Pictures numbers what get returns, a new number each time it differs, and
// waits on changed between: a Viewer's Next for a display that tells when it
// may have changed but not what. get fills the buffer it is given (or a new
// one when it is too small) and returns it: two buffers take turns, so a
// display that changes many times a second is not a new picture's worth of
// garbage each time. A picture's Pix is the caller's until the next call.
func Pictures(get func(dst []byte) ([]byte, int, int), changed <-chan struct{}) func(ctx context.Context, after uint64) (Picture, error) {
	var last, spare []byte
	var size [2]int
	var seq uint64
	return func(ctx context.Context, after uint64) (Picture, error) {
		for {
			pix, w, h := get(spare)
			if seq == 0 || [2]int{w, h} != size || !bytes.Equal(pix, last) {
				seq++
				last, spare = pix, last
				size = [2]int{w, h}
			} else {
				spare = pix
			}
			if seq > after {
				return Picture{Pix: last, Width: w, Height: h, Stride: w * 4, Seq: seq}, nil
			}
			select {
			case <-changed:
			case <-ctx.Done():
				return Picture{}, context.Cause(ctx)
			}
		}
	}
}

// Viewer is a person's connection to a Worker's display.
type Viewer struct {
	// Next is the view's next picture after the one numbered after (0: what
	// it shows now), waiting for it: what Screen pushes as video.
	Next func(ctx context.Context, after uint64) (Picture, error)
	// Input passes the person's input, RFB client messages, to the display
	// and tells the agent what they did (Relay). The agent is never paused for it.
	Input func(src io.Reader) error
	// Clipboard is the clipboard of what the view shows, the person's while
	// they use it: what they paste becomes it, and what they copy there comes
	// back. Nil: none to share.
	Clipboard screencast.Clipboard
	// Close ends the view; a layout it made (Fit) is put back, or kept for
	// AwayKeep when the view said Away.
	Close func()
	// Away, when set, says the person's app went to the background and this
	// view ends for that: its layout outlives it for AwayKeep (the view that
	// comes back lays nothing out again), unless another view fits first.
	Away func()
	// Fit lays the agent's display out for the person's view, width x height
	// points at dpr pixels a point: the display takes the view's shape
	// (ViewShape) and the browser window fills it. The newest view that fits
	// has the layout; width 0, or that view closing, puts it back. It answers
	// what the view now shows; Notify hears later changes (the page's host,
	// the window put back).
	Fit func(width, height int, dpr float64) Reflow
	// Parting, when set, says this view is of the page as it goes, for its last
	// picture: a size its agent pinned gives way to the view's, and the agent is
	// not told of a layout that is put back before it looks. Before Fit.
	Parting func()
	// Notify, when set, hears every change of how the display is shown.
	Notify func(func(Reflow))
	// Trouble, when set, hears why the person's input cannot reach what the
	// view shows, and "" once it can again; it hears the present one at once.
	Trouble func(func(problem string))
	// Locked, when set, hears whether the computer is locked (a locked one
	// paints none of the view's page): at once, and on every change.
	Locked func(func(locked bool))
}
