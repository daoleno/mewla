package server

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/classifier"
)

type sessionPageFixture struct {
	server     *Server
	manager    *auth.Manager
	privateKey ed25519.PrivateKey
	deviceID   string
	worker     *classifier.Worker
	live       bool
}

func newSessionPageFixture(t *testing.T, cwd string) *sessionPageFixture {
	t.Helper()
	manager, privateKey, deviceID := sessionFileAuthFixture(t)
	f := &sessionPageFixture{
		manager:    manager,
		privateKey: privateKey,
		deviceID:   deviceID,
		worker:     &classifier.Worker{ID: "main:@page", Cwd: cwd, ProcessID: 77, StartedAt: time.Date(2026, 11, 24, 3, 0, 0, 0, time.UTC)},
		live:       true,
	}
	f.server = New(manager, nil, nil, nil, nil, nil, nil)
	f.server.sessionFileWorkerLoader = func(id string) *classifier.Worker {
		if !f.live || id != f.worker.ID {
			return nil
		}
		copy := *f.worker
		return &copy
	}
	return f
}

// grant asks for a page grant for reference and returns the response.
func (f *sessionPageFixture) grant(t *testing.T, reference string) *httptest.ResponseRecorder {
	t.Helper()
	resolved, err := openSessionFile(f.worker.Cwd, reference)
	generation := ""
	if err == nil {
		generation = resolved.generation
		_ = resolved.file.Close()
	}
	body, _ := json.Marshal(map[string]any{
		"worker_id":  f.worker.ID,
		"process_id": f.worker.ProcessID,
		"started_at": f.worker.StartedAt.UnixMilli(),
		"path":       reference,
		"generation": generation,
	})
	request := httptest.NewRequest(http.MethodPost, "/session-page-grant", bytes.NewReader(body))
	request.Header.Set("Authorization", sessionFileAuthorizationHeader(t, f.privateKey, f.manager.DaemonID(), f.deviceID))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(response, request)
	return response
}

