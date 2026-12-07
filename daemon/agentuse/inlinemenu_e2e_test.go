package agentuse

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// An agent types into a sign-in in the person's Chrome, where a password
// manager puts its inline menu into the page as a frame of its own extension.
// Chrome then takes the tab's debugger from Mewla's extension (an extension may
// not debug another extension's frames) and refuses it back while the frame is
// there. 2026-12-01, Bitwarden on the owner's Mac: the agent's page closed 44 ms
// after it filled a code field, four times out of four. The page must stay the
// agent's: the same Playwright page, its state, the next step working.
//
// The stand-in in testdata/inline-menu does to a page what Bitwarden 2026.11
// does. MEWLA_E2E_EXTENSIONS loads unpacked extensions in its place (a real
// password manager) and MEWLA_E2E_PROFILE starts from a copy of a Chrome
// profile (one signed in to it); MEWLA_E2E_MENU_WAIT is how long a step waits
// for the menu (Bitwarden takes up to a second) and MEWLA_E2E_SETTLE how long
// after a page loads the first key goes (Dashlane reads a page for a second
// or two before it answers typing); MEWLA_E2E_FIELDS picks fields
// (email, password, sudo_email_otp, note; "none" for only the code sent).
//
//	DISPLAY=:98 MEWLA_E2E_CHROME=<chrome for testing> MEWLA_E2E_MCP=<@playwright/mcp/cli.js> \
//	  MEWLA_E2E_BIN=<mewla binary> go test ./agentuse -run InlineMenuE2E -v -count=1
func TestInlineMenuE2E(t *testing.T) {
	chromeBin, mcpCLI, mewla := os.Getenv("MEWLA_E2E_CHROME"), os.Getenv("MEWLA_E2E_MCP"), os.Getenv("MEWLA_E2E_BIN")
	if chromeBin == "" || mcpCLI == "" || mewla == "" || (runtime.GOOS == "linux" && os.Getenv("DISPLAY") == "") {
		t.Skip("set MEWLA_E2E_CHROME, MEWLA_E2E_MCP and MEWLA_E2E_BIN (and DISPLAY on Linux)")
	}
	wait, settle := 600*time.Millisecond, time.Duration(0)
	if v, err := time.ParseDuration(os.Getenv("MEWLA_E2E_MENU_WAIT")); err == nil {
		wait = v
	}
	if v, err := time.ParseDuration(os.Getenv("MEWLA_E2E_SETTLE")); err == nil {
		settle = v
	}
	root, err := os.MkdirTemp("", "e2e-menu")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	state := filepath.Join(root, "state")
	profile := filepath.Join(root, "chrome")
	if from := os.Getenv("MEWLA_E2E_PROFILE"); from != "" {
		if out, err := exec.Command("cp", "-a", from, profile).CombinedOutput(); err != nil {
			t.Fatalf("copy the profile: %v %s", err, out)
		}
		for _, lock := range []string{"SingletonLock", "SingletonSocket", "SingletonCookie"} {
			os.Remove(filepath.Join(profile, lock))
		}
		// A profile that loaded Mewla's extension from elsewhere keeps loading it from there, and runs the
		// service worker it cached: the one under test is loaded instead.
		os.RemoveAll(filepath.Join(profile, "Default", "Service Worker"))
		prefsPath := filepath.Join(profile, "Default", "Preferences")
		var prefs map[string]any
		if raw, err := os.ReadFile(prefsPath); err == nil && json.Unmarshal(raw, &prefs) == nil {
			if exts, ok := prefs["extensions"].(map[string]any); ok {
				if settings, ok := exts["settings"].(map[string]any); ok {
					delete(settings, MewlaExtensionID)
				}
			}
			raw, _ = json.Marshal(prefs)
			os.WriteFile(prefsPath, raw, 0o600)
		}
	}

	var site *httptest.Server
	var posts atomic.Int32
	var lastCode atomic.Value
	lastCode.Store("")
	site = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sessions/sudo":
			if r.Method == http.MethodPost {
				_ = r.ParseForm()
				posts.Add(1)
				lastCode.Store(r.PostForm.Get("sudo_email_otp"))
			}
			io.WriteString(w, `<title>confirmed</title><body>Access confirmed`)
		case "/person":
			io.WriteString(w, `<title>person</title><body>the person's page`)
		case "/inner":
			io.WriteString(w, `<title>inner</title><body><input type="email" id="inner" autocomplete="username" aria-label="Inner email">`)
		case "/framed":
			// A sign-in in a cross-site frame (an out-of-process one) of a page with a select, a file and a checkbox.
			inner := strings.Replace(site.URL, "127.0.0.1", "localhost", 1) + "/inner"
			fmt.Fprintf(w, `<title>framed</title><body><iframe src="%s" style="width:400px;height:120px"></iframe>
<input type="email" id="email" autocomplete="username" aria-label="Email"><select id="plan"><option>solo</option><option>team</option></select>
<input type="file" id="file"><input type="checkbox" id="agree">`, inner)
		default:
			// A sign-in and a code field shaped as GitHub's "Confirm access", and a plain field.
			io.WriteString(w, `<title>sign in</title><body style="margin:30px">
<form action="/signin" method="post"><input type="email" id="email" name="email" autocomplete="username" aria-label="Email">
<input type="password" id="password" name="password" autocomplete="current-password" aria-label="Password"></form>
<form action="/sessions/sudo" method="post"><input type="text" name="sudo_email_otp" id="sudo_email_otp" inputmode="numeric"
 pattern="([0-9]{8})" placeholder="XXXXXXXX" autocomplete="one-time-code" aria-label="Code"><button type="submit">Verify</button></form>
<p><input type="text" id="note" aria-label="Note">`)
		}
	}))
	defer site.Close()

	svc, err := New(state, true)
	if err != nil {
		t.Fatal(err)
	}
	svc.lookChrome = func(string) (chromeInstall, bool) { return chromeInstall{chromeBin, profile}, true }
	svc.lookDesktop = func() ([]string, bool) {
		if runtime.GOOS == "linux" {
			return []string{"DISPLAY=" + os.Getenv("DISPLAY")}, true
		}
		return nil, true
	}
	svc.executable = func() (string, error) { return mewla, nil }
	extDir, err := svc.ExtensionDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.InstallNativeHost(profile, mewla, []string{MewlaExtensionID}); err != nil {
		t.Fatal(err)
	}
	pkg := svc.packageDir()
	if err := os.MkdirAll(pkg, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(filepath.Dir(filepath.Dir(mcpCLI))), filepath.Join(pkg, "node_modules")); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(pkg, ".mewla-installed"), []byte(lockStamp()+"\n"), 0o600)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	bridge := svc.Bridge()
	go func() {
		if err := bridge.Serve(ctx); err != nil {
			t.Errorf("the bridge can't listen: %v", err)
		}
	}()

	menu, _ := filepath.Abs("testdata/inline-menu")
	if others := os.Getenv("MEWLA_E2E_EXTENSIONS"); others != "" {
		menu = others
	}
	extensions := []string{extDir, menu}
	chrome := exec.Command(chromeBin, "--user-data-dir="+profile, "--no-first-run", "--no-default-browser-check",
		"--remote-debugging-port=9334", "--load-extension="+strings.Join(extensions, ","), "--window-size=900,700", site.URL+"/person")
	if runtime.GOOS == "linux" {
		chrome.Args = append(chrome.Args, "--no-sandbox")
		chrome.Env = append(os.Environ(), "HOME="+root)
	}
	if err := chrome.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = chrome.Process.Kill(); _ = chrome.Wait() }()
	for i := 0; i < 100 && !bridge.HasHost(); i++ {
		time.Sleep(200 * time.Millisecond)
	}
	if !bridge.HasHost() {
		t.Fatal("Mewla's extension never connected through its native host")
	}
	if status := svc.Refresh(); status.Browser.State != BrowserReady {
		t.Fatalf("browser status %+v", status.Browser)
	}
	argv, env, err := svc.MCPServer()
	if err != nil {
		t.Fatal(err)
	}
	argv[1] = mcpCLI
	// The tools run for a Worker, as the daemon starts them: what the extension says about its pages is kept for it.
	const worker = "mh-e2e"
	mcp := startMCP(t, argv, append(env, "MEWLA_WORKER_ID="+worker))
	defer mcp.close()
	// What the extension saw: each time Chrome took the page and what came of it.
	heals := func() string {
		return extensionEval(t, `Promise.resolve(JSON.stringify(self.mewlaHeals ?? []))`)
	}
	defer func() {
		if t.Failed() {
			time.Sleep(10 * time.Second)
			t.Logf("extension %s, heals: %s; detaches: %s", extensionEval(t, `Promise.resolve(chrome.runtime.getManifest().version + (self.mewlaHeals ? "" : " (an older relay.js)"))`), heals(), extensionEval(t, `Promise.resolve(JSON.stringify(self.e2eDetaches))`))
			t.Logf("tabs: %s", extensionEval(t, `chrome.tabs.query({}).then(ts => JSON.stringify(ts.map(x => ({id: x.id, win: x.windowId, url: x.url}))))`))
		}
	}()

	out := mcp.call(t, "browser_navigate", map[string]any{"url": site.URL + "/"})
	if !strings.Contains(out, "sign in") {
		t.Fatalf("navigate: %s", out)
	}
	agentTab := func() string {
		return extensionEval(t, `chrome.debugger.getTargets().then(ts => JSON.stringify(ts.filter(x => x.attached && x.type === 'page').map(x => x.tabId)))`)
	}
	tabBefore := agentTab()
	// Every time Chrome takes a tab's debugger from the extension, as Chrome says it.
	extensionEval(t, `Promise.resolve((self.e2eDetaches = [], chrome.debugger.onDetach.addListener((s, why) => self.e2eDetaches.push([Date.now(), s.tabId, why])), 'ok'))`)

	detaches := func() int {
		var n int
		_ = json.Unmarshal([]byte(extensionEval(t, `Promise.resolve(String(self.e2eDetaches.length))`)), &n)
		return n
	}
	taken := map[string]int{}
	// Each field, five times, on a fresh visit (the menu comes on a field's first focus): the value is in, and the
	// page answers the step after.
	ms, settleMS := wait.Milliseconds(), settle.Milliseconds()
	fields := []string{"email", "password", "sudo_email_otp", "note"}
	if only := os.Getenv("MEWLA_E2E_FIELDS"); only != "" {
		fields = strings.Split(only, ",")
	}
	for _, field := range fields {
		for i := 1; i <= 5 && field != "none"; i++ {
			value := fmt.Sprintf("1234567%d", i)
			before := detaches()
			out, err := mcp.callE("browser_run_code_unsafe", map[string]any{"code": fmt.Sprintf(`async (page) => {
			  await page.goto(%q);
			  await page.waitForTimeout(%d);
			  await page.locator('#%s').fill('%s');
			  await page.waitForTimeout(%d);
			  return JSON.stringify({ value: await page.locator('#%s').inputValue(), title: await page.title() });
			}`, site.URL+"/", settleMS, field, value, ms, field)})
			if err != nil || !strings.Contains(out, `\"value\":\"`+value+`\"`) {
				t.Fatalf("%s, time %d: %v %s", field, i, err, out)
			}
			taken[field] += detaches() - before
		}
	}

	// Neighbours: the menu in a cross-site frame of the page (an out-of-process frame, a child session of the tab's
	// that Chrome takes too), and a select, a file and a checkbox on the page after Chrome took and gave it back.
	upload := filepath.Join(root, "note.txt")
	os.WriteFile(upload, []byte("hello"), 0o600)
	before := detaches()
	out, err = mcp.callE("browser_run_code_unsafe", map[string]any{"code": fmt.Sprintf(`async (page) => {
	  await page.goto(%q);
	  await page.waitForTimeout(%d);
	  const inner = page.frameLocator('iframe').locator('#inner');
	  await inner.fill('framed@example.com');
	  await page.waitForTimeout(%d);
	  await page.locator('#email').fill('top@example.com');
	  await page.waitForTimeout(%d);
	  await page.selectOption('#plan', 'team');
	  await page.setInputFiles('#file', %q);
	  await page.check('#agree');
	  return JSON.stringify({ inner: await inner.inputValue(), email: await page.inputValue('#email'), plan: await page.inputValue('#plan'),
	    file: await page.$eval('#file', e => e.files[0] && e.files[0].name), agree: await page.isChecked('#agree') });
	}`, site.URL+"/framed", settleMS, ms, ms, upload)})
	want := `{\"inner\":\"framed@example.com\",\"email\":\"top@example.com\",\"plan\":\"team\",\"file\":\"note.txt\",\"agree\":true}`
	if err != nil || !strings.Contains(out, want) {
		t.Fatalf("the framed page: %v %s", err, out)
	}
	taken["framed page, select, file, checkbox"] += detaches() - before

	// The owner's case: a code is filled and sent in one script, five times; each reaches the site, and the page
	// that comes next (where the stand-in shows its "save this login?" bar) is read.
	for i := 1; i <= 5; i++ {
		code := fmt.Sprintf("8765432%d", i)
		before := detaches()
		out, err := mcp.callE("browser_run_code_unsafe", map[string]any{"code": fmt.Sprintf(`async (page) => {
		  await page.goto(%q);
		  await page.waitForTimeout(%d);
		  await page.getByLabel('Code').fill('%s');
		  await page.waitForTimeout(%d);
		  await page.getByRole('button', { name: 'Verify' }).click();
		  await page.waitForURL('**/sessions/sudo');
		  await page.waitForTimeout(%d);
		  return await page.title();
		}`, site.URL+"/", settleMS, code, ms, ms)})
		if err != nil || !strings.Contains(out, "confirmed") || lastCode.Load().(string) != code {
			t.Fatalf("send %d: %v %s (the site has %d posts, last code %q)", i, err, out, posts.Load(), lastCode.Load())
		}
		taken["code filled and sent"] += detaches() - before
	}
	t.Logf("times Chrome took the page, by step (5 runs each): %v", taken)
	if n := posts.Load(); n != 5 {
		t.Fatalf("the site got %d posts, want 5", n)
	}

	// The agent kept its one tab all along, and the stand-in did take the page from it (else nothing was tested).
	if after := agentTab(); after != tabBefore {
		t.Fatalf("the agent's tab was %s and is %s", tabBefore, after)
	}
	out = mcp.call(t, "browser_tabs", map[string]any{"action": "list"})
	if strings.Count(out, "- ") != 1 && strings.Count(out, "(current)") != 1 {
		t.Fatalf("tabs: %s", out)
	}
	var seen []struct {
		Outcome string `json:"outcome"`
		Frames  int    `json:"frames"`
	}
	raw := heals()
	_ = json.Unmarshal([]byte(raw), &seen)
	healed := 0
	for _, h := range seen {
		if h.Outcome == "healed" {
			healed++
		} else {
			t.Errorf("a heal did not hold: %s", raw)
		}
	}
	if healed == 0 {
		t.Fatalf("Chrome never took the page from the agent: the stand-in's menu did not come (%s)", raw)
	}
	t.Logf("Chrome took the page %d times; each time it was the agent's again: %s", healed, raw)

	// 12-07, the owner's case: the person types into a sign-in in the agent's window from Screen, and the password
	// manager's menu comes as their click focuses the field. Their keys reach the page all the same, through the
	// extension's own debugger in a tab the agent's tools do not hold (one Chrome took, one left for the person).
	bridge.mu.Lock()
	personKey := fmt.Sprintf("c%s-%d", bridge.run, bridge.nextID)
	bridge.mu.Unlock()
	personTab := extensionEval(t, `chrome.tabs.query({}).then(async ts => { const a = ts.find(x => x.url && x.url.startsWith('`+site.URL+`') && !x.url.endsWith('/person')); const n = await chrome.tabs.create({ windowId: a.windowId, url: '`+site.URL+`/', active: true }); return String(n.id); })`)
	time.Sleep(1500 * time.Millisecond)
	var personWS string
	for _, target := range cdpTargets(t) {
		if target["type"] == "page" && fmt.Sprint(target["url"]) == site.URL+"/" {
			personWS = fmt.Sprint(target["webSocketDebuggerUrl"])
		}
	}
	t.Logf("the person's tab %s, in the agent's window: %s", personTab, extensionEval(t, `chrome.tabs.query({}).then(ts => JSON.stringify(ts.map(x => ({id: x.id, win: x.windowId, active: x.active, url: x.url}))))`))
	at := func(id string) (float64, float64) {
		var xy [2]float64
		raw := evalIn(t, personWS, `(() => { const r = document.getElementById('`+id+`').getBoundingClientRect(); return JSON.stringify([r.left + r.width/2 + (outerWidth - innerWidth), r.top + r.height/2 + (outerHeight - innerHeight)]); })()`)
		_ = json.Unmarshal([]byte(raw), &xy)
		return xy[0], xy[1]
	}
	click := func(x, y float64) {
		for _, kind := range []string{"mousePressed", "mouseReleased"} {
			if err := bridge.PageInput(personKey, PageInput{Method: "Input.dispatchMouseEvent", Params: map[string]any{"type": kind, "x": x, "y": y, "button": "left", "clickCount": 1}}); err != nil {
				t.Fatalf("the person's click: %v", err)
			}
		}
	}
	keys := func(text string) {
		for _, r := range text {
			for _, down := range []bool{true, false} {
				params := map[string]any{"type": "keyUp", "key": string(r)}
				if down {
					params["type"], params["text"] = "keyDown", string(r)
				}
				if err := bridge.PageInput(personKey, PageInput{Method: "Input.dispatchKeyEvent", Params: params}); err != nil {
					t.Fatalf("the person's key: %v", err)
				}
				time.Sleep(15 * time.Millisecond)
			}
		}
	}
	value := func(id string) string {
		var v string
		_ = json.Unmarshal([]byte(evalIn(t, personWS, `JSON.stringify(document.getElementById('`+id+`').value)`)), &v)
		return v
	}
	if personWS == "" {
		t.Fatal("the person's tab is not open")
	}
	beforePerson := detaches()
	x, y := at("email")
	click(x, y)
	time.Sleep(wait)
	keys("person@example.com")
	for i := 0; i < 50 && value("email") != "person@example.com"; i++ {
		time.Sleep(100 * time.Millisecond)
	}
	if got := value("email"); got != "person@example.com" {
		t.Fatalf("the person typed into the sign-in with the menu up; it has %q (detaches %d)", got, detaches()-beforePerson)
	}
	menus := evalIn(t, personWS, `String(document.querySelectorAll('body > div[popover]').length)`)
	t.Logf("the person's keys reached the sign-in (the menu's frames now %s, Chrome took the tab %d times meanwhile)", menus, detaches()-beforePerson)
	extensionEval(t, `chrome.tabs.remove(`+personTab+`).then(() => 'ok')`)

	// A page that cannot be had back: the tab goes to another extension's own page. The agent's Worker is told,
	// through the extension, its native host and the bridge, and the window stays.
	if os.Getenv("MEWLA_E2E_EXTENSIONS") != "" {
		return
	}
	standIn := unpackedExtensionID(t, menu)
	_, _ = mcp.callE("browser_navigate", map[string]any{"url": "chrome-extension://" + standIn + "/menu.html"})
	var notes []string
	for i := 0; i < 50 && len(notes) == 0; i++ {
		time.Sleep(100 * time.Millisecond)
		notes = bridge.TakeNotes(worker)
	}
	if len(notes) != 1 || !strings.Contains(notes[0], "the tab went to another extension's own page") || !strings.Contains(notes[0], "still open in your window") {
		t.Fatalf("the Worker's notes: %q", notes)
	}
	t.Logf("the Worker hears: %s", notes[0])
	out, err = mcp.callE("browser_navigate", map[string]any{"url": site.URL + "/"})
	if err != nil || !strings.Contains(out, "sign in") {
		t.Fatalf("the agent goes on in its window: %v %s", err, out)
	}
	lostOpen := 0
	for _, target := range cdpTargets(t) {
		if target["type"] == "page" && strings.HasSuffix(fmt.Sprint(target["url"]), standIn+"/menu.html") {
			lostOpen++
		}
	}
	if lostOpen != 1 {
		t.Fatalf("the page the agent lost is not open (%d)", lostOpen)
	}
}

// unpackedExtensionID is the ID Chrome gives an extension loaded unpacked from dir: its path's SHA-256, the first
// 32 hex digits written a to p.
func unpackedExtensionID(t *testing.T, dir string) string {
	t.Helper()
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(real))
	id := make([]byte, 32)
	for i, c := range hex.EncodeToString(sum[:16]) {
		v := c - '0'
		if c >= 'a' {
			v = c - 'a' + 10
		}
		id[i] = byte('a' + v)
	}
	return string(id)
}
