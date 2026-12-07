//go:build darwin && !screenfake

package screen

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// 12-01: a tap from the phone on what lies in front of an agent's browser
// window on a Mac (the owner's GitHub passkey prompt) went to the page under
// it. A Chrome for Testing window lies on the agent display, another app in
// front, and its page opens what a page can open over it: a popup window,
// Chrome's own passkey dialog, the open panel of a file field (a sheet on the
// window). A tap from the person's view of the agent's window, made where each
// one's button is, reaches it, and none reaches the page; nothing comes to the
// front. A tap on the page still goes to the page.
//
//	MEWLA_PROMPT_PROBE=<Chrome for Testing binary> go test ./screen -run PhoneTapsReach -v -count=1
func TestPhoneTapsReachWhatLiesInFrontOfAnAgentWindow(t *testing.T) {
	chromeBin := os.Getenv("MEWLA_PROMPT_PROBE")
	if chromeBin == "" {
		t.Skip("set MEWLA_PROMPT_PROBE=<Chrome for Testing binary>")
	}
	b, ok := newBackend().(*macBackend)
	if !ok || !b.AgentDisplayAvailable() || !loadApps() {
		t.Skip("no agent display here")
	}
	bounds, err := b.HoldAgentDisplay("front-taps")
	if err != nil {
		t.Skipf("agent display: %v", err)
	}
	defer b.ReleaseAgentDisplay("front-taps")

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	base := fmt.Sprintf("http://localhost:%d", ln.Addr().(*net.TCPAddr).Port)
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/popup":
			io.WriteString(w, `<title>popup</title><body style="margin:0"><button id=pb style="position:absolute;left:40px;top:40px;width:200px;height:60px" onclick="opener.popClicks=(opener.popClicks||0)+1">popup button</button><input id=pi style="position:absolute;left:40px;top:130px;width:200px;height:30px">`)
		default:
			io.WriteString(w, `<title>agent</title><body style="margin:0">
<button id=b style="position:absolute;left:40px;top:30px;width:160px;height:50px" onclick="window.clicks=(window.clicks||0)+1">count</button>
<input id=f type=file style="position:absolute;left:40px;top:110px">
<button id=pk style="position:absolute;left:40px;top:170px;width:160px;height:40px">passkey</button>
<script>
document.getElementById('pk').onclick=()=>{window.pk='asking';window.ac=new AbortController();navigator.credentials.get({signal:window.ac.signal,publicKey:{challenge:new Uint8Array(32),rpId:'localhost',timeout:60000,userVerification:'preferred'}}).then(()=>window.pk='got',e=>window.pk='failed '+e.name)};
document.getElementById('f').addEventListener('cancel',()=>window.fileCancelled=1);
</script>`)
		}
	})}
	go srv.Serve(ln)
	defer srv.Close()

	at := bounds.Min.Add(image.Pt(0, 40))
	// The agent's window, listed where it is put before it opens, as the
	// bridge does: the agent display's guard leaves it (and what its page
	// opens over it) there.
	a := newAgentWindows(b)
	defer a.Close()
	b.SetAgentWindowPlaces(a.places, a.displayMoved)
	defer b.SetAgentWindowPlaces(nil, nil)
	a.Opened("c1-1", "mh-front", image.Rect(at.X, at.Y, at.X+800, at.Y+500))
	// Chrome's helpers write the profile a moment after it is killed: removed here, not by t.TempDir.
	profileDir, err := os.MkdirTemp("", "fronttaps")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(profileDir)
	chrome := exec.Command(chromeBin, "--user-data-dir="+profileDir+"/profile", "--no-first-run", "--no-default-browser-check",
		"--remote-debugging-port=9336", "--window-size=800,500", fmt.Sprintf("--window-position=%d,%d", at.X, at.Y), base+"/")
	if err := chrome.Start(); err != nil {
		t.Skipf("chrome: %v", err)
	}
	defer func() { _ = chrome.Process.Kill(); _ = chrome.Wait() }()
	page := cdpPage(t, base+"/", 30*time.Second)
	if page == nil {
		t.Fatal("the page never opened")
	}
	defer page.Close()
	// The person is in another app.
	_ = exec.Command("/usr/bin/open", "-b", "com.apple.finder").Run()
	front := 0
	for i := 0; i < 20 && (front == 0 || front == chrome.Process.Pid); i++ {
		time.Sleep(250 * time.Millisecond)
		front = workspaceFrontPID()
	}
	appName := func(pid int) string {
		out, _ := exec.Command("/bin/ps", "-o", "comm=", "-p", fmt.Sprint(pid)).Output()
		return strings.TrimSpace(string(out))
	}
	t.Logf("in front: %d %s; Chrome is %d", front, appName(front), chrome.Process.Pid)
	onScreen := func() []windowInfo {
		list, _ := windowInfos(cgWindowListOnScreenOnly | cgWindowListExcludeDesktop)
		return list
	}
	main, ok := chromeWindowAt(onScreen(), chrome.Process.Pid, 700)
	if !ok {
		t.Fatal("no Chrome window on the agent display")
	}

	// The person's view of the agent's window.
	if main.Bounds != image.Rect(at.X, at.Y, at.X+800, at.Y+500) {
		a.Opened("c1-1", "mh-front", main.Bounds)
	}
	var mu sync.Mutex
	var toPage []string
	a.SetPageInput(func(key string, in PageInput) error {
		mu.Lock()
		defer mu.Unlock()
		toPage = append(toPage, fmt.Sprint(in.Params["type"]))
		// The page's way, as the extension goes: a DevTools event at the page's point.
		if in.Method == "Input.dispatchMouseEvent" {
			geo := page.eval(`JSON.stringify([outerWidth-innerWidth, outerHeight-innerHeight])`)
			var off [2]float64
			_ = json.Unmarshal([]byte(geo), &off)
			params := map[string]any{}
			for k, v := range in.Params {
				params[k] = v
			}
			params["x"], params["y"] = in.Params["x"].(float64)-off[0], in.Params["y"].(float64)-off[1]
			page.send(in.Method, params)
		}
		return nil
	})
	view, err := a.View("mh-front")
	if err != nil {
		t.Fatal(err)
	}
	defer view.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pic, err := view.Next(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	scale := float64(pic.Width) / float64(main.Bounds.Dx())
	t.Logf("view %dx%d of the window at %v", pic.Width, pic.Height, main.Bounds)
	// The view is the page alone, below the window's tabs, toolbar and infobar
	// (Accessibility is asked for it every two seconds).
	want := int(float64(main.Bounds.Dy()-int(g0Top(page))) * scale)
	for i := 0; i < 20 && abs(pic.Height-want) > 2; i++ {
		time.Sleep(250 * time.Millisecond)
		if next, err := view.Next(ctx, 0); err == nil {
			pic = next
		}
	}
	if abs(pic.Height-want) > 2 {
		t.Errorf("the view is %d high, want the page's %d", pic.Height, want)
	}
	// A tap from the phone at a point of the screen (global points), on the
	// view as it shows the window now (macOS moves the window for a sheet
	// wider than it): a fresh picture first, as the phone always has.
	tap := func(p image.Point) {
		t.Helper()
		time.Sleep(1200 * time.Millisecond)
		fctx, fcancel := context.WithTimeout(context.Background(), 5*time.Second)
		now, _ := view.Next(fctx, 0)
		fcancel()
		place := main.Bounds
		for _, w := range onScreen() {
			if w.ID == main.ID {
				place = w.Bounds
			}
		}
		// The view is the window's page alone: it ends at the window's bottom.
		origin := image.Pt(place.Max.X-int(float64(now.Width)/scale), place.Max.Y-int(float64(now.Height)/scale))
		x, y := int(float64(p.X-origin.X)*scale), int(float64(p.Y-origin.Y)*scale)
		src, in := io.Pipe()
		done := make(chan error, 1)
		go func() { done <- view.Input(src) }()
		for _, mask := range []byte{1, 0} {
			msg := []byte{5, mask, 0, 0, 0, 0}
			binary.BigEndian.PutUint16(msg[2:], uint16(x))
			binary.BigEndian.PutUint16(msg[4:], uint16(y))
			if _, err := in.Write(msg); err != nil {
				t.Fatal(err)
			}
		}
		_ = in.Close()
		<-done
	}
	typeKeys := func(text string) {
		t.Helper()
		src, in := io.Pipe()
		done := make(chan error, 1)
		go func() { done <- view.Input(src) }()
		for _, r := range text {
			for _, down := range []byte{1, 0} {
				msg := []byte{4, down, 0, 0, 0, 0, 0, 0}
				binary.BigEndian.PutUint32(msg[4:], uint32(r))
				if _, err := in.Write(msg); err != nil {
					t.Fatal(err)
				}
			}
		}
		_ = in.Close()
		<-done
	}
	wait := func(what string, done func() bool) bool {
		for i := 0; i < 40; i++ {
			if done() {
				return true
			}
			time.Sleep(250 * time.Millisecond)
		}
		t.Errorf("%s", what)
		return false
	}
	sentToPage := func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(toPage)
	}
	geo := page.eval(`JSON.stringify({sx:screenX,sy:screenY,top:outerHeight-innerHeight,left:outerWidth-innerWidth})`)
	var g struct{ SX, SY, Top, Left float64 }
	_ = json.Unmarshal([]byte(geo), &g)
	pagePoint := func(x, y float64) image.Point { return image.Pt(int(g.SX+g.Left+x), int(g.SY+g.Top+y)) }

	// The page itself: the tap goes the page's way.
	tap(pagePoint(120, 55))
	wait("a tap on the page did not reach it", func() bool { return page.eval(`String(window.clicks||0)`) == "1" })
	if sentToPage() != 2 {
		t.Fatalf("the page's way got %d events for a tap on the page, want a press and a release", sentToPage())
	}

	// 1. A popup window over it.
	page.evalGesture(`window.open('/popup','p','width=420,height=300,left=` + fmt.Sprint(at.X+200) + `,top=` + fmt.Sprint(at.Y+80) + `');1`)
	popup := cdpPage(t, base+"/popup", 10*time.Second)
	if popup == nil {
		t.Fatal("the popup never opened")
	}
	time.Sleep(time.Second)
	pg := popup.eval(`JSON.stringify({sx:screenX,sy:screenY,top:outerHeight-innerHeight})`)
	var pgeo struct{ SX, SY, Top float64 }
	_ = json.Unmarshal([]byte(pg), &pgeo)
	tap(image.Pt(int(pgeo.SX+140), int(pgeo.SY+pgeo.Top+70)))
	if wait("a tap on the popup's button did not reach it", func() bool { return page.eval(`String(window.popClicks||0)`) == "1" }) {
		t.Log("1 popup: the tap pressed its button")
	}
	// Its field: a tap, then the phone's keys.
	tap(image.Pt(int(pgeo.SX+140), int(pgeo.SY+pgeo.Top+145)))
	time.Sleep(300 * time.Millisecond)
	typeKeys("in the popup")
	if wait("the phone's keys did not reach the popup's field", func() bool { return popup.eval(`document.getElementById('pi').value`) == "in the popup" }) {
		t.Log("1 popup: a tap on its field and the phone's keys typed into it")
	} else {
		t.Logf("1 popup's field has %q", popup.eval(`document.getElementById('pi').value`))
	}
	popup.eval(`window.close();1`)
	popup.Close()
	time.Sleep(time.Second)

	// buttonAt finds a button in front of the page by its title.
	buttonAt := func(step string, titles ...string) (image.Point, bool) {
		for i := 0; i < 20; i++ {
			for _, b := range axButtons(chrome.Process.Pid, onScreen()) {
				for _, title := range titles {
					if strings.Contains(b.name, title) && b.at.In(main.Bounds.Inset(-200)) {
						return b.at, true
					}
				}
			}
			time.Sleep(250 * time.Millisecond)
		}
		t.Errorf("%s: no %v button in front of the page", step, titles)
		return image.Point{}, false
	}

	// 2. Chrome's own passkey dialog.
	page.click(t, image.Pt(120, 190))
	if cancelAt, ok := buttonAt("2 passkey", "Cancel", "取消"); ok {
		tap(cancelAt)
		if wait("a tap on the passkey dialog's Cancel did not reach it", func() bool {
			return strings.HasPrefix(page.eval(`String(window.pk||'')`), "failed")
		}) {
			t.Logf("2 passkey dialog: the tap answered it (%s)", page.eval(`String(window.pk)`))
		}
	}
	page.eval(`window.ac&&window.ac.abort();1`)
	time.Sleep(time.Second)

	// 3. A file field's open panel, a sheet on the window.
	page.click(t, image.Pt(80, 120))
	if cancelAt, ok := buttonAt("3 open panel", "Cancel", "取消"); ok {
		tap(cancelAt)
		if wait("a tap on the open panel's Cancel did not reach it", func() bool { return page.eval(`String(window.fileCancelled||0)`) == "1" }) {
			t.Log("3 open panel: the tap cancelled it")
		}
	}

	if n := sentToPage(); n != 2 {
		t.Errorf("taps on what lies in front of the page also went to the page (%d events)", n)
	}
	if now := workspaceFrontPID(); front != 0 && now != front {
		t.Errorf("the app in front changed from %d %s to %d %s", front, appName(front), now, appName(now))
	}
}

