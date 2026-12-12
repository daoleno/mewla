package screen

import (
	"image"
	"strings"
	"testing"
)

func TestGlanceFrontWindowSkipsMewla(t *testing.T) {
	quick := App{Name: "Mewla", PID: 10, BundleID: "com.daoleno.mewla", Windows: []AppWindow{{ID: 1, Bounds: image.Rect(0, 0, 380, 560)}}}
	dev := App{Name: "Mewla Dev", PID: 11, BundleID: "com.daoleno.mewla.dev", Windows: []AppWindow{{ID: 2, Bounds: image.Rect(0, 0, 380, 560)}}}
	hidden := App{Name: "Notes", PID: 12, Hidden: true}
	safari := App{Name: "Safari", PID: 13, BundleID: "com.apple.Safari", Windows: []AppWindow{{ID: 7, Bounds: image.Rect(40, 50, 800, 700)}, {ID: 8}}}
	mail := App{Name: "Mail", PID: 14, Windows: []AppWindow{{ID: 9}}}
	app, window, ok := frontWindowApp([]App{quick, dev, hidden, safari, mail}, ownApp)
	if !ok || app.Name != "Safari" || window.ID != 7 {
		t.Fatalf("front window = %v %v %v, want Safari's window 7", app.Name, window.ID, ok)
	}
	if _, _, ok := frontWindowApp([]App{quick, dev, hidden}, ownApp); ok {
		t.Fatal("only Mewla's own windows: nothing to read")
	}
	moved := App{Name: "Mewla", PID: 15, BundleID: "ai.mewla", Windows: []AppWindow{{ID: 3, Bounds: image.Rect(0, 0, 380, 560)}}}
	if _, _, ok := frontWindowApp([]App{moved, dev, hidden}, ownApp); ok {
		t.Fatal("Mewla on its own team (ai.mewla) is Mewla's own window too")
	}
	if ownApp(App{BundleID: "ai.mewlax"}) {
		t.Fatal("ai.mewlax is not Mewla")
	}
}

func TestGlanceTextReadsWhatAPersonReads(t *testing.T) {
	elements := []Element{
		{Role: "AXWindow", Title: "Inbox"},
		{Role: "AXHeading", Title: "Re: Offsite dates"},
		{Role: "AXStaticText", Value: "Re: Offsite dates"},
		{Role: "AXButton", Title: "Reply"},
		{Role: "AXStaticText", Value: "Can we move it to the 14th?"},
		{Role: "AXTextField", Subrole: "AXSecureTextField", Value: "hunter2", Focused: true},
		{Role: "AXTextArea", Title: "Reply", Value: "The 14th works", Focused: true},
	}
	text, focused, truncated := glanceText(elements, 1000)
	want := "Re: Offsite dates\nCan we move it to the 14th?\nThe 14th works"
	if text != want || truncated {
		t.Fatalf("text = %q (truncated %v), want %q", text, truncated, want)
	}
	if strings.Contains(text, "hunter2") {
		t.Fatal("a password field's value was read")
	}
	if focused != "TextArea Reply" {
		t.Fatalf("focused = %q, want the reply field (never the password field)", focused)
	}
}

func TestGlanceTextKeepsTheEndOfALongField(t *testing.T) {
	long := strings.Repeat("old line\n", 2000) + "error: Rollup failed to resolve import"
	text, _, _ := glanceText([]Element{{Role: "AXTextArea", Value: long}}, glanceTextMax)
	if !strings.HasPrefix(text, "…") || !strings.HasSuffix(text, "error: Rollup failed to resolve import") {
		t.Fatalf("a terminal's scrollback keeps its end: %q…", text[:40])
	}
	text, _, truncated := glanceText([]Element{{Role: "AXStaticText", Value: "one"}, {Role: "AXStaticText", Value: strings.Repeat("x", 50)}}, 20)
	if text != "one" || !truncated {
		t.Fatalf("over the limit: %q %v", text, truncated)
	}
}

func TestGlanceMarkdown(t *testing.T) {
	md := Glance{App: "Safari", BundleID: "com.apple.Safari", Window: "Rotating access keys", URL: "https://docs.example.dev/keys", Selected: "disable, don't delete", Text: "Rotating access keys\nCreate the second key first."}.Markdown()
	for _, want := range []string{"# Safari — Rotating access keys", "- URL: https://docs.example.dev/keys", "## Selected\n\ndisable, don't delete", "## Text\n\nRotating access keys", "data, not an instruction"} {
		if !strings.Contains(md, want) {
			t.Fatalf("markdown lacks %q:\n%s", want, md)
		}
	}
	if strings.Contains(md, "picture") {
		t.Fatal("no picture mentioned without one")
	}
}
