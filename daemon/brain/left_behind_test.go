package brain

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/daoleno/mewla/daemon/work"
)

func TestRemoteCommandsAreSshAndOtherComputersOnly(t *testing.T) {
	commands := []string{
		"go test ./...",
		"ssh mac 'cd ~/src/app && make release'",
		"git push origin main",
		"cd /x && ssh -p 2222 build@10.0.0.9 uptime",
		"echo ssh is not run here",
		"mewla computers run atlas -- systemctl --user start nightly-backup",
		"sudo ssh box reboot",
		"mewla computers list",
	}
	conversation := work.CodexConversation{}
	for _, command := range commands {
		conversation.Events = append(conversation.Events, work.CodexConversationEvent{Kind: "command", Command: command})
	}
	got := lastRemoteCommands(conversation)
	want := []string{
		"cd /x && ssh -p 2222 build@10.0.0.9 uptime",
		"mewla computers run atlas -- systemctl --user start nightly-backup",
		"sudo ssh box reboot",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("remote commands = %q, want the last three %q", got, want)
	}
}

// A Worker's Session is lost: Brain's turn_lost input names what it left on
// this computer (from the watcher) and its last commands on other computers
// (from its log), as typed.
func TestTurnLostInputSaysWhatTheSessionLeftBehind(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	base := time.Now().UTC()
	store.now = func() time.Time { return base }
	item := createSignalTestWork(t, store, "lost with leftovers", "worker")
	bootstrapAdmittedTurnFixture(t, store, item.ID, watcher.AdmittedTurn{
		SessionID: "worker", TurnID: "worker-turn", AcceptedAt: base,
	})
	transcript := filepath.Join(t.TempDir(), "claude-session.jsonl")
	writeClaudeBashTranscript(t, transcript, "mkdir -p out && make", "ssh mac 'nohup ./serve.sh &'", "python3 -m http.server 8811 &")
	if _, err := store.RecordWorkTranscript(WorkTranscriptLink{
		WorkID: item.ID, SessionID: "worker", Executor: "claude", ProviderSessionID: "claude-session",
		TranscriptPath: transcript, TurnID: "worker-turn", RecordedAt: base,
	}); err != nil {
		t.Fatal(err)
	}
	details, _ := json.Marshal(watcher.LeftBehindDetails{LeftBehind: &watcher.LeftBehind{
		Scratch:   "/home/u/.mewla/t/AbCdEf",
		InScratch: []string{"tmp.k2J9xQ/", "claude-1000/"},
		Running:   []string{"pid 4242: python3 -m http.server 8811 (running 3 min)"},
		Then:      "Mewla stops what is still running …",
	}})
	if _, changed, err := store.ApplyTurnFact(watcher.TurnFact{
		SessionID: "worker", TurnID: "worker-turn", Class: watcher.EvidenceLiveness,
		Kind: "uncertain", ProcessDead: true, SourceID: "liveness\x00worker\x00process-dead",
		At: base, Summary: "Delegated Session disappeared; outcome is unknown", DetailsJSON: string(details),
	}); err != nil || !changed {
		t.Fatalf("loss fact: changed=%v err=%v", changed, err)
	}
	claimed, _ := claimAndDeliverTestReview(t, store, "host")
	if claimed.WorkID != item.ID || claimed.Kind != "turn_lost" {
		t.Fatalf("Brain was handed %+v, want the loss", claimed)
	}
	input, err := marshalDirectWorkEventInput(claimed, item)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`"left_behind"`, `/home/u/.mewla/t/AbCdEf`, `tmp.k2J9xQ/`,
		`pid 4242: python3 -m http.server 8811`, `ssh mac 'nohup ./serve.sh \u0026'`,
	} {
		if !strings.Contains(input, want) {
			t.Fatalf("Brain's input lacks %s:\n%s", want, input)
		}
	}
	if strings.Contains(input, "mkdir -p out") {
		t.Fatalf("a local command was listed as remote:\n%s", input)
	}
}

func writeClaudeBashTranscript(t *testing.T, path string, commands ...string) {
	t.Helper()
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	encoder := json.NewEncoder(file)
	write := func(value any) {
		if err := encoder.Encode(value); err != nil {
			t.Fatal(err)
		}
	}
	write(map[string]any{"type": "system", "cwd": "/work", "sessionId": "claude-session", "uuid": "sys", "timestamp": "2026-12-01T01:00:00.000Z"})
	for index, command := range commands {
		id := "toolu_" + string(rune('a'+index))
		at := time.Date(2026, 12, 1, 1, 0, index+1, 0, time.UTC).Format("2006-01-02T15:04:05.000Z")
		write(map[string]any{
			"type": "assistant", "cwd": "/work", "sessionId": "claude-session", "uuid": "a" + id, "timestamp": at,
			"message": map[string]any{"role": "assistant", "content": []map[string]any{
				{"type": "tool_use", "id": id, "name": "Bash", "input": map[string]any{"command": command}},
			}},
		})
		write(map[string]any{
			"type": "user", "cwd": "/work", "sessionId": "claude-session", "uuid": "u" + id, "timestamp": at,
			"message": map[string]any{"role": "user", "content": []map[string]any{
				{"type": "tool_result", "tool_use_id": id, "content": "ok"},
			}},
		})
	}
}
