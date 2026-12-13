//go:build ghosttyvt && cgo && (linux || darwin)

package watcher

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeComposerSource is an agent with a composer: it asks for bracketed
// paste, draws "› <paste>" for each paste unless FAKE_SILENT is set (the way
// Codex 0.172 can hold a paste without drawing it), and records each Enter's
// draft, one line per submit. With FAKE_PICKER a paste brings up a folder
// gate drawn as Codex 0.172 draws it, which takes no paste; an Enter or a
// digit there records "trust-saved" (what Codex writes to the person's
// config), as 0.4.76's Brain activation did (#131).
const fakeComposerSource = `package main

import (
	"bytes"
	"fmt"
	"os"
)

func main() {
	record, _ := os.OpenFile(os.Args[1], os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	silent := os.Getenv("FAKE_SILENT") != ""
	picker, gate := os.Getenv("FAKE_PICKER") != "", false
	draw := func(draft string) {
		fmt.Printf("\x1b[2J\x1b[H› %s\r\n\r\n  fake-model · ~/work\r\n", draft)
	}
	fmt.Print("\x1b[?2004h")
	draw("Ask anything")
	var draft, pending []byte
	inPaste := false
	buf := make([]byte, 64<<10)
	for {
		n, err := os.Stdin.Read(buf)
		if err != nil {
			return
		}
		pending = append(pending, buf[:n]...)
		for len(pending) > 0 {
			if inPaste {
				end := bytes.Index(pending, []byte("\x1b[201~"))
				if end < 0 {
					break
				}
				if picker || gate {
					pending = pending[end+6:]
					inPaste = false
					if !gate {
						gate = true
						fmt.Print("\x1b[2J\x1b[H  Folder access\r\n  /work\r\n\r\n  Trust this folder? Your trust decision will be saved.\r\n\r\n› 1. Trust and continue\r\n  2. Back to Agent Command Center\r\n\r\n  enter continue · esc back\r\n")
					}
					continue
				}
				draft = append(draft, pending[:end]...)
				pending = pending[end+6:]
				inPaste = false
				if !silent {
					draw(string(draft))
				}
				continue
			}
			if bytes.HasPrefix(pending, []byte("\x1b[200~")) {
				pending, inPaste = pending[6:], true
				continue
			}
			if gate {
				if pending[0] == '\r' || (pending[0] >= '1' && pending[0] <= '9') {
					fmt.Fprintln(record, "trust-saved")
				}
				pending = pending[1:]
				continue
			}
			switch pending[0] {
			case '\r':
				fmt.Fprintf(record, "%q\n", draft)
				draft = nil
				draw("Ask anything")
			case 0x15:
				draft = nil
			}
			pending = pending[1:]
		}
	}
}
`

func buildFakeComposer(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join(dir, "main.go")
	if err := os.WriteFile(src, []byte(fakeComposerSource), 0o600); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "fake-composer")
	if out, err := exec.Command("go", "build", "-o", bin, src).CombinedOutput(); err != nil {
		t.Fatalf("build fake composer: %v: %s", err, out)
	}
	return bin
}