// chromeWindowAt is the pid's window at least minWidth wide.
func chromeWindowAt(list []windowInfo, pid, minWidth int) (windowInfo, bool) {
	for _, w := range list {
		if w.PID == pid && w.Layer == 0 && w.Bounds.Dx() >= minWidth {
			return w, true
		}
	}
	return windowInfo{}, false
}

type axButton struct {
	name    string
	at      image.Point
	pid     int
	actions []string
}

// axWalk calls visit for every element in the windows of the pids (the
// browser's and each window owner's), depth first, until visit says stop.
func axWalk(pids []int, visit func(pid int, e uintptr) (stop bool)) {
	seen := map[int]bool{}
	stopped := false
	withPool(func() {
		for _, pid := range pids {
			if seen[pid] || stopped {
				continue
			}
			seen[pid] = true
			app := appsLib.createApplication(int32(pid))
			if app == 0 {
				continue
			}
			var walk func(e uintptr, depth int)
			walk = func(e uintptr, depth int) {
				if stopped || depth > 14 {
					return
				}
				if visit(pid, e) {
					stopped = true
					return
				}
				children, code := axCopy(e, "AXChildren")
				if code != 0 || children == 0 {
					return
				}
				defer axLib.release(children)
				for i, n := int64(0), axLib.arrayCount(children); i < n; i++ {
					walk(axLib.arrayAt(children, i), depth+1)
				}
			}
			if wins, code := axCopy(app, "AXWindows"); code == 0 && wins != 0 {
				for i, n := int64(0), axLib.arrayCount(wins); i < n; i++ {
					walk(axLib.arrayAt(wins, i), 0)
				}
				axLib.release(wins)
			}
			axLib.release(app)
		}
	})
}

