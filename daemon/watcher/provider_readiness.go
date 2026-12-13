package watcher

import (
	"strings"
	"time"
	"unicode"

	"github.com/daoleno/mewla/daemon/agysession"
	"github.com/daoleno/mewla/daemon/lazyre"
)

const piProjectTrustSessionKey = "__mewla_pi_trust_session__"

// claudeFirstRunRepeat is how long a first-run screen that was answered may
// stay before it is answered again: the screen is still drawn for a moment
// after its Enter.
const claudeFirstRunRepeat = 3 * time.Second

// claudeFirstRunScreen names which of the two screens a Claude Code that never
// ran on this computer shows before anything else is on screen, "" for any
// other. Neither decides anything: the theme picker (Enter keeps the
// highlighted theme; /theme changes it later) and the security note ("Press
// Enter to continue"). A Brain or a Worker on a new person's Claude waited
// there unseen (Windows 11, Claude 2.1.325). The login choice that may follow
// is not one of them: it stays the person's.
func claudeFirstRunScreen(command, content string) string {
	if !isClaudeCommand(command) {
		return ""
	}
	tail := lastNonEmptyLines(content, 24)
	has := func(prefix string) bool {
		for _, line := range tail {
			if strings.HasPrefix(line, prefix) {
				return true
			}
		}
		return false
	}
	if has("Choose the text style that looks best with your terminal") && has("To change this later, run /theme") {
		return "theme"
	}
	if has("Security notes:") && len(tail) > 0 && strings.HasPrefix(tail[0], "Press Enter to continue") {
		return "security"
	}
	return ""
}

// claudeFirstRun answers each first-run screen once, again only when it is
// still there claudeFirstRunRepeat later.
type claudeFirstRun map[string]time.Time

func (answered claudeFirstRun) due(screen string, now time.Time) bool {
	if screen == "" {
		return false
	}
	at, ok := answered[screen]
	return !ok || now.Sub(at) >= claudeFirstRunRepeat
}

// lastNonEmptyLines is the screen's last n non-blank lines, trimmed, last
// first.
func lastNonEmptyLines(content string, n int) []string {
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	var tail []string
	for i := len(lines) - 1; i >= 0 && len(tail) < n; i-- {
		if line := strings.TrimSpace(lines[i]); line != "" {
			tail = append(tail, line)
		}
	}
	return tail
}

// advanceStartupTrustPromptOnce answers a startup trust picker that Mewla's own
// launch of a Worker could not answer on its command line: Pi's (session-only).
// Codex's is not here. Delegated Codex launches carry their folder
// trust and show no screen, and a person's own Codex session is theirs to
// answer, not Mewla's.
func advanceStartupTrustPromptOnce(
	alreadyAdvanced bool,
	command string,
	content string,
	guard func() error,
	sendKey func(string) error,
) (bool, bool, bool) {
	if alreadyAdvanced {
		return true, false, true
	}
	key := ""
	switch {
	case isPiProjectTrustPrompt(command, content):
		key = piProjectTrustSessionKey
	default:
		return false, false, true
	}
	if guard != nil && guard() != nil {
		return false, false, false
	}
	if sendKey == nil || sendKey(key) != nil {
		return false, false, false
	}
	return true, true, true
}

// isPiProjectTrustPrompt recognizes Pi's startup project trust picker. The
// full option set and action footer are required so arbitrary pane text or a
// stale transcript cannot cause an input key sequence to be sent. A later Pi
// header/chrome means the picker has already been consumed and must not be
// revisited from scrollback.
func isPiProjectTrustPrompt(command, content string) bool {
	if !isPiCommand(command) {
		return false
	}
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	titleMatches := piProjectTrustTitleRe.FindAllStringIndex(normalized, -1)
	if len(titleMatches) == 0 {
		return false
	}
	start := titleMatches[len(titleMatches)-1][0]
	current := normalized[start:]
	lower := strings.ToLower(current)
	for _, required := range []string{
		"this allows pi to load .pi settings and resources",
		"trust parent folder (",
		"trust (this session only)",
		"do not trust (this session only)",
		"navigate  enter select",
		"escape/ctrl+c cancel",
	} {
		if !strings.Contains(lower, required) {
			return false
		}
	}
	return !piVersionRe.MatchString(current) && !piChromeRe.MatchString(current)
}

