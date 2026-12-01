package classifier

import (
	"github.com/daoleno/mewla/daemon/agysession"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// WorkerState represents the classified state of a Worker's Session.
type WorkerState string

const (
	StateRunning WorkerState = "running"
	StateBlocked WorkerState = "blocked"
	StateDone    WorkerState = "done"
	StateFailed  WorkerState = "failed"
	StateRemoved WorkerState = "removed"
	StateUnknown WorkerState = "unknown"
)

// Worker holds the current state and metadata for a single execution session.
// Relaunch is a Session's agent ended while its Work was open: State is
// "restarting", "waiting" (held for its provider; nothing runs), "restarted"
// or "stopped", and Line says it in a person's
// words ("Restarted after a crash", "Stopped after 3 restarts"): never a
// signal name or exit code, which stay in Brain's event and the log.
type Relaunch struct {
	State string `json:"state"`
	Line  string `json:"line"`
}

type Worker struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Window is the Session's name alone; Name adds the Session id to it.
	// Notifications name the Worker by it.
	Window  string `json:"-"`
	Project string `json:"project,omitempty"`
	Cwd     string `json:"cwd,omitempty"`
	Command string `json:"command,omitempty"`
	// ExecutorID names the executors.toml entry the Worker was launched from.
	// Empty for a Worker Mewla did not launch.
	ExecutorID string `json:"executor_id,omitempty"`
	// Computer names the other computer this Worker runs on for this
	// computer's Brain; LentTo the computer whose Brain owns this Worker that
	// runs here. Both are empty for an ordinary local Worker.
	Computer string `json:"computer,omitempty"`
	LentTo   string `json:"lent_to,omitempty"`
	// ComputerID is Computer's daemon id, so the app opens it there.
	// LentID is the id the owning computer knows a lent Worker by.
	ComputerID string `json:"computer_id,omitempty"`
	LentID     string `json:"lent_id,omitempty"`
	// ComputerQuietSince is when the computer a remote Worker runs on was
	// last heard from, set while it is not connected. The Worker keeps
	// running there; what it does arrives in order when it is back.
	ComputerQuietSince *time.Time `json:"computer_quiet_since,omitempty"`
	// AgentControl is the socket of the agent's own control server, when the
	// launch started one for Mewla. It is never sent to a phone.
	AgentControl string      `json:"-"`
	State        WorkerState `json:"status"`
	Summary      string      `json:"summary"`
	Phase        string      `json:"phase,omitempty"`
	Attention    string      `json:"attention,omitempty"`
	TaskClass    string      `json:"task_class,omitempty"`
	EventKind    string      `json:"event_kind,omitempty"`
	DetailsJSON  string      `json:"details_json,omitempty"`
	// Prompt is the blocking prompt open in the Worker's terminal right now.
	Prompt *Prompt `json:"prompt,omitempty"`
	// PromptUnidentified says why a blocked Worker's dialog has no Prompt (and
	// so no id to answer): the dialog is open, but the screen cannot support an
	// exact identity. It is empty whenever Prompt is set.
	PromptUnidentified string `json:"prompt_unidentified,omitempty"`
	NeedsAttention     bool   `json:"needs_attention,omitempty"`
	// ProgressRefused is why Mewla refused the Worker's last progress report
	// (its words are in ProgressRefusedSummary), until a report is accepted:
	// a Worker whose reports do not land must not look silently fine.
	ProgressRefused        string     `json:"progress_refused,omitempty"`
	ProgressRefusedSummary string     `json:"progress_refused_summary,omitempty"`
	ProgressRefusedAt      *time.Time `json:"progress_refused_at,omitempty"`
	// Relaunch is what happened to the Session's agent after its program
	// ended while its Work was open; nil once the agent shows something newer.
	Relaunch       *Relaunch  `json:"relaunch,omitempty"`
	LastProgressAt *time.Time `json:"last_progress_at,omitempty"`
	// RunningSince is when a Session whose own terminal says it is working
	// (not a delegated Worker's ledger turn) began this run, as the daemon
	// first saw it; absent otherwise.
	RunningSince        *time.Time `json:"running_since,omitempty"`
	ExpectedNextCheckAt *time.Time `json:"expected_next_check_at,omitempty"`
	LeaseSeconds        int        `json:"lease_seconds,omitempty"`
	LastLines           []string   `json:"last_output_lines"`
	StartedAt           time.Time  `json:"started_at,omitempty"`
	UpdatedAt           time.Time  `json:"updated_at"`
	LastSeenAt          time.Time  `json:"last_seen_at,omitempty"`
	ProcessID           int        `json:"process_id,omitempty"`
	Hidden              bool       `json:"hidden,omitempty"`
	Delegated           bool       `json:"delegated,omitempty"`
	PaneAlive           bool       `json:"-"`
}

