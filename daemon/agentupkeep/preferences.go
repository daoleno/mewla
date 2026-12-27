package agentupkeep

import (
	"encoding/json"
	"path/filepath"
	"strings"

	"github.com/daoleno/mewla/daemon/agentcopy"
	"github.com/daoleno/mewla/daemon/hostdeps"
)

var managedClaude = []string{
	"/etc/claude-code",
	"/Library/Application Support/ClaudeCode",
	"/Library/Managed Preferences/com.anthropic.claudecode.plist",
}

func claudePreferences(c agentcopy.Copy) (string, *left) {
	unknown := &left{Code: ReasonSettings}
	managed := &left{Code: ReasonManaged}
	disabled := &left{Code: ReasonTurnedOff}
	if !hostdeps.LoginSettingsKnown() {
		return "", unknown
	}
	if configured("CLAUDE_CONFIG_DIR") {
		return "", managed
	}
	for _, dir := range managedClaude {
		if strings.HasSuffix(dir, ".plist") {
			if present(dir) {
				return "", managed
			}
			continue
		}
		if present(filepath.Join(dir, "managed-settings.json")) || present(filepath.Join(dir, "managed-settings.d")) {
			return "", managed
		}
	}
	dir := filepath.Join(homeDir(), ".claude")
	for _, file := range []string{"managed-settings.json", "managed-settings.d", "remote-settings.json"} {
		if present(filepath.Join(dir, file)) {
			return "", managed
		}
	}
	var state struct {
		AutoUpdates   *bool
		InstallMethod string
	}
	if readPreferences(dir+".json", &state) != nil {
		return "", unknown
	}
	if state.AutoUpdates != nil && !*state.AutoUpdates {
		return "", disabled
	}
	if c.Manager == agentcopy.Installer && state.InstallMethod != "" && state.InstallMethod != "native" {
		return "", managed
	}
	settings := struct {
		AutoUpdatesChannel                                                             string
		MinimumVersion, MaximumVersion, RequiredMinimumVersion, RequiredMaximumVersion string
		Env                                                                            map[string]string
	}{}
	if readPreferences(filepath.Join(dir, "settings.json"), &settings) != nil {
		return "", unknown
	}
	for _, name := range []string{"DISABLE_UPDATES", "DISABLE_AUTOUPDATER", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC"} {
		if switchedOff(name) || updateOff(settings.Env[name]) {
			return "", disabled
		}
	}
	if settings.MaximumVersion+settings.MinimumVersion+settings.RequiredMinimumVersion+settings.RequiredMaximumVersion != "" {
		return "", &left{Code: ReasonPinned}
	}
	if c.Manager == agentcopy.Homebrew {
		// The two casks have distinct channels. A package-manager opt-in
		// delegates updates to Claude itself, an explicit opt-out is final.
		const key = "CLAUDE_CODE_PACKAGE_MANAGER_AUTO_UPDATE"
		if configured(key) || settings.Env[key] != "" {
			if switchedOff(key) || updateOff(settings.Env[key]) {
				return "", &left{Code: ReasonSelfUpdating}
			}
			return "", disabled
		}
	}
	switch settings.AutoUpdatesChannel {
	case "", "latest":
		return "latest", nil
	case "stable":
		return "stable", nil
	default:
		return "", managed
	}
}

func agyPreferences() *left {
	if !hostdeps.LoginSettingsKnown() {
		return &left{Code: ReasonSettings}
	}
	if switchedOff("AGY_CLI_DISABLE_AUTO_UPDATE") {
		return &left{Code: ReasonTurnedOff}
	}
	dir := filepath.Join(homeDir(), ".gemini", "antigravity-cli")
	if present(filepath.Join(dir, "managed-settings.json")) {
		return &left{Code: ReasonManaged}
	}
	var settings map[string]json.RawMessage
	if readPreferences(filepath.Join(dir, "settings.json"), &settings) != nil {
		return &left{Code: ReasonSettings}
	}
	for name, value := range settings {
		switch strings.ToLower(name) {
		case "autoupdate", "autoupdates":
			if string(value) == "false" {
				return &left{Code: ReasonTurnedOff}
			}
			if string(value) == "true" {
				continue
			}
		case "disableautoupdate":
			if string(value) == "true" {
				return &left{Code: ReasonTurnedOff}
			}
			if string(value) == "false" {
				continue
			}
		case "pinnedversion", "minimumversion", "maximumversion", "requiredmaximumversion":
			return &left{Code: ReasonPinned}
		default:
			if !strings.Contains(strings.ToLower(name), "update") {
				continue
			}
		}
		return &left{Code: ReasonManaged}
	}
	return nil
}

func claudeSource(c agentcopy.Copy, path string) (source, *left) {
	channel, why := claudePreferences(c)
	if why != nil {
		return nil, why
	}
	return fallbackSource(c, path, "claude", channel)
}

func agySource(c agentcopy.Copy, path string) (source, *left) {
	if why := agyPreferences(); why != nil {
		return nil, why
	}
	return fallbackSource(c, path, "agy", "")
}

func fallbackSource(c agentcopy.Copy, path, name, channel string) (source, *left) {
	switch c.Manager {
	case agentcopy.App:
		return nil, &left{Code: ReasonInApp, App: c.AppName}
	case agentcopy.Homebrew:
		if !c.Formula && (name == "agy" && c.Package == "antigravity-cli" || name == "claude" && (c.Package == "claude-code" || c.Package == "claude-code@latest")) {
			return caskSource(c, path, name)
		}
	case agentcopy.Installer:
		return nativeSource(c, name, channel)
	case agentcopy.NPM, agentcopy.PNPM, agentcopy.Bun:
		// A global Claude update can leave npm's stub in place when the
		// manager blocks postinstall. Never change install-script permissions.
		if name == "claude" && c.Package == "@anthropic-ai/claude-code" {
			return nil, &left{Code: ReasonPackage, Command: "claude doctor"}
		}
	}
	return nil, &left{Code: ReasonOtherTool}
}
