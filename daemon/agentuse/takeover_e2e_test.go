package agentuse

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/screen"
	"github.com/daoleno/mewla/daemon/vdisplay"
)

// takeOverFromThePhone is the person's view of an agent's window on a Mac's
// agent display, taken over from a phone, as Screen does it: the window is
// laid out for the phone (the page at the phone's width, its view the page
// alone), taps and keys made on the phone's picture reach the page's fields
// where they were made, and Give back puts the window back as it was.
func takeOverFromThePhone(t *testing.T, aw *screen.AgentWindows, worker string, bridge *Bridge, windowKey, siteURL string, navigate func(url string)) {
	t.Helper()
	if aw == nil {
		t.Fatal("this Mac lists no agent windows")
	}
	frontAtStart := frontAppPID()
	t.Logf("app in front as the phone's phase starts: %d", frontAtStart)
	navigate(siteURL + "/signin")
	time.Sleep(time.Second)
	t.Logf("app in front after the agent's navigate: %d", frontAppPID())
	var ws string
	for _, target := range cdpTargets(t) {
		if target["type"] == "page" && strings.HasSuffix(fmt.Sprint(target["url"]), "/signin") {
			ws = fmt.Sprint(target["webSocketDebuggerUrl"])
		}
	}
	if ws == "" {
		t.Fatal("the sign-in page is not open")
	}
	before := agentWindowBounds(t)
	pageSize := func() [2]float64 {
		var size [2]float64
		_ = json.Unmarshal([]byte(evalIn(t, ws, `JSON.stringify([innerWidth, innerHeight])`)), &size)
		return size
	}
	pageBefore := pageSize()
	aw.SetPageInput(func(key string, in screen.PageInput) error {
		err := bridge.PageInput(key, PageInput{Method: in.Method, Params: in.Params})
		if in.Method == "Input.dispatchMouseEvent" {
			t.Logf("the view sent %s at %v,%v to %s: %v", in.Params["type"], in.Params["x"], in.Params["y"], key, err)
		}
		return err
	})
	aw.SetReflow(func(key string, content image.Rectangle, zoom float64) (image.Rectangle, string, error) {
		got, err := bridge.Reflow(key, WindowBounds{Left: content.Min.X, Top: content.Min.Y, Width: content.Dx(), Height: content.Dy()}, zoom)
		if err != nil {
			return image.Rectangle{}, "", err
		}
		c := got.Content
		return image.Rect(c.Left, c.Top, c.Left+c.Width, c.Top+c.Height), got.Host, nil
	})
	view, err := aw.View(worker)
	if err != nil {
		t.Fatal(err)
	}
	defer view.Close()
	var mu sync.Mutex
	var heard []vdisplay.Reflow
	view.Notify(func(r vdisplay.Reflow) {
		mu.Lock()
		heard = append(heard, r)
		mu.Unlock()
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	var perPagePixel float64
	send := func(msgs ...[]byte) {
		t.Helper()
		src, in := io.Pipe()
		done := make(chan error, 1)
		go func() { done <- view.Input(src) }()
		for _, m := range msgs {
			if _, err := in.Write(m); err != nil {
				t.Fatal(err)
			}
		}
		_ = in.Close()
		<-done
	}
	tapField := func(id string) {
		t.Helper()
		var r [2]float64
		_ = json.Unmarshal([]byte(evalIn(t, ws, `(() => { const r = document.getElementById('`+id+`').getBoundingClientRect(); return JSON.stringify([r.left + r.width/2, r.top + r.height/2]); })()`)), &r)
		x, y := uint16(r[0]*perPagePixel+0.5), uint16(r[1]*perPagePixel+0.5)
		var msgs [][]byte
		for _, mask := range []byte{1, 0} {
			msg := []byte{5, mask, 0, 0, 0, 0}
			binary.BigEndian.PutUint16(msg[2:], x)
			binary.BigEndian.PutUint16(msg[4:], y)
			msgs = append(msgs, msg)
		}
		send(msgs...)
	}
	typeKeys := func(text string) {
		var msgs [][]byte
		for _, r := range text {
			for _, down := range []byte{1, 0} {
				msg := []byte{4, down, 0, 0, 0, 0, 0, 0}
				binary.BigEndian.PutUint32(msg[4:], uint32(r))
				msgs = append(msgs, msg)
			}
		}
		send(msgs...)
	}
	value := func(id string) string {
		var v string
		_ = json.Unmarshal([]byte(evalIn(t, ws, `JSON.stringify(document.getElementById('`+id+`').value)`)), &v)
		return v
	}
	waitValue := func(id, want string) {
		t.Helper()
		for i := 0; i < 50 && value(id) != want; i++ {
			time.Sleep(100 * time.Millisecond)
		}
		if got := value(id); got != want {
			t.Errorf("typed %q into %s on the phone's picture; the page has %q", want, id, got)
		}
	}
	// Watching, not held: the view is the page alone (the window's bars are
	// not in it), and a tap and keys on it reach the field under them.
	time.Sleep(2500 * time.Millisecond)
	pic, err := view.Next(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("watching: picture %dx%d of a page %vx%v", pic.Width, pic.Height, pageBefore[0], pageBefore[1])
	savePicture(t, "view-watching.png", pic)
	if got, want := float64(pic.Width)/float64(pic.Height), pageBefore[0]/pageBefore[1]; math.Abs(got-want) > 0.02 {
		t.Errorf("watching, the picture is %dx%d, not the page's shape (%vx%v): the window's bars are in it", pic.Width, pic.Height, pageBefore[0], pageBefore[1])
	}
	perPagePixel = float64(pic.Width) / pageBefore[0]
	evalIn(t, ws, `document.getElementById('email').value=''; 'cleared'`)
	tapField("email")
	typeKeys("watching@example.com")
	waitValue("email", "watching@example.com")
	t.Logf("app in front after the watching tap and keys: %d", frontAppPID())

	// Take over, from a phone 390 points wide at 3 pixels a point.
	view.Hold(true)
	front := func(when string) { t.Logf("app in front %s: %d", when, frontAppPID()) }
	front("before Take over")
	state := view.Fit(390, 750, 3)
	front("after the layout")
	if !state.On {
		t.Fatalf("Take over did not lay the window out for the phone: %+v", state)
	}
	laid := agentWindowBounds(t)
	page := pageSize()
	t.Logf("laid out for the phone: %+v; the window %+v (was %+v); the page %vx%v (was %vx%v)", state, laid, before, page[0], page[1], pageBefore[0], pageBefore[1])
	if math.Abs(page[0]-390) > 1 {
		t.Errorf("the page is %v wide, want the phone's 390", page[0])
	}
	time.Sleep(1500 * time.Millisecond)
	pic, err = view.Next(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	savePicture(t, "view-laid-out.png", pic)
	// The view is the page alone: the picture's shape is the page's.
	if got, want := float64(pic.Width)/float64(pic.Height), page[0]/page[1]; math.Abs(got-want) > 0.02 {
		t.Errorf("the picture is %dx%d, not the page's shape (%vx%v)", pic.Width, pic.Height, page[0], page[1])
	}
	perPagePixel = float64(pic.Width) / page[0]

	evalIn(t, ws, `document.getElementById('email').value=''; document.getElementById('pw').value=''; window.__downs=[]; addEventListener('mousedown', e => __downs.push([e.clientX, e.clientY]), true); 'cleared'`)
	t.Logf("laid out, as the page measures itself: %s", evalIn(t, ws, `JSON.stringify({outer:[outerWidth, outerHeight], inner:[innerWidth, innerHeight], dpr: devicePixelRatio, email: document.getElementById('email').getBoundingClientRect().toJSON()})`))
	tapField("email")
	t.Logf("the tap on the email field reached the page at %s", evalIn(t, ws, `JSON.stringify(__downs)`))
	if after, err := view.Next(ctx, 0); err == nil {
		savePicture(t, "view-after-tap.png", after)
	}
	front("after the tap")
	typeKeys("phone@example.com")
	waitValue("email", "phone@example.com")
	front("after typing")
	tapField("pw")
	time.Sleep(300 * time.Millisecond)
	typeKeys("ph0ne")
	waitValue("pw", "ph0ne")
	t.Logf("the phone's taps and keys reached the laid-out page's fields")

	// Give back: the window is put back as the agent left it.
	view.Hold(false)
	front("after Give back")
	if now := frontAppPID(); now != frontAtStart {
		t.Errorf("the phone's view brought another app to the front: %d, was %d", now, frontAtStart)
	}
	var after WindowBounds
	for i := 0; i < 40; i++ {
		after = agentWindowBounds(t)
		if after == before {
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
	if after != before {
		t.Errorf("Give back left the window at %+v, it was at %+v", after, before)
	}
	if now := pageSize(); math.Abs(now[0]-pageBefore[0]) > 1 {
		t.Errorf("Give back left the page %v wide, it was %v", now[0], pageBefore[0])
	}
	mu.Lock()
	defer mu.Unlock()
	if len(heard) < 2 || !heard[0].On || heard[len(heard)-1].On {
		t.Errorf("the view heard %+v, want laid out and then put back", heard)
	}
}

// savePicture writes a view's picture where the rig keeps its logs (MEWLA_E2E_SHOTS), to see what it showed.
func savePicture(t *testing.T, name string, pic vdisplay.Picture) {
	dir := os.Getenv("MEWLA_E2E_SHOTS")
	if dir == "" {
		return
	}
	img := image.NewRGBA(image.Rect(0, 0, pic.Width, pic.Height))
	for y := 0; y < pic.Height; y++ {
		for x := 0; x < pic.Width; x++ {
			o := y*pic.Stride + x*4
			r, g, b := pic.Pix[o], pic.Pix[o+1], pic.Pix[o+2]
			if !pic.RGB {
				r, b = b, r
			}
			img.Set(x, y, color.RGBA{r, g, b, 255})
		}
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Logf("picture %s: %v", name, err)
		return
	}
	defer f.Close()
	_ = png.Encode(f, img)
}

// frontOnTheMac is a page an agent left for the person, done at the Mac itself
// (12-07: the window sat on the agent display beside a MacBook's own screen,
// out of the owner's sight): Leave keeps it, Front brings it onto the person's
// display in front, holding the agent off, and Back puts it back on the agent
// display and tells the waiting Worker the person is done.
func frontOnTheMac(t *testing.T, aw *screen.AgentWindows, worker string, bridge *Bridge, agentDisplay WindowBounds, chromePID int) {
	t.Helper()
	aw.SetKeep(bridge.KeepWindow)
	aw.SetFront(func(key string, content image.Rectangle) (image.Rectangle, string, error) {
		got, err := bridge.Front(key, WindowBounds{Left: content.Min.X, Top: content.Min.Y, Width: content.Dx(), Height: content.Dy()})
		if err != nil {
			return image.Rectangle{}, "", err
		}
		c := got.Content
		return image.Rect(c.Left, c.Top, c.Left+c.Width, c.Top+c.Height), got.Host, nil
	})
	aw.SetReflow(func(key string, content image.Rectangle, zoom float64) (image.Rectangle, string, error) {
		got, err := bridge.Reflow(key, WindowBounds{Left: content.Min.X, Top: content.Min.Y, Width: content.Dx(), Height: content.Dy()}, zoom)
		if err != nil {
			return image.Rectangle{}, "", err
		}
		c := got.Content
		return image.Rect(c.Left, c.Top, c.Left+c.Width, c.Top+c.Height), got.Host, nil
	})
	woken := make(chan string, 1)
	aw.SetPersonDone(func(w, what string) { woken <- w + "/" + what })
	if err := aw.Leave(worker, "Testers form"); err != nil {
		t.Fatalf("leave on a Mac: %v", err)
	}
	if !aw.Kept(worker) {
		t.Fatal("the left window is not kept")
	}
	if err := aw.Front(worker); err != nil {
		t.Fatalf("front: %v", err)
	}
	time.Sleep(time.Second)
	on := agentWindowBounds(t)
	t.Logf("brought onto the Mac's own screen: window at %+v (agent display %+v), app in front %d", on, agentDisplay, frontAppPID())
	// The person is at the Mac and does the page there: Chrome is the app in front, unlike anything an agent does.
	if front := frontAppPID(); front != chromePID {
		t.Errorf("the page brought onto the Mac's screen is not in front: the app in front is %d, Chrome is %d", front, chromePID)
	}
	if on.Left >= agentDisplay.Left && on.Left < agentDisplay.Left+agentDisplay.Width {
		t.Fatalf("the window is still on the agent display: %+v", on)
	}
	if dir := os.Getenv("MEWLA_E2E_SHOTS"); dir != "" {
		if out, err := exec.Command("screencapture", "-x", filepath.Join(dir, "view-front-on-mac.png")).CombinedOutput(); err != nil {
			t.Logf("screencapture: %v %s", err, out)
		}
	}
	if err := aw.Begin(worker); err == nil {
		t.Fatal("the agent was not held off while the window is on the person's screen")
	}
	if err := aw.Back(worker); err != nil {
		t.Fatalf("back: %v", err)
	}
	time.Sleep(time.Second)
	back := agentWindowBounds(t)
	if back.Left < agentDisplay.Left || back.Left >= agentDisplay.Left+agentDisplay.Width {
		t.Fatalf("not put back on the agent display: %+v", back)
	}
	select {
	case got := <-woken:
		t.Logf("put back at %+v; the Worker is told: %s", back, got)
	case <-time.After(3 * time.Second):
		t.Fatal("the Worker was not told the person is done")
	}
}
