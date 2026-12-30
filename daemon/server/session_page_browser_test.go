package server

import (
	"context"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// A page that keeps its state in localStorage, as a single-file Slidev deck or a Vite app does from its
// first line: in the page's opaque sandbox the browser refuses that storage, and the page used to stop there
// with nothing drawn (12-10, a 1.3 MB Slidev build opened from a Brain reply showed white). Drawn by a real
// headless Chrome against the real handler; skipped where no Chrome is installed (the injection's own test
// below gates everywhere).
func TestSessionPageWithStorageRendersInTheSandbox(t *testing.T) {
	chrome := sessionPageChrome(t)
	t.Setenv("HOME", t.TempDir())
	cwd := t.TempDir()
	writeFiles(t, cwd, map[string]string{"deck/index.html": `<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><title>deck</title>
<script type="module">
localStorage.setItem("slidev-color-schema", "light");
sessionStorage.setItem("slide", "1");
document.cookie = "seen=1";
var drawn = document.createElement("p");
drawn.id = "drawn";
drawn.textContent = "drawn:" + localStorage.getItem("slidev-color-schema") + ":" + sessionStorage.getItem("slide") + ":" + document.cookie + ":" + self.origin;
document.body.appendChild(drawn);
</script></head><body></body></html>`})
	f := newSessionPageFixture(t, cwd)
	page := f.pagePath(t, "deck/index.html")
	served := httptest.NewServer(f.server.Handler())
	defer served.Close()

	out := dumpSessionPage(t, chrome, served.URL+page)
	// Drawn with the state it wrote, still in an opaque origin ("null"): the sandbox holds.
	if !strings.Contains(out, "drawn:light:1:seen=1:null") {
		t.Fatalf("the page drew nothing in its sandbox:\n%s", out)
	}
}

// What a page keeps in localStorage outlives it, in a real browser: written then loaded again at once (a
// language switch), and read by a browser started fresh, as the app opened again is. The page stays opaque.
func TestSessionPageStorageOutlivesThePage(t *testing.T) {
	chrome := sessionPageChrome(t)
	t.Setenv("HOME", t.TempDir())
	cwd := t.TempDir()
	writeFiles(t, cwd, map[string]string{"report.html": `<!DOCTYPE html>
<meta charset="utf-8"><body><script>
var visits = Number(localStorage.getItem("visits") || 0);
localStorage.setItem("visits", visits + 1);
localStorage.mark = "读过 <\/b>";
if (visits === 0) location.reload();
else document.body.textContent = "visits:" + visits + " mark:" + localStorage.getItem("mark").length + " lasting:" + (localStorage instanceof Storage) + " origin:" + self.origin;
</script></body>`})
	f := newSessionPageFixture(t, cwd)
	served := httptest.NewServer(f.server.Handler())
	defer served.Close()
	for _, want := range []string{"visits:1 mark:7 lasting:true origin:null", "visits:2 mark:7 lasting:true origin:null"} {
		if out := dumpSessionPage(t, chrome, served.URL+f.pagePath(t, "report.html")); !strings.Contains(out, want) {
			t.Fatalf("want %q:\n%s", want, out[max(0, len(out)-600):])
		}
	}
}

func sessionPageChrome(t *testing.T) string {
	t.Helper()
	for _, name := range []string{"google-chrome-stable", "google-chrome", "chromium", "chromium-browser"} {
		if path, err := exec.LookPath(name); err == nil {
			return path
		}
	}
	t.Skip("no Chrome to draw the page")
	return ""
}

func dumpSessionPage(t *testing.T, chrome, url string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, chrome, "--headless=new", "--no-sandbox", "--disable-gpu", "--no-first-run",
		"--user-data-dir="+t.TempDir(), "--virtual-time-budget=3000", "--dump-dom", url).Output()
	if err != nil {
		t.Fatalf("chrome: %v", err)
	}
	return string(out)
}
