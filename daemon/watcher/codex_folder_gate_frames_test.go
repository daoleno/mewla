package watcher

import (
	"strings"
	"testing"
)

// Frames of codex-cli 0.172.0's two folder gates as the session host read them
// (probe 12-14, evidence-partial/probe): `codex --remote` with no decision
// recorded draws "Trust this folder?"; plain `codex` on a folder recorded
// untrusted draws "Open restricted". Codex clears the screen, draws the gate
// top down, and clears it again once answered. Only the scratch folder is
// renamed; rows, blanks and wrapping are as read.
const (
	realTrustGate = "\n  Folder access\n  /home/person/work\n\n" +
		"  Trust this folder? Codex can read, edit, and run files here, subject to your permission settings. Folder settings can run code automatically, even without a model request. Continue only if you\n" +
		"  trust these files. Your trust decision will be saved.\n\n" +
		"› 1. Trust and continue\n  2. Back to Agent Command Center\n\n  enter continue · esc back\n"
	realRestrictedGate = "\n  Folder access\n  /home/person/work\n\n" +
		"  Config, hooks, and exec policies from untrusted folders stay disabled. Trusted project folders can still contribute settings. Skills still load, and tools follow your permission settings. Opening\n" +
		"  will not change saved trust.\n\n" +
		"› 1. Open restricted\n  2. Back to Agent Command Center\n\n  enter continue · esc back\n"
	// At 44 columns, the selection on the second option.
	realTrustGateNarrow = "\n  Folder access\n  /home/person/projects/a-folder-with-a-lon\n  g-name/work\n\n" +
		"  Trust this folder? Codex can read, edit,\n  and run files here, subject to your\n  permission settings. Folder settings can\n" +
		"  run code automatically, even without a\n  model request. Continue only if you\n  trust these files. Your trust decision\n  will be saved.\n\n" +
		"  1. Trust and continue\n› 2. Back to Agent Command Center\n\n  enter continue · esc back\n"
	// The frame read while Codex reflowed to 44 columns: wrapped rows lost
	// their indent.
	realRestrictedGateReflowing = "\n  Folder access\n  /home/person/projects/a-folder-with-a-l\nong-name/work\n\n" +
		"  Config, hooks, and exec policies from untr\nusted folders stay disabled. Trusted project\n folders can still contribute settings. Skil\n" +
		"ls still load, and tools follow your permiss\nion settings. Opening\n  will not change saved trust.\n\n" +
		"  1. Open restricted\n› 2. Back to Agent Command Center\n\n  enter continue · esc back\n"
	// Back to a wide window: a row of the narrow frame left above the gate.
	realRestrictedGateWidened = "ttings. Skills still load, and tools follow your permiss\n" + realRestrictedGate
	// Answered: the gate cleared, the composer back.
	realComposerAfterGate = "\n  >_ OpenAI Codex (v0.172.0)\n     ~/work\n\n  permissions: YOLO mode\n\n" +
		"› Ask Codex to do anything\n\n  stand-in default · ~/work\n  ← for agents · ? for shortcuts                                                               ⚠ 1 warning · f2 to view\n"
	realComposerAfterGateLoading = "\n  >_ OpenAI Codex (v0.172.0)\n     ~/work\n\n› Ask Codex to do anything\n\n  ? for shortcuts\n"
	realDraftAfterGate           = "\n  >_ OpenAI Codex (v0.172.0)\n     ~/work\n\n  permissions: YOLO mode\n\n" +
		"› 1. write tests\n  2. run tests\n\n  stand-in default · ~/work\n"
)

// drawnTopDown is every frame of gate as Codex draws it row by row after
// clearing the screen, up to the whole gate: each holds the gate's rows from
// its heading on.
func drawnTopDown(gate string) []string {
	rows := strings.Split(strings.TrimSuffix(gate, "\n"), "\n")
	heading := 0
	for index, row := range rows {
		if strings.TrimSpace(row) == "Folder access" {
			heading = index
			break
		}
	}
	var frames []string
	for end := heading + 1; end <= len(rows); end++ {
		frames = append(frames, strings.Join(rows[:end], "\n")+"\n")
	}
	return frames
}

func TestCodexFolderGateIsSeenWhileItWaitsHoweverDrawn(t *testing.T) {
	gates := map[string]string{
		"trust":                  realTrustGate,
		"restricted":             realRestrictedGate,
		"trust, narrow, moved":   realTrustGateNarrow,
		"restricted, reflowing":  realRestrictedGateReflowing,
		"restricted, widened":    realRestrictedGateWidened,
		"trust, second selected": strings.Replace(strings.Replace(realTrustGate, "› 1.", "  1.", 1), "  2. Back", "› 2. Back", 1),
	}
	for name, gate := range gates {
		for index, frame := range drawnTopDown(gate) {
			for _, screen := range []string{frame, zshWizardAnswered + frame, codexLoadingFrame + "\n" + frame} {
				if !codexPickerShown(screen) {
					t.Errorf("%s, drawn to row %d: the waiting gate was not seen:\n%s", name, index, screen)
				}
				if isCodexStartupReady(screen) {
					t.Errorf("%s, drawn to row %d: read as ready:\n%s", name, index, screen)
				}
			}
		}
	}
}

func TestCodexFolderGateAnsweredOrInADraftIsNotWaiting(t *testing.T) {
	for name, screen := range map[string]string{
		"composer back after the answer":           realComposerAfterGate,
		"composer back, still loading":             realComposerAfterGateLoading,
		"numbered draft after the answer":          realDraftAfterGate,
		"gate rows left above the composer":        realTrustGate + realComposerAfterGate,
		"gate rows left above a numbered draft":    realRestrictedGate + realDraftAfterGate,
		"a draft with the gate's heading as a row": "  >_ OpenAI Codex (v0.172.0)\n     ~/work\n\n› notes\n  Folder access\n  enter continue · esc back\n\n  stand-in default · ~/work\n",
	} {
		if codexPickerShown(screen) {
			t.Errorf("%s: read as a waiting gate:\n%s", name, screen)
		}
	}
	for name, screen := range codexDrafts {
		if codexPickerShown(screen) {
			t.Errorf("%s: read as a waiting gate:\n%s", name, screen)
		}
	}
}