// A paste the agent draws is submitted as soon as it shows; one it never
// draws still gets its Enter, at the cap. Either way it is submitted once.
func TestHostPasteShownSubmitsWhenDrawnAndAtTheCapOtherwise(t *testing.T) {
	bin := buildFakeComposer(t)
	for _, test := range []struct {
		name    string
		silent  bool
		payload string
		fast    bool
	}{
		{name: "drawn", payload: "Please reply briefly MKR-drawn-END", fast: true},
		{name: "drawn as a placeholder-sized paste", payload: strings.Repeat("abc ", 300) + "MKR-long-END", fast: true},
		{name: "never drawn", silent: true, payload: "Please reply briefly MKR-silent-END"},
	} {
		t.Run(test.name, func(t *testing.T) {
			h := newHostHarness(t)
			record := filepath.Join(h.root, "record")
			env := []string{"PATH=/usr/bin:/bin", "HOME=" + h.root}
			if test.silent {
				env = append(env, "FAKE_SILENT=1")
			}
			id := createHostSession(t, h.w, backendCreateSpec{
				name: "fake-composer", cwd: h.root, env: env,
				command: "stty raw -echo; exec " + bin + " " + record,
			})
			waitUntil(t, 10*time.Second, "fake composer", func() bool {
				return strings.Contains(hostScreen(h.w, id), "Ask anything")
			})
			const cap = 1500 * time.Millisecond
			// Codex's own provider, its ready check included, at a shorter cap.
			adapter := sessionInputProviderForCommand("codex")
			adapter.settle = cap
			started := time.Now()
			if ok, err := h.w.sessions().inputIO().submitPaste(id, test.payload, adapter, nil); !ok || err != nil {
				t.Fatalf("submitPaste = %v, %v", ok, err)
			}
			took := time.Since(started)
			if test.fast && took >= cap/2 {
				t.Fatalf("a drawn paste waited %v, want well under the %v cap", took, cap)
			}
			if !test.fast && took < cap {
				t.Fatalf("an undrawn paste was submitted after %v, before the %v cap", took, cap)
			}
			waitUntil(t, 5*time.Second, "the submit reaching the agent", func() bool {
				data, _ := os.ReadFile(record)
				return strings.Count(string(data), "\n") >= 1
			})
			time.Sleep(200 * time.Millisecond)
			data, _ := os.ReadFile(record)
			want := strings.ReplaceAll(strings.Trim(string(data), "\n"), `\"`, `"`)
			if strings.Count(string(data), "\n") != 1 || !strings.Contains(want, test.payload) {
				t.Fatalf("the agent recorded %q, want one submit of %q", data, test.payload)
			}
		})
	}
}

// #131: a paste that brings up a picker in place of the composer (Codex 0.172's
// "Trust this folder?" coming up after the loading frame was read as ready)
// never gets the Enter: nothing is chosen, nothing submitted, and Mewla reads
// the agent as not ready. Before the fix the Enter came at the cap and chose
// "Trust and continue".
func TestHostPasteNeverPressesEnterOnAPickerThatTookTheScreen(t *testing.T) {
	bin := buildFakeComposer(t)
	h := newHostHarness(t)
	record := filepath.Join(h.root, "record")
	id := createHostSession(t, h.w, backendCreateSpec{
		name: "fake-composer", cwd: h.root, env: []string{"PATH=/usr/bin:/bin", "HOME=" + h.root, "FAKE_PICKER=1"},
		command: "stty raw -echo; exec " + bin + " " + record,
	})
	waitUntil(t, 10*time.Second, "fake composer", func() bool {
		return strings.Contains(hostScreen(h.w, id), "Ask anything")
	})
	adapter := sessionInputProviderForCommand("codex")
	adapter.settle = 1500 * time.Millisecond
	started, err := h.w.sessions().inputIO().submitPaste(id, "You are Brain inside Mewla. 1 2 3", adapter, nil)
	if started || !errors.Is(err, ErrWorkerInputNotReady) {
		t.Fatalf("submitPaste onto a picker = %v, %v; want not started, agent input not ready", started, err)
	}
	if !strings.Contains(hostScreen(h.w, id), "Trust and continue") {
		t.Fatalf("the picker is gone:\n%s", hostScreen(h.w, id))
	}
	// A second attempt reads the picker before any byte and sends nothing.
	if started, err := h.w.sessions().inputIO().submitPaste(id, "again", adapter, nil); started || !errors.Is(err, ErrWorkerInputNotReady) {
		t.Fatalf("submitPaste with the picker up = %v, %v; want nothing sent", started, err)
	}
	time.Sleep(300 * time.Millisecond)
	if data, _ := os.ReadFile(record); len(data) != 0 {
		t.Fatalf("the agent recorded %q; want no choice and no submit", data)
	}
}
