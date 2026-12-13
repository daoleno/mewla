package watcher

import (
	"errors"
	"fmt"
	"github.com/daoleno/mewla/daemon/agysession"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/logonce"
	"github.com/daoleno/mewla/daemon/shellquote"
	"github.com/daoleno/mewla/daemon/workerproc"
)

type processInfo struct {
	pid       int
	ppid      int
	pgid      int
	tpgid     int
	startedAt time.Time
	comm      string
	args      string
	// argsUnread marks a user process whose command line could not be read
	// (Linux shows an empty one while exec is still setting the new program
	// up, macOS ps prints "(comm)", a Windows read can fail while the creator
	// is still writing the new process's parameters). Its arguments are
	// unknown, not empty.
	argsUnread bool
}

// commandLineUnread says whether a command line read as args (with readErr
// from the read, where the platform reports one) stands for one that could
// not be read: an error, nothing, or the "(comm)" / "[comm]" a process table
// prints in its place.
func commandLineUnread(comm, args string, readErr error) bool {
	if readErr != nil {
		return true
	}
	args = strings.TrimSpace(args)
	return args == "" || (comm != "" && (args == "("+comm+")" || args == "["+comm+"]"))
}

// snapshotProcesses returns nil when ps failed: a nil map means the process
// table is unknown, which is not the same as "no processes". Callers must not
// treat a nil map as evidence that a process is gone or that a Worker's
// identity changed.
func snapshotProcesses() map[int]processInfo {
	processes, err := snapshotProcessesErr()
	psFailures.Note("watcher process snapshot (keeping the last known Worker process identities)", err)
	return processes
}

// psFailures logs a failing ps once per distinct failure and again after a
// success, so a broken ps shows up in the log without one line per poll.
var psFailures logonce.Log

// processColdAge is how old a reading of a process outside every pane's tree
// may be before the poll loop reads it again.
const processColdAge = 30 * time.Second

// snapshotProcessesNear is snapshotProcesses for the poll loop: where the
// platform can, it keeps reading the panes' own process trees afresh and
// rereads the rest of the machine's processes only now and then.
func snapshotProcessesNear(roots []int) map[int]processInfo {
	processes, err := snapshotProcessTableNear(roots)
	psFailures.Note("watcher process snapshot (keeping the last known Worker process identities)", err)
	return processes
}

// snapshotProcessesErr is snapshotProcesses with the failing detail kept for
// ownership-probe diagnostics.
func snapshotProcessesErr() (map[int]processInfo, error) {
	return snapshotProcessTable()
}

// snapshotProcessesNearErr is the table a decision about one pane needs: the
// panes' own process trees (and the pane at pid, which an inventory may not
// have reached yet) are read afresh, the rest of the machine is the shared
// reading of the last processColdAge. Reading every process of the machine for
// each such decision was a /proc walk of its own, several a second.
func snapshotProcessesNearErr(roots []int, pid int) (map[int]processInfo, error) {
	return snapshotProcessTableNear(append(append([]int(nil), roots...), pid))
}

// commandStderr returns ": <stderr>" for a failed exec.Cmd.Output, truncated
// for logs.
func commandStderr(err error) string {
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		return ""
	}
	stderr := strings.TrimSpace(string(exitErr.Stderr))
	if stderr == "" {
		return ""
	}
	return ": " + truncateDiagnostic(stderr)
}

func truncateDiagnostic(value string) string {
	const limit = 200
	if len(value) > limit {
		return value[:limit] + "…"
	}
	return value
}

// describeForegroundGroup summarizes why foreground authority was not proven:
// the pane's foreground group and each member's command name and detected
// provider family. Process arguments are never included because they can
// carry credentials.
func describeForegroundGroup(panePID int, processes map[int]processInfo) string {
	pane, ok := processes[panePID]
	if !ok {
		return fmt.Sprintf("pane pid %d is absent from the process snapshot", panePID)
	}
	members := make([]string, 0, 4)
	for _, process := range processes {
		if pane.tpgid <= 0 || process.pgid != pane.tpgid {
			continue
		}
		family := ""
		if detected := workerCommandFromProcess(process); detected != "" {
			family = workerProviderFamily(detected)
			if family == "" {
				family = "unknown-provider"
			}
		}
		members = append(members, fmt.Sprintf("%d(ppid=%d comm=%s provider=%s)",
			process.pid, process.ppid, normalizeCommand(process.comm), family))
		if len(members) == 8 {
			members = append(members, "…")
			break
		}
	}
	sort.Strings(members)
	return fmt.Sprintf("pane pid %d pgid=%d tpgid=%d foreground group [%s]",
		panePID, pane.pgid, pane.tpgid, strings.Join(members, " "))
}