func pidsOf(browser int, windows []windowInfo) []int {
	pids := []int{browser}
	for _, w := range windows {
		pids = append(pids, w.PID)
	}
	return pids
}

// axButtons are the buttons in the windows of the browser and of the windows' owners.
func axButtons(browser int, windows []windowInfo) []axButton {
	var out []axButton
	axWalk(pidsOf(browser, windows), func(pid int, e uintptr) bool {
		if axString(e, "AXRole") == "AXButton" {
			if pos, size, good := windowFrame(e); good {
				out = append(out, axButton{name: axString(e, "AXTitle") + "|" + axString(e, "AXDescription"), at: image.Pt(int(pos.X+size.W/2), int(pos.Y+size.H/2)), pid: pid, actions: axActionNames(e)})
			}
		}
		return len(out) > 40
	})
	return out
}

// cdpConn is one page's DevTools connection.
type cdpConn struct {
	t    *testing.T
	conn *websocket.Conn
	id   int
}

// cdpPage connects to the page at url on port 9336.
func cdpPage(t *testing.T, url string, wait time.Duration) *cdpConn {
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		resp, err := http.Get("http://127.0.0.1:9336/json/list")
		if err == nil {
			var targets []map[string]any
			_ = json.NewDecoder(resp.Body).Decode(&targets)
			resp.Body.Close()
			for _, tg := range targets {
				if tg["type"] == "page" && fmt.Sprint(tg["url"]) == url {
					conn, _, err := websocket.DefaultDialer.Dial(fmt.Sprint(tg["webSocketDebuggerUrl"]), nil)
					if err == nil {
						return &cdpConn{t: t, conn: conn}
					}
				}
			}
		}
		time.Sleep(250 * time.Millisecond)
	}
	return nil
}

