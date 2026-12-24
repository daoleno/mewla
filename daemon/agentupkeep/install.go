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

	"github.com/daoleno/mewla/daemon/agentcopy"
)

const (
	codexPackage = "@openai/codex"
	// Where Codex's own installer reads its newest release, and the installer.
	codexInstallerURL = "https://chatgpt.com/codex/install.sh"
	codexChannelURL   = "https://releases.openai.com/codex/channels/latest"
	caskURL           = "https://formulae.brew.sh/api/cask/%s.json"

	askTimeout     = 60 * time.Second
	installTimeout = 15 * time.Minute
)

// source is one way Codex is installed: what its newest version is, how to
// put that in a folder of its own to try, and how to install it for real.
type source interface {
	// Latest is the newest release this way offers.
	Latest(ctx context.Context) (string, error)
	// Stage puts the newest release in dir and returns its program.
	Stage(ctx context.Context, dir string) (string, error)
	// Install makes version the installed one.
	Install(ctx context.Context, version string) error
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
	switch c.Manager {
	case agentcopy.Installer:
		if pinnedRelease(c.Root) {
			return nil, &left{Code: ReasonPinned, Command: (*codexInstaller)(nil).Command()}
		}
		if !writable(c.Root) || !writable(filepath.Dir(c.Launcher)) {
			return nil, &left{Code: ReasonNotWritable, Command: (*codexInstaller)(nil).Command()}
		}
		return &codexInstaller{home: filepath.Dir(filepath.Dir(c.Root)), bin: filepath.Dir(c.Launcher), path: path}, nil
	case agentcopy.NPM, agentcopy.Bun, agentcopy.PNPM:
		if c.Package != codexPackage {
			return nil, &left{Code: ReasonOtherTool}
		}
		packages := filepath.Dir(filepath.Dir(filepath.Dir(c.Real))) // the @openai folder
		if c.Manager == agentcopy.PNPM {
			packages = c.Root
		}
		src := &nodePackage{manager: c.Manager, root: c.Root, name: c.Package, path: path}
		if !writable(packages) {
			return nil, &left{Code: ReasonNotWritable, Command: src.Command()}
		}
		return src, nil
	case agentcopy.Homebrew:
		if !strings.HasPrefix(c.Package, "codex") {
			return nil, &left{Code: ReasonOtherTool}
		}
		src := &brewCask{root: c.Root, cask: c.Package, path: path}
		if !writable(filepath.Join(c.Root, "Caskroom", c.Package)) {
			return nil, &left{Code: ReasonNotWritable, Command: src.Command()}
		}
		return src, nil
	case agentcopy.App:
		return nil, &left{Code: ReasonInApp, App: c.AppName}
	default:
		return nil, &left{Code: ReasonOtherTool}
	}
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
	home, bin, path string
	script          []byte
}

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

func (s *codexInstaller) Stage(ctx context.Context, dir string) (string, error) {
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
func (s *codexInstaller) Install(ctx context.Context, _ string) error {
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
	manager          agentcopy.Manager
	root, name, path string
}

func (s *nodePackage) env() []string {
	env := personEnv(s.path, filepath.Join(s.root, "bin"))
	switch s.manager {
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

func (s *nodePackage) Stage(ctx context.Context, dir string) (string, error) {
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
	_, runErr := s.run(ctx, installTimeout, args...)
	program := filepath.Join(folder, "node_modules", ".bin", "codex")
	if _, err := os.Stat(program); err != nil {
		return "", errors.Join(runErr, err)
	}
	return program, nil
}

func (s *nodePackage) Install(ctx context.Context, version string) error {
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
	_, err := s.run(ctx, installTimeout, args...)
	return err
}

// brewCask is Homebrew's cask.
type brewCask struct{ root, cask, path string }

func (s *brewCask) Command() string { return "brew upgrade --cask " + s.cask }

func (s *brewCask) run(ctx context.Context, timeout time.Duration, args ...string) (string, error) {
	env := append(personEnv(s.path, filepath.Join(s.root, "bin")), "NONINTERACTIVE=1", "HOMEBREW_NO_ENV_HINTS=1", "HOMEBREW_NO_INSTALL_CLEANUP=1")
	return tool(ctx, timeout, env, filepath.Join(s.root, "bin", "brew"), args...)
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
func (s *brewCask) Stage(ctx context.Context, dir string) (string, error) {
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

func (s *brewCask) Install(ctx context.Context, _ string) error {
	_, err := s.run(ctx, installTimeout, "upgrade", "--cask", s.cask)
	return err
}