func parseProcessSnapshot(out []byte, location *time.Location) map[int]processInfo {
	if location == nil {
		location = time.Local
	}
	processes := make(map[int]processInfo)
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 10 {
			continue
		}
		pid, err1 := strconv.Atoi(fields[0])
		ppid, err2 := strconv.Atoi(fields[1])
		pgid, err3 := strconv.Atoi(fields[2])
		tpgid, err4 := strconv.Atoi(fields[3])
		startedAt, err5 := time.ParseInLocation(
			"Mon Jan 2 15:04:05 2006",
			strings.Join(fields[4:9], " "),
			location,
		)
		if err1 != nil || err2 != nil || err3 != nil || err4 != nil || err5 != nil {
			continue
		}

		args := ""
		if len(fields) > 10 {
			args = strings.Join(fields[10:], " ")
		}

		processes[pid] = processInfo{
			pid:        pid,
			ppid:       ppid,
			pgid:       pgid,
			tpgid:      tpgid,
			startedAt:  startedAt,
			comm:       fields[9],
			args:       args,
			argsUnread: commandLineUnread(fields[9], args, nil),
		}
	}
	return processes
}

type foregroundTargetAuthority struct {
	command    string
	foreground processInfo
	provider   processInfo
}

// resolveForegroundTargetProcess binds terminal mutation authority to both the
// kernel's foreground process-group leader and one coherent Provider process
// in that leader's same-PGID descendant lineage. Other process groups cannot
// influence the result; conflicting or indeterminate foreground Providers
// fail closed.
func resolveForegroundTargetProcess(panePID int, processes map[int]processInfo) (foregroundTargetAuthority, bool) {
	paneProcess, ok := processes[panePID]
	if !ok || paneProcess.startedAt.IsZero() || paneProcess.tpgid <= 0 {
		return foregroundTargetAuthority{}, false
	}
	foregroundPID := paneProcess.tpgid
	foreground, ok := processes[foregroundPID]
	if !ok ||
		foreground.pid != foregroundPID ||
		foreground.pgid != foregroundPID ||
		foreground.startedAt.IsZero() ||
		!processDescendsFrom(panePID, foregroundPID, processes) {
		return foregroundTargetAuthority{}, false
	}

	providerFamily := ""
	bestScore := -1
	bestCommand := ""
	bestProcess := processInfo{}
	bestTied := false
	resumeCommand := ""
	var providerLineage []processInfo
	for _, process := range processes {
		if process.pgid != foregroundPID {
			continue
		}
		detected := workerCommandFromProcess(process)
		if detected == "" {
			continue
		}
		if process.startedAt.IsZero() || process.argsUnread ||
			!processDescendsFrom(foregroundPID, process.pid, processes) {
			// A provider whose command line is not readable yet (just
			// exec'd) has no provable identity: undecided until it is.
			return foregroundTargetAuthority{}, false
		}
		family := workerProviderFamily(detected)
		if family == "" {
			return foregroundTargetAuthority{}, false
		}
		for _, previous := range providerLineage {
			if !processDescendsFrom(previous.pid, process.pid, processes) &&
				!processDescendsFrom(process.pid, previous.pid, processes) {
				// Live-control Codex launches legitimately place two sibling
				// subtrees in the pane's foreground process group: the headless
				// app-server support process and the interactive --remote TUI
				// client (each half may itself be a node wrapper plus its
				// native descendant, and the app-server half is forked by the
				// pane shell before it execs the TUI). Only that
				// support/client sibling combination is determinate; every
				// other sibling provider combination is indeterminate and
				// fails closed.
				if family != "codex" ||
					isCodexAppServerProcess(previous.args) == isCodexAppServerProcess(process.args) {
					return foregroundTargetAuthority{}, false
				}
			}
		}
		providerLineage = append(providerLineage, process)
		if providerFamily == "" {
			providerFamily = family
		} else if providerFamily != family {
			return foregroundTargetAuthority{}, false
		}
		if resume, _ := commandResumeArg(detected); resume {
			if resumeCommand != "" && resumeCommand != detected {
				return foregroundTargetAuthority{}, false
			}
			resumeCommand = detected
		}
		score := workerProcessScore(process, detected)
		switch {
		case score > bestScore:
			bestScore = score
			bestCommand = detected
			bestProcess = process
			bestTied = false
		case score == bestScore && process.pid != bestProcess.pid:
			bestTied = true
		}
	}
	if providerFamily != "" {
		if bestTied || bestCommand == "" || bestProcess.pid <= 0 {
			return foregroundTargetAuthority{}, false
		}
		if providerFamily == "codex" {
			// A headless Codex app-server support process is never the
			// interactive pane identity: without a provable TUI client the pane
			// is not a sendable agent surface. This also covers the brief launch
			// window in which the native app-server half out-scores the node
			// wrapper TUI before the native TUI descendant exists.
			if isCodexAppServerProcess(bestProcess.args) {
				return foregroundTargetAuthority{}, false
			}
			// The installed Codex CLI is a node launcher whose native binary is
			// the interactive process (node rewrites its comm, e.g. "MainThread").
			// While the best candidate is still the launcher, the pane identity
			// is converging: fail closed so the ready-wait keeps polling instead
			// of freezing on an identity that the mutation-boundary re-proof
			// cannot reproduce once the native descendant exists.
			if normalizeCommand(bestProcess.comm) != "codex" {
				return foregroundTargetAuthority{}, false
			}
		}
		if resumeCommand != "" && workerProviderFamily(bestCommand) == providerFamily {
			bestCommand = resumeCommand
		}
		return foregroundTargetAuthority{
			command:    bestCommand,
			foreground: foreground,
			provider:   bestProcess,
		}, true
	}

	command := normalizeCommand(foreground.comm)
	if command == "" {
		return foregroundTargetAuthority{}, false
	}
	return foregroundTargetAuthority{
		command:    command,
		foreground: foreground,
		provider:   foreground,
	}, true
}