func isWorkerInputReady(command, content string) bool {
	if workerCommandName(command) == "dsh" {
		return strings.Contains(content, "DSH ready.")
	}
	if agysession.IsCommand(command) {
		ready, _, _ := agysession.Screen(strings.Split(content, "\n"))
		return ready
	}
	if !needsInputReadinessWait(command, content) {
		return true
	}
	explicitCodex := isCodexCommand(command)
	if explicitCodex {
		return isCodexStartupReady(content)
	}
	if isClaudeCommand(command) {
		return isClaudeInputReady(content)
	}
	if isGrokCommand(command) || looksLikeGrokPane(content) {
		return isGrokInputReady(content)
	}
	if isPiCommand(command) {
		return isPiInputReady(content)
	}
	if isOpenCodeCommand(command) || looksLikeOpenCodePane(content) {
		return isOpenCodeInputReady(content)
	}
	if isAntigravityCommand(command) {
		return isAntigravityInputReady(content)
	}
	return strings.TrimSpace(content) != ""
}

// zshNewUserQuitKey is the zsh-newuser-install answer that quits and changes
// nothing; it never writes ~/.zshrc, and the prompt returns on the next launch.
const zshNewUserQuitKey = "q"

var zshNewUserQuitRe = lazyre.New(`\(q\)\s+Quit and do nothing`)

// isZshNewUserPrompt reports whether the pane is zsh's first-run wizard, which
// a login shell without any zsh startup file shows and then waits on, so the
// launch command behind it never runs.
func isZshNewUserPrompt(content string) bool {
	return strings.Contains(content, "zsh-newuser-install") && zshNewUserQuitRe.MatchString(content)
}

// ohMyZshUpdateQuestion is the question Oh My Zsh's update check asks in an
// interactive shell once its update interval (13 days by default) has passed
// and its remote has new commits. It holds `zsh -i -l -c <agent>` until a key
// is read, so the agent never starts: a Claude Worker on a Mac waited there
// until its 45 s handoff ran out, twice, 12-12.
const ohMyZshUpdateQuestion = "[oh-my-zsh] Would you like to update? [Y/n]"

// ohMyZshUpdateSkipKey answers that question with a key that is neither yes
// (y, Y, Enter: run the update) nor no (n, N: postpone it, written to the
// person's update stamp): Oh My Zsh prints its "update manually" reminder and
// changes nothing, so the person is asked again in their own next shell.
const ohMyZshUpdateSkipKey = "q"

// isOhMyZshUpdatePrompt reports whether the pane's last line is that
// question, still unanswered. The reminder Oh My Zsh prints instead in
// reminder mode ("It's time to update!") waits for nobody and is not it.
func isOhMyZshUpdatePrompt(content string) bool {
	tail := lastNonEmptyLines(content, 1)
	return len(tail) == 1 && tail[0] == ohMyZshUpdateQuestion
}

// launchShellPrompt names a question a login shell's own startup files ask
// before the launch command runs, and the key that answers it changing
// nothing; "" for any other screen.
func launchShellPrompt(content string) (name, key string) {
	switch {
	case isZshNewUserPrompt(content):
		return "zsh-newuser-install", zshNewUserQuitKey
	case isOhMyZshUpdatePrompt(content):
		return "oh-my-zsh update", ohMyZshUpdateSkipKey
	}
	return "", ""
}

func isCodexStartupReady(content string) bool {
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	if len(lines) > 80 {
		normalized = strings.Join(lines[len(lines)-80:], "\n")
	}
	lower := strings.ToLower(normalized)
	lastHeader := strings.LastIndex(lower, "openai codex")
	if lastHeader < 0 {
		lastHeader = strings.LastIndex(lower, ">_ codex")
	}
	lastFooter := -1
	if match := codexFooterReadyRe.FindAllStringIndex(normalized, -1); len(match) > 0 {
		lastFooter = match[len(match)-1][0]
	}
	composerIndexes := codexComposerReadyRe.FindAllStringIndex(normalized, -1)
	if len(composerIndexes) == 0 {
		return false
	}
	lastComposer := composerIndexes[len(composerIndexes)-1][0]
	// A picker is never the composer, under a banner or not: its selected
	// option ("› 1. Trust and continue" over "2. …"), or a row of Codex's
	// folder gates (the "Folder access" heading, the "enter continue · esc
	// back" footer) drawn after the banner, as a picker drawn below a stale
	// banner and footer, or only partly drawn, is.
	if codexPickerAt(normalized[lastComposer:]) {
		return false
	}
	// Without the banner, the composer must sit on Codex's own footer: the
	// rows under it are only Codex's status and hint rows. Codex 0.172 no
	// longer prints "% context left" there, so the footer regex alone missed
	// every Codex whose banner had scrolled away.
	if lastHeader < 0 && lastFooter < 0 && !codexFooterFollows(normalized[lastComposer:]) {
		return false
	}
	epoch := lastHeader
	if epoch < 0 {
		epoch = lastComposer
		if lastFooter >= 0 && lastFooter < epoch {
			epoch = lastFooter
		}
	}
	lower = strings.ToLower(normalized)
	if gate := codexGateRowRe.FindAllStringIndex(normalized, -1); len(gate) > 0 && gate[len(gate)-1][0] >= epoch {
		return false
	}
	for _, blocked := range []string{
		"update available",
		"update now",
		"skip until next version",
		"select a model",
		"choose a model",
		"loading model",
		"starting codex",
		"trust this folder",
		"do you trust the contents",
		"press enter to continue",
	} {
		if blockedAt := strings.LastIndex(lower, blocked); blockedAt >= epoch {
			return false
		}
	}
	return lastComposer >= lastHeader
}