// blockedPatterns match output that indicates the agent is waiting for user input.
//
// Approval/rejection patterns intentionally require interactive phrasing.
// Static agent mode chrome such as Grok's "always-approve" footer must not match:
// bare "approve|reject" previously false-positive blocked every Grok session in
// YOLO/always-approve mode.
var blockedPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\(Y/n\)\s*$`),
	regexp.MustCompile(`(?i)\(y/N\)\s*$`),
	regexp.MustCompile(`(?i)\?\s*$`),
	regexp.MustCompile(`(?i)Do you want to proceed`),
	regexp.MustCompile(`(?i)Should I continue`),
	// Interactive approval gates only (not "always-approve" mode chrome).
	regexp.MustCompile(`(?i)please\s+approve`),
	regexp.MustCompile(`(?i)approve\s+or\s+reject`),
	regexp.MustCompile(`(?i)\breject\s+(this|the|and)\b`),
	regexp.MustCompile(`(?i)Press enter to continue`),
	regexp.MustCompile(`(?i)Press enter to confirm or esc to cancel`),
	regexp.MustCompile(`(?i)Action Required`),
	regexp.MustCompile(`(?i)Would you like`),
	regexp.MustCompile(`(?i)Is this ok`),
	regexp.MustCompile(`(?i)Shall I`),
	// Antigravity (agy): its sign-in menu, which waits for a person in a browser.
	regexp.MustCompile(`Select login method`),
	// Antigravity's permission dialog (agy 1.5.14): "Requesting permission for:",
	// the action, "Run this command?" and "1. Yes, run command / 2. No, cancel".
	regexp.MustCompile(`^Requesting permission for:?$`),
	regexp.MustCompile(`^Run this command\?$`),
	// Claude Code specific
	regexp.MustCompile(`(?i)Do you want to create`),
	regexp.MustCompile(`(?i)Do you want to run`),
	regexp.MustCompile(`(?i)Do you want to edit`),
	regexp.MustCompile(`(?i)Do you want to delete`),
	regexp.MustCompile(`(?i)Allow .+ to`),
}

var immediateBlockedPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)Press enter to confirm or esc to cancel`),
	regexp.MustCompile(`(?i)Press enter to continue`),
	regexp.MustCompile(`(?i)Action Required`),
}

var readyComposerLineRe = regexp.MustCompile(`^\s*(?:[›❯]\s*|→\s*Add a follow-up.*)$`)

// Grok paints provider-native choice menus only in the live TUI. Canonical
// conversation sources (updates.jsonl / chat_history.jsonl) do not carry the
// ordered options, so Interface must treat the current pane lines as the sole
// live fact. Match structure, not one English billing string.
// Optional ›/> prefix is Grok's selection caret; a plain-text screen has no reverse-video.
// A screen may keep bare glyphs or parenthesize them as (○)/(●)/(O).
var grokChoiceOptionRe = regexp.MustCompile(`(?i)^\s*[›>]?\s*[1-9]\s*(?:[○●◯◉◎]|\([○●◯◉◎Oo\s]*\))\s+\S`)
var grokChoiceFooterRe = regexp.MustCompile(`(?i)(?:↑\s*/\s*↓|↑|↓).{0,24}navigate|(?i)\bnavigate\b.{0,40}\benter\b|(?i)\benter\s*:\s*submit\b|(?i)\benter\s+confirm\b`)

// failedPatterns match output that indicates the agent has encountered an error.
var failedPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)^error:`),
	regexp.MustCompile(`(?i)^fatal:`),
	regexp.MustCompile(`(?i)^panic:`),
	regexp.MustCompile(`(?i)traceback \(most recent call last\)`),
	regexp.MustCompile(`(?i)unhandled exception`),
	regexp.MustCompile(`\bFAILED\b`),
	regexp.MustCompile(`(?i)command not found`),
	regexp.MustCompile(`(?i)permission denied`),
	regexp.MustCompile(`(?i)segmentation fault`),
	// Antigravity (agy) prints this when a turn ends on a model or API error
	// that its own retries did not clear.
	regexp.MustCompile(`^⚠ agent executor error`),
}

var nonFatalDiagnosticStartPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\bwork transcript lookup failed for (codex|claude)\b`),
}

