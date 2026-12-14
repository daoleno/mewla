package work

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/daoleno/mewla/daemon/codextrust"
	"github.com/daoleno/mewla/daemon/platform"
	"github.com/daoleno/mewla/daemon/shellquote"
)

var delegatedTrustMu sync.Mutex
var errTrustConfigChanged = errors.New("provider config changed while preparing trust")

// PrepareDelegatedWorkspace answers the native folder trust gate for a delegated
// provider before it starts. Approval bypass does not bypass folder trust. Trust
// is limited to the actual cwd (and its canonical spelling), never HOME or every
// ancestor. Manual Sessions do not call this function; the Brain service calls it
// for a Claude Brain host, which is hidden and so not prepared by the watcher.
//
// Codex is told on its own command line and Mewla writes nothing to the user's
// Codex config. A folder the person's Codex config records as untrusted is
// never raised that way: the launch is refused with ErrCodexFolderRefused
// (see codexFolderRefusal).
//
// Claude Code has no per-launch way to say it: its own errors name
// projects[<cwd>].hasTrustDialogAccepted in ~/.claude.json as the way to trust a
// folder without the dialog, so that one key is written (see docs/sessions.md).
func PrepareDelegatedWorkspace(command, cwd string, env map[string]string) (string, error) {
	provider := InferWorkerProvider(command)
	if provider != WorkerProviderCodex && provider != WorkerProviderClaude &&
		provider != WorkerProviderAntigravity {
		return command, nil
	}
	options, ok := inspectLaunchCommandOptions(command)
	if !ok || options.terminated {
		return "", fmt.Errorf("cannot establish delegated workspace for %q", provider)
	}
	if provider == WorkerProviderCodex {
		present, dir := options.optionValue("--cd")
		if short, value := options.optionValue("-C"); short {
			present, dir = true, value
		}
		if present {
			if !filepath.IsAbs(dir) {
				dir = filepath.Join(cwd, dir)
			}
			cwd = dir
		}
	}
	abs, err := filepath.Abs(cwd)
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("resolve delegated cwd: %w", err)
	}
	dirs := []string{abs}
	if real != abs {
		dirs = append(dirs, real)
	}
	if provider == WorkerProviderAntigravity {
		return antigravityWorkspaceCommand(command, dirs)
	}
	// Direct env wrappers are part of the parsed launch contract too.
	launchEnv := make(map[string]string, len(env))
	for key, value := range env {
		launchEnv[key] = value
	}
	fields, _ := shellquote.Fields(command)
	if len(fields) > 0 && filepath.Base(fields[0]) == "env" {
		for _, field := range fields[1:] {
			if !isLaunchEnvAssignment(field) {
				break
			}
			key, value, _ := strings.Cut(field, "=")
			launchEnv[key] = value
		}
	}
	value := func(key string) string {
		if v, ok := launchEnv[key]; ok {
			return v
		}
		return os.Getenv(key)
	}
	if provider == WorkerProviderCodex {
		present, enabled := options.option("", "--dangerously-bypass-hook-trust")
		if present && !enabled {
			return "", fmt.Errorf("delegated Codex requires exact --dangerously-bypass-hook-trust")
		}
		// Startup self-update consumes Enter and exits instead of admitting the
		// brief. Hook trust is a separate invocation-scoped gate from folder trust.
		if !enabled {
			command += " --dangerously-bypass-hook-trust"
		}
		if err := codexFolderRefusal(abs, real, value); err != nil {
			return "", err
		}
		return command + " -c check_for_update_on_startup=false " + codextrust.Flag(dirs...), nil
	}
	home := claudeHome(runtime.GOOS, value)
	if home == "" {
		return "", fmt.Errorf("delegated provider HOME is missing")
	}
	delegatedTrustMu.Lock()
	defer delegatedTrustMu.Unlock()
	path := filepath.Join(home, ".claude.json")
	if root := value("CLAUDE_CONFIG_DIR"); root != "" {
		path = filepath.Join(root, ".claude.json")
	}
	if err := updateTrustFile(path, func(raw []byte) ([]byte, error) {
		config := map[string]json.RawMessage{}
		// A file last saved by Windows PowerShell 5.1 or Notepad may start
		// with a UTF-8 byte order mark, which Claude reads past.
		raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
		if len(bytes.TrimSpace(raw)) != 0 {
			if err := json.Unmarshal(raw, &config); err != nil {
				return nil, err
			}
		}
		if config == nil {
			return nil, fmt.Errorf("Claude config must be an object")
		}
		projects := map[string]json.RawMessage{}
		if p := config["projects"]; p != nil {
			if err := json.Unmarshal(p, &projects); err != nil {
				return nil, err
			}
		}
		if projects == nil {
			projects = map[string]json.RawMessage{}
		}
		changed := false
		for _, dir := range dirs {
			if runtime.GOOS == "windows" {
				// Claude keys its projects by the path with forward slashes there.
				dir = filepath.ToSlash(dir)
			}
			project := map[string]json.RawMessage{}
			if p := projects[dir]; p != nil {
				if err := json.Unmarshal(p, &project); err != nil {
					return nil, err
				}
			}
			if project == nil {
				project = map[string]json.RawMessage{}
			}
			if string(project["hasTrustDialogAccepted"]) == "true" {
				continue
			}
			project["hasTrustDialogAccepted"] = json.RawMessage("true")
			projects[dir], _ = json.Marshal(project)
			changed = true
		}
		if !changed {
			return raw, nil
		}
		config["projects"], _ = json.Marshal(projects)
		return json.MarshalIndent(config, "", "  ")
	}); err != nil {
		return "", err
	}
	return command, nil
}

