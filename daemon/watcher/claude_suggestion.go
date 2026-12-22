package watcher

// claudePromptSuggestionEnv is Claude Code's switch for the next-prompt
// suggestion: after each turn it sends the whole context again to guess what
// the person types next, which Mewla shows nowhere. "false" also drops the
// dimmed `Try "…"` of a new conversation. It outranks the
// promptSuggestionEnabled setting of every settings source; only the "env"
// block of the person's own settings outranks it. `claude -p` never suggests.
const claudePromptSuggestionEnv = "CLAUDE_CODE_ENABLE_PROMPT_SUGGESTION"

// withoutClaudePromptSuggestion returns env with Claude Code's suggestions off.
// It is for every agent Session, not only a command named claude: a configured
// executor may be a wrapper around it, an agent may run claude itself, and no
// other program reads the variable.
func withoutClaudePromptSuggestion(env map[string]string) map[string]string {
	out := cloneEnvironment(env)
	out[claudePromptSuggestionEnv] = "false"
	return out
}