// pagePath grants reference and returns the page's URL path.
func (f *sessionPageFixture) pagePath(t *testing.T, reference string) string {
	t.Helper()
	response := f.grant(t, reference)
	if response.Code != http.StatusOK {
		t.Fatalf("grant %s: status=%d body=%q", reference, response.Code, response.Body.String())
	}
	var answer struct {
		Version     int    `json:"version"`
		Path        string `json:"path"`
		ExpiresAtMS int64  `json:"expires_at_ms"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	if answer.Version != 1 || !strings.HasPrefix(answer.Path, sessionPagePrefix) || answer.ExpiresAtMS <= time.Now().UnixMilli() {
		t.Fatalf("grant answer = %#v", answer)
	}
	return answer.Path
}

func (f *sessionPageFixture) get(path string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:4000"+path, nil)
	request.Host = "127.0.0.1:4000"
	response := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(response, request)
	return response
}

func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// folderOf: the page path's grant prefix, to ask for other files under the same grant.
func folderOf(pagePath string) string {
	return pagePath[:strings.LastIndex(pagePath, "/")+1]
}

func assertSandboxed(t *testing.T, label string, response *httptest.ResponseRecorder) {
	t.Helper()
	policy := response.Header().Get("Content-Security-Policy")
	if !strings.HasPrefix(policy, "sandbox allow-scripts ") || strings.Contains(policy, "allow-same-origin") || strings.Contains(policy, "allow-top-navigation") {
		t.Fatalf("%s: status %d, policy %q is not an opaque sandbox", label, response.Code, policy)
	}
	if response.Header().Get("Referrer-Policy") != "no-referrer" || response.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("%s: headers = %v", label, response.Header())
	}
}

func TestSessionPageServesThePageAndItsFolderSandboxed(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cwd := t.TempDir()
	writeFiles(t, cwd, map[string]string{
		"out/report.html":    `<!doctype html><script src="./chart.js"></script>`,
		"out/chart.js":       "console.log(1)",
		"out/data.json":      `{"ok":true}`,
		"out/style.css":      "body{}",
		"out/img/x.png":      "\x89PNG\r\n\x1a\n",
		"out/page two.html":  `<meta charset="gbk">`,
		"out/.env":           "SECRET=1",
		"out/.git/config":    "[core]",
		"outside.html":       "<p>outside</p>",
		"other/secrets.html": "<p>other</p>",
	})
	f := newSessionPageFixture(t, cwd)
	page := f.pagePath(t, "out/report.html")
	folder := folderOf(page)

	entry := f.get(page)
	if entry.Code != http.StatusOK || entry.Body.String() != `<!doctype html>`+sessionPageScripts(`{"items":[]}`)+`<script src="./chart.js"></script>` {
		t.Fatalf("entry: status=%d body=%q", entry.Code, entry.Body.String())
	}
	if got := entry.Header().Get("Content-Type"); got != "text/html; charset=utf-8" {
		t.Fatalf("entry content type = %q", got)
	}
	if entry.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Fatal("the page's opaque origin cannot read its own files")
	}
	policy := entry.Header().Get("Content-Security-Policy")
	scope := "http://127.0.0.1:4000" + folder + " https://127.0.0.1:4000" + folder
	for _, want := range []string{"default-src " + scope + " https: ", "connect-src " + scope + " https: wss:", "frame-ancestors http://127.0.0.1:4000 https://127.0.0.1:4000", "form-action 'none'"} {
		if !strings.Contains(policy, want) {
			t.Fatalf("policy %q lacks %q", policy, want)
		}
	}
	assertSandboxed(t, "entry", entry)

	for name, contentType := range map[string]string{"chart.js": "text/javascript; charset=utf-8", "data.json": "application/json", "style.css": "text/css; charset=utf-8", "img/x.png": "image/png", "page%20two.html": "text/html; charset=gbk"} {
		response := f.get(folder + name)
		if response.Code != http.StatusOK || response.Header().Get("Content-Type") != contentType {
			t.Fatalf("%s: status=%d type=%q", name, response.Code, response.Header().Get("Content-Type"))
		}
		assertSandboxed(t, name, response)
	}

	// Nothing above the folder, no hidden file, no other system's separator, no empty part.
	for _, name := range []string{"../outside.html", "%2e%2e/outside.html", "img/..%2f..%2foutside.html", "..%5coutside.html", ".env", ".git/config", "", "img/", "%2Fetc%2Fpasswd"} {
		response := f.get(folder + name)
		// The mux sends a path with ".." to its clean form, which no longer carries the grant.
		if response.Code >= 300 && response.Code < 400 {
			response = f.get(response.Header().Get("Location"))
		}
		if response.Code == http.StatusOK {
			t.Fatalf("%q was served: %q", name, response.Body.String())
		}
		assertSandboxed(t, "refusal "+name, response)
	}
	// A file of another folder is reachable only through its own grant.
	other := f.pagePath(t, "other/secrets.html")
	if f.get(folder+"secrets.html").Code == http.StatusOK || f.get(folderOf(other)+"report.html").Code == http.StatusOK {
		t.Fatal("a grant reached another folder")
	}
}

// Every HTML file of the page gets the storage script before anything of its own, after its doctype (a page keeps
// its standards mode); it is told its own charset in the header, since the script moves its declaration past the
// 1024 bytes a browser reads for one. Other files are served as written.
func TestSessionPageHTMLGetsStorageBeforeItsOwnScripts(t *testing.T) {
	script := sessionPageScripts("null")
	for _, c := range []struct{ page, served string }{
		{`<!DOCTYPE html><html><script type="module">localStorage</script>`, `<!DOCTYPE html>` + script + `<html><script type="module">localStorage</script>`},
		{"\xEF\xBB\xBF\n<!-- built -->\n<!doctype html>\n<p>x", "\xEF\xBB\xBF\n<!-- built -->\n<!doctype html>" + script + "\n<p>x"},
		{"\xEF\xBB\xBF<p>no doctype", "\xEF\xBB\xBF" + script + "<p>no doctype"},
		{`<html><p>no doctype`, script + `<html><p>no doctype`},
	} {
		if got := string(withSessionPageScripts([]byte(c.page), "null")); got != c.served {
			t.Fatalf("%q served as %q", c.page, got)
		}
	}
	for page, contentType := range map[string]string{
		`<meta charset="utf-8">`: "text/html; charset=utf-8",
		`<meta charset=GBK>`:     "text/html; charset=gbk",
		`<meta http-equiv="Content-Type" content="text/html; charset=Shift_JIS">`: "text/html; charset=shift_jis",
		`<p>no charset`: "text/html; charset=utf-8",
		strings.Repeat(" ", 1100) + `<meta charset="gbk">`: "text/html; charset=utf-8",
	} {
		if got := sessionPageHTMLContentType([]byte(page)); got != contentType {
			t.Fatalf("%.40q: content type %q, want %q", page, got, contentType)
		}
	}
	for _, line := range strings.Split(sessionPageStorageScript+sessionPageDownloadsScript, "\n") {
		for _, r := range line {
			if r > 0x7f {
				t.Fatalf("the storage script is not ASCII: %q", line)
			}
		}
	}
	if strings.Contains(strings.ToLower(sessionPageStorageScript+sessionPageDownloadsScript), "</script") {
		t.Fatal("a page script closes its own tag")
	}

	t.Setenv("HOME", t.TempDir())
	cwd := t.TempDir()
	writeFiles(t, cwd, map[string]string{"deck/index.html": "<!doctype html><p>deck", "deck/two.htm": "<p>two", "deck/app.js": "localStorage"})
	f := newSessionPageFixture(t, cwd)
	folder := folderOf(f.pagePath(t, "deck/index.html"))
	script = sessionPageScripts(`{"items":[]}`)
	for name, body := range map[string]string{"index.html": "<!doctype html>" + script + "<p>deck", "two.htm": script + "<p>two", "app.js": "localStorage"} {
		response := f.get(folder + name)
		if response.Code != http.StatusOK || response.Body.String() != body || response.Header().Get("Content-Length") != strconv.Itoa(len(body)) {
			t.Fatalf("%s: status=%d length=%q body=%.80q", name, response.Code, response.Header().Get("Content-Length"), response.Body.String())
		}
	}
	// A range of the page is a range of what is served.
	request := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:4000"+folder+"index.html", nil)
	request.Header.Set("Range", "bytes=0-22")
	response := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusPartialContent || response.Body.String() != "<!doctype html><script>" {
		t.Fatalf("range: status=%d body=%q", response.Code, response.Body.String())
	}
}

func TestSessionPageRefusesASymlinkOutOfItsFolder(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cwd := t.TempDir()
	writeFiles(t, cwd, map[string]string{"out/report.html": "<p>r</p>", "secret.txt": "secret", "out/inner/real.txt": "inner"})
	if err := os.Symlink(filepath.Join(cwd, "secret.txt"), filepath.Join(cwd, "out", "escape.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(cwd, filepath.Join(cwd, "out", "up")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(cwd, "out", "inner", "real.txt"), filepath.Join(cwd, "out", "alias.txt")); err != nil {
		t.Fatal(err)
	}
	f := newSessionPageFixture(t, cwd)
	folder := folderOf(f.pagePath(t, "out/report.html"))
	for _, name := range []string{"escape.txt", "up/secret.txt"} {
		if response := f.get(folder + name); response.Code == http.StatusOK {
			t.Fatalf("%s escaped the folder: %q", name, response.Body.String())
		}
	}
	if response := f.get(folder + "alias.txt"); response.Code != http.StatusOK || response.Body.String() != "inner" {
		t.Fatalf("a link inside the folder: status=%d", response.Code)
	}
}

func TestSessionPageGrantLapsesAndOutlivesTheSession(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cwd := t.TempDir()
	writeFiles(t, cwd, map[string]string{"report.html": "<p>r</p>", "notes.txt": "n"})
	f := newSessionPageFixture(t, cwd)
	page := f.pagePath(t, "report.html")

	// The Session ended: the grant it gave still opens the page and its files.
	f.live = false
	if response := f.get(page); response.Code != http.StatusOK {
		t.Fatalf("after the Session: status=%d", response.Code)
	}
	// The ended run still grants its own files (session_runs.go); a run never seen live does not.
	if response := f.grant(t, "report.html"); response.Code != http.StatusOK {
		t.Fatalf("a grant for the ended run: status=%d", response.Code)
	}
	f.worker.ProcessID += 9
	if response := f.grant(t, "report.html"); response.Code != http.StatusConflict {
		t.Fatalf("a grant for a run never seen live: status=%d", response.Code)
	}
	f.worker.ProcessID -= 9
	f.live = true

	// A changed signature, or a grant moved to another folder, is refused.
	token := strings.TrimPrefix(folderOf(page), sessionPagePrefix)
	token = strings.TrimSuffix(token, "/")
	encoded, signature, _ := strings.Cut(token, ".")
	tampered := sessionPagePrefix + encoded + "." + strings.Repeat("0", len(signature)) + "/report.html"
	if response := f.get(tampered); response.Code != http.StatusUnauthorized {
		t.Fatalf("tampered: status=%d", response.Code)
	}
	forged, _ := f.server.verifySessionPageGrant(token)
	forged.Root = "/"
	payload, _ := json.Marshal(forged)
	if response := f.get(sessionPagePrefix + base64.RawURLEncoding.EncodeToString(payload) + "." + signature + "/etc/passwd"); response.Code != http.StatusUnauthorized {
		t.Fatal("a forged root was served")
	}

	// Past its lifetime the link is refused.
	f.server.sessionFileCapabilityClock = func() time.Time { return time.Now().Add(sessionPageGrantTTL + time.Minute) }
	expired := f.get(page)
	if expired.Code != http.StatusUnauthorized {
		t.Fatalf("expired: status=%d", expired.Code)
	}
	assertSandboxed(t, "expired", expired)
	f.server.sessionFileCapabilityClock = nil

	// A device no longer paired loses its open pages.
	if _, err := f.manager.RevokeDevice(f.deviceID); err != nil {
		t.Fatal(err)
	}
	if response := f.get(page); response.Code != http.StatusUnauthorized {
		t.Fatalf("revoked device: status=%d", response.Code)
	}
}

func TestSessionPageGrantIsForHTMLOnly(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cwd := t.TempDir()
	writeFiles(t, cwd, map[string]string{"notes.txt": "n", "readme.md": "# r", "fake.html": "\x00\x01binary"})
	f := newSessionPageFixture(t, cwd)
	for _, name := range []string{"notes.txt", "readme.md", "fake.html"} {
		if response := f.grant(t, name); response.Code == http.StatusOK {
			t.Fatalf("%s got a page grant", name)
		}
	}
	if response := f.get(sessionPagePrefix + "garbage/report.html"); response.Code != http.StatusUnauthorized {
		t.Fatalf("garbage grant: status=%d", response.Code)
	}
}

func TestSessionPageServesNoFolderOfTheHomeOrStateRoot(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	home, _ = filepath.EvalSymlinks(home)
	state := filepath.Join(home, ".mewla")
	writeFiles(t, home, map[string]string{
		"report.html":                           "<p>home</p>",
		"notes.txt":                             "private",
		".mewla/report.html":                    "<p>state</p>",
		".mewla/devices.json":                   "{}",
		".mewla/brain/report.html":              "<p>brain</p>",
		".mewla/brain/secrets.txt":              "s",
		".mewla/brain/workspace/out/chart.html": "<p>chart</p>",
		".mewla/brain/workspace/out/data.json":  "{}",
		".mewla/worktrees/repo/r.html":          "<p>w</p>",
		".mewla/worktrees/repo/d.csv":           "a,b",
		"projects/q3/report.html":               "<p>q3</p>",
		"projects/q3/data.csv":                  "a,b",
	})
	f := newSessionPageFixture(t, home)
	cases := []struct {
		page, sibling string
		siblings      bool
	}{
		{"report.html", "notes.txt", false},
		{".mewla/report.html", "devices.json", false},
		{".mewla/brain/report.html", "secrets.txt", false},
		{".mewla/brain/workspace/out/chart.html", "data.json", true},
		{".mewla/worktrees/repo/r.html", "d.csv", true},
		{"projects/q3/report.html", "data.csv", true},
	}
	for _, c := range cases {
		page := f.pagePath(t, c.page)
		if response := f.get(page); response.Code != http.StatusOK {
			t.Fatalf("%s: the page itself: status=%d", c.page, response.Code)
		}
		if served := f.get(folderOf(page)+c.sibling).Code == http.StatusOK; served != c.siblings {
			t.Fatalf("%s: sibling %s served=%v, want %v", c.page, c.sibling, served, c.siblings)
		}
	}
	if sessionPageServesFolder("/") || sessionPageServesFolder(filepath.Dir(home)) || sessionPageServesFolder(state) {
		t.Fatal("the filesystem root, a folder holding the home or the state root serve their files")
	}
}

func TestPrivateListenerServesSessionPages(t *testing.T) {
	if !privateAllowedPath("/session-page/abc.def/report.html") || !privateAllowedPath("/session-page-grant") {
		t.Fatal("the private listener refuses Session pages")
	}
	if privateAllowedPath("/session-pages") || privateAllowedPath("/pair") {
		t.Fatal("the private listener serves more than its routes")
	}
}

// A film in a page plays and downloads whatever its size (owner 12-28: a 152 MB film beside an index.html
// answered "Session file exceeds the size limit" to the player and to Download): it streams from disk in Range
// requests. The page's bound is for what is read whole.
func TestSessionPageStreamsAFilmOfAnySize(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cwd := t.TempDir()
	writeFiles(t, cwd, map[string]string{"demo/index.html": `<video src="film.mp4" controls></video><a href="film.mp4" download>Download</a>`})
	const size = 160 << 20
	// Sparse but for a mark in the middle: it takes no disk.
	film, err := os.Create(filepath.Join(cwd, "demo", "film.mp4"))
	if err != nil {
		t.Fatal(err)
	}
	mark := []byte("THE-MIDDLE-OF-THE-FILM")
	if err := film.Truncate(size); err != nil {
		t.Fatal(err)
	}
	if _, err := film.WriteAt(mark, size/2); err != nil {
		t.Fatal(err)
	}
	if err := film.Close(); err != nil {
		t.Fatal(err)
	}
	f := newSessionPageFixture(t, cwd)
	server := httptest.NewServer(f.server.Handler())
	defer server.Close()
	url := server.URL + folderOf(f.pagePath(t, "demo/index.html")) + "film.mp4"

	seek, _ := http.NewRequest(http.MethodGet, url, nil)
	seek.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", size/2, size/2+len(mark)-1))
	response, err := http.DefaultClient.Do(seek)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if response.StatusCode != http.StatusPartialContent || !bytes.Equal(got, mark) || response.Header.Get("Content-Type") != "video/mp4" {
		t.Fatalf("seek: status=%d type=%q body=%q", response.StatusCode, response.Header.Get("Content-Type"), got)
	}

	want := sha256.New()
	source, err := os.Open(filepath.Join(cwd, "demo", "film.mp4"))
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	if _, err := io.Copy(want, source); err != nil {
		t.Fatal(err)
	}
	// Nothing is read whole: serving the film allocates a small part of its size.
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	download, err := http.Get(url + "?disposition=attachment&filename=My%20film.mp4")
	if err != nil {
		t.Fatal(err)
	}
	defer download.Body.Close()
	sum := sha256.New()
	written, err := io.Copy(sum, download.Body)
	if err != nil || download.StatusCode != http.StatusOK || written != size || !bytes.Equal(sum.Sum(nil), want.Sum(nil)) {
		t.Fatalf("download: status=%d bytes=%d err=%v", download.StatusCode, written, err)
	}
	runtime.ReadMemStats(&after)
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated > 32<<20 {
		t.Fatalf("download: %d bytes allocated for a %d byte film", allocated, size)
	}
	if got := download.Header.Get("Content-Disposition"); got != `attachment; filename="My film.mp4"` {
		t.Fatalf("download: Content-Disposition=%q", got)
	}
}

// What is read whole keeps its bound, and says in plain words that it can be downloaded, which gives the
// file's own bytes.
func TestSessionPageOffersADownloadOfWhatIsTooBigToShow(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cwd := t.TempDir()
	writeFiles(t, cwd, map[string]string{"demo/index.html": "<p>hi</p>"})
	for _, name := range []string{"huge.html", "huge.js", "huge.css", "huge.csv"} {
		if err := os.WriteFile(filepath.Join(cwd, "demo", name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(filepath.Join(cwd, "demo", name), maxSessionPageFileBytes+1); err != nil {
			t.Fatal(err)
		}
	}
	f := newSessionPageFixture(t, cwd)
	folder := folderOf(f.pagePath(t, "demo/index.html"))
	for _, name := range []string{"huge.html", "huge.js", "huge.css"} {
		refused := f.get(folder + name)
		body := refused.Body.String()
		if refused.Code != http.StatusRequestEntityTooLarge || !strings.Contains(body, "Download it") ||
			!strings.Contains(body, `href="?disposition=attachment"`) || strings.Contains(body, "size limit") {
			t.Fatalf("%s: status=%d body=%q", name, refused.Code, body)
		}
		assertSandboxed(t, name, refused)
		saved := f.get(folder + name + "?disposition=attachment")
		if saved.Code != http.StatusOK || saved.Body.Len() != maxSessionPageFileBytes+1 {
			t.Fatalf("%s download: status=%d bytes=%d", name, saved.Code, saved.Body.Len())
		}
	}
	if data := f.get(folder + "huge.csv"); data.Code != http.StatusOK || data.Body.Len() != maxSessionPageFileBytes+1 {
		t.Fatalf("huge.csv: status=%d bytes=%d", data.Code, data.Body.Len())
	}
	// A download of a page is the file as it is: nothing of Mewla's added.
	if saved := f.get(folder + "index.html?disposition=attachment"); saved.Body.String() != "<p>hi</p>" {
		t.Fatalf("index.html download = %q", saved.Body.String())
	}
}
