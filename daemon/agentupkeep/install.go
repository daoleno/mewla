package agentupkeep

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/daoleno/mewla/daemon/agentcopy"
	"github.com/daoleno/mewla/daemon/providerpaths"
)

const (
	codexPackage = "@openai/codex"
	// Where Codex's own installer reads its newest release, and the installer.
	codexInstallerURL = "https://chatgpt.com/codex/install.sh"
	codexChannelURL   = "https://releases.openai.com/codex/channels/latest"
	caskURL           = "https://formulae.brew.sh/api/cask/%s.json"

	askTimeout     = 60 * time.Second
	installTimeout = 15 * time.Minute
	installPoll    = 250 * time.Millisecond
)

// source is one way an agent is installed: what its newest version is, how to
// put that in a folder of its own to try, and how to install it for real.
type source interface {
	// Latest is the newest release this way offers.
	Latest(ctx context.Context) (string, error)
	// Stage puts version, the newest release, in dir and returns its program.
	Stage(ctx context.Context, dir, version string) (string, error)
	// Install makes version the installed one. dir is the folder Stage was
	// given, or an empty one when version passed the check before.
	Install(ctx context.Context, dir, version string) error
	// Keeps is what Install replaces, and a folder on the same disk to set
	// it aside in.
	Keeps() (dir string, paths []string)
	// Tidy removes what an Install that was cut off left in its way.
	Tidy()
	// Command is what a person would type for it.
	Command() string
}

// left is why a copy is not Mewla's to update.
type left struct {
	Code string
	// App is the application a copy is inside.
	App string
	// Command is what a person would type to update it all the same.
	Command string
}

// codexSource is how to update a copy of Codex, or why it is left alone.
func codexSource(c agentcopy.Copy, path string) (source, *left) {
	src, leave := codexInstall(c, path)
	if leave == nil && startupCheckOff(codexHomeDir()) {
		return nil, &left{Code: ReasonTurnedOff, Command: src.Command()}
	}
	return src, leave
}

func codexHomeDir() string {
	home, _ := os.UserHomeDir()
	return providerpaths.CodexHome(home)
}

// startupCheckOff reads check_for_update_on_startup = false in the person's
// own Codex config: their word, or their organisation's, for no updates.
// (Mewla passes the same on its launch lines, to keep Codex's prompt away.)
func startupCheckOff(codexHome string) bool {
	var config struct {
		Check *bool `toml:"check_for_update_on_startup"`
	}
	_, err := toml.DecodeFile(filepath.Join(codexHome, "config.toml"), &config)
	return err == nil && config.Check != nil && !*config.Check
}

func codexInstall(c agentcopy.Copy, path string) (source, *left) {
	switch c.Manager {
	case agentcopy.Installer:
		if pinnedRelease(c.Root) {
			return nil, &left{Code: ReasonPinned, Command: (*codexInstaller)(nil).Command()}
		}
		if !writable(c.Root) || !writable(filepath.Dir(c.Launcher)) {
			return nil, &left{Code: ReasonNotWritable}
		}
		return &codexInstaller{launcher: c.Launcher, home: filepath.Dir(filepath.Dir(c.Root)), bin: filepath.Dir(c.Launcher), path: path}, nil
	case agentcopy.Homebrew:
		if c.Formula || !strings.HasPrefix(c.Package, "codex") {
			return otherInstall(c, path, codexPackage)
		}
		src := &brewCask{root: c.Root, cask: c.Package, path: path, launcher: c.Launcher}
		if !writable(filepath.Join(c.Root, "Caskroom", c.Package)) {
			return nil, &left{Code: ReasonNotWritable} // another user's Homebrew; it refuses sudo
		}
		return src, nil
	default:
		return otherInstall(c, path, codexPackage)
	}
}

// otherInstall is a copy that the agent's own installer did not put there. pkg
// is the agent's npm package.
func otherInstall(c agentcopy.Copy, path, pkg string) (source, *left) {
	switch c.Manager {
	case agentcopy.NPM, agentcopy.Bun, agentcopy.PNPM:
		if c.Package != pkg {
			return nil, &left{Code: ReasonOtherTool}
		}
		src := &nodePackage{manager: c.Manager, root: c.Root, name: c.Package, path: path, launcher: c.Launcher}
		if packages := src.packages(); !writable(packages) {
			// The same command fails for this user as it does for Mewla.
			if c.Manager == agentcopy.NPM && ownedByRoot(packages) {
				return nil, &left{Code: ReasonNotWritable, Command: "sudo " + src.Command()}
			}
			return nil, &left{Code: ReasonNotWritable}
		}
		return src, nil
	case agentcopy.Homebrew:
		// `brew upgrade` of a formula moves what it stands on too (pi's Node),
		// so that is the person's to run.
		if c.Formula {
			return nil, &left{Code: ReasonOtherTool, Command: "brew upgrade " + c.Package}
		}
		return nil, &left{Code: ReasonOtherTool, Command: "brew upgrade --cask " + c.Package}
	case agentcopy.App:
		return nil, &left{Code: ReasonInApp, App: c.AppName}
	case agentcopy.Unknown:
		if src := newOwnWay(c, path, pkg); src != nil {
			return src, nil
		}
	}
	return nil, &left{Code: ReasonOtherTool}
}