// codexFooterRowsMax bounds the rows Codex draws under its composer: the
// status row (model, effort, folder, thread) and the hint row, with room for a
// notice.
const codexFooterRowsMax = 4

// codexFooterRowRe is one row of Codex's footer under the composer. Every
// footer row Codex draws is a list of items joined by " · " ("gpt-5.6-sol
// xhigh · 87% left · ~/repo", "GPT-6.2 Astra · GPT default · ~/repo · title",
// "← for agents · ? for shortcuts  ⚠ 1 warning · f2 to view"), or the lone
// "? for shortcuts" hint. A picker's options ("2. Skip"), a draft's further
// lines or tool output are not.
var codexFooterRowRe = lazyre.New(`(?i)\s·\s|\?\s+for\s+shortcuts|\bcontext\s+left\b`)

// codexGateRowRe is a whole row of Codex 0.172's folder gates ("Trust this
// folder?", "Open restricted"): the heading, or the footer of its pickers.
var codexGateRowRe = lazyre.New(`(?im)^[\t \x{00A0}]*(?:folder access|enter continue\s*·\s*esc back)[\t \x{00A0}]*$`)

// codexPickerShown reports that a screen shows one of Codex's pickers: its
// last "›" row is a picker's selected option, or a folder gate row is drawn
// below it (a gate over a stale composer), or there is no "›" row and a gate
// row is on the screen.
func codexPickerShown(screen string) bool {
	normalized := strings.ReplaceAll(screen, "\r\n", "\n")
	last := -1
	if rows := codexComposerReadyRe.FindAllStringIndex(normalized, -1); len(rows) > 0 {
		last = rows[len(rows)-1][0]
		if codexPickerAt(normalized[last:]) {
			return true
		}
	}
	gate := codexGateRowRe.FindAllStringIndex(normalized, -1)
	return len(gate) > 0 && gate[len(gate)-1][0] > last
}

// codexPickerAt reports that the "›" row at the start of fromComposer is a
// picker's selected option: a numbered row with another numbered row among
// the next rows. A draft that starts "1. " has no such second row.
func codexPickerAt(fromComposer string) bool {
	lines := strings.Split(fromComposer, "\n")
	if !codexPickerOptionRe.MatchString(strings.TrimSpace(lines[0])) {
		return false
	}
	seen := 0
	for _, line := range lines[1:] {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if codexPickerOptionRe.MatchString(line) {
			return true
		}
		if seen++; seen >= 3 {
			break
		}
	}
	return false
}

// codexPickerOptionRe is a numbered option of one of Codex's pickers (trust,
// update, model): the selected one carries the composer's "›".
var codexPickerOptionRe = lazyre.New(`^(?:›\s*)?\d+\.\s`)

// codexFooterFollows reports that the composer line at the start of fromComposer
// is followed only by Codex's own footer rows, and at least one of them. A
// picker's selected option is not a composer, whatever is drawn under it.
func codexFooterFollows(fromComposer string) bool {
	lines := strings.Split(fromComposer, "\n")
	if codexPickerOptionRe.MatchString(strings.TrimSpace(lines[0])) {
		return false
	}
	rows := 0
	for _, line := range lines[1:] {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		rows++
		if rows > codexFooterRowsMax || codexPickerOptionRe.MatchString(line) || !codexFooterRowRe.MatchString(line) {
			return false
		}
	}
	return rows > 0
}

func isGrokInputReady(content string) bool {
	current := latestGrokPaneContent(content)
	if strings.TrimSpace(current) == "" {
		return false
	}
	return grokChromeReadyRe.MatchString(current) && grokPromptReadyRe.MatchString(current)
}

func looksLikeGrokPane(content string) bool {
	lower := strings.ToLower(content)
	return strings.Contains(lower, "grok") &&
		(strings.Contains(lower, "always-approve") ||
			strings.Contains(lower, "xai") ||
			strings.Contains(lower, "enter:send") ||
			strings.Contains(lower, "shift+tab:mode") ||
			grokChromeReadyRe.MatchString(content))
}