var timestampedLogLineRe = regexp.MustCompile(`^\d{4}/\d{2}/\d{2} \d{2}:\d{2}:\d{2}\b`)

// Classify determines screen-derived state from Session output and liveness.
//
// It never returns Running. Pane liveness and recent output churn only prove the
// session is alive; active-turn Running comes from lifecycle progress leases or
// provider activity adapters via ResolveSessionStatus.
//
//	Session alive?  ──no──→ check last lines ──failed patterns?──→ FAILED
//	                                           └──otherwise──→ DONE
//	        │yes
//	        ▼
//	last N lines match blocked pattern? ──yes──→ BLOCKED
//	        │no
//	        ▼
//	last N lines match failed pattern? ──yes──→ FAILED
//	        │no
//	        ▼
//	UNKNOWN (idle / no durable activity signal)
//
// command is the live pane process command line. Grok radio/footer menus are
// only classified when that command is Grok; the same painted lines under
// Codex/Claude/Cursor/shell must not phantom-block another provider.
func Classify(paneAlive bool, lines []string, command string) (WorkerState, string) {
	if len(lines) == 0 {
		if !paneAlive {
			return StateDone, "Session ended (no output)"
		}
		return StateUnknown, "No output yet"
	}

	if agysession.IsCommand(command) {
		// Mewla's own Antigravity Session program: its screen says exactly
		// what it waits for, and agy's words in it are the conversation.
		_, blocked, summary := agysession.Screen(lines)
		switch {
		case !paneAlive:
			return StateDone, truncate(firstNonEmptyText(summary, "Session ended"), 100)
		case blocked:
			return StateBlocked, truncate(summary, 100)
		case summary != "":
			return StateUnknown, truncate(summary, 100)
		}
		return StateUnknown, "Session idle"
	}

	// Get the last few meaningful lines for pattern matching.
	tail := lastNonEmpty(lines, 10)
	if isAntigravityCommand(command) {
		if paneAlive && antigravityFirstRunScreen(lines) {
			return StateBlocked, "Finish Antigravity's first-run setup in the terminal"
		}
		tail = withoutAntigravityChrome(tail)
	}
	interactiveTail := linesAfterLastReadyComposer(tail)
	if isCodexPane(command, lines) {
		// Codex's composer carries placeholder or draft text, so the bare-caret
		// rule never sees it and scrollback would be scanned for prompts.
		interactiveTail = linesAfterLastCodexComposer(interactiveTail)
	}
	lastLine := ""
	if len(interactiveTail) > 0 {
		lastLine = interactiveTail[len(interactiveTail)-1]
	}

	if !paneAlive {
		// Pane is dead. Check if it failed or completed normally.
		if line := matchingFailedLine(tail); line != "" {
			return StateFailed, truncate(line, 100)
		}
		return StateDone, summarize(tail)
	}

	if isClaudePane(command, lines) && ClaudeModelSwitchConfirm(strings.Join(lines, "\n")) {
		// Claude's /model asking to confirm a switch ("Switch model?") is
		// answered by Mewla's Model sheet, not waited on: never blocked.
		return StateUnknown, "Switching model"
	}
	if line := matchingImmediateBlockedLine(interactiveTail); line != "" {
		return StateBlocked, truncate(line, 100)
	}
	if isGrokCommand(command) {
		if line := matchingGrokChoiceMenu(tail); line != "" {
			return StateBlocked, truncate(line, 100)
		}
	}

	// Pane is alive. Check for blocked state first (highest priority after dead).
	for _, p := range blockedPatterns {
		if p.MatchString(strings.TrimSpace(lastLine)) {
			return StateBlocked, truncate(lastLine, 100)
		}
	}

	// Check for failed patterns in recent output. A Claude Session that shows
	// its ready composer is waiting for the person: what it printed above the
	// composer is the conversation (a command's error it reports, a "permission
	// denied" it quotes), not the Session failing.
	failedScan := tail
	if isClaudePane(command, lines) {
		failedScan = interactiveTail
	}
	if line := matchingFailedLine(failedScan); line != "" {
		return StateFailed, truncate(line, 100)
	}

	// Broader blocked scan (prompt may not be the final line).
	for _, p := range blockedPatterns {
		for _, line := range interactiveTail {
			if p.MatchString(strings.TrimSpace(line)) {
				return StateBlocked, truncate(line, 100)
			}
		}
	}

	if summarize(tail) != "" {
		return StateUnknown, summarize(tail)
	}
	return StateUnknown, "Session idle"
}

