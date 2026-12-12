package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// agentSignedIn says whether an agent CLI looks signed in, from its own files
// and environment, without running it: known is false for an agent Mewla
// cannot tell. It only guides the first-run row; the agent's own screen,
// which Brain reads when it starts on it, is what counts. Secrets are never
// read: a file's size, a key's presence, a keychain item's existence.
func agentSignedIn(id string) (signedIn, known bool) {
	home, _ := os.UserHomeDir()
	switch id {
	case "claude":
		return claudeSignedIn(home, runtime.GOOS == "darwin" && claudeKeychainItem()), true
	case "codex":
		return codexSignedIn(home), true
	}
	return false, false
}

var claudeKeyEnv = []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN", "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY"}

// claudeSignedIn: a key or a cloud provider in the environment or in
// settings.json's env, an apiKeyHelper, the sign-in Claude Code keeps on
// Linux (.credentials.json) or the account it records beside a macOS
// keychain sign-in (keychain).
func claudeSignedIn(home string, keychain bool) bool {
	for _, key := range claudeKeyEnv {
		if strings.TrimSpace(os.Getenv(key)) != "" {
			return true
		}
	}
	dir := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR"))
	if dir == "" {
		dir = filepath.Join(home, ".claude")
	}
	if settings, err := os.ReadFile(filepath.Join(dir, "settings.json")); err == nil {
		if bytes.Contains(settings, []byte(`"apiKeyHelper"`)) {
			return true
		}
		for _, key := range claudeKeyEnv {
			if bytes.Contains(settings, []byte(`"`+key+`"`)) {
				return true
			}
		}
	}
	if info, err := os.Stat(filepath.Join(dir, ".credentials.json")); err == nil && info.Size() > 2 {
		return true
	}
	return keychain
}

// claudeKeychainItem reports that the login keychain holds Claude Code's
// sign-in (its existence only: no -w, nothing is read out of it).
func claudeKeychainItem() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "/usr/bin/security", "find-generic-password", "-s", "Claude Code-credentials").Run() == nil
}

var codexStore = regexp.MustCompile(`(?m)^\s*(cli_auth_credentials_store\s*=\s*"(keyring|auto)"|model_provider\s*=)`)

// codexSignedIn: an OpenAI key in the environment, auth.json, a keyring store
// this cannot look into, or a model provider of the person's own (its key is
// that provider's).
func codexSignedIn(home string) bool {
	for _, key := range []string{"OPENAI_API_KEY", "CODEX_API_KEY"} {
		if strings.TrimSpace(os.Getenv(key)) != "" {
			return true
		}
	}
	dir := strings.TrimSpace(os.Getenv("CODEX_HOME"))
	if dir == "" {
		dir = filepath.Join(home, ".codex")
	}
	if info, err := os.Stat(filepath.Join(dir, "auth.json")); err == nil && info.Size() > 2 {
		return true
	}
	config, err := os.ReadFile(filepath.Join(dir, "config.toml"))
	return err == nil && codexStore.Match(config)
}
