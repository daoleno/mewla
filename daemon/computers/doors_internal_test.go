package computers

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/auth"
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
	known := []string{"mac", "Mac mini", "Mac", "daoleno的MacBook Pro", "Paul’s MacBook Pro", "Paul's Mac", "win", "Lab: east"}
	for value, want := range map[string]string{
		"mac:/Users/me/RESULT.md": "mac|/Users/me/RESULT.md",
		"mac:~/x":                 "mac|~/x",
		"win:C:\\Users\\me":       "win|C:\\Users\\me",
		"win:D:/out/q3":           "win|D:/out/q3",
		"daoleno的MacBook Pro:/Users/daoleno/tmp/x.md": "daoleno的MacBook Pro|/Users/daoleno/tmp/x.md",
		"daoleno的macbook pro:/Users/me":               "daoleno的macbook pro|/Users/me",
		"Paul’s MacBook Pro:/Users/paul":              "Paul’s MacBook Pro|/Users/paul",
		"Paul's Mac:~/x y.md":                         "Paul's Mac|~/x y.md",
		"Mac mini:/Users/me/a:b.md":                   "Mac mini|/Users/me/a:b.md",
		"Mac:/Users/me/Mac mini:/x":                   "Mac|/Users/me/Mac mini:/x",
		"Lab: east:/srv/x":                            "Lab: east|/srv/x",
		// Not a known name: split at the first ":" for the caller to
		// resolve (a unique name prefix, an id), as it always was.
		"work:/srv/x":           "work|/srv/x",
		"Mac m:/srv":            "Mac m|/srv",
		"/home/me/x":            "",
		"C:\\Users":             "",
		"C:/Users":              "",
		"https://example.com/x": "",
		"mac:relative":          "",
		"mac:\\Users":           "",
		"mac:":                  "",
		":/x":                   "",
	} {
		computer, path, ok := SplitComputerPath(value, known)
		got := ""
		if ok {
			got = computer + "|" + path
		}
		if got != want {
			t.Errorf("%q = %q, want %q", value, got, want)
		}
	}
}