func foregroundTargetProcess(panePID int, processes map[int]processInfo) (string, time.Time, int, bool) {
	authority, ok := resolveForegroundTargetProcess(panePID, processes)
	if !ok {
		return "", time.Time{}, 0, false
	}
	return authority.command, authority.provider.startedAt, authority.provider.pid, true
}

func processDescendsFrom(rootPID, processID int, processes map[int]processInfo) bool {
	if rootPID <= 0 || processID <= 0 {
		return false
	}
	visited := make(map[int]struct{})
	for current := processID; current > 0; {
		if current == rootPID {
			return true
		}
		if _, duplicate := visited[current]; duplicate {
			return false
		}
		visited[current] = struct{}{}
		process, ok := processes[current]
		if !ok || process.ppid == current {
			return false
		}
		current = process.ppid
	}
	return false
}

func detectWorkerProcess(baseCommand string, panePID int, processes map[int]processInfo, fallbackAt time.Time) (string, time.Time, int) {
	command, startedAt, pid, _ := detectWorkerProcessStart(baseCommand, panePID, processes, fallbackAt)
	return command, startedAt, pid
}

// detectWorkerProcessStart is detectWorkerProcess that also says whether the
// returned start is the caller's fallbackAt (the poll's own snapshot time)
// rather than a process start the scan read: that value moves on every poll.
func detectWorkerProcessStart(baseCommand string, panePID int, processes map[int]processInfo, fallbackAt time.Time) (string, time.Time, int, bool) {
	command := normalizeCommand(baseCommand)
	baseStartedAt := time.Time{}
	basePID := 0
	if proc, ok := processes[panePID]; ok {
		baseStartedAt = proc.startedAt
		basePID = proc.pid
	}

	if panePID > 0 && len(processes) > 0 {
		scan := descendantProcesses(panePID, processes)
		if proc, ok := processes[panePID]; ok {
			scan = append([]processInfo{proc}, scan...)
		}
		codexResumeSeen := false
		grokResumeSeen := false
		codexResumeCommand := ""
		grokResumeCommand := ""
		bestScore := -1
		var bestCommand string
		var bestProcess processInfo
		for _, proc := range scan {
			if detected := workerCommandFromProcess(proc); detected != "" {
				if isCodexResumeCommandLine(detected) {
					codexResumeSeen = true
					codexResumeCommand = detected
				}
				if isGrokResumeCommandLine(detected) {
					grokResumeSeen = true
					grokResumeCommand = detected
				}
				score := workerProcessScore(proc, detected)
				if bestScore == -1 || score > bestScore {
					bestScore = score
					bestCommand = detected
					bestProcess = proc
				}
			}
		}
		if bestCommand != "" {
			if bestCommand == "codex" && codexResumeSeen {
				if codexResumeCommand != "" {
					bestCommand = codexResumeCommand
				} else {
					bestCommand = "codex resume"
				}
			}
			if bestCommand == "grok" && grokResumeSeen {
				if grokResumeCommand != "" {
					bestCommand = grokResumeCommand
				} else {
					bestCommand = "grok resume"
				}
			}
			return bestCommand, firstNonZeroTime(bestProcess.startedAt, fallbackAt), bestProcess.pid, bestProcess.startedAt.IsZero()
		}
	}

	if workerCommandName(command) == "agy" && panePID > 0 {
		// The scan above does not know agy, so without this the Worker's start
		// would be each poll's own snapshot time, which moves on every poll.
		scan := descendantProcesses(panePID, processes)
		if proc, ok := processes[panePID]; ok {
			scan = append([]processInfo{proc}, scan...)
		}
		for _, proc := range scan {
			if isAntigravityProcess(proc) && !proc.startedAt.IsZero() {
				return command, proc.startedAt, proc.pid, false
			}
		}
	}
	if isWorkerCommand(command) {
		return command, fallbackAt, basePID, true
	}
	return command, baseStartedAt, basePID, false
}