func (c *cdpConn) Close() { _ = c.conn.Close() }

func (c *cdpConn) send(method string, params map[string]any) map[string]any {
	c.id++
	if err := c.conn.WriteJSON(map[string]any{"id": c.id, "method": method, "params": params}); err != nil {
		c.t.Logf("PROBE devtools %s: %v", method, err)
		return nil
	}
	for {
		var m map[string]any
		_ = c.conn.SetReadDeadline(time.Now().Add(10 * time.Second))
		if err := c.conn.ReadJSON(&m); err != nil {
			c.t.Logf("PROBE devtools %s: %v", method, err)
			return nil
		}
		if id, _ := m["id"].(float64); int(id) == c.id {
			return m
		}
	}
}

func (c *cdpConn) evalWith(expr string, gesture bool) string {
	m := c.send("Runtime.evaluate", map[string]any{"expression": expr, "returnByValue": true, "userGesture": gesture})
	if r, ok := m["result"].(map[string]any); ok {
		if v, ok := r["result"].(map[string]any); ok {
			return fmt.Sprint(v["value"])
		}
	}
	return ""
}

func (c *cdpConn) eval(expr string) string        { return c.evalWith(expr, false) }
func (c *cdpConn) evalGesture(expr string) string { return c.evalWith(expr, true) }

// click presses and releases at a page point, as the person's input reaches a page today.
func (c *cdpConn) click(t *testing.T, p image.Point) {
	for _, kind := range []string{"mousePressed", "mouseReleased"} {
		c.send("Input.dispatchMouseEvent", map[string]any{"type": kind, "x": p.X, "y": p.Y, "button": "left", "clickCount": 1})
	}
}

func (c *cdpConn) key(key string) {
	for _, kind := range []string{"rawKeyDown", "keyUp"} {
		c.send("Input.dispatchKeyEvent", map[string]any{"type": kind, "key": key, "code": key, "windowsVirtualKeyCode": 27})
	}
}

// g0Top is how far below its window's top the page starts.
func g0Top(page *cdpConn) float64 {
	var top float64
	_ = json.Unmarshal([]byte(page.eval(`String(outerHeight-innerHeight)`)), &top)
	return top
}