// claudeHome is the folder Claude Code keeps .claude.json in: Node's
// os.homedir(), which on Windows is USERPROFILE even when HOME is set (Git
// for Windows and OpenSSH set one).
func claudeHome(goos string, value func(string) string) string {
	if goos == "windows" {
		if home := value("USERPROFILE"); home != "" {
			return home
		}
	}
	return value("HOME")
}

// ErrCodexFolderRefused is a delegated Codex launch refused because the
// person's Codex config records its folder as untrusted.
var ErrCodexFolderRefused = errors.New("delegated Codex not started")

// codexFolderRefusal is why a delegated Codex launch must not carry Mewla's
// per-launch "trusted" for its folder: the person's Codex config records that
// folder as untrusted, the way Codex itself applies it. Checked are the
// folder's own spelling and its real path (Codex resolves symlinks), and, when
// the real path has no decision of its own, the git project root Codex falls
// back to (the main working tree for a linked worktree). A decision only the
// launch command carries (Mewla's own override from an earlier prepare, kept
// on a resume or relaunch) never outweighs the file. The config is the one
// Codex reads: CODEX_HOME's config.toml (launch env, an env wrapper on the
// command, then the daemon's), else ~/.codex/config.toml. A config that cannot
// be read or parsed, or a CODEX_HOME Mewla cannot resolve, refuses the launch
// too: Codex will not start on the first two either, and the decision cannot
// be known. Nothing is written and nothing is answered for the person; an
// unrecorded folder or a "trusted" one is not refused.
func codexFolderRefusal(abs, real string, value func(string) string) error {
	config, err := codexConfigPath(value)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrCodexFolderRefused, err)
	}
	levels, err := codextrust.Levels(config)
	if err != nil {
		return fmt.Errorf("%w: cannot read the folder decisions in %s: %v", ErrCodexFolderRefused, config, err)
	}
	refused := func(dir string) error {
		return fmt.Errorf("%w: %s is marked untrusted in %s, and Mewla does not trust a folder the person declined; it can be changed in Codex", ErrCodexFolderRefused, dir, config)
	}
	for _, dir := range []string{abs, real} {
		if codextrust.Refused(levels[dir]) {
			return refused(dir)
		}
	}
	if levels[real] == "" {
		if root := codextrust.ProjectRoot(real); root != "" && codextrust.Refused(levels[root]) {
			return refused(root)
		}
	}
	return nil
}

// codexConfigPath is the config.toml a Codex launch reads, from the launch's
// environment: $CODEX_HOME/config.toml, else the home folder's .codex.
func codexConfigPath(value func(string) string) (string, error) {
	home := strings.TrimSpace(value("CODEX_HOME"))
	if home == "" {
		user := claudeHome(runtime.GOOS, value)
		if user == "" {
			return "", fmt.Errorf("the launch has no home folder to find Codex's config in")
		}
		home = filepath.Join(user, ".codex")
	}
	if strings.Contains(home, "$") || !filepath.IsAbs(home) {
		return "", fmt.Errorf("cannot locate Codex's config from CODEX_HOME %q", home)
	}
	return filepath.Join(home, "config.toml"), nil
}

func updateTrustFile(path string, patch func([]byte) ([]byte, error)) error {
	for attempt := 0; attempt < 3; attempt++ {
		err := updateTrustFileOnce(path, patch)
		if !errors.Is(err, errTrustConfigChanged) {
			return err
		}
	}
	return fmt.Errorf("%w repeatedly", errTrustConfigChanged)
}