// Preserve only the explicit transcript identity from the proven provider
// process. Other launch arguments (including settings/credentials) are private.
// claudeBundledToolRun is Claude running its bundled ripgrep: its own
// executable started under the name rg (on Windows, claude.exe with the
// command line `rg --files …`). Such a child comes and goes with every file
// search; it is a tool run, never the agent, and taking it for the agent made
// a new Session's identity change under its first prompt.
func claudeBundledToolRun(args string) bool {
	fields := strings.Fields(strings.TrimSpace(args))
	if len(fields) == 0 {
		return false
	}
	first := strings.ToLower(strings.Trim(fields[0], `"'`))
	if i := strings.LastIndexAny(first, `/\`); i >= 0 {
		first = first[i+1:]
	}
	return strings.TrimSuffix(first, ".exe") == "rg"
}

func claudeProcessCommand(command, args string) string {
	fields := splitLaunchFields(args)
	for i, field := range fields {
		flag, value, hasValue := strings.Cut(field, "=")
		switch flag {
		case "--resume", "-r", "--session-id":
			if !hasValue && i+1 < len(fields) {
				value = fields[i+1]
			}
			if value == "" || strings.HasPrefix(value, "-") {
				continue
			}
			if flag == "-r" {
				flag = "--resume"
			}
			return command + " " + flag + " " + shellquote.Word(value)
		}
	}
	return command
}

func workerCommandFromProcess(proc processInfo) string {
	lowerComm := normalizeCommand(proc.comm)
	lowerArgs := strings.ToLower(proc.args)
	switch lowerComm {
	case "sh", "bash", "dash", "zsh", "fish":
		// A shell command line is launch intent, not proof that the provider
		// process exists. Bind only the actual child (or an exec-replaced pane).
		return ""
	}
	// Mewla's own commands name agents as option values (an agent runs
	// `mewla worker spawn -executor codex`); a mewla process is an agent only
	// as dsh-session.
	if lowerComm == "mewla" && !strings.Contains(lowerArgs, " dsh-session ") && !strings.Contains(lowerArgs, " agy-session ") {
		return ""
	}
	// An Antigravity Session Mewla starts is its own program holding agy.
	if agysession.IsCommand(proc.args) {
		return proc.args
	}

	if lowerComm == "claude" || lowerComm == "claude-code" || lowerComm == "cc" {
		if claudeBundledToolRun(proc.args) {
			return ""
		}
		return claudeProcessCommand(lowerComm, proc.args)
	}
	// Provider identity comes from the executable, not option values. A
	// provider can run --model claude-opus-5-5-high without becoming a Claude
	// process.
	argsExecutable := processArgsExecutableBase(lowerArgs)
	if argsExecutable == "claude" || argsExecutable == "claude-code" || argsExecutable == "cc" {
		return claudeProcessCommand("claude", proc.args)
	}
	// Codex, Grok and OpenCode are named by the program the process runs (its
	// comm, or the script an interpreter runs), never by text further on in its
	// arguments: a hook, search or curl whose argv quotes "codex resume <id>"
	// is not Codex, and taking it for the provider moved a live Host's
	// identity at every turn end (12-13).
	program := processProgramName(lowerArgs)
	if lowerComm == "codex" || program == "codex" {
		if resume, sessionID := commandResumeArg(lowerArgs); resume {
			if sessionID != "" {
				return "codex resume " + sessionID
			}
			return "codex resume"
		}
		return "codex"
	}
	if lowerComm == "grok" || program == "grok" {
		if resume, sessionID := commandResumeArg(lowerArgs); resume {
			if sessionID != "" {
				return "grok --resume " + sessionID
			}
			return "grok resume"
		}
		return "grok"
	}
	// Exact basename only for pi: avoid substring false positives (pip, pixel).
	if lowerComm == "pi" || processArgsExecutableBase(lowerArgs) == "pi" {
		return "pi"
	}
	if strings.Contains(lowerArgs, " dsh-session ") {
		return proc.args
	}
	if lowerComm == "dsh" {
		return "dsh"
	}
	if lowerComm == "opencode" || program == "opencode" {
		// The session it was launched on is its identity: a daemon that
		// restarts finds the Session by it.
		if session := opencodeSessionArg(proc.args); session != "" {
			return "opencode --session " + shellquote.Word(session)
		}
		return "opencode"
	}
	return ""
}

// isAntigravityProcess reports Antigravity's CLI, one Go binary named agy.
// It is not a provider family (workerCommandFromProcess), so it takes no part
// in the foreground proof; detectWorkerProcess only uses it to read its start.
func isAntigravityProcess(proc processInfo) bool {
	return normalizeCommand(proc.comm) == "agy" ||
		processArgsExecutableBase(strings.ToLower(proc.args)) == "agy"
}

// processArgsExecutableBase returns filepath.Base of the first non-shell/env
// field in a process args string. Unlike substring path checks, this rejects
// near-misses such as /bin/pip for provider "pi".
func processArgsExecutableBase(args string) string {
	fields := strings.Fields(strings.TrimSpace(args))
	for _, field := range fields {
		base := normalizeCommand(field)
		switch base {
		case "", "env", "node", "nodejs", "bun", "deno", "python", "python3", "sh", "bash", "dash", "zsh", "fish":
			continue
		default:
			return base
		}
	}
	return ""
}

// processProgramName is the program a process runs, from its args: the base
// name of its executable or, for an interpreter (node, bun, deno, python) or a
// shell, of the script it was started on, past the interpreter's own options
// and their values. An interpreter given inline code (-e, -c, --eval, --print)
// runs no script: the interpreter is the program, and the code is data.
// Arguments after the program are data and never name it.
func processProgramName(lowerArgs string) string {
	interpreter := ""
	optionValue := false
	for _, field := range strings.Fields(strings.TrimSpace(lowerArgs)) {
		field = strings.Trim(field, `"'`)
		if field == "" {
			continue
		}
		if interpreter != "" {
			if optionValue {
				optionValue = false
				continue
			}
			if strings.HasPrefix(field, "-") {
				switch field {
				case "-e", "-c", "-p", "--eval", "--print":
					return interpreter
				case "-r", "--require", "--import", "--loader", "--experimental-loader":
					optionValue = true
				}
				continue
			}
			if strings.Contains(field, "=") {
				continue // env NAME=value
			}
		}
		base := normalizeCommand(field)
		switch base {
		case "env", "node", "nodejs", "bun", "deno", "python", "python3", "sh", "bash", "dash", "zsh", "fish":
			interpreter = base
			continue
		}
		for _, suffix := range []string{".js", ".mjs", ".cjs", ".exe"} {
			base = strings.TrimSuffix(base, suffix)
		}
		return base
	}
	return ""
}