func linesAfterLastReadyComposer(lines []string) []string {
	lastComposer := -1
	for index, line := range lines {
		if readyComposerLineRe.MatchString(strings.TrimSpace(line)) {
			lastComposer = index
		}
	}
	if lastComposer < 0 {
		return lines
	}
	return lines[lastComposer+1:]
}

func matchingImmediateBlockedLine(lines []string) string {
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		for _, p := range immediateBlockedPatterns {
			if p.MatchString(trimmed) {
				return trimmed
			}
		}
	}
	return ""
}

func matchingGrokChoiceMenu(lines []string) string {
	optionLine := ""
	footerLine := ""
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if optionLine == "" && grokChoiceOptionRe.MatchString(trimmed) {
			optionLine = trimmed
		}
		if footerLine == "" && grokChoiceFooterRe.MatchString(trimmed) {
			footerLine = trimmed
		}
	}
	if optionLine == "" || footerLine == "" {
		return ""
	}
	return footerLine
}

// antigravityFirstRunScreen is agy's first-run choices after a sign-in (the
// colour scheme, then the terms and data-use choice). Both are the person's to
// answer. Their colour-scheme preview ends in "press Enter to continue", which
// is not the summary of anything.
func antigravityFirstRunScreen(lines []string) bool {
	from := 0
	if len(lines) > 40 {
		from = len(lines) - 40
	}
	for _, line := range lines[from:] {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "Choose your color scheme") || strings.HasPrefix(line, "Terms of Service & Data Use") {
			return true
		}
	}
	return false
}

func isAntigravityCommand(command string) bool {
	return commandBaseName(command) == "agy"
}

var antigravityChromeRe = regexp.MustCompile(`^(?:─{8,}|>|\? for shortcuts\b.*)$`)

// withoutAntigravityChrome drops agy's composer frame (the rules, the empty
// "> " line and the "? for shortcuts" footer), which is on screen whenever agy
// waits and says nothing about what it did last.
func withoutAntigravityChrome(lines []string) []string {
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if !antigravityChromeRe.MatchString(strings.TrimSpace(line)) {
			out = append(out, line)
		}
	}
	return out
}

func isGrokCommand(command string) bool {
	base := commandBaseName(command)
	return base == "grok" || strings.HasPrefix(base, "grok-")
}

func matchingFailedLine(lines []string) string {
	inNonFatalBlock := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if timestampedLogLineRe.MatchString(trimmed) {
			inNonFatalBlock = false
		}
		if startsNonFatalDiagnosticBlock(trimmed) {
			inNonFatalBlock = true
			continue
		}
		if inNonFatalBlock {
			continue
		}
		for _, p := range failedPatterns {
			if p.MatchString(trimmed) {
				return trimmed
			}
		}
	}
	return ""
}

func startsNonFatalDiagnosticBlock(line string) bool {
	for _, p := range nonFatalDiagnosticStartPatterns {
		if p.MatchString(line) {
			return true
		}
	}
	return false
}

func lastNonEmpty(lines []string, n int) []string {
	var result []string
	for i := len(lines) - 1; i >= 0 && len(result) < n; i-- {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed != "" {
			result = append([]string{lines[i]}, result...)
		}
	}
	return result
}

func truncate(s string, maxLen int) string {
	s = strings.TrimSpace(s)
	if maxLen <= 0 {
		return ""
	}
	if len(s) <= maxLen {
		return s
	}
	if maxLen < 3 {
		return strings.Repeat(".", maxLen)
	}
	end := maxLen - 3
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end] + "..."
}

func summarize(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	last := strings.TrimSpace(lines[len(lines)-1])
	return truncate(last, 100)
}

func firstNonEmptyText(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
