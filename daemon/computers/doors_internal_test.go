package computers

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/watcher"
)

func TestSwapIDsReplacesTheSessionOnly(t *testing.T) {
	type view struct {
		ID   string
		Hint string
		Tags []string
	}
	got := swapIDs(view{ID: "mh-0123456789abcdef", Hint: "mewla worker answer -id mh-0123456789abcdef -prompt p", Tags: []string{"mh-0123456789abcdef", "x"}}, "mh-0123456789abcdef", "rw-aa")
	if got.ID != "rw-aa" || got.Hint != "mewla worker answer -id rw-aa -prompt p" || got.Tags[0] != "rw-aa" || got.Tags[1] != "x" {
		t.Fatalf("swap = %+v", got)
	}
	type cursor struct {
		ID     string
		Cursor uint64
	}
	big := swapIDs(cursor{ID: "mh-0123456789abcdef", Cursor: 1<<63 + 12345}, "mh-0123456789abcdef", "rw-aa")
	if big.Cursor != 1<<63+12345 || big.ID != "rw-aa" {
		t.Fatalf("a large number changed: %+v", big)
	}
	short := swapIDs(view{ID: "%12", Hint: "%123 and %12"}, "%12", "rw-bb")
	if short.ID != "rw-bb" || short.Hint != "%123 and %12" {
		t.Fatalf("a short id is swapped only whole: %+v", short)
	}
}

func TestLedgerCallsNameOnlyTheCallersWorkers(t *testing.T) {
	ledger := &recordingLedger{}
	owns := func(sessions, works []string) error {
		for _, id := range sessions {
			if id != "rw-mine" {
				return CodedError("not_found", "no such Worker")
			}
		}
		for _, id := range works {
			if id != "work-mine" {
				return CodedError("not_found", "no such Work")
			}
		}
		return nil
	}
	mine, _ := json.Marshal(ledgerArgs{SessionID: "rw-mine", Fact: &watcher.TurnFact{SessionID: "rw-mine"}})
	if _, err := applyLedger(ledger, ledgerApplyFact, mine, owns); err != nil || ledger.calls != 1 {
		t.Fatalf("own fact: %v (%d calls)", err, ledger.calls)
	}
	// The fact names someone else's Session though the call names mine.
	mixed, _ := json.Marshal(ledgerArgs{SessionID: "rw-mine", Fact: &watcher.TurnFact{SessionID: "%3"}})
	if _, err := applyLedger(ledger, ledgerApplyFact, mixed, owns); err == nil || ledger.calls != 1 {
		t.Fatalf("mixed fact reached the ledger: %v", err)
	}
	// The admission names my Worker but someone else's Work.
	otherWork, _ := json.Marshal(ledgerArgs{SessionID: "rw-mine", Admission: &watcher.InputAdmission{SessionID: "rw-mine", WorkID: "work-other"}})
	if _, err := applyLedger(ledger, ledgerPrepareAdmission, otherWork, owns); err == nil {
		t.Fatal("an admission for another Work was served")
	}
	none, _ := json.Marshal(ledgerArgs{})
	if _, err := applyLedger(ledger, ledgerTurn, none, owns); err == nil {
		t.Fatal("a call naming no Worker was served")
	}
}

type recordingLedger struct{ calls int }

func (l *recordingLedger) Turn(string) (watcher.TurnSnapshot, bool, error) {
	return watcher.TurnSnapshot{}, false, nil
}
func (l *recordingLedger) ApplyTurnFact(watcher.TurnFact) (watcher.TurnSnapshot, bool, error) {
	l.calls++
	return watcher.TurnSnapshot{}, true, nil
}
func (l *recordingLedger) ApplyDelegatedTurnProgress(watcher.TurnFact) (watcher.TurnProgressResult, error) {
	l.calls++
	return watcher.TurnProgressResult{}, nil
}

func TestComputerPaths(t *testing.T) {
	for value, want := range map[string]string{
		"mac:/Users/me/RESULT.md": "mac|/Users/me/RESULT.md",
		"mac:~/x":                 "mac|~/x",
		"win:C:\\Users\\me":       "win|C:\\Users\\me",
		"/home/me/x":              "",
		"C:\\Users":               "",
		"https://example.com/x":   "",
		"mac:relative":            "",
	} {
		computer, path, ok := SplitComputerPath(value)
		got := ""
		if ok {
			got = computer + "|" + path
		}
		if got != want {
			t.Errorf("%q = %q, want %q", value, got, want)
		}
	}
}

func TestBriefFolderStaysInsideTheCallersArea(t *testing.T) {
	m := &Manager{dir: t.TempDir()}
	peer := Peer{Key: "in:computer-1", DaemonID: "0123456789abcdef0123"}
	put := func(path string) error {
		raw, _ := json.Marshal(contextPut{Token: "0123456789abcdef", Name: "brief", Path: path, Data: []byte("x")})
		_, err := m.serveContextPut(context.Background(), peer, raw)
		return err
	}
	if err := put("BRIEF.md"); err != nil {
		t.Fatal(err)
	}
	if err := put("sub/notes.md"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"../escape", "/etc/passwd", "..", "sub/../../escape"} {
		if err := put(bad); err == nil {
			t.Errorf("%q was written", bad)
		}
	}
	raw, _ := json.Marshal(contextPut{Token: "../../../tmp/xx", Name: "brief", Path: "a"})
	if _, err := m.serveContextPut(context.Background(), peer, raw); err == nil {
		t.Error("a token with a path was taken")
	}
}

func TestRunKeepsTheExitCodeAndStopsAtItsTimeout(t *testing.T) {
	m := &Manager{}
	raw, _ := json.Marshal(RunRequest{Argv: []string{"sh", "-c", "echo hi; echo err >&2; exit 7"}})
	answer, err := m.serveRun(context.Background(), Peer{Name: "linux"}, raw)
	out := answer.(RunResult)
	if err != nil || out.ExitCode != 7 || string(out.Stdout) != "hi\n" || string(out.Stderr) != "err\n" {
		t.Fatalf("run = %+v, %v", out, err)
	}
	raw, _ = json.Marshal(RunRequest{Argv: []string{"sh", "-c", "sleep 30 & sleep 30"}, Timeout: 300 * time.Millisecond})
	started := time.Now()
	answer, err = m.serveRun(context.Background(), Peer{Name: "linux"}, raw)
	if err != nil || !answer.(RunResult).TimedOut || time.Since(started) > 10*time.Second {
		t.Fatalf("timeout = %+v, %v after %s", answer, err, time.Since(started))
	}
	raw, _ = json.Marshal(RunRequest{Argv: []string{"sh", "-c", "head -c 2000000 /dev/zero"}})
	answer, _ = m.serveRun(context.Background(), Peer{Name: "linux"}, raw)
	if out := answer.(RunResult); !out.Truncated || len(out.Stdout) > maxRunOutput {
		t.Fatalf("big output = %d bytes truncated=%v", len(out.Stdout), out.Truncated)
	}
	if !strings.Contains(clipText(strings.Repeat("a", 300), 10), "…") {
		t.Fatal("clip")
	}
}
