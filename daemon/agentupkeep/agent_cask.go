package agentupkeep

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/daoleno/mewla/daemon/agentcopy"
)

// Homebrew ships Claude as a single binary and agy as a command wrapper
// that explicitly disables the native updater. Never run agy update there.
// claude update delegates to brew, but does not let us constrain its flags.
type agentCask struct {
	root, cask, path, launcher               string
	name, installed, wanted, checksum, tried string
}

func caskSource(c agentcopy.Copy, path, name string) (source, *left) {
	s := &agentCask{root: c.Root, cask: c.Package, path: path, launcher: c.Launcher, name: name}
	manual := &left{Code: ReasonManual, Command: s.Command()}
	if c.Launcher != filepath.Join(c.Root, "bin", name) || c.Launcher != c.Program {
		return nil, manual
	}
	if configured("HOMEBREW_NO_AUTO_UPDATE") || configured("HOMEBREW_NO_INSTALL_FROM_API") || configured("HOMEBREW_CASK_OPTS") {
		return nil, &left{Code: ReasonManaged, Command: s.Command()}
	}
	dir := filepath.Join(c.Root, "Caskroom", c.Package)
	var receipt caskReceipt
	if readPreferences(filepath.Join(dir, ".metadata", "INSTALL_RECEIPT.json"), &receipt) != nil || receipt.Source.Tap != "homebrew/cask" || !receipt.Requested || receipt.Flight {
		return nil, manual
	}
	s.installed = receipt.Source.Version
	if !s.validRelease(s.installed) || c.Real != (caskChange{}).target(c, s.installed) {
		return nil, manual
	}
	if !writable(dir) || !writable(filepath.Dir(c.Launcher)) || !writable(filepath.Join(c.Root, "var")) {
		return nil, &left{Code: ReasonNotWritable}
	}
	return s, nil
}

func (s *agentCask) Tidy()           {}
func (s *agentCask) Command() string { return "brew upgrade --cask " + s.cask }

func (s *agentCask) validRelease(v string) bool {
	if s.name != "agy" {
		return stable(v)
	}
	version, build, ok := strings.Cut(v, ",")
	return ok && stable(version) && build != "" && strings.Trim(build, "0123456789") == ""
}

func (s *agentCask) version(v string) string {
	if s.name == "agy" {
		v, _, _ = strings.Cut(v, ",")
	}
	return v
}

func (s *agentCask) brew(ctx context.Context, args ...string) (string, error) {
	env := append(personEnv(s.path, filepath.Join(s.root, "bin")), "NONINTERACTIVE=1", "HOMEBREW_NO_ENV_HINTS=1", "HOMEBREW_NO_INSTALL_CLEANUP=1", "HOMEBREW_NO_AUTO_UPDATE=1", "HOMEBREW_NO_INSTALLED_DEPENDENTS_CHECK=1", "HOMEBREW_NO_ANALYTICS=1")
	return tool(ctx, installTimeout, env, filepath.Join(s.root, "bin", "brew"), args...)
}

type caskInfo struct {
	Token, Tap, Version, Installed, SHA256 string
	Pinned                                 *bool
	Disabled, Deprecated                   bool
	DependsOn                              map[string]json.RawMessage `json:"depends_on"`
	Artifacts                              []map[string]json.RawMessage
}

// accept only the known, independent, single-command casks. A new script,
// dependency or install destination needs a fresh look.
func (s *agentCask) accepts(info caskInfo) bool {
	if info.Token != s.cask || info.Tap != "homebrew/cask" || info.Installed != s.installed || info.Pinned == nil || info.Disabled || info.Deprecated || len(info.SHA256) != 64 || !s.validRelease(info.Version) {
		return false
	}
	for key := range info.DependsOn {
		if key != "macos" && key != "arch" {
			return false
		}
	}
	commands := 0
	for _, artifact := range info.Artifacts {
		if len(artifact) == 1 && artifact["zap"] != nil {
			continue
		}
		if script := artifact["generate_completions_from_executable"]; s.name == "codex" && len(artifact) == 1 && script != nil {
			var args []json.RawMessage
			if json.Unmarshal(script, &args) != nil || len(args) != 3 || string(args[0]) != `"bin/codex"` || string(args[1]) != `"completion"` {
				return false
			}
			continue
		}
		var target string
		if len(artifact) != 2 || json.Unmarshal(artifact["target"], &target) != nil || target != s.launcher {
			return false
		}
		if s.name == "agy" {
			var parts []json.RawMessage
			var wrapper struct {
				Executable string
				Env        map[string]string
			}
			if json.Unmarshal(artifact["command_wrapper"], &parts) != nil || len(parts) != 2 || string(parts[0]) != `"agy"` || json.Unmarshal(parts[1], &wrapper) != nil ||
				wrapper.Executable != filepath.Join(s.root, "Caskroom", s.cask, info.Version, "antigravity") || wrapper.Env["AGY_CLI_DISABLE_AUTO_UPDATE"] != "true" {
				return false
			}
		} else {
			want := "claude"
			if s.name == "codex" {
				want = "bin/codex"
			}
			var binary []string
			if json.Unmarshal(artifact["binary"], &binary) != nil || len(binary) != 1 || binary[0] != want {
				return false
			}
		}
		commands++
	}
	return commands == 1
}

