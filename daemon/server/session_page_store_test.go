package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/statedir"
)

var sessionPageKeptPattern = regexp.MustCompile(`\}\)\s*\((null|\{"items":.*?\})\);</script>`)

// kept is the localStorage the served page at path starts with.
func (f *sessionPageFixture) kept(t *testing.T, path string) map[string]string {
	t.Helper()
	response := f.get(path)
	match := sessionPageKeptPattern.FindStringSubmatch(response.Body.String())
	if response.Code != http.StatusOK || match == nil || match[1] == "null" {
		t.Fatalf("%s: status=%d, no store in the page", path, response.Code)
	}
	var seed struct {
		Items [][2]string `json:"items"`
	}
	if err := json.Unmarshal([]byte(match[1]), &seed); err != nil {
		t.Fatalf("%s: store %q: %v", path, match[1], err)
	}
	items := map[string]string{}
	for _, pair := range seed.Items {
		items[pair[0]] = pair[1]
	}
	return items
}

// post writes to the store below the grant of the page at path, as its script does from an opaque origin.
func (f *sessionPageFixture) post(path, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:4000"+folderOf(path)+sessionPageStorePath, strings.NewReader(body))
	request.Header.Set("Origin", "null")
	request.Header.Set("Content-Type", "text/plain;charset=UTF-8")
	response := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(response, request)
	return response
}

func (f *sessionPageFixture) keep(t *testing.T, path, writer string, n int, changes ...[2]any) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"writer": writer, "n": n, "changes": changes})
	if response := f.post(path, string(body)); response.Code != http.StatusNoContent {
		t.Fatalf("write: status=%d body=%q", response.Code, response.Body.String())
	}
}

func TestSessionPageStorageIsKeptPerFile(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cwd := t.TempDir()
	writeFiles(t, cwd, map[string]string{"a.html": "<p>a", "b.html": "<p>b", "deeper/a.html": "<p>c"})
	f := newSessionPageFixture(t, cwd)
	a, b, c := f.pagePath(t, "a.html"), f.pagePath(t, "b.html"), f.pagePath(t, "deeper/a.html")

	f.keep(t, a, "one", 2, [2]any{"place", "a's"}, [2]any{"__proto__", "</script><p>中文 😀"})
	f.keep(t, b, "two", 1, [2]any{"place", "b's"})

	// The same key names, apart: by file, a same name in another folder too.
	if got := f.kept(t, a); got["place"] != "a's" || got["__proto__"] != "</script><p>中文 😀" || len(got) != 2 {
		t.Fatalf("a keeps %q", got)
	}
	if got := f.kept(t, b); got["place"] != "b's" || len(got) != 1 {
		t.Fatalf("b keeps %q", got)
	}
	if got := f.kept(t, c); len(got) != 0 {
		t.Fatalf("deeper/a.html keeps %q", got)
	}
	// A page's grant reaches its own file's store only: another file read under it starts with the grant's, so
	// neither reading nor writing under a.html's grant touches what b.html keeps.
	if got := f.kept(t, folderOf(a)+"b.html"); got["place"] != "a's" {
		t.Fatalf("b.html under a.html's grant sees %q", got)
	}
	f.keep(t, folderOf(a)+"b.html", "three", 1, [2]any{"place", "a's, from the linked page"})
	if got := f.kept(t, b); got["place"] != "b's" {
		t.Fatalf("a write under a.html's grant reached b.html: %q", got)
	}
	// The store is never a file of the page, and what the page served is ASCII with no tag of the value's.
	if response := f.get(folderOf(a) + sessionPageStorePath); response.Code != http.StatusForbidden {
		t.Fatalf("reading the store: status=%d", response.Code)
	}
	served := f.get(a)
	if strings.Count(served.Body.String(), "</script>") != 2 || strings.ContainsFunc(served.Body.String(), func(r rune) bool { return r > 0x7f }) {
		t.Fatalf("the value left its script: %q", served.Body.String())
	}
	// Never from a cache: the store changes while the file does not.
	if served.Header().Get("Cache-Control") != "no-store" || served.Header().Get("Last-Modified") != "" {
		t.Fatalf("cacheable: %v", served.Header())
	}

	// A new version of the file, opened again under a new grant, keeps it; so does a daemon started again.
	writeFiles(t, cwd, map[string]string{"a.html": "<p>a, the second version"})
	f.server.pageStores = sessionPageStores{}
	if got := f.kept(t, f.pagePath(t, "a.html")); got["place"] != "a's, from the linked page" {
		t.Fatalf("after a new version: %q", got)
	}

	// Removing and clearing.
	f.keep(t, a, "one", 3, [2]any{"__proto__", nil})
	if got := f.kept(t, a); len(got) != 1 {
		t.Fatalf("after a removal: %q", got)
	}
	if response := f.post(a, `{"writer":"one","n":5,"clear":true,"changes":[["new","x"]]}`); response.Code != http.StatusNoContent {
		t.Fatalf("clear: status=%d", response.Code)
	}
	if got := f.kept(t, a); len(got) != 1 || got["new"] != "x" {
		t.Fatalf("after clear: %q", got)
	}
	// A write that was overtaken by a later one of the same load changes nothing.
	f.keep(t, a, "one", 4, [2]any{"new", "older"})
	if got := f.kept(t, a); got["new"] != "x" {
		t.Fatalf("an overtaken write applied: %q", got)
	}
}