// pinnedRelease reports that a Codex package folder was put on one release by
// name. The installer notes the release it chose as the newest; choosing one
// by name drops that note. An install older than the note has no history.
func pinnedRelease(root string) bool {
	current, err := os.Readlink(filepath.Join(root, "current"))
	if err != nil {
		return false
	}
	release := filepath.Base(current)
	if strings.HasPrefix(release, "local-") {
		return true
	}
	if marker, err := os.ReadFile(filepath.Join(root, "auto-update-version")); err == nil {
		return strings.TrimSpace(string(marker)) != release
	}
	_, err = os.Stat(filepath.Join(root, "selection-history"))
	return err == nil
}

// codexInstaller is Codex's own per-user install.
type codexInstaller struct {
	home, bin, path, launcher string
	script                    []byte
}

func (s *codexInstaller) Keeps() (string, []string) {
	root := filepath.Join(s.home, "packages", "standalone")
	paths := []string{s.launcher, filepath.Join(root, "current"), filepath.Join(root, "auto-update-version"), filepath.Join(root, "selection-history")}
	if release, err := filepath.EvalSymlinks(filepath.Join(root, "current")); err == nil {
		paths = append(paths, release)
	}
	return root, paths
}

func (*codexInstaller) Tidy() {}

func (*codexInstaller) Command() string { return "codex update" }

func (*codexInstaller) Latest(ctx context.Context) (string, error) { return codexChannelLatest(ctx) }

func codexChannelLatest(ctx context.Context) (string, error) {
	raw, err := fetch(ctx, codexChannelURL, 4<<20)
	if err != nil {
		return "", err
	}
	var release struct {
		Tag string `json:"tag_name"`
	}
	version := ""
	if err := json.Unmarshal(raw, &release); err == nil {
		version = strings.TrimPrefix(release.Tag, "rust-v")
	}
	if !stable(version) {
		return "", fmt.Errorf("%s names no release", codexChannelURL)
	}
	return version, nil
}

func (s *codexInstaller) run(ctx context.Context, env []string) error {
	if s.script == nil {
		script, err := fetch(ctx, codexInstallerURL, 4<<20)
		if err != nil {
			return err
		}
		s.script = script
	}
	file, err := os.CreateTemp("", "mewla-codex-install-*.sh")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(s.script)
	if err := errors.Join(err, file.Close()); err != nil {
		return err
	}
	_, err = tool(ctx, installTimeout, append(env, "CODEX_NON_INTERACTIVE=1"), "/bin/sh", file.Name())
	return err
}

func (s *codexInstaller) Stage(ctx context.Context, dir, _ string) (string, error) {
	home, bin := filepath.Join(dir, "install"), filepath.Join(dir, "bin")
	if err := errors.Join(os.MkdirAll(home, 0o700), os.MkdirAll(bin, 0o700)); err != nil {
		return "", err
	}
	env := without(personEnv("/usr/bin:/bin:/usr/sbin:/sbin", bin), "HOME", "CODEX_HOME", "CODEX_INSTALL_DIR", "CODEX_RELEASE")
	env = append(env, "HOME="+home, "CODEX_HOME="+filepath.Join(home, ".codex"), "CODEX_INSTALL_DIR="+bin)
	if err := s.run(ctx, env); err != nil {
		return "", err
	}
	return filepath.Join(bin, "codex"), nil
}

// Install runs the installer as `codex update` does. It takes the newest
// release, not one by name: naming one would pin it.
func (s *codexInstaller) Install(ctx context.Context, _, _ string) error {
	env := without(personEnv(s.path, s.bin), "CODEX_HOME", "CODEX_INSTALL_DIR", "CODEX_RELEASE")
	return s.run(ctx, append(env, "CODEX_HOME="+s.home, "CODEX_INSTALL_DIR="+s.bin))
}