func TestManagerSplitsPathsByKnownNames(t *testing.T) {
	authManager, err := auth.NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := &Manager{opts: Options{Auth: authManager}}
	for i, name := range []string{"daoleno的MacBook Pro", "Mac", "Mac mini"} {
		m.state.Peers = append(m.state.Peers, outboundPeer{Name: name, DaemonID: fmt.Sprintf("%064x", i+1)})
	}
	for value, want := range map[string]string{
		"daoleno的MacBook Pro:/Users/daoleno/tmp/x/RESULT.md": "daoleno的MacBook Pro|/Users/daoleno/tmp/x/RESULT.md",
		"Mac mini:/srv/x": "Mac mini|/srv/x",
		"Mac:/srv/x":      "Mac|/srv/x",
		// A name prefix that is unique still names its computer.
		"daoleno:/srv/x": "daoleno|/srv/x",
	} {
		computer, path, err := m.SplitPath(value)
		if err != nil {
			t.Errorf("%q: %v", value, err)
			continue
		}
		if got := computer + "|" + path; got != want {
			t.Errorf("%q = %q, want %q", value, got, want)
		}
	}
	for _, value := range []string{"nobody:/srv/x", "Not a Mac:/srv/x", "/srv/x"} {
		_, _, err := m.SplitPath(value)
		if err == nil || !strings.Contains(err.Error(), "daoleno的MacBook Pro, Mac, Mac mini") && !strings.Contains(err.Error(), "known computers") {
			t.Errorf("%q: error %v does not list the known computers", value, err)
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

// A computer that came back under a new identity hides its old entry; two
// live computers of one name are both kept and the name alone is refused.
func TestReplacedIdentitiesAndOneNameForTwo(t *testing.T) {
	day := time.Date(2026, 11, 23, 15, 0, 0, 0, time.UTC)
	seen := day.Add(time.Hour)
	views := []PeerView{
		{Name: "mac", DaemonID: "aaaaaaaaaaaaaaaa1111", Direction: DirectionInbound, LastSeen: &seen, added: day},
		{Name: "mac", DaemonID: "bbbbbbbbbbbbbbbb2222", Direction: DirectionInbound, Online: true, added: day.Add(48 * time.Hour)},
		{Name: "manjaro", DaemonID: "cccccccccccccccc", Online: true, added: day},
		{Name: "manjaro", DaemonID: "dddddddddddddddd", Online: true, added: day.Add(time.Hour)},
		{Name: "studio", DaemonID: "eeeeeeeeeeeeeeee", added: day.Add(72 * time.Hour)},
	}
	markReplaced(views)
	if views[0].ReplacedBy != "bbbbbbbbbbbb" || views[1].ReplacedBy != "" {
		t.Fatalf("mac entries = %+v / %+v", views[0], views[1])
	}
	if views[2].ReplacedBy != "" || views[3].ReplacedBy != "" || views[4].ReplacedBy != "" {
		t.Fatalf("live or unique entries marked replaced: %+v", views[2:])
	}
	if got := listed(views, false); len(got) != 4 {
		t.Fatalf("list = %d entries", len(got))
	}
	if got := listed(views, true); len(got) != 5 {
		t.Fatalf("list -all = %d entries", len(got))
	}

	// An old entry seen after the new one was paired is not replaced: both
	// were in use.
	later := day.Add(72 * time.Hour)
	both := []PeerView{
		{Name: "mac", DaemonID: "aaaa", LastSeen: &later, added: day},
		{Name: "mac", DaemonID: "bbbb", Online: true, added: day.Add(48 * time.Hour)},
	}
	markReplaced(both)
	if both[0].ReplacedBy != "" {
		t.Fatalf("an entry in use after the new pairing was hidden: %+v", both[0])
	}
}

func TestWithRules(t *testing.T) {
	if got := WithRules("brief", "  ", "", "mac"); got != "brief" {
		t.Fatalf("no rules changed the brief: %q", got)
	}
	if got := WithRules("", "No builds on battery.", "", "mac"); !strings.HasPrefix(got, "Rules of this computer (mac)") {
		t.Fatalf("rules alone = %q", got)
	}
}

// Review fix 7: a brief folder is held to this computer's own limits, and
// one no Worker uses goes after contextKeep.
func TestBriefFoldersAreHeldToThisComputersLimits(t *testing.T) {
	m := &Manager{dir: t.TempDir()}
	m.state.Lent = map[string]lentSession{}
	peer := Peer{Key: "in:computer-0123456789abcdef", Name: "linux"}
	put := func(token, path string, offset int64, size int) error {
		raw, _ := json.Marshal(contextPut{Token: token, Name: "brief", Path: path, Offset: offset, Data: make([]byte, size)})
		_, err := m.serveContextPut(context.Background(), peer, raw)
		return err
	}
	if err := put("0123456789abcdef", "a", maxContextBytes, 1); ErrorCode(err) != "too_large" {
		t.Fatalf("a write past the size limit = %v", err)
	}
	if err := put("0123456789abcdef", "a", 1<<40, 0); ErrorCode(err) != "too_large" {
		t.Fatalf("an offset far past the limit = %v", err)
	}
	if err := put("0123456789abcdef", "a", 0, 1024); err != nil {
		t.Fatal(err)
	}
	if err := put("0123456789abcdef", "b", 0, maxContextBytes-1023); ErrorCode(err) != "too_large" {
		t.Fatalf("a folder past its total = %v", err)
	}
	for i := 1; i < maxContextFolders; i++ {
		if err := put(fmt.Sprintf("%016x", i), "a", 0, 1); err != nil {
			t.Fatal(err)
		}
	}
	if err := put("ffffffffffffffff", "a", 0, 1); ErrorCode(err) != "too_large" {
		t.Fatalf("folder %d = %v", maxContextFolders+1, err)
	}
	// One a lent Worker uses stays; the others go once old.
	kept := filepath.Join(m.contextRoot(peer), "0123456789abcdef", "brief")
	m.state.Lent["rw-1"] = lentSession{ContextDir: kept}
	m.collectContext(time.Now().Add(contextKeep + time.Hour))
	if _, err := os.Stat(kept); err != nil {
		t.Fatalf("the folder a Worker uses went: %v", err)
	}
	if folders, _ := os.ReadDir(m.contextRoot(peer)); len(folders) != 1 {
		t.Fatalf("%d folders left; want the used one", len(folders))
	}
}