// Latest asks the same brew that will perform the upgrade, including its
// installed version and pin. A changed recipe must not be installed unseen.
func (s *agentCask) Latest(ctx context.Context) (string, error) {
	out, err := s.brew(ctx, "info", "--cask", "--json=v2", s.cask)
	if err != nil {
		return "", err
	}
	var info struct{ Casks []caskInfo }
	if json.Unmarshal([]byte(out), &info) != nil || len(info.Casks) != 1 {
		return "", errCaskChanged
	}
	c := info.Casks[0]
	if !s.accepts(c) {
		return "", errCaskChanged
	}
	if *c.Pinned {
		return s.version(c.Version), errCaskPinned
	}
	if s.wanted != "" && (c.Version != s.wanted || c.SHA256 != s.checksum) {
		return "", errCaskChanged
	}
	s.wanted, s.checksum = c.Version, c.SHA256
	return s.version(c.Version), nil
}

var errCaskPinned = errors.New("Homebrew has pinned this cask")
var errCaskChanged = errors.New("Homebrew's cask does not match this install")

func (s *agentCask) Stage(ctx context.Context, dir, version string) (string, error) {
	if _, err := s.brew(ctx, "fetch", "--cask", s.cask); err != nil {
		return "", err
	}
	cache, err := s.brew(ctx, "--cache", "--cask", s.cask)
	if err != nil {
		return "", err
	}
	payload := filepath.Join(dir, "download")
	if err := copyFile(strings.TrimSpace(cache), payload, 0700); err != nil {
		return "", err
	}
	file, err := os.Open(payload)
	if err != nil {
		return "", err
	}
	defer file.Close()
	h := sha256.New()
	if _, err := io.Copy(h, file); err != nil {
		return "", err
	}
	if fmt.Sprintf("%x", h.Sum(nil)) != s.checksum {
		return "", errCaskChanged
	}
	program := filepath.Join(dir, s.name)
	if s.name == "codex" {
		if _, err := tool(ctx, askTimeout, trialEnv(dir, "/usr/bin:/bin"), "/usr/bin/tar", "-xf", payload, "-C", dir); err != nil {
			return "", err
		}
		s.tried = filepath.Join(dir, "bin", "codex")
		return s.tried, nil
	}
	if s.name == "agy" {
		if _, err := tool(ctx, askTimeout, trialEnv(dir, "/usr/bin:/bin"), "/usr/bin/tar", "-xzf", payload, "-C", dir, "antigravity"); err != nil {
			return "", err
		}
		payload = filepath.Join(dir, "antigravity")
	}
	s.tried = program
	return program, moveInto(payload, program)
}

func (s *agentCask) Install(ctx context.Context, _ string, version string) error {
	if version != s.version(s.wanted) {
		return errCaskChanged
	}
	_, err := s.brew(ctx, "upgrade", "--cask", "--skip-cask-deps", "--require-sha", s.cask)
	return err
}

// A cask upgrade owns its two releases and their metadata, never the other
// versions, pins or unrelated files in the same Caskroom.
func (s *agentCask) Keeps() (string, []string) {
	dir := filepath.Join(s.root, "Caskroom", s.cask)
	meta := filepath.Join(dir, ".metadata")
	return filepath.Join(s.root, "var"), []string{
		s.launcher, filepath.Join(dir, s.installed), filepath.Join(dir, s.wanted),
		filepath.Join(meta, s.installed), filepath.Join(meta, s.wanted),
		filepath.Join(meta, "INSTALL_RECEIPT.json"), filepath.Join(meta, "config.json"),
	}
}

type caskReceipt struct {
	Source    struct{ Tap, Version string }
	Flight    bool `json:"uninstall_flight_blocks"`
	Requested bool `json:"installed_on_request"`
}

func (c caskChange) receipt(copy agentcopy.Copy) (caskReceipt, error) {
	var receipt caskReceipt
	err := readPreferences(filepath.Join(copy.Root, "Caskroom", copy.Package, ".metadata", "INSTALL_RECEIPT.json"), &receipt)
	return receipt, err
}

func (c caskChange) target(copy agentcopy.Copy, version string) string {
	name := "claude"
	if copy.Package == "codex" {
		name = "bin/codex"
	}
	if copy.Package == "antigravity-cli" {
		name = filepath.Join(".homebrew-command-wrappers", "agy")
	}
	return filepath.Join(copy.Root, "Caskroom", copy.Package, version, name)
}

func (c caskChange) owns(copy agentcopy.Copy) bool {
	receipt, err := c.receipt(copy)
	if err != nil {
		return false
	}
	if v := receipt.Source.Version; v != "" && (v != c.From && v != c.To || receipt.Source.Tap != "homebrew/cask") {
		return false
	}
	target, err := os.Readlink(copy.Program)
	if errors.Is(err, os.ErrNotExist) {
		return true
	}
	if err != nil {
		return false
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(copy.Program), target)
	}
	return target == c.target(copy, c.From) || target == c.target(copy, c.To)
}

func (c caskChange) verify(copy agentcopy.Copy, version string) error {
	receipt, err := c.receipt(copy)
	if err != nil || receipt.Source.Version != version || !receipt.Requested || receipt.Flight || receipt.Source.Tap != "homebrew/cask" {
		return errCaskChanged
	}
	real, err := filepath.EvalSymlinks(copy.Program)
	if err != nil || real != c.target(copy, version) {
		return errCaskChanged
	}
	return nil
}