func without(env []string, names ...string) []string {
	kept := env[:0:0]
next:
	for _, entry := range env {
		for _, name := range names {
			if strings.HasPrefix(entry, name+"=") {
				continue next
			}
		}
		kept = append(kept, entry)
	}
	return kept
}

// nodePackage is a global package of npm, bun or pnpm.
type nodePackage struct {
	manager                    agentcopy.Manager
	root, name, path, launcher string
}

// packages is the folder the package's own folder is replaced in.
func (s *nodePackage) packages() string {
	switch s.manager {
	case agentcopy.PNPM:
		return s.root
	case agentcopy.Bun:
		return filepath.Join(s.root, "install", "global", "node_modules", filepath.Dir(s.name))
	default:
		return filepath.Join(s.root, "lib", "node_modules", filepath.Dir(s.name))
	}
}

func (s *nodePackage) Keeps() (string, []string) {
	paths := []string{s.launcher}
	switch s.manager {
	case agentcopy.PNPM:
		return s.root, append(paths, filepath.Join(s.root, "global"))
	case agentcopy.Bun:
		global := filepath.Join(s.root, "install", "global")
		for _, name := range []string{"package.json", "bun.lock", "bun.lockb"} {
			paths = append(paths, filepath.Join(global, name))
		}
		if s.name == piPackage {
			// What it stands on lies loose beside it, and changes with it.
			return s.root, append(paths, filepath.Join(global, "node_modules"))
		}
		// Its program is a package of its own beside it (codex-linux-x64).
		beside, _ := filepath.Glob(filepath.Join(s.packages(), filepath.Base(s.name)+"*"))
		return s.root, append(paths, beside...)
	default:
		return s.packages(), append(paths, filepath.Join(s.packages(), filepath.Base(s.name)))
	}
}

// Tidy: npm moves the old package to .codex-XXXXXXXX, always the same name,
// and refuses to start over one that a cut-off install left.
func (s *nodePackage) Tidy() {
	if s.manager != agentcopy.NPM {
		return
	}
	for _, item := range []string{filepath.Join(s.packages(), filepath.Base(s.name)), s.launcher} {
		left, _ := filepath.Glob(filepath.Join(filepath.Dir(item), "."+filepath.Base(item)+"-????????"))
		for _, path := range left {
			_ = os.RemoveAll(path)
		}
	}
}

// env holds the package manager to this install. The agent's own update command
// runs a plain `npm install -g`, which goes where that npm keeps its packages:
// with two Nodes on a computer that was the other copy.
func (s *nodePackage) env() []string {
	env := personEnv(s.path, filepath.Join(s.root, "bin"))
	switch s.manager {
	case agentcopy.NPM:
		env = append(without(env, "npm_config_prefix", "NPM_CONFIG_PREFIX"), "npm_config_prefix="+s.root)
	case agentcopy.Bun:
		env = append(without(env, "BUN_INSTALL"), "BUN_INSTALL="+s.root)
	case agentcopy.PNPM:
		env = append(without(personEnv(s.path, filepath.Join(s.root, "bin"), s.root), "PNPM_HOME"), "PNPM_HOME="+s.root)
	}
	return env
}

// program is the package manager that keeps this install: the npm beside it,
// not whichever Node's npm PATH names first (that would put a second copy
// beside this one).
func (s *nodePackage) program() (string, error) {
	return lookIn(joinPath(append([]string{filepath.Join(s.root, "bin")}, filepath.SplitList(s.path)...)...), string(s.manager))
}

func (s *nodePackage) run(ctx context.Context, timeout time.Duration, args ...string) (string, error) {
	program, err := s.program()
	if err != nil {
		return "", err
	}
	return tool(ctx, timeout, s.env(), program, args...)
}

// flags are the options the agent's own updater gives this package manager:
// pi runs no install scripts, OpenCode's puts its program in place.
func (s *nodePackage) flags() []string {
	switch {
	case s.name == piPackage:
		return []string{"--ignore-scripts"}
	case s.name == opencodePackage && s.manager == agentcopy.PNPM:
		return []string{"--allow-build=" + s.name}
	case s.name == opencodePackage && s.manager == agentcopy.Bun:
		return []string{"--trust"}
	}
	return nil
}

func (s *nodePackage) Command() string {
	switch s.manager {
	case agentcopy.Bun:
		return "bun install -g " + s.name + "@latest"
	case agentcopy.PNPM:
		return "pnpm add -g " + s.name + "@latest"
	default:
		return "npm install -g " + s.name + "@latest"
	}
}

