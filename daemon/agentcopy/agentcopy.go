// Package agentcopy says which copy of an agent's CLI a Mewla Session starts,
// and what installed it. A computer often has several (Homebrew, npm under two
// Node versions, the agent's own installer); updating, showing a version or
// listing models for any other copy says nothing about what runs.
package agentcopy

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/hostdeps"
	"github.com/daoleno/mewla/daemon/providerpaths"
)

// Manager is what installed a copy, and so what updates it.
type Manager string

const (
	// Installer is the agent's own installer, a per-user install.
	Installer Manager = "installer"
	NPM       Manager = "npm"
	PNPM      Manager = "pnpm"
	Bun       Manager = "bun"
	Homebrew  Manager = "homebrew"
	// App is a copy inside another application, which updates with it.
	App Manager = "app"
	// Mise, Volta and Asdf install the agent as a tool of their own, at the
	// version their config names.
	Mise  Manager = "mise"
	Volta Manager = "volta"
	Asdf  Manager = "asdf"
	// Unknown is any other: a system package, a project's own dependency, a
	// build or a wrapper of the person's.
	Unknown Manager = "unknown"
)

// Copy is one installed copy of an agent's CLI.
type Copy struct {
	// Launcher is the file the lookup finds: often a symlink, or a shim.
	Launcher string
	// Program is the file that runs: behind a shim, the one it starts.
	Program string
	// Real is Program with its symlinks followed.
	Real    string
	Manager Manager
	// Package is the package's name (npm, pnpm, bun) or cask (Homebrew).
	Package string
	// Formula: a Homebrew copy that is a formula, not a cask.
	Formula bool
	// Root is where Manager keeps it: npm's prefix, bun's and pnpm's home,
	// Homebrew's prefix, the folder of the agent's own installer (Codex's
	// package folder, ~/.grok, ~/.opencode, pi's install folder).
	Root string
	// AppName is the application an App copy is inside.
	AppName string
	// Unconfirmed means a shim failed to identify its selected installation.
	Unconfirmed bool `json:",omitempty"`
}

// shimTimeout bounds asking a version manager what its shim starts.
const shimTimeout = 10 * time.Second

// Resolver finds copies. The zero value looks where a Session looks.
type Resolver struct {
	// Home is the person's home; "" means the running user's.
	Home string
	// Look finds a program as a Session does; nil means hostdeps.SessionLookPath.
	Look func(name string) (string, error)
	// PATH is where the search goes on when a shim has nothing to start; ""
	// means the person's PATH.
	PATH string
	// Which asks a version manager which file its shim for name starts; nil
	// runs `<manager> which <name>` from Home.
	Which func(manager, name string) (string, error)
}

// Resolve is the copy a Session started now would run.
func Resolve(name string) (Copy, error) { return Resolver{}.Resolve(name) }

// Resolve is the copy of name a Session started now would run.
func (r Resolver) Resolve(name string) (Copy, error) {
	look := r.Look
	if look == nil {
		look = hostdeps.SessionLookPath
	}
	launcher, err := look(name)
	if err != nil {
		return Copy{}, err
	}
	if manager := shimManager(launcher); manager != "" {
		name := filepath.Base(name) // a launch command may name the shim by its path
		program, err := r.which(manager, name)
		if err != nil {
			// The shim passes to the next one on PATH when its manager has no
			// active version (mise does; the MacBook of 12-24 ran its
			// installer's Codex that way).
			next, ok := r.nextOnPath(name)
			if !ok {
				return Copy{}, exec.ErrNotFound
			}
			fallback := r.describe(next, next)
			fallback.Unconfirmed = true
			return fallback, nil
		}
		return r.describe(launcher, program), nil
	}
	return r.describe(launcher, launcher), nil
}

func (r Resolver) home() string {
	if r.Home != "" {
		return r.Home
	}
	home, _ := os.UserHomeDir()
	return home
}

func (r Resolver) path() string {
	if r.PATH != "" {
		return r.PATH
	}
	return hostdeps.UserPATH(os.Getenv("PATH"))
}

func (r Resolver) which(manager, name string) (string, error) {
	if r.Which != nil {
		return r.Which(manager, name)
	}
	program, err := lookIn(manager, r.path())
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), shimTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, "which", name)
	cmd.Dir = r.home()
	cmd.Env = append(os.Environ(), "PATH="+r.path())
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	path := strings.TrimSpace(string(out))
	if info, err := os.Stat(path); err != nil || info.IsDir() || !filepath.IsAbs(path) {
		return "", exec.ErrNotFound
	}
	return path, nil
}

// nextOnPath is the first copy on PATH that is no shim.
func (r Resolver) nextOnPath(name string) (string, bool) {
	for _, dir := range filepath.SplitList(r.path()) {
		path, err := exec.LookPath(filepath.Join(dir, name))
		if err == nil && shimManager(path) == "" {
			return path, true
		}
	}
	return "", false
}

func lookIn(name, pathList string) (string, error) {
	for _, dir := range filepath.SplitList(pathList) {
		if path, err := exec.LookPath(filepath.Join(dir, name)); err == nil {
			return path, nil
		}
	}
	return "", exec.ErrNotFound
}

// shimManager is the version manager whose shim path is, "" for a program.
func shimManager(path string) string {
	slash := filepath.ToSlash(path)
	real := path
	if target, err := filepath.EvalSymlinks(path); err == nil {
		real = target
	}
	switch base := filepath.Base(real); {
	case base == "mise" && filepath.Base(path) != "mise":
		return "mise"
	case strings.HasPrefix(base, "volta") && !strings.HasPrefix(filepath.Base(path), "volta"),
		strings.Contains(slash, "/.volta/bin/"):
		return "volta"
	case strings.Contains(slash, "/.asdf/shims/"):
		return "asdf"
	case strings.Contains(slash, "/mise/shims/"):
		return "mise"
	}
	return ""
}

