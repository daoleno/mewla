package watcher

import "testing"

// #131 (0.4.76 release gate): Codex 0.172 run as an app-server's TUI first
// draws a loading frame (banner, folder, composer, "? for shortcuts"), then,
// once the app-server answers, its folder gate. Mewla read the loading frame
// as ready, pasted Brain's activation, and pressed Enter on the gate that had
// come up meanwhile, saving the person's trust. Rows below are captured from
// codex-cli 0.172.0 in the Brain host's Session (session host screen text).

const codexLoadingFrame = "  >_ OpenAI Codex (v0.172.0)\n" +
	"     ~/.mewla/brain/workspace\n" +
	"\n" +
	"› Ask Codex to do anything\n" +
	"\n" +
	"  ? for shortcuts\n"

const codexTrustGate = "  Folder access\n" +
	"  /home/person/.mewla/brain/workspace\n" +
	"\n" +
	"  Trust this folder? Codex can read, edit, and run files here, subject to your permission settings. Folder settings can\n" +
	"  trust these files. Your trust decision will be saved.\n" +
	"\n" +
	"› 1. Trust and continue\n" +
	"  2. Back to Agent Command Center\n" +
	"\n" +
	"  enter continue · esc back\n"

const codexRestrictedGate = "  Folder access\n" +
	"  /home/person/.mewla/brain/workspace\n" +
	"\n" +
	"  Config, hooks, and exec policies from untrusted folders stay disabled. Trusted project folders can still contribute\n" +
	"  settings. Skills still load, and tools follow your permission settings. Opening will not change saved trust.\n" +
	"\n" +
	"› 1. Open restricted\n" +
	"  2. Back to Agent Command Center\n" +
	"\n" +
	"  enter continue · esc back\n"

// The zsh first-run wizard Mewla answers with "q", above the gate (a fresh
// HOME's login shell).
const zshWizardAnswered = "(1)  Continue to the main menu.\n\n--- Type one of the keys in parentheses --- q\n\n"

func TestCodexFolderGateIsNeverReadyWhateverIsLeftAboveOrBelow(t *testing.T) {
	for _, test := range []struct{ name, screen string }{
		{"trust gate after the zsh wizard", zshWizardAnswered + codexTrustGate},
		{"trust gate below the stale loading frame", codexLoadingFrame + "\n" + codexTrustGate},
		{"restricted gate below the stale loading frame", codexLoadingFrame + "\n" + codexRestrictedGate},
		{"gate heading only, options not drawn yet", codexLoadingFrame + "\n  Folder access\n  /home/person/.mewla/brain/workspace\n"},
		{"options and footer only, question not drawn", codexLoadingFrame + "\n› 1. Trust and continue\n  2. Back to Agent Command Center\n\n  enter continue · esc back\n"},
		{"picker over the stale footer", "  >_ OpenAI Codex (v0.172.0)\n     ~/.mewla/brain/workspace\n\n› 1. Trust and continue\n  2. Back to Agent Command Center\n\n  ? for shortcuts\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if isCodexStartupReady(test.screen) {
				t.Fatalf("a Codex folder gate read as ready:\n%s", test.screen)
			}
		})
	}
}

func TestCodexComposerStaysReadyBesideGateWords(t *testing.T) {
	for _, test := range []struct{ name, screen string }{
		// The loading frame is still read as ready; the Enter guard in
		// submitPaste keeps a gate that replaces it from getting the Enter.
		{"loading frame", codexLoadingFrame},
		{"composer after the gate was answered", "  >_ OpenAI Codex (v0.172.0)\n     ~/.mewla/brain/workspace\n  permissions: YOLO mode\n\n" +
			"› Ask Codex to do anything\n\n  mock-model default · ~/.mewla/brain/workspace\n  ← for agents · ? for shortcuts\n"},
		{"a reply that names the gate's words", "  >_ OpenAI Codex (v0.172.0)\n     ~/work\n\n" +
			"• The folder access prompt says enter continue · esc back; I pressed nothing.\n\n" +
			"› Ask Codex to do anything\n\n  mock-model default · ~/work\n  ← for agents · ? for shortcuts\n"},
		{"a draft that starts with a number", "  >_ OpenAI Codex (v0.172.0)\n     ~/work\n\n" +
			"› 1. tidy the docs\n\n  mock-model default · ~/work\n  ← for agents · ? for shortcuts\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if !isCodexStartupReady(test.screen) {
				t.Fatalf("Codex's composer read as not ready:\n%s", test.screen)
			}
		})
	}
}

// What submitPaste withholds input on: only a picker the screen shows. Any
// other screen, one readiness does not recognise included, is sent to as
// before (a Worker mid-turn, an inert test program).
func TestCodexPickerShownOnlyForAPicker(t *testing.T) {
	for _, screen := range []string{
		zshWizardAnswered + codexTrustGate,
		codexLoadingFrame + "\n" + codexTrustGate,
		codexLoadingFrame + "\n" + codexRestrictedGate,
		codexLoadingFrame + "\n  Folder access\n  /home/person/.mewla/brain/workspace\n",
		codexLoadingFrame + "\n› 1. Trust and continue\n  2. Back to Agent Command Center\n\n  enter continue · esc back\n",
		"  >_ OpenAI Codex (v0.172.0)\n     ~/w\n\n› 1. Trust and continue\n  2. Back to Agent Command Center\n\n  ? for shortcuts\n",
	} {
		if !codexPickerShown(screen) {
			t.Errorf("picker not seen:\n%s", screen)
		}
	}
	for _, screen := range []string{
		codexLoadingFrame,
		"fixture ready\n",
		"",
		"  >_ OpenAI Codex (v0.172.0)\n     ~/work\n\n• The folder access prompt says enter continue · esc back.\n\n› Ask Codex to do anything\n\n  mock-model default · ~/work\n",
		"  >_ OpenAI Codex (v0.172.0)\n     ~/work\n\n› 1. tidy the docs\n\n  mock-model default · ~/work\n",
		"• Working (9s • esc to interrupt)\n\n› Ask Codex to do anything\n\n  GPT-6.2 Astra · GPT default · ~/w\n",
	} {
		if codexPickerShown(screen) {
			t.Errorf("a non-picker screen read as a picker:\n%s", screen)
		}
	}
}
