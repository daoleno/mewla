package watcher

import (
	"strings"
	"testing"
)

func TestOpenCodeUnicodePlaceholder(t *testing.T) {
	// OpenCode 1.18.30 uses U+2026 in the empty composer.
	pane := "  Ask anything\u2026 \"What is the tech stack of this project?\"\n" +
		"  Build · DeepSeek V4.1 Flash OpenCode Go\n" +
		"  ~/acelabs/perpetuo:main                                        1.18.30\n"
	for _, placeholder := range []string{"\u2026", "..."} {
		ready := strings.ReplaceAll(pane, "\u2026", placeholder)
		if !isOpenCodeInputReady(ready) || !looksLikeOpenCodePane(ready) {
			t.Fatalf("placeholder %q not recognized", placeholder)
		}
		for _, overlay := range []string{"Select a model", "Permission required", "Sign in"} {
			if isOpenCodeInputReady(ready + overlay) {
				t.Fatalf("overlay %q must block readiness", overlay)
			}
		}
		busy := strings.ReplaceAll(ready, "~/acelabs/perpetuo:main                                        1.18.30", "esc interrupt  ctrl+p commands")
		if isOpenCodeInputReady(busy) {
			t.Fatal("busy footer must block readiness")
		}
		if isOpenCodeInputReady(strings.ReplaceAll(ready, "Ask anything"+placeholder, "draft")) {
			t.Fatal("draft must block readiness")
		}
	}
}