// Latest asks the package manager, which knows the registry the person uses.
func (s *nodePackage) Latest(ctx context.Context) (string, error) {
	args := []string{"view", s.name, "version"}
	if s.manager == agentcopy.Bun {
		// bun looks up nothing outside a folder with a package.json.
		args = []string{"pm", "--cwd", filepath.Join(s.root, "install", "global"), "view", s.name, "version"}
	}
	out, err := s.run(ctx, askTimeout, args...)
	for _, line := range strings.Split(out, "\n") {
		if version := strings.TrimSpace(line); stable(version) {
			return version, nil
		}
	}
	if err == nil {
		err = fmt.Errorf("%s names no version of %s", s.manager, s.name)
	}
	return "", err
}

func (s *nodePackage) Stage(ctx context.Context, dir, _ string) (string, error) {
	folder := filepath.Join(dir, "package")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(folder, "package.json"), []byte("{\"private\":true}\n"), 0o600); err != nil {
		return "", err
	}
	spec := s.name + "@latest"
	var args []string
	switch s.manager {
	case agentcopy.Bun:
		args = []string{"add", "--cwd", folder, spec}
	case agentcopy.PNPM:
		args = []string{"add", "--dir", folder, spec}
	default:
		args = []string{"install", "--prefix", folder, "--no-audit", "--no-fund", spec}
	}
	_, runErr := s.run(ctx, installTimeout, append(args, s.flags()...)...)
	program := filepath.Join(folder, "node_modules", ".bin", filepath.Base(s.launcher))
	if _, err := os.Stat(program); err != nil {
		return "", errors.Join(runErr, err)
	}
	return program, nil
}

func (s *nodePackage) Install(ctx context.Context, _, version string) error {
	spec := s.name + "@" + version
	var args []string
	switch s.manager {
	case agentcopy.Bun:
		args = []string{"install", "-g", spec}
	case agentcopy.PNPM:
		args = []string{"add", "-g", spec}
	default:
		args = []string{"install", "-g", "--prefix", s.root, "--no-audit", "--no-fund", spec}
	}
	_, err := s.run(ctx, installTimeout, append(args, s.flags()...)...)
	return err
}

// brewCask is Homebrew's cask.
type brewCask struct{ root, cask, path, launcher string }

// Outside Caskroom: Homebrew takes every folder in there for a cask.
func (s *brewCask) Keeps() (string, []string) {
	return filepath.Join(s.root, "var"), []string{s.launcher, filepath.Join(s.root, "Caskroom", s.cask)}
}

func (*brewCask) Tidy() {}

func (s *brewCask) Command() string { return "brew upgrade --cask " + s.cask }

func (s *brewCask) env() []string {
	return append(personEnv(s.path, filepath.Join(s.root, "bin")), "NONINTERACTIVE=1", "HOMEBREW_NO_ENV_HINTS=1", "HOMEBREW_NO_INSTALL_CLEANUP=1")
}

func (s *brewCask) run(ctx context.Context, timeout time.Duration, args ...string) (string, error) {
	return tool(ctx, timeout, s.env(), filepath.Join(s.root, "bin", "brew"), args...)
}

func (s *brewCask) Latest(ctx context.Context) (string, error) {
	raw, err := fetch(ctx, fmt.Sprintf(caskURL, s.cask), 4<<20)
	if err != nil {
		return "", err
	}
	var cask struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(raw, &cask); err != nil || !stable(cask.Version) {
		return "", fmt.Errorf("Homebrew names no version of %s", s.cask)
	}
	return cask.Version, nil
}

// Stage downloads what the upgrade will install and unpacks it; the upgrade
// then takes it from Homebrew's cache.
func (s *brewCask) Stage(ctx context.Context, dir, _ string) (string, error) {
	if _, err := s.run(ctx, installTimeout, "fetch", "--cask", s.cask); err != nil {
		return "", err
	}
	out, err := s.run(ctx, askTimeout, "--cache", "--cask", s.cask)
	if err != nil {
		return "", err
	}
	folder := filepath.Join(dir, "package")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return "", err
	}
	if _, err := tool(ctx, installTimeout, os.Environ(), "tar", "-xf", strings.TrimSpace(out), "-C", folder); err != nil {
		return "", err
	}
	program := filepath.Join(folder, "bin", "codex")
	_, err = os.Stat(program)
	return program, err
}

func (s *brewCask) Install(ctx context.Context, _, _ string) error {
	_, err := s.run(ctx, installTimeout, "upgrade", "--cask", s.cask)
	return err
}