func latestGrokPaneContent(content string) string {
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	lower := strings.ToLower(normalized)
	if idx := strings.LastIndex(lower, "grok"); idx >= 0 {
		// Prefer the latest chrome block; keep preceding context so the composer
		// prompt above the Grok footer is still visible for readiness checks.
		start := idx - 400
		if start < 0 {
			start = 0
		}
		return normalized[start:]
	}
	lines := strings.Split(normalized, "\n")
	if len(lines) > 60 {
		return strings.Join(lines[len(lines)-60:], "\n")
	}
	return normalized
}

// HoldsFirstMessage reports whether a Session started with command can be
// handed a first message: its agent UI has a known input prompt to wait for.
// A shell (or an unknown program) has none, so text sent at start would run
// as a command line instead of reaching an agent.
func HoldsFirstMessage(command string) bool {
	return needsInputReadinessWait(command, "")
}

func needsInputReadinessWait(command, content string) bool {
	if workerCommandName(command) == "dsh" || agysession.IsCommand(command) {
		return true
	}
	lowerContent := strings.ToLower(content)
	return isCodexCommand(command) ||
		isClaudeCommand(command) ||
		isGrokCommand(command) ||
		isPiCommand(command) ||
		isOpenCodeCommand(command) ||
		isAntigravityCommand(command) ||
		strings.Contains(lowerContent, "openai codex") ||
		looksLikeGrokPane(content) ||
		looksLikeOpenCodePane(content)
}

func isPiInputReady(content string) bool {
	if strings.TrimSpace(content) == "" {
		return false
	}
	if !piVersionRe.MatchString(content) && !piChromeRe.MatchString(content) {
		return false
	}
	if !piFooterRe.MatchString(content) {
		return false
	}
	// Evaluate overlays only in the latest Pi UI epoch. Older transcript and
	// startup scrollback may contain these words after the provider is idle.
	if headers := piVersionRe.FindAllStringIndex(content, -1); len(headers) > 0 {
		current := content[headers[len(headers)-1][0]:]
		if piBlockedOverlayRe.MatchString(current) {
			return false
		}
	}
	borders := piEditorBorderRe.FindAllStringIndex(content, -1)
	if len(borders) < 2 {
		return false
	}
	// Empty editor: two horizontal rules with only blank/whitespace between them.
	between := content[borders[len(borders)-2][1]:borders[len(borders)-1][0]]
	if strings.TrimSpace(between) != "" {
		return false
	}
	return true
}

func isOpenCodeInputReady(content string) bool {
	if strings.TrimSpace(content) == "" {
		return false
	}
	if openCodeBlockedOverlayRe.MatchString(content) {
		return false
	}
	return (openCodeComposerPlaceholderRe.MatchString(content) || openCodeComposerEmpty(content)) &&
		openCodeAgentLineRe.MatchString(content) &&
		(openCodeVersionFooterRe.MatchString(content) || openCodeIdleFooterRe.MatchString(content))
}

// openCodeComposerEmpty reports OpenCode 2's composer box with no draft. The
// "Ask anything…" placeholder appears only in an empty session; a session
// opened with --session shows blank "┃" rows above the agent line instead.
func openCodeComposerEmpty(content string) bool {
	lines := strings.Split(content, "\n")
	for index := len(lines) - 1; index >= 0; index-- {
		line := strings.TrimSpace(lines[index])
		if !strings.HasPrefix(line, "┃") || !openCodeAgentLineRe.MatchString(line) {
			continue
		}
		blank := 0
		for above := index - 1; above >= 0; above-- {
			row := strings.TrimSpace(lines[above])
			if !strings.HasPrefix(row, "┃") {
				break
			}
			if strings.TrimSpace(strings.TrimPrefix(row, "┃")) != "" {
				return false
			}
			blank++
		}
		return blank > 0
	}
	return false
}

func looksLikeOpenCodePane(content string) bool {
	lower := strings.ToLower(content)
	return openCodeComposerPlaceholderRe.MatchString(content) ||
		(strings.Contains(lower, "tab agents") && strings.Contains(lower, "ctrl+p commands"))
}