func TestPiAndOpenCodeInputReadyPredicates(t *testing.T) {
	piReady := `
 pi v0.73.1
 escape interrupt · ctrl+c/ctrl+d clear/exit · / commands · ! bash · ctrl+o

────────────────────────────────────────────────────────────────────────────────

────────────────────────────────────────────────────────────────────────────────
~/project
0.0%/272k (auto)                                                gpt-5.4 • medium
`
	if !isPiInputReady(piReady) {
		t.Fatal("expected pi ready pane")
	}
	if used := strings.Replace(piReady, "\n0.0%/", "\n↑2.1k ↓34 $0.012 0.8%/", 1); used == piReady || !isPiInputReady(used) {
		t.Fatal("a pi that has done a turn is not read as ready")
	}
	separatorOnly := "pi v0.85.1\nescape interrupt · / commands · ! bash\n" +
		"────────────────────────────────────────────────────────────────\n\n" +
		"────────────────────────────────────────────────────────────────\n"
	if isPiInputReady(separatorOnly) {
		t.Fatal("Pi version/chrome and arbitrary separators without the footer must not be ready")
	}
	for _, overlay := range []string{
		"Select a model",
		"Sign in to continue",
		"API key required",
		"Permission required",
		"Working...",
	} {
		if isPiInputReady(piReady + "\n" + overlay + "\n") {
			t.Fatalf("Pi overlay %q must block readiness", overlay)
		}
	}
	piDraft := `
 pi v0.73.1
────────────────────────────────────────────────────────────────────────────────
draft still sitting here
────────────────────────────────────────────────────────────────────────────────
`
	if isPiInputReady(piDraft) {
		t.Fatal("nonempty editor must not be ready")
	}

	ocReady := `
   ┃
   ┃  Ask anything... "Fix broken tests"
   ┃
   ┃  Build auto · GPT-5.3 Chat (latest) OpenAI
   ╹▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀
   tab agents  ctrl+p commands
  ~/project                                  1.18.13
`
	if !isOpenCodeInputReady(ocReady) {
		t.Fatal("expected opencode ready pane")
	}
	ocPlain := `
   ┃  Ask anything...
   ┃  Build · GPT-5.3
  ~/project                                  1.18.13
`
	if !isOpenCodeInputReady(ocPlain) {
		t.Fatal("expected plain Build · ready pane")
	}
	// OpenCode 1.18.15 (captured live 2026-08-08): the idle footer dropped the
	// semver; cwd stays left and "ctrl+p commands" stays right. The busy
	// footer ("esc interrupt ... ctrl+p commands") must not pass because it
	// does not start with a filesystem path.
	ocIdleV11815 := `
   ┃
   ┃  Ask anything...
   ┃
   ┃  Build auto · DeepSeek V4 Flash (2x usage) OpenCode Go · max
   ╹▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀
   /home/daoleno/project  220.5K (22%) · $0.01  ctrl+p commands
`
	if !isOpenCodeInputReady(ocIdleV11815) {
		t.Fatal("expected opencode 1.18.15 idle footer ready pane")
	}
	// Exact live capture from real Calendar occurrence d9ff47a4 (Session @71,
	// 2026-08-08): the home cwd /home/daoleno renders as a bare "~" and the
	// 1.18.15 idle footer still carries the semver. This pane must be ready.
	ocHomeV11815 := `
   ┃  Ask anything... "What is the tech stack of this project?"
   ┃  Build auto · DeepSeek V4 Flash (2x usage) OpenCode Go · max
   tab agents  ctrl+p commands
  ~                                                                    1.18.15
`
	if !isOpenCodeInputReady(ocHomeV11815) {
		t.Fatal("expected opencode 1.18.15 home-cwd tilde footer ready pane")
	}
	// Same home-cwd "~" abbreviation on the path/usage/ctrl+p footer layout.
	ocHomeCtrlPV11815 := `
   ┃
   ┃  Ask anything...
   ┃
   ┃  Build auto · DeepSeek V4 Flash (2x usage) OpenCode Go · max
   ╹▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀
  ~  220.5K (22%) · $0.01  ctrl+p commands
`
	if !isOpenCodeInputReady(ocHomeCtrlPV11815) {
		t.Fatal("expected opencode 1.18.15 home-cwd tilde ctrl+p footer ready pane")
	}
	// A real draft replaces the "Ask anything..." placeholder; even with the
	// exact tilde footer the pane must not be treated as ready.
	ocDraftV11815 := `
   ┃  What is the tech stack of this project?
   ┃  Build auto · DeepSeek V4 Flash (2x usage) OpenCode Go · max
   tab agents  ctrl+p commands
  ~                                                                    1.18.15
`
	if isOpenCodeInputReady(ocDraftV11815) {
		t.Fatal("draft composer without the Ask anything placeholder must not be ready")
	}
	ocBusyV11815 := `
   ┃
   ┃  Ask anything... "Fix broken tests"
   ┃  Build auto · GPT-5.3 Chat (latest) OpenAI
   ╹▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀
   esc interrupt         109.7K (11%) · $0.01  ctrl+p commands
`
	if isOpenCodeInputReady(ocBusyV11815) {
		t.Fatal("busy esc interrupt footer must not be ready")
	}
	ocFalseCtrlP := `
   ┃  Ask anything...
   ┃  Build · GPT-5.3
   some tool output  ctrl+p commands
`
	if isOpenCodeInputReady(ocFalseCtrlP) {
		t.Fatal("non-footer ctrl+p commands text must not satisfy OpenCode idle footer")
	}
	ocBlocked := ocReady + "\nSelect a model\n"
	if isOpenCodeInputReady(ocBlocked) {
		t.Fatal("model picker must not be ready")
	}
	ocFalseSemver := `
   ┃  Ask anything...
   ┃  Build · GPT-5.3
   installed package 2.3.4 successfully
   tab agents  ctrl+p commands
`
	if isOpenCodeInputReady(ocFalseSemver) {
		t.Fatal("arbitrary pane semver must not satisfy OpenCode footer")
	}
	// A tilde-prefixed transcript line must still anchor the semver: prose
	// between the tilde and a later version is not a footer.
	ocTildeTranscriptSemver := `
   ┃  Ask anything...
   ┃  Build · GPT-5.3
   ~  npm installed 2.3.4
`
	if isOpenCodeInputReady(ocTildeTranscriptSemver) {
		t.Fatal("tilde transcript line must not satisfy OpenCode footer")
	}
	ocToolOutput := `
   ┃  Ask anything...
   ┃  Build · GPT-5.3
   Node.js 20.11.0
   typescript 5.4.5
`
	if isOpenCodeInputReady(ocToolOutput) {
		t.Fatal("tool-output semver must not satisfy OpenCode footer")
	}
	if !needsInputReadinessWait("pi", "") || !needsInputReadinessWait("opencode", "") {
		t.Fatal("pi/opencode must wait for readiness")
	}
	if !isPiCommand("env PATH=/x -- pi --session /tmp/a.jsonl") {
		t.Fatal("env-wrapped pi detection failed")
	}
	if !isOpenCodeCommand("opencode --auto") {
		t.Fatal("opencode detection failed")
	}
	if workerProviderFamily("pi") != "pi" || workerProviderFamily("opencode --auto") != "opencode" {
		t.Fatal("provider family mismatch")
	}
	if got := workerCommandFromProcess(processInfo{comm: "pi", args: "pi --session /tmp/x.jsonl"}); got != "pi" {
		t.Fatalf("pi process = %q", got)
	}
	if got := workerCommandFromProcess(processInfo{comm: "pip", args: "/usr/bin/pip install x"}); got != "" {
		t.Fatalf("pip must not look like pi: %q", got)
	}
	if got := workerCommandFromProcess(processInfo{comm: "node", args: "node /opt/bin/opencode --auto"}); got != "opencode" {
		t.Fatalf("opencode node wrapper = %q", got)
	}
	if !isWorkerCommand("pi --session /tmp/x.jsonl") || !isWorkerCommand("opencode --auto") {
		t.Fatal("isAgentCommand must recognize pi/opencode")
	}
}

func TestOpenCode2ResumedSessionComposerIsReady(t *testing.T) {
	// OpenCode 2.0.32 opened with --session on a session that has history.
	pane := "     Build · DeepSeek V4.1 Flash · 10.5s · 54.2 tok/s\n" +
		"  ┃\n  ┃\n  ┃\n" +
		"  ┃  Build · DeepSeek V4.1 Flash OpenCode Go\n" +
		"  ╹▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀\n" +
		"  ~/.mewla/t/ocproof2                                  8.3K (1%) · $0.00  ctrl+p commands\n"
	if !isOpenCodeInputReady(pane) {
		t.Fatal("resumed session with an empty composer must be ready")
	}
	if isOpenCodeInputReady(strings.Replace(pane, "  ┃\n  ┃\n  ┃\n", "  ┃\n  ┃  draft\n  ┃\n", 1)) {
		t.Fatal("a draft in the composer must block readiness")
	}
	if isOpenCodeInputReady(strings.Replace(pane, "~/.mewla/t/ocproof2                                  8.3K (1%) · $0.00  ctrl+p commands", "esc interrupt  ctrl+p commands", 1)) {
		t.Fatal("busy footer must block readiness")
	}
}