func workerProcessScore(proc processInfo, detected string) int {
	lowerComm := normalizeCommand(proc.comm)
	detectedName := workerCommandName(detected)
	switch {
	case detectedName == "codex" || detectedName == "grok" || detectedName == "pi" || detectedName == "opencode":
		score := 50
		if lowerComm == "codex" || lowerComm == "grok" || lowerComm == "pi" || lowerComm == "opencode" {
			score = 100
		}
		if resume, _ := commandResumeArg(detected); resume {
			score += 10
		}
		// Live-control Codex launches put two codex processes in one pane: the
		// headless app server and the --remote TUI client. The TUI client is the
		// agent identity (pane foreground); the app server must never win the
		// tie or the watcher loses provider identity for the pane.
		if detectedName == "codex" {
			if isCodexAppServerProcess(proc.args) {
				score -= 20
			}
			if isCodexTUIClientProcess(proc.args) {
				score += 20
			}
		}
		return score
	case detectedName == "claude" || detectedName == "claude-code" || detectedName == "cc":
		if lowerComm == detectedName {
			return 100
		}
		return 50
	default:
		return 0
	}
}

// isCodexAppServerProcess reports the headless `codex app-server` half of a
// live-control launch (its argv starts with `codex app-server` or carries
// `--listen`).
func isCodexAppServerProcess(command string) bool {
	fields := strings.Fields(strings.TrimSpace(command))
	if len(fields) >= 2 && normalizeCommand(fields[0]) == "codex" && normalizeCommand(fields[1]) == "app-server" {
		return true
	}
	for _, field := range fields {
		if field == "--listen" || strings.HasPrefix(field, "--listen=") {
			return true
		}
	}
	return false
}

