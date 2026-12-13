package watcher

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
)

const flipHost = 2990310

var flipHostStarted = time.Date(2026, 12, 13, 9, 33, 20, 0, time.UTC)

// codexHostGroup is a Brain Host's foreground process group: one bare Codex
// process that is the pane, the group leader and the provider, plus whatever
// children it has right now.
func codexHostGroup(children ...processInfo) map[int]processInfo {
	table := map[int]processInfo{
		flipHost: {
			pid: flipHost, ppid: 4025354, pgid: flipHost, tpgid: flipHost, startedAt: flipHostStarted,
			comm: "codex", args: "/opt/codex/bin/codex --model gpt-5.6-sol --no-alt-screen",
		},
	}
	for _, child := range children {
		table[child.pid] = child
	}
	return table
}

func hostChild(pid, ppid int, comm, args string) processInfo {
	return processInfo{
		pid: pid, ppid: ppid, pgid: flipHost, tpgid: flipHost,
		startedAt: flipHostStarted.Add(time.Hour), comm: comm, args: args,
	}
}

// turnCompleteHook is Codex's turn-complete notify program as it runs in the
// Host's group (12-13, sampled at every turn end): a bash script, so its comm
// is the script's name, whose one argument is the turn's JSON (synthetic here:
// it names codex, "resume flag" and a session), and the curl it starts with the
// last message as text. Each lives about three seconds.
func turnCompleteHook() []processInfo {
	payload := `{"type":"agent-turn-complete","thread-id":"019a0000-0000-7000-8000-000000000001",` +
		`"input-messages":["check the codex resume flag of session 019a0000"],` +
		`"last-assistant-message":"ran codex resume flag --last on the thread"}`
	return []processInfo{
		hostChild(flipHost+1, flipHost, "notify.sh", "/bin/bash /home/u/.codex/notify.sh "+payload),
		hostChild(flipHost+2, flipHost+1, "curl", "curl -s -X POST https://example.invalid/send -d text=codex resume flag done"),
	}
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

// 12-13 18:49:52 and every Brain turn end after it: the notify hook's argv
// (and its curl's) read as "codex resume flag", so the Host's identity moved
// from codex to "codex resume flag" and back while the provider never
// changed, and the next review delivery was refused. A program is Codex by its
// own executable, never by text in its arguments: ordinary children coming and
// going leave the Host's identity where it is.
func TestOrdinaryChildrenNamingCodexInTheirArgumentsDoNotChangeTheHostIdentity(t *testing.T) {
	alone, ok := identityFromTable(flipHost, codexHostGroup())
	if !ok || alone.Command != "codex" || alone.ProcessID != flipHost {
		t.Fatalf("host alone = %+v ok=%v", alone, ok)
	}
	hook := turnCompleteHook()
	cases := map[string][]processInfo{
		"notify hook":           hook[:1],
		"notify hook and curl":  hook,
		"curl left alone":       hook[1:],
		"a search":              {hostChild(flipHost+3, flipHost, "rg", "rg -n codex resume flag daemon/watcher")},
		"a node tool":           {hostChild(flipHost+4, flipHost, "node", "node /tmp/tool.js codex resume 019a0000 --last")},
		"a python script":       {hostChild(flipHost+5, flipHost, "python3", "python3 -c pass codex resume flag")},
		"a commit message":      {hostChild(flipHost+6, flipHost, "git", "git commit -m support flags before codex resume in hiddenlaunch")},
		"a grok-named argument": {hostChild(flipHost+7, flipHost, "rg", "rg -n grok --resume flag")},
		// An interpreter option's value is not the program, nor is inline code.
		"node --require=<path>": {hostChild(flipHost+10, flipHost, "node", "node --require=/tmp/codex.js /tmp/tool.js resume flag")},
		"node --require <path>": {hostChild(flipHost+11, flipHost, "node", "node --require /tmp/codex.js /tmp/tool.js resume flag")},
		"node -e text":          {hostChild(flipHost+12, flipHost, "node", "node -e codex resume flag")},
		"python -c text":        {hostChild(flipHost+13, flipHost, "python3", "python3 -c codex resume flag")},
	}
	for name, children := range cases {
		t.Run(name, func(t *testing.T) {
			with, ok := identityFromTable(flipHost, codexHostGroup(children...))
			if !ok {
				t.Fatal("the Host's identity became unprovable while an ordinary child ran")
			}
			if with != alone {
				t.Fatalf("identity with child = %+v, want unchanged %+v", with, alone)
			}
			// The mutation-boundary re-proof across the child coming and going.
			if err := guardTargetIdentity(func(string) (targetProcessIdentity, bool) {
				return identityFromTable(flipHost, codexHostGroup())
			}, "mh-host", with); err != nil {
				t.Fatalf("guard refused across an ordinary child: %v", err)
			}
		})
	}
}

// What the guard exists for still fails: the provider replaced under the same
// PID (a new start time), a different provider process, a replaced pane.
func TestRealHostReplacementsStillFailTheIdentityGuard(t *testing.T) {
	frozen, ok := identityFromTable(flipHost, codexHostGroup(turnCompleteHook()...))
	if !ok {
		t.Fatal("frozen identity unresolved")
	}
	restarted := codexHostGroup()
	host := restarted[flipHost]
	host.startedAt = host.startedAt.Add(time.Second)
	restarted[flipHost] = host

	replacedProvider := codexHostGroup()
	replacedProvider[flipHost+9] = processInfo{
		pid: flipHost + 9, ppid: flipHost, pgid: flipHost, tpgid: flipHost,
		startedAt: flipHostStarted.Add(time.Minute), comm: "codex", args: "codex resume 019a0000-0000-7000-8000-000000000002",
	}
	replacedHost := replacedProvider[flipHost]
	replacedHost.comm, replacedHost.args = "zsh", "zsh"
	replacedProvider[flipHost] = replacedHost

	for name, table := range map[string]map[int]processInfo{
		"same PID, new start time": restarted,
		"another provider process": replacedProvider,
	} {
		t.Run(name, func(t *testing.T) {
			if err := guardTargetIdentity(func(string) (targetProcessIdentity, bool) {
				return identityFromTable(flipHost, table)
			}, "mh-host", frozen); err == nil {
				t.Fatal("the guard accepted a replaced provider")
			}
		})
	}
}

// Real launch shapes keep proving their identity, resume included; two
// unrelated Codex TUIs in one group stay indeterminate.
func TestRealCodexLaunchShapesStillProveTheirIdentity(t *testing.T) {
	const pane = 10
	at := flipHostStarted
	mk := func(pid, ppid int, comm, args string) processInfo {
		return processInfo{pid: pid, ppid: ppid, pgid: pane, tpgid: pane, startedAt: at.Add(time.Duration(pid) * time.Second), comm: comm, args: args}
	}
	codexBin := "/home/u/.local/share/mise/installs/node/24.18.0/bin/codex"
	socket := "unix:///home/u/.mewla/codex-ctl/codex-ctl-abc.sock"
	cases := []struct {
		name    string
		table   map[int]processInfo
		want    string
		wantPID int
	}{
		{"native resume", map[int]processInfo{pane: mk(pane, 1, "codex", "codex resume 019a0000-0000-7000-8000-000000000003 --no-alt-screen")},
			"codex resume 019a0000-0000-7000-8000-000000000003", pane},
		{"global flags before resume", map[int]processInfo{pane: mk(pane, 1, "codex", "codex --dangerously-bypass-approvals-and-sandbox -c check_for_update_on_startup=false resume 019a0000-0000-7000-8000-000000000004 --no-alt-screen")},
			"codex resume 019a0000-0000-7000-8000-000000000004", pane},
		{"node wrapper with interpreter flags and its native child", map[int]processInfo{
			pane: mk(pane, 1, "node", "node --no-warnings "+codexBin+" resume 019a0000-0000-7000-8000-000000000005"),
			11:   mk(11, pane, "codex", "codex resume 019a0000-0000-7000-8000-000000000005"),
		}, "codex resume 019a0000-0000-7000-8000-000000000005", 11},
		{"node wrapper preloading a module, and its native child", map[int]processInfo{
			pane: mk(pane, 1, "node", "node --require=/tmp/hook.js "+codexBin+" resume 019a0000-0000-7000-8000-000000000007"),
			12:   mk(12, pane, "codex", "codex resume 019a0000-0000-7000-8000-000000000007"),
		}, "codex resume 019a0000-0000-7000-8000-000000000007", 12},
		{"app-server and remote TUI, with the notify hook", map[int]processInfo{
			pane: mk(pane, 1, "zsh", "zsh"),
			21:   mk(21, pane, "MainThread", "node "+codexBin+" app-server --listen "+socket),
			22:   mk(22, 21, "codex", "app-server --listen "+socket),
			23:   mk(23, pane, "codex", "--remote "+socket+" --model gpt-5.6-sol"),
			24:   mk(24, 23, "notify.sh", "/bin/bash /home/u/.codex/notify.sh {\"input-messages\":[\"codex resume flag\"]}"),
		}, "codex", 23},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			authority, ok := resolveForegroundTargetProcess(pane, tc.table)
			if !ok || authority.command != tc.want || authority.provider.pid != tc.wantPID {
				t.Fatalf("authority = %q pid %d ok=%v; want %q pid %d", authority.command, authority.provider.pid, ok, tc.want, tc.wantPID)
			}
		})
	}
	two := map[int]processInfo{
		pane: mk(pane, 1, "zsh", "zsh"),
		31:   mk(31, pane, "codex", "codex --no-alt-screen"),
		32:   mk(32, pane, "codex", "codex resume 019a0000-0000-7000-8000-000000000006"),
	}
	if authority, ok := resolveForegroundTargetProcess(pane, two); ok {
		t.Fatalf("two unrelated Codex processes proved %q", authority.command)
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

// A real refusal (the Host's provider restarted under the same PID between the
// frozen identity and the keystrokes) still reaches the real Host entry point's
// pre-mutation abort: nothing is typed, and the admission is aborted through
// the ledger synchronously while the Session's input serialization is held.
// That callback is where the Brain lane once deadlocked on itself.
func TestBrainHostDeliveryRefusedByAReplacedProviderAbortsThroughTheLedgerInsideTheInputLock(t *testing.T) {
	hostID := "mh-identity-flip"
	io := newFakeSessionInputIO()
	base := newFakeTurnLedger()
	var replaced atomic.Bool
	base.prepareHook = func(InputAdmission) { replaced.Store(true) }
	ledger := &abortObservingLedger{fakeTurnLedger: base}
	w := lifecycleTestWatcher(io, base, &scriptedProviderActivityProbe{})
	w.sessionInput.ledger = ledger
	w.turnLedger = ledger
	ledger.sessionLock = func() *sync.Mutex { return &w.sessionInput.session(hostID).mu }
	w.targetProcessResolver = func(string) (targetProcessIdentity, bool) {
		table := codexHostGroup()
		if replaced.Load() {
			host := table[flipHost]
			host.startedAt = host.startedAt.Add(time.Second)
			table[flipHost] = host
		}
		return identityFromTable(flipHost, table)
	}
	w.workers[hostID] = &classifier.Worker{
		ID: hostID, Command: "codex", Cwd: "/repo/mewla", Hidden: true,
		PaneAlive: true, State: classifier.StateDone,
	}

	result, err := w.SubmitBrainHostInput(hostID, "Work review payload", "claim-flip", "work-flip", "turn-flip", time.Now().UTC())
	if err == nil || result.Outcome != InputNotSubmitted {
		t.Fatalf("result = %+v, %v; want a definite refusal before mutation", result, err)
	}
	if !replaced.Load() {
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

// The 12-13 path itself, through the real Host entry point: the notify hook
// comes and goes on every identity read while a Work review is delivered. The
// review goes in once, nothing is aborted, and the provider confirms it.
func TestBrainHostDeliveryGoesThroughWhileTheNotifyHookComesAndGoes(t *testing.T) {
	hostID := "mh-notify-hook"
	io := newFakeSessionInputIO()
	base := newFakeTurnLedger()
	ledger := &abortObservingLedger{fakeTurnLedger: base}
	now := time.Now().UTC()
	payload := "Work review payload"
	probe := &scriptedProviderActivityProbe{steps: []ProviderActivityObservation{
		{Structured: true, FallbackAllowed: true},
		{
			ID: "host-activity", Status: "running", StartedAt: now.Add(time.Second),
			AdmissionStream: "codex\x00host\x00/rollout", AdmissionID: "host-message",
			AdmissionCursor: 1, AdmissionAt: now.Add(time.Second),
			InputSHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(payload))), Structured: true,
		},
	}}
	w := lifecycleTestWatcher(io, base, probe)
	w.sessionInput.ledger = ledger
	w.turnLedger = ledger
	ledger.sessionLock = func() *sync.Mutex { return &w.sessionInput.session(hostID).mu }
	var reads atomic.Int32
	w.targetProcessResolver = func(string) (targetProcessIdentity, bool) {
		if reads.Add(1)%2 == 1 {
			return identityFromTable(flipHost, codexHostGroup(turnCompleteHook()...))
		}
		return identityFromTable(flipHost, codexHostGroup())
	}
	w.workers[hostID] = &classifier.Worker{
		ID: hostID, Command: "codex", Cwd: "/repo/mewla", Hidden: true,
		PaneAlive: true, State: classifier.StateDone,
	}

	result, err := w.SubmitBrainHostInput(hostID, payload, "claim-hook", "work-hook", "turn-hook", now)
	if err != nil || result.Outcome != InputAccepted {
		t.Fatalf("result = %+v, %v; want the review accepted while the hook came and went", result, err)
	}
	if reads.Load() < 3 {
		t.Fatalf("identity read %d times; the hook never came and went across the delivery", reads.Load())
	}
	if got := ledger.aborts.Load(); got != 0 {
		t.Fatalf("ledger aborts = %d; an ordinary child refused the delivery", got)
	}
	if len(io.queues) != 1 || len(io.submissions) != 1 {
		t.Fatalf("terminal effects queues=%d submissions=%d, want the review once", len(io.queues), len(io.submissions))
	}
}
