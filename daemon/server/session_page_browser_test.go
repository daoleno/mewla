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
	chrome := ""
	for _, name := range []string{"google-chrome-stable", "google-chrome", "chromium", "chromium-browser"} {
		if path, err := exec.LookPath(name); err == nil {
			chrome = path
			break
		}
	}
	if chrome == "" {
		t.Skip("no Chrome to draw the page")
	}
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

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, chrome, "--headless=new", "--no-sandbox", "--disable-gpu", "--no-first-run",
		"--user-data-dir="+t.TempDir(), "--virtual-time-budget=3000", "--dump-dom", served.URL+page).Output()
	if err != nil {
		t.Fatalf("chrome: %v", err)
	}
	// Drawn with the state it wrote, still in an opaque origin ("null"): the sandbox holds.
	if !strings.Contains(string(out), "drawn:light:1:seen=1:null") {
		t.Fatalf("the page drew nothing in its sandbox:\n%s", out)
	}
}