// isCodexTUIClientProcess reports the `--remote` TUI client half of a
// live-control launch.
func isCodexTUIClientProcess(command string) bool {
	for _, field := range strings.Fields(strings.TrimSpace(command)) {
		if field == "--remote" || strings.HasPrefix(field, "--remote=") {
			return true
		}
	}
	return false
}

// refineProcessStartedAt replaces an observed second-granularity process
// start with the platform's sub-second evidence for the same PID when that
// evidence is consistent with the observation. ps lstart truncates to whole
// seconds, so the true start of the same process lies in [observed,
// observed+1s). The guard accepts the wider [observed, observed+2s) as
// fail-safe tolerance for observation scheduling; any value outside it
// (foreign or recycled pid, fake test observation, stale snapshot) keeps the
// observed value. The function never fabricates or widens precision: without
// evidence, or with contradictory evidence, the observed value is returned
// unchanged.
func refineProcessStartedAt(observed time.Time, pid int) time.Time {
	if observed.IsZero() {
		return observed
	}
	precise, ok := workerproc.StartTime(pid)
	if !ok {
		return observed
	}
	if precise.Before(observed) || !precise.Before(observed.Add(2*time.Second)) {
		return observed
	}
	return precise
}

func descendantProcesses(rootPID int, processes map[int]processInfo) []processInfo {
	if rootPID <= 0 || len(processes) == 0 {
		return nil
	}

	children := make(map[int][]processInfo)
	for _, proc := range processes {
		children[proc.ppid] = append(children[proc.ppid], proc)
	}

	// A cycle in the parent ids (a reused pid) must not walk forever.
	visited := map[int]bool{rootPID: true}
	var result []processInfo
	queue := append([]processInfo(nil), children[rootPID]...)
	for len(queue) > 0 {
		proc := queue[0]
		queue = queue[1:]
		if visited[proc.pid] {
			continue
		}
		visited[proc.pid] = true
		result = append(result, proc)
		queue = append(queue, children[proc.pid]...)
	}

	return result
}

// dropReusedParents clears a parent id that names a process started after
// its child. Windows keeps a process's parent id after the parent exits and
// may hand that pid to a later process, even one below the child, so the
// recorded parent is then a stranger and can close a cycle.
func dropReusedParents(processes map[int]processInfo) {
	for pid, proc := range processes {
		parent, ok := processes[proc.ppid]
		if !ok || proc.ppid == pid {
			continue
		}
		if !parent.startedAt.IsZero() && !proc.startedAt.IsZero() && parent.startedAt.After(proc.startedAt) {
			proc.ppid = 0
			processes[pid] = proc
		}
	}
}

// opencodeSessionArg is the value of an OpenCode command line's --session
// (or -s) option.
func opencodeSessionArg(args string) string {
	fields := splitLaunchFields(args)
	for i, field := range fields {
		flag, value, inline := strings.Cut(field, "=")
		if flag != "--session" && flag != "-s" {
			continue
		}
		if !inline && i+1 < len(fields) {
			value = fields[i+1]
		}
		if value != "" && !strings.HasPrefix(value, "-") {
			return value
		}
	}
	return ""
}