func isClaudeInputReady(content string) bool {
	if strings.TrimSpace(content) == "" {
		return false
	}
	// Ready evidence is the pair of an empty composer line and the
	// permission/mode footer below it. Composer: prompt glyph with only
	// spaces/tabs/NBSP (plus the fixed suggestion placeholder). Footer: mode
	// indication (auto mode, bypass permissions or manual mode).
	//
	// The "Claude Code vX.Y.Z" banner is not required: `claude --resume`
	// replays the transcript, which scrolls the banner out of the pane while
	// the TUI is fully usable (captured live 2026-10-24 on a resumed 432 MB
	// transcript: transcript, empty composer and auto-mode footer, no header).
	composers := claudeComposerRe.FindAllStringIndex(content, -1)
	footers := claudeModeFooterRe.FindAllStringIndex(content, -1)
	if len(composers) == 0 || len(footers) == 0 {
		return false
	}
	composer := composers[len(composers)-1]
	if footers[len(footers)-1][0] < composer[1] {
		return false
	}
	// Evaluate overlays in the current UI epoch. Claude keeps startup text in
	// scrollback after the TUI becomes usable; treating words such as
	// "loading" from that old epoch as live state causes a ready Worker to
	// time out and the shared handoff to report input-not-ready. A header, when
	// the pane still shows one, bounds the epoch earlier; otherwise the last
	// composer is the anchor.
	start := composer[0]
	if headers := claudeHeaderRe.FindAllStringIndex(content, -1); len(headers) > 0 {
		start = max(headers[len(headers)-1][0], composer[0]-96)
	}
	return !claudeBlockedOverlayRe.MatchString(content[start:])
}

// submitDelay is how long a paste is given before Enter. For an agent with a
// pasteShown signal it is only the longest wait for that signal.
func submitDelay(command string) time.Duration {
	if isCodexCommand(command) {
		// Codex takes an Enter that reaches it together with a paste as part
		// of the paste: the message is held, nothing shows, and it leaves only
		// with the next key (measured on Codex 0.172: pastes of 1-1.5 KB with
		// Enter at once, every time). Codex draws a taken paste within a few
		// milliseconds, so this is only the cap on waiting for that.
		return 2 * time.Second
	}
	if isGrokCommand(command) {
		// Large spawn briefs need a settle window before Enter or Grok keeps the draft unsent.
		return 300 * time.Millisecond
	}
	if isClaudeCommand(command) {
		// Claude needs settle time for initial brief to be fully pasted before submit.
		return 250 * time.Millisecond
	}
	return 120 * time.Millisecond
}

func inputReadyTimeout(command string) time.Duration {
	if isCodexCommand(command) {
		return codexInputStartupStallTimeout
	}
	if isClaudeCommand(command) {
		return claudeInputReadyTimeout
	}
	if isGrokCommand(command) {
		return grokInputReadyTimeout
	}
	if isPiCommand(command) {
		return piInputReadyTimeout
	}
	if isOpenCodeCommand(command) {
		return openCodeInputReadyTimeout
	}
	return initialInputReadyTimeout
}

// pasteShownFunc reports, from the visible screen, that an agent has taken a
// paste: the paste is drawn in its composer, so an Enter now is a key of its
// own. typed is what was typed before the paste.
type pasteShownFunc func(screen, typed, payload string) bool

// pasteShown is the agent's signal that a paste was taken, nil for an agent
// that shows none (Enter then waits submitDelay).
func pasteShown(command string) pasteShownFunc {
	if isCodexCommand(command) {
		return codexPasteShown
	}
	return nil
}

// codexPasteTail is how many non-space characters of the paste's end must
// show at the end of Codex's composer.
const codexPasteTail = 24

// codexPasteShown: Codex's composer, from its "›" row down to the first blank
// row, shows the paste. Codex draws a paste over 1000 characters as
// "[Pasted Content N chars]" and a shorter one as its text with the cursor
// after it, so a composer taller than the screen still ends with the paste's
// last characters. Spaces are left out of the comparison: Codex wraps rows.
func codexPasteShown(screen, typed, payload string) bool {
	lines := strings.Split(screen, "\n")
	start := -1
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.HasPrefix(strings.TrimSpace(lines[i]), "›") {
			start = i
			break
		}
	}
	if start < 0 {
		return false
	}
	var composer strings.Builder
	for _, line := range lines[start:] {
		if strings.TrimSpace(line) == "" {
			break
		}
		composer.WriteString(line)
	}
	got := strings.TrimPrefix(withoutSpace(composer.String()), "›")
	got, ok := strings.CutPrefix(got, withoutSpace(typed))
	if !ok {
		return false
	}
	if strings.HasPrefix(got, "[PastedContent") && strings.HasSuffix(got, "chars]") {
		return true
	}
	tail := []rune(withoutSpace(payload))
	if len(tail) == 0 {
		return false
	}
	tail = tail[max(0, len(tail)-codexPasteTail):]
	return strings.HasSuffix(got, string(tail))
}

func withoutSpace(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
}
