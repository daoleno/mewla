//go:build ghosttyvt && cgo && (linux || darwin)

package watcher

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/sessionhost"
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
	"strings"
)

// gateScreen is the gate FAKE_GATE names, drawn as Codex 0.172 draws it:
// "trust" (default), "restricted", "second" (the selection on its second
// option), "narrow" (wrapped at 44 columns); "-partial" leaves out its last
// row, as a frame read before Codex drew it.
func gateScreen() string {
	kind, partial := strings.CutSuffix(os.Getenv("FAKE_GATE"), "-partial")
	body := "  Trust this folder? Your trust decision will be saved.\r\n\r\n› 1. Trust and continue\r\n  2. Back to Agent Command Center\r\n"
	switch kind {
	case "restricted":
		body = "  Config, hooks, and exec policies from untrusted folders stay disabled.\r\n  Opening will not change saved trust.\r\n\r\n› 1. Open restricted\r\n  2. Back to Agent Command Center\r\n"
	case "second":
		body = "  Trust this folder? Your trust decision will be saved.\r\n\r\n  1. Trust and continue\r\n› 2. Back to Agent Command Center\r\n"
	case "narrow":
		body = "  Trust this folder? Codex can read, edit,\r\n  and run files here. Your trust decision\r\n  will be saved.\r\n\r\n› 1. Trust and continue\r\n  2. Back to Agent Command Center\r\n"
	}
	screen := "  Folder access\r\n  /work\r\n\r\n" + body
	if !partial {
		screen += "\r\n  enter continue · esc back\r\n"
	}
	return screen
}