var (
	nodePackageRe = regexp.MustCompile(`^(.*)/node_modules/((?:@[^/]+/)?[^/]+)/`)
	caskRe        = regexp.MustCompile(`^(.*)/Caskroom/([^/]+)/`)
	formulaRe     = regexp.MustCompile(`^(.*)/Cellar/([^/]+)/`)
	appRe         = regexp.MustCompile(`/([^/]+)\.app/Contents/`)
	miseToolRe    = regexp.MustCompile(`/mise/installs/([^/]+)/`)
)

// describe says what installed program, from where it really is.
func (r Resolver) describe(launcher, program string) Copy {
	real := program
	if target, err := filepath.EvalSymlinks(program); err == nil {
		real = target
	}
	c := Copy{Launcher: launcher, Program: program, Real: real, Manager: Unknown}
	path := filepath.ToSlash(real)
	home := r.home()
	standalone := filepath.Join(providerpaths.CodexHome(home), "packages", "standalone")
	if resolved, err := filepath.EvalSymlinks(standalone); err == nil {
		standalone = resolved
	}
	if strings.HasPrefix(real, filepath.Join(standalone, "releases")+string(filepath.Separator)) {
		c.Manager, c.Root = Installer, standalone
		return c
	}
	if root := ownInstall(home, filepath.Base(program), real); root != "" {
		c.Manager, c.Root = Installer, root
		return c
	}
	if m := caskRe.FindStringSubmatch(path); m != nil {
		c.Manager, c.Root, c.Package = Homebrew, m[1], m[2]
		return c
	}
	if m := formulaRe.FindStringSubmatch(path); m != nil && !strings.Contains(path, "/node_modules/") {
		c.Manager, c.Root, c.Package, c.Formula = Homebrew, m[1], m[2], true
		return c
	}
	if m := appRe.FindStringSubmatch(path); m != nil {
		c.Manager, c.AppName = App, m[1]
		return c
	}
	if strings.Contains(path, "/.volta/tools/") {
		c.Manager = Volta
		return c
	}
	if strings.Contains(path, "/.asdf/installs/") && !strings.Contains(path, "/.asdf/installs/nodejs/") {
		c.Manager = Asdf
		return c
	}
	// Node under mise is a Node like any other; every other tool there is
	// mise's to update.
	if m := miseToolRe.FindStringSubmatch(path); m != nil && m[1] != "node" {
		c.Manager = Mise
		return c
	}
	if m := nodePackageRe.FindStringSubmatch(path); m != nil {
		c.describeNode(m[1], m[2], path)
		return c
	}
	if root, name, ok := pnpmLauncher(real); ok {
		c.Manager, c.Root, c.Package = PNPM, root, name
	}
	return c
}

// ownInstall is the folder of the agent's own per-user install that program is
// in, "" for any other: Grok's keeps each version as a file, OpenCode's is one
// file, pi's a launcher that starts the release its install folder names.
func ownInstall(home, command, program string) string {
	dir, name := filepath.Split(program)
	dir = filepath.Clean(dir)
	above := filepath.Dir(dir)
	same := func(want string) bool {
		real, err := filepath.EvalSymlinks(want)
		return dir == want || (err == nil && dir == real)
	}
	switch {
	case command == "claude" && claudeVersion.MatchString(name) && same(filepath.Join(home, ".local", "share", "claude", "versions")):
		return above
	case command == "agy" && name == "agy" && same(filepath.Join(home, ".local", "bin")):
		return dir
	case strings.HasPrefix(name, "grok-") && same(filepath.Join(providerpaths.GrokHome(home), "downloads")):
		return above
	case (name == "opencode" || name == "opencode.exe") && same(filepath.Join(home, ".opencode", "bin")):
		return above
	case name == "pi" && filepath.Base(dir) == "bin":
		install := filepath.Join(above, "install")
		if _, err := os.Stat(filepath.Join(install, "managed-install.json")); err == nil {
			return install
		}
	}
	return ""
}

var claudeVersion = regexp.MustCompile(`^\d+\.\d+\.\d+$`)

func (c *Copy) describeNode(parent, name, path string) {
	switch {
	case strings.HasSuffix(parent, "/install/global"):
		// ~/.bun/install/global/node_modules/<name>
		c.Manager, c.Package = Bun, name
		c.Root = filepath.FromSlash(strings.TrimSuffix(parent, "/install/global"))
	case strings.HasSuffix(parent, "/lib"):
		c.Manager, c.Package = NPM, name
		c.Root = filepath.FromSlash(strings.TrimSuffix(parent, "/lib"))
	}
}

// pnpmLauncher reads a pnpm global launcher: a script in PNPM_HOME, or since
// pnpm 11 in its bin folder, that starts a package under PNPM_HOME/global.
func pnpmLauncher(launcher string) (root, name string, ok bool) {
	home := filepath.Dir(launcher)
	if filepath.Base(home) == "bin" {
		home = filepath.Dir(home)
	}
	info, err := os.Stat(launcher)
	if err != nil || info.Size() > 64<<10 {
		return "", "", false
	}
	raw, err := os.ReadFile(launcher)
	if err != nil {
		return "", "", false
	}
	m := pnpmScriptRe.FindSubmatch(raw)
	if m == nil {
		return "", "", false
	}
	if info, err := os.Stat(filepath.Join(home, "global")); err != nil || !info.IsDir() {
		return "", "", false
	}
	return home, string(m[1]), true
}

var pnpmScriptRe = regexp.MustCompile(`global/(?:[^/"\s]+/)+?node_modules/((?:@[^/"\s]+/)?[^./"\s][^/"\s]*)/`)