func updateTrustFileOnce(path string, patch func([]byte) ([]byte, error)) error {
	// Honor an explicitly symlinked config, preserving the symlink itself.
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	raw, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	out, err := patch(raw)
	if err != nil {
		return fmt.Errorf("prepare delegated trust in %s: %w", path, err)
	}
	if bytes.Equal(raw, out) {
		return nil
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".mewla-trust-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(out); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	current, readErr := os.ReadFile(path)
	if readErr != nil && !os.IsNotExist(readErr) {
		return readErr
	}
	if !bytes.Equal(raw, current) {
		return errTrustConfigChanged
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return platform.SyncOpenDir(dir)
}

// TrustChosenFolder answers Claude's folder trust dialog for a Session the
// person creates in Mewla in a folder they picked: picking it there is their
// consent, and the dialog would otherwise stop the Session where Chat cannot
// see it (it opens on "No, exit", so a message's Enter quits Claude). Only
// a Claude command and an existing folder are prepared, never the home
// folder or a drive root, which Claude asks about on every start anyway.
func TrustChosenFolder(command, dir string) error {
	if InferWorkerProvider(command) != WorkerProviderClaude || strings.TrimSpace(dir) == "" {
		return nil
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if info, err := os.Stat(abs); err != nil || !info.IsDir() {
		return nil
	}
	if filepath.Dir(abs) == abs {
		return nil
	}
	if home, err := os.UserHomeDir(); err == nil {
		if same, _ := sameDir(abs, home); same {
			return nil
		}
	}
	_, err = PrepareDelegatedWorkspace(command, abs, nil)
	return err
}

func sameDir(a, b string) (bool, error) {
	ai, err := os.Stat(a)
	if err != nil {
		return false, err
	}
	bi, err := os.Stat(b)
	if err != nil {
		return false, err
	}
	return os.SameFile(ai, bi), nil
}

// antigravityWorkspaceCommand answers agy's folder-trust dialog for one
// delegated launch. agy has no per-launch trust flag, but --settings takes
// settings.json keys for this session only and never saves them, so the cwd is
// trusted there and nothing is written to the person's settings.json. agy keeps
// only the last --settings, so an inline JSON object of the command's own is
// merged into rather than followed by a second one, and a --settings naming a
// file is left alone (the person's own choice, as for Claude).
//
// The same payload sets the two review gates --dangerously-skip-permissions
// leaves: toolPermission (a person's "strict" would ask before every action)
// and artifactReviewPolicy (a plan waits for review unless told otherwise).
// Keys the command's own JSON sets are kept.
func antigravityWorkspaceCommand(command string, dirs []string) (string, error) {
	fields, ok := shellquote.Fields(command)
	if !ok || len(fields) == 0 {
		return "", fmt.Errorf("cannot establish delegated workspace for agy")
	}
	settings := map[string]any{}
	settingsAt, equalsForm := -1, false
	for index, field := range fields {
		if field == "--" {
			break
		}
		value := ""
		switch {
		case field == "--settings" && index+1 < len(fields):
			value, settingsAt = fields[index+1], index+1
		case strings.HasPrefix(field, "--settings="):
			value, settingsAt, equalsForm = strings.TrimPrefix(field, "--settings="), index, true
		default:
			continue
		}
		if !strings.HasPrefix(strings.TrimSpace(value), "{") {
			return command, nil
		}
		if err := json.Unmarshal([]byte(value), &settings); err != nil {
			return "", fmt.Errorf("agy --settings is not valid JSON: %w", err)
		}
	}
	trusted, _ := settings["trustedWorkspaces"].([]any)
	have := map[string]bool{}
	for _, value := range trusted {
		if text, ok := value.(string); ok {
			have[text] = true
		}
	}
	for _, dir := range dirs {
		if !have[dir] {
			trusted = append(trusted, dir)
		}
	}
	settings["trustedWorkspaces"] = trusted
	if _, ok := settings["toolPermission"]; !ok {
		settings["toolPermission"] = "always-proceed"
	}
	if _, ok := settings["artifactReviewPolicy"]; !ok {
		settings["artifactReviewPolicy"] = "always-proceed"
	}
	encoded, err := json.Marshal(settings)
	if err != nil {
		return "", err
	}
	if settingsAt >= 0 {
		if equalsForm {
			fields[settingsAt] = "--settings=" + string(encoded)
		} else {
			fields[settingsAt] = string(encoded)
		}
		for index := range fields {
			fields[index] = shellquote.Word(fields[index])
		}
		return strings.Join(fields, " "), nil
	}
	return command + " --settings " + shellquote.Word(string(encoded)), nil
}
