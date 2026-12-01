package work

import (
	"context"
	"os"
	"reflect"
	"testing"
)

func TestParseGrokModelsReadsItsList(t *testing.T) {
	// grok 1.0.77 `grok models`, signed out.
	out := "You are not authenticated.\n\nDefault model: grok-4.6\n\nAvailable models:\n  * grok-4.6 (default)\n  - grok-4.5\n"
	want := []CLIModel{{ID: "grok-4.6", Default: true}, {ID: "grok-4.5"}}
	if got := ParseGrokModels(out); !reflect.DeepEqual(got, want) {
		t.Fatalf("models = %#v", got)
	}
}

func TestLaunchModelFlag(t *testing.T) {
	for command, want := range map[string]string{
		"grok --no-alt-screen -m grok-4.5":      "grok-4.5",
		"grok --model=grok-4.6 --no-alt-screen": "grok-4.6",
		"grok --no-alt-screen":                  "",
	} {
		if got := LaunchModelFlag(command); got != want {
			t.Errorf("%q: %q", command, got)
		}
	}
}

// Signed out, Grok still prints its models; none can run, so it has no menu
// (11-24: the Session offered grok-4.5 and typed /model into the sign-in
// screen, reporting the switch as made).
func TestReadCLIModelsRefusesSignedOutGrok(t *testing.T) {
	dir := t.TempDir()
	script := dir + "/grok"
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf 'You are not authenticated.\\n\\nDefault model: grok-4.6\\n\\nAvailable models:\\n  * grok-4.6 (default)\\n  - grok-4.5\\n'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if models, err := ReadCLIModels(context.Background(), WorkerProviderGrok, script, dir); err == nil || len(models) != 0 {
		t.Fatalf("signed-out Grok listed %v, err %v", models, err)
	}
}

// The command a restarted daemon reads off an OpenCode process names its session.
func TestOpenCodeSessionReadOffItsProcess(t *testing.T) {
	token, present, err := ProviderResumeToken(WorkerProviderOpenCode, "opencode --session ses_df3d77817ffeKfRAo26OMA6s7w")
	if err != nil || !present || token != "ses_df3d77817ffeKfRAo26OMA6s7w" {
		t.Fatalf("session %q present %v err %v", token, present, err)
	}
}

// A DSH Session whose program has not opened its socket yet is not ready.
func TestDSHSessionReadyNeedsItsSocket(t *testing.T) {
	if DSHSessionReady("session-00000000-0000-0000-0000-000000000000") {
		t.Fatal("a DSH Session without a socket is ready")
	}
}
