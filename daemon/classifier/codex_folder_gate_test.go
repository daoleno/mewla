package classifier

import "testing"

// The gate waits from its heading on, footer drawn or not, whichever option
// is selected; a live composer drawn after it (banner, a "›" row that is not
// an option, the status row) means it was answered or is draft text.
func TestCodexFolderGatePending(t *testing.T) {
	gate := "  Folder access\n  /home/person/work\n\n  Trust this folder? Your trust decision will be saved.\n\n› 1. Trust and continue\n  2. Back to Agent Command Center\n"
	composer := "  >_ OpenAI Codex (v0.172.0)\n     ~/work\n\n› Ask Codex to do anything\n\n  stand-in default · ~/work\n"
	for screen, want := range map[string]bool{
		gate + "\n  enter continue · esc back\n": true,
		gate:                                     true,
		"  Folder access\n  /home/person/work\n": true,
		"\n› 1. Open restricted\n  2. Back\n\n  enter continue · esc back\n": true,
		gate + "\n" + composer: false,
		composer:               false,
		"› 1. write tests\n  2. run tests\n\n  stand-in default · ~/work\n": false,
		"› notes\n  Folder access\n\n  stand-in default · ~/work\n":         false,
		"": false,
	} {
		if got := CodexFolderGatePending(screen); got != want {
			t.Errorf("CodexFolderGatePending = %v, want %v:\n%s", got, want, screen)
		}
	}
}