func main() {
	record, _ := os.OpenFile(os.Args[1], os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	silent := os.Getenv("FAKE_SILENT") != ""
	picker, gate := os.Getenv("FAKE_PICKER") != "", false
	draw := func(draft string) {
		rows := strings.NewReplacer("\r\n", "\r\n  ", "\r", "\r\n  ", "\n", "\r\n  ").Replace(draft)
		fmt.Printf("\x1b[2J\x1b[H› %s\r\n\r\n  fake-model · ~/work\r\n", rows)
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
						fmt.Print("\x1b[2J\x1b[H" + gateScreen())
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

// records reads the fake composer's record: one submitted draft per line, or
// "trust-saved".
func records(t *testing.T, path string) []string {
	t.Helper()
	data, _ := os.ReadFile(path)
	var out []string
	for _, line := range strings.Split(strings.TrimRight(string(data), "\n"), "\n") {
		if line == "" {
			continue
		}
		if unquoted, err := strconv.Unquote(line); err == nil {
			line = unquoted
		}
		out = append(out, line)
	}
	return out
}

func startFakeComposer(t *testing.T, bin string, extraEnv ...string) (*hostHarness, string, string) {
	t.Helper()
	h := newHostHarness(t)
	record := filepath.Join(h.root, "record")
	id := createHostSession(t, h.w, backendCreateSpec{
		name: "fake-composer", cwd: h.root, env: append([]string{"PATH=/usr/bin:/bin", "HOME=" + h.root}, extraEnv...),
		command: "stty raw -echo; exec " + bin + " " + record,
	})
	waitUntil(t, 10*time.Second, "fake composer", func() bool {
		return strings.Contains(hostScreen(h.w, id), "Ask anything")
	})
	return h, id, record
}

// #131: no Enter ever reaches a picker that has taken the screen in place of
// the composer (Codex 0.172's "Trust this folder?" coming up after the loading
// frame was read as ready), whatever the draft text has in common with the
// screen: nothing is chosen, nothing submitted, and Mewla reads the agent as
// not ready. 0.4.76 pressed the Enter at the cap and chose "Trust and
// continue"; 01ca4f4c1 still did when the payload matched the screen: before
// the paste ("anything" against "Ask anything"), after it ("Center" against
// "Back to Agent Command Center"), or with the picker already up.
func TestHostPasteNeverPressesEnterOnAPickerThatTookTheScreen(t *testing.T) {
	bin := buildFakeComposer(t)
	for _, test := range []struct {
		name, payload, gate string
		pickerFirst         bool
	}{
		{name: "the paste brings the picker up", payload: "You are Brain inside Mewla. 1 2 3"},
		{name: "the composer already ends with the payload", payload: "anything"},
		{name: "the picker ends with the payload", payload: "Center"},
		{name: "the picker is already up and ends with the payload", payload: "Center", pickerFirst: true},
		{name: "the picker is already up", payload: "again", pickerFirst: true},
		// REVIEW-addfc2f95: the gate read before its footer row was drawn.
		{name: "a gate without its footer yet", payload: "check draft", gate: "trust-partial"},
		{name: "a gate without its footer yet, already up", payload: "Center", gate: "trust-partial", pickerFirst: true},
		{name: "the restricted gate", payload: "check draft", gate: "restricted"},
		{name: "the restricted gate without its footer yet", payload: "check draft", gate: "restricted-partial"},
		{name: "the selection on the second option", payload: "check draft", gate: "second-partial"},
		{name: "a narrow gate", payload: "check draft", gate: "narrow-partial"},
	} {
		t.Run(test.name, func(t *testing.T) {
			h, id, record := startFakeComposer(t, bin, "FAKE_PICKER=1", "FAKE_GATE="+test.gate)
			adapter := sessionInputProviderForCommand("codex")
			adapter.settle = 1500 * time.Millisecond
			io := h.w.sessions().inputIO()
			if test.pickerFirst {
				if started, err := io.submitPaste(id, "You are Brain inside Mewla.", adapter, nil); started || !errors.Is(err, ErrWorkerInputNotReady) {
					t.Fatalf("submitPaste bringing the picker up = %v, %v; want not started, agent input not ready", started, err)
				}
			}
			before := false
			started, err := io.submitPaste(id, test.payload, adapter, func() error { before = true; return nil })
			if started || !errors.Is(err, ErrWorkerInputNotReady) {
				t.Fatalf("submitPaste onto a picker = %v, %v; want not started, agent input not ready", started, err)
			}
			if test.pickerFirst && before {
				t.Fatal("with the picker already up the attempt reached its first byte")
			}
			time.Sleep(300 * time.Millisecond)
			if !strings.Contains(hostScreen(h.w, id), "Back to Agent Command Center") {
				t.Fatalf("the picker is gone:\n%s", hostScreen(h.w, id))
			}
			if got := records(t, record); len(got) != 0 {
				t.Fatalf("the agent recorded %q; want no choice and no submit", got)
			}
		})
	}
}

// Without a picker every draft is submitted once, whatever it looks like: a
// numbered list (drawn as a picker's options are, even one that reads as the
// gate's), a short word the screen already ends with, a draft an earlier
// attempt left, the same message twice. A draft the screen showed before the
// paste cannot show this one: its Enter waits the whole cap, as before.
func TestHostPasteSubmitsEveryDraftOnce(t *testing.T) {
	bin := buildFakeComposer(t)
	const cap = 1500 * time.Millisecond
	for _, test := range []struct {
		name     string
		payloads []string
		leftOver string // pasted, not submitted, before the first payload
		atCap    bool
	}{
		{name: "a two-line numbered list", payloads: []string{"1. write tests\n2. run tests"}},
		{name: "a numbered list that reads as the gate", payloads: []string{"1. Trust and continue\n2. Back to Agent Command Center"}},
		{name: "a word the picker would end with", payloads: []string{"Center"}},
		{name: "a word the composer already ends with", payloads: []string{"anything"}, atCap: true},
		{name: "a draft an earlier attempt left", payloads: []string{"Please reply briefly MKR-left-END"}, leftOver: "Please reply briefly MKR-left-END", atCap: true},
		{name: "the same message twice", payloads: []string{"Please reply briefly MKR-twice-END", "Please reply briefly MKR-twice-END"}},
		{name: "a long message", payloads: []string{strings.Repeat("a long message, ", 400) + "MKR-long-END"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			h, id, record := startFakeComposer(t, bin)
			adapter := sessionInputProviderForCommand("codex")
			adapter.settle = cap
			io := h.w.sessions().inputIO()
			if test.leftOver != "" {
				if _, err := io.(hostInputIO).b.input(id, pasteSteps(test.leftOver, adapter)); err != nil {
					t.Fatal(err)
				}
				waitUntil(t, 5*time.Second, "the left draft drawn", func() bool {
					return codexPasteShown(hostScreen(h.w, id), "", test.leftOver)
				})
			}
			for i, payload := range test.payloads {
				started := time.Now()
				if ok, err := io.submitPaste(id, payload, adapter, nil); !ok || err != nil {
					t.Fatalf("submitPaste #%d = %v, %v", i, ok, err)
				}
				took := time.Since(started)
				if test.atCap && took < cap {
					t.Fatalf("a payload the screen showed before its paste was submitted after %v, before the %v cap", took, cap)
				}
				if !test.atCap && took >= cap/2 {
					t.Fatalf("a drawn paste waited %v, want well under the %v cap", took, cap)
				}
				waitUntil(t, 5*time.Second, "the submit reaching the agent", func() bool { return len(records(t, record)) > i })
			}
			time.Sleep(200 * time.Millisecond)
			got := records(t, record)
			if len(got) != len(test.payloads) {
				t.Fatalf("the agent recorded %q, want %d submits", got, len(test.payloads))
			}
			for i, payload := range test.payloads {
				if strings.ReplaceAll(got[i], "\r", "\n") != payload {
					t.Fatalf("submit #%d = %q, want %q", i, got[i], payload)
				}
			}
		})
	}
}

// A screen that cannot be read may hide a picker: an attempt whose screen
// stays unreadable before its first byte sends nothing, and one whose screen
// stays unreadable at the last look gets no Enter (its paste stays a draft).
// A read that fails now and then does not stop a message.
func TestHostPasteNeverPressesEnterOnAScreenItCannotRead(t *testing.T) {
	bin := buildFakeComposer(t)
	for _, test := range []struct {
		name      string
		readsOK   int  // reads that succeed before every read fails
		alternate bool // every other read fails
		submitted bool
	}{
		{name: "unreadable before the first byte"},
		{name: "unreadable after the paste", readsOK: 2},
		{name: "every other read fails", alternate: true, submitted: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			h, id, record := startFakeComposer(t, bin, "FAKE_SILENT=1")
			adapter := sessionInputProviderForCommand("codex")
			adapter.settle = 500 * time.Millisecond
			io := h.w.sessions().inputIO().(hostInputIO)
			reads := 0
			io.capture = func(params sessionhost.CaptureParams) (sessionhost.Capture, error) {
				reads++
				if (test.alternate && reads%2 == 0) || (!test.alternate && reads > test.readsOK) {
					return sessionhost.Capture{}, errors.New("capture failed")
				}
				return io.b.capture(params)
			}
			before := false
			started, err := io.submitPaste(id, "Please reply briefly MKR-unread-END", adapter, func() error { before = true; return nil })
			time.Sleep(300 * time.Millisecond)
			got := records(t, record)
			if test.submitted {
				if !started || err != nil || len(got) != 1 {
					t.Fatalf("submitPaste = %v, %v, recorded %q; want one submit", started, err, got)
				}
				return
			}
			if started || !errors.Is(err, errPasteScreenUnread) || len(got) != 0 {
				t.Fatalf("submitPaste = %v, %v, recorded %q; want no Enter, screen unread", started, err, got)
			}
			if test.readsOK == 0 && before {
				t.Fatal("an unreadable screen reached the first byte")
			}
		})
	}
}