func TestSessionPageStorageWrites(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cwd := t.TempDir()
	writeFiles(t, cwd, map[string]string{"report.html": "<p>r"})
	f := newSessionPageFixture(t, cwd)
	page := f.pagePath(t, "report.html")
	write := `{"writer":"w","n":1,"changes":[["k","v"]]}`

	response := f.post(page, write)
	if response.Code != http.StatusNoContent {
		t.Fatalf("write: status=%d body=%q", response.Code, response.Body.String())
	}
	// The page stays an opaque origin: sandboxed without allow-same-origin, on this answer too.
	assertSandboxed(t, "a write", response)
	for _, bad := range []string{`{"writer":"","n":1}`, `{"writer":"w","n":2,"changes":[[null,"v"]]}`, `nonsense`} {
		if response := f.post(page, bad); response.Code == http.StatusNoContent {
			t.Fatalf("%q was taken", bad)
		}
	}
	// A browser's bound on one page: past it the write is refused and what is kept stays.
	big, _ := json.Marshal(map[string]any{"writer": "w", "n": 3, "changes": [][2]string{{"big", strings.Repeat("x", maxSessionPageStoreUnits)}}})
	if response := f.post(page, string(big)); response.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("over the bound: status=%d", response.Code)
	}
	if got := f.kept(t, page); len(got) != 1 || got["k"] != "v" {
		t.Fatalf("kept %q", got)
	}

	// One store is bounded on disk too: characters that take six bytes each there.
	// Two writes, each within the bound of one, that together pass it.
	heavy := func(key string) [2]any { return [2]any{key, strings.Repeat("\x01", 3<<19)} }
	f.keep(t, page, "heavy", 1, heavy("a"))
	body, _ := json.Marshal(map[string]any{"writer": "heavy", "n": 2, "changes": [][2]any{heavy("b")}})
	if response := f.post(page, string(body)); response.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("over the bound on disk: status=%d", response.Code)
	}
	if response := f.post(page, `{"writer":"heavy","n":3,"changes":[["a",null]]}`); response.Code != http.StatusNoContent {
		t.Fatalf("after it: status=%d", response.Code)
	}

	// Reading a page lapses with the grant; a page left open still writes for a week.
	at := func(age time.Duration) {
		f.server.sessionFileCapabilityClock = func() time.Time { return time.Now().Add(sessionPageGrantTTL + age) }
	}
	at(time.Hour)
	if response := f.get(page); response.Code != http.StatusUnauthorized {
		t.Fatalf("an expired page was served: status=%d", response.Code)
	}
	if response := f.post(page, `{"writer":"w","n":5,"changes":[["k","later"]]}`); response.Code != http.StatusNoContent {
		t.Fatalf("a write an hour on: status=%d", response.Code)
	}
	at(sessionPageStoreWriteGrace + time.Hour)
	if response := f.post(page, write); response.Code != http.StatusUnauthorized {
		t.Fatalf("a write a week on: status=%d", response.Code)
	}
	f.server.sessionFileCapabilityClock = nil
	if got := f.kept(t, page); got["k"] != "later" {
		t.Fatalf("kept %q", got)
	}

	// A forged signature, and a device no longer paired, write nothing.
	token := strings.TrimSuffix(strings.TrimPrefix(folderOf(page), sessionPagePrefix), "/")
	encoded, signature, _ := strings.Cut(token, ".")
	if response := f.post(sessionPagePrefix+encoded+"."+strings.Repeat("0", len(signature))+"/report.html", write); response.Code != http.StatusUnauthorized {
		t.Fatalf("forged: status=%d", response.Code)
	}
	if _, err := f.manager.RevokeDevice(f.deviceID); err != nil {
		t.Fatal(err)
	}
	if response := f.post(page, write); response.Code != http.StatusUnauthorized {
		t.Fatalf("revoked: status=%d", response.Code)
	}
}

