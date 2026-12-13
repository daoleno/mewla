package watcher

import (
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
)

// codexHostWithTransientChild is the Brain Host's process group as the 12-13
// 18:49:52 refusal logged it: one bare Codex process that is the pane, the
// foreground group leader and the provider (no "resume" in its argv), plus,
// while it lives, a short non-shell child in the same group whose argv names
// codex and "resume <word>" (a search such as `rg -n codex resume flag`).
func codexHostWithTransientChild(childAlive bool) map[int]processInfo {
	const host = 2990310
	started := time.Date(2026, 12, 13, 9, 33, 20, 0, time.UTC)
	table := map[int]processInfo{
		host: {
			pid: host, ppid: 4025354, pgid: host, tpgid: host, startedAt: started,
			comm: "codex", args: "/opt/codex/bin/codex --model gpt-5.6-sol --no-alt-screen",
		},
	}
	if childAlive {
		table[host+1] = processInfo{
			pid: host + 1, ppid: host, pgid: host, tpgid: host, startedAt: started.Add(time.Hour),
			comm: "rg", args: "rg -n codex resume flag daemon/watcher",
		}
	}
	return table
}

func identityFromTable(pane int, table map[int]processInfo) (targetProcessIdentity, bool) {
	paneProcess, ok := table[pane]
	if !ok {
		return targetProcessIdentity{}, false
	}
	authority, ok := resolveForegroundTargetProcess(pane, table)
	if !ok {
		return targetProcessIdentity{}, false
	}
	return targetProcessIdentity{
		Command:         strings.TrimSpace(authority.command),
		PanePID:         pane,
		PaneStart:       paneProcess.startedAt.UnixNano(),
		ForegroundID:    authority.foreground.pid,
		ForegroundStart: authority.foreground.startedAt.UnixNano(),
		ProcessID:       authority.provider.pid,
		ProcessStart:    authority.provider.startedAt.UnixNano(),
	}, true
}

// The refusal's exact shape: same pane, foreground and provider PIDs and
// start times, only Command moved from "codex resume flag" to "codex". A
// child's argv, not the provider's, decided the Host's resume identity.
func TestTransientCodexArgvChildFlipsTheHostIdentity(t *testing.T) {
	const host = 2990310
	withChild, ok := identityFromTable(host, codexHostWithTransientChild(true))
	if !ok {
		t.Fatal("host identity unresolved while the child runs")
	}
	withoutChild, ok := identityFromTable(host, codexHostWithTransientChild(false))
	if !ok {
		t.Fatal("host identity unresolved after the child exits")
	}
	if withChild.Command != "codex resume flag" || withoutChild.Command != "codex" {
		t.Fatalf("commands = %q then %q; want the logged codex resume flag then codex", withChild.Command, withoutChild.Command)
	}
	if withChild.ProcessID != host || withoutChild.ProcessID != host ||
		withChild.ForegroundID != host || withoutChild.ForegroundID != host ||
		withChild.ProcessStart != withoutChild.ProcessStart {
		t.Fatalf("provider moved: %+v then %+v; the log had the same PIDs and starts", withChild, withoutChild)
	}
	resolver := func(string) (targetProcessIdentity, bool) { return withoutChild, true }
	if err := guardTargetIdentity(resolver, "mh-host", withChild); err == nil {
		t.Fatal("the mutation-boundary guard accepted the moved identity")
	}
}

// abortObservingLedger records how the input owner reaches the ledger when the
// guard refuses: Brain's ledger (Service.AbortInputAdmission) re-entered its
// own lane from exactly this call.
type abortObservingLedger struct {
	*fakeTurnLedger
	aborts        atomic.Int32
	sessionLocked atomic.Bool
	sessionLock   func() *sync.Mutex
}

func (l *abortObservingLedger) AbortInputAdmission(sessionID, proposedTurnID, receipt, payloadSHA256 string) (InputAdmission, error) {
	l.aborts.Add(1)
	if lock := l.sessionLock(); lock.TryLock() {
		lock.Unlock()
	} else {
		l.sessionLocked.Store(true)
	}
	return l.fakeTurnLedger.AbortInputAdmission(sessionID, proposedTurnID, receipt, payloadSHA256)
}

// The real Host entry point with the flipping process group: the identity is
// frozen while the child runs, the child exits before the keystrokes, and the
// guard refuses. Nothing reaches the terminal, and the admission is aborted
// through the ledger synchronously, while the Session's input serialization is
// still held. That callback is where the Brain lane deadlocked on itself.
func TestBrainHostDeliveryRefusedByAnIdentityFlipAbortsThroughTheLedgerInsideTheInputLock(t *testing.T) {
	const host = 2990310
	hostID := "mh-identity-flip"
	io := newFakeSessionInputIO()
	base := newFakeTurnLedger()
	var childExited atomic.Bool
	base.prepareHook = func(InputAdmission) { childExited.Store(true) }
	ledger := &abortObservingLedger{fakeTurnLedger: base}
	w := lifecycleTestWatcher(io, base, &scriptedProviderActivityProbe{})
	w.sessionInput.ledger = ledger
	w.turnLedger = ledger
	ledger.sessionLock = func() *sync.Mutex { return &w.sessionInput.session(hostID).mu }
	w.targetProcessResolver = func(string) (targetProcessIdentity, bool) {
		return identityFromTable(host, codexHostWithTransientChild(!childExited.Load()))
	}
	w.workers[hostID] = &classifier.Worker{
		ID: hostID, Command: "codex", Cwd: "/repo/mewla", Hidden: true,
		PaneAlive: true, State: classifier.StateDone,
	}

	result, err := w.SubmitBrainHostInput(hostID, "Work review payload", "claim-flip", "work-flip", "turn-flip", time.Now().UTC())
	if err == nil || result.Outcome != InputNotSubmitted {
		t.Fatalf("result = %+v, %v; want a definite refusal before mutation", result, err)
	}
	if !childExited.Load() {
		t.Fatal("the admission was never prepared: the refusal came before the path that deadlocked")
	}
	if got := ledger.aborts.Load(); got != 1 {
		t.Fatalf("ledger aborts = %d before the submit returned; want the one synchronous abort", got)
	}
	if !ledger.sessionLocked.Load() {
		t.Fatal("the ledger abort ran outside the Session input lock")
	}
	if len(io.queues) != 0 || len(io.submissions) != 0 {
		t.Fatalf("terminal effects queues=%d submissions=%d after a refused identity", len(io.queues), len(io.submissions))
	}
	if submission, found, _ := base.InputAdmission(hostID, "turn-flip"); !found || submission.State != InputAdmissionAborted {
		t.Fatalf("admission = %+v found=%v; want aborted", submission, found)
	}
}