func TestSessionPageStoreIsTheFilesWhereItIs(t *testing.T) {
	here := sessionPageStoreIdentity("", "/home/a/report.html")
	if there := sessionPageStoreIdentity("computer-1", "/home/a/report.html"); there == here {
		t.Fatal("a file of another computer shares this computer's store")
	}
}

func TestSessionPageStoresAreDroppedByAgeThenSize(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	for name, age := range map[string]time.Duration{"new.json": 0, "older.json": time.Hour, "oldest.json": 2 * time.Hour, "stale.json": sessionPageStoreAge + time.Hour} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, bytes.Repeat([]byte("x"), 100), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, now.Add(-age), now.Add(-age)); err != nil {
			t.Fatal(err)
		}
	}
	pruneSessionPageStores(dir, now, 250)
	entries, _ := os.ReadDir(dir)
	var left []string
	for _, entry := range entries {
		left = append(left, entry.Name())
	}
	if strings.Join(left, " ") != "new.json older.json" {
		t.Fatalf("left %q", left)
	}
}

// A page with a policy of its own (a report that connects nowhere) reaches its store and nothing else new.
func TestSessionPageOwnPolicyStillReachesItsStore(t *testing.T) {
	const store = "http://h/session-page/t/.mewla-store https://h/session-page/t/.mewla-store"
	for _, c := range []struct{ page, served string }{
		{
			`<meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src 'unsafe-inline'; connect-src 'none'"><script>x</script>`,
			`<meta http-equiv="Content-Security-Policy" content="default-src &#39;none&#39;; script-src &#39;unsafe-inline&#39;; connect-src ` + store + `"><script>x</script>`,
		},
		{
			`<META content='default-src data:' http-equiv=content-security-policy>`,
			`<META content="default-src data:; connect-src data: ` + store + `" http-equiv=content-security-policy>`,
		},
		{
			`<meta http-equiv="content-security-policy" content="default-src &#39;none&#39;">`,
			`<meta http-equiv="content-security-policy" content="default-src &#39;none&#39;; connect-src ` + store + `">`,
		},
		// Nothing to add: no policy, one that does not say where it connects, or a text inside a script.
		{`<p>plain`, `<p>plain`},
		{`<meta http-equiv="content-security-policy" content="img-src data:">`, `<meta http-equiv="content-security-policy" content="img-src data:">`},
		{`<script>a='<meta http-equiv="content-security-policy" content="connect-src \'none\'">'</script>`, `<script>a='<meta http-equiv="content-security-policy" content="connect-src \'none\'">'</script>`},
	} {
		if got := string(allowSessionPageStore([]byte(c.page), store)); got != c.served {
			t.Fatalf("%q\nserved as %q\nwant      %q", c.page, got, c.served)
		}
	}
}

// A daemon started with its own state directory keeps its pages out of it as out of the state root.
func TestSessionPageServesNoFolderOfTheDaemonsState(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	base := statedir.Canonical(t.TempDir())
	state := filepath.Join(base, "state")
	for root, serves := range map[string]bool{
		base:                               false,
		state:                              false,
		filepath.Join(state, "page-store"): false,
		filepath.Join(state, "brain", "workspace", "a"): true,
		filepath.Join(base, "work"):                     true,
	} {
		if got := sessionPageServesFolder(root, state); got != serves {
			t.Fatalf("%s: serves %v, want %v", root, got, serves)
		}
	}
}
