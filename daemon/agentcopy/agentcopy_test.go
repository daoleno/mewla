//go:build !windows

package agentcopy

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func program(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func link(t *testing.T, target, path string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestResolveNamesWhatInstalledTheCopy(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", "")
	t.Setenv("GROK_HOME", "")
	in := func(parts ...string) string { return filepath.Join(append([]string{home}, parts...)...) }
	const js = "node_modules/@openai/codex/bin/codex.js"
	pnpm := in("pnpm", "codex")
	program(t, pnpm)
	if err := os.WriteFile(pnpm, []byte("#!/bin/sh\nexec node \"$basedir/global/5/node_modules/@openai/codex/bin/codex.js\" \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	pnpm11 := program(t, in("pnpm11", "bin", "codex"))
	if err := os.WriteFile(pnpm11, []byte("#!/bin/sh\nexec node \"$basedir/../global/v11/3eece6eb/node_modules/@openai/codex/bin/codex.js\" \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{in("pnpm", "global"), in("pnpm11", "global"), in(".pi/agent/install")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(in(".pi/agent/install/managed-install.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]struct {
		launcher string
		want     Copy
	}{
		"its own installer": {link(t, program(t, in(".codex/packages/standalone/releases/0.180.0-x/bin/codex")), in("a/codex")),
			Copy{Manager: Installer, Root: in(".codex/packages/standalone")}},
		"native Claude":        {link(t, program(t, in(".local/share/claude/versions/2.1.354")), in(".local/bin/claude")), Copy{Manager: Installer, Root: in(".local/share/claude")}},
		"native agy":           {program(t, in(".local/bin/agy")), Copy{Manager: Installer, Root: in(".local/bin")}},
		"Homebrew agy wrapper": {link(t, program(t, in("brew/Caskroom/antigravity-cli/1.6.4,42/.homebrew-command-wrappers/agy")), in("brew/bin/agy")), Copy{Manager: Homebrew, Root: in("brew"), Package: "antigravity-cli"}},
		"Grok's own installer": {link(t, program(t, in(".grok/downloads/grok-1.0.92-linux-x86_64")), in(".grok/bin/grok")),
			Copy{Manager: Installer, Root: in(".grok")}},
		"OpenCode's own installer": {program(t, in(".opencode/bin/opencode")), Copy{Manager: Installer, Root: in(".opencode")}},
		"pi's own installer":       {link(t, program(t, in(".pi/agent/bin/pi")), in("i/pi")), Copy{Manager: Installer, Root: in(".pi/agent/install")}},
		"another pi":               {program(t, in("j/bin/pi")), Copy{Manager: Unknown}},
		"npm under fnm": {link(t, program(t, in(".local/share/fnm/node-versions/v22/installation/lib", js)), in("b/codex")),
			Copy{Manager: NPM, Root: in(".local/share/fnm/node-versions/v22/installation"), Package: "@openai/codex"}},
		"npm under mise's node": {link(t, program(t, in(".local/share/mise/installs/node/24.18.0/lib", js)), in("c/codex")),
			Copy{Manager: NPM, Root: in(".local/share/mise/installs/node/24.18.0"), Package: "@openai/codex"}},
		"a tool of mise's": {link(t, program(t, in(".local/share/mise/installs/npm-openai-codex/0.177/lib", js)), in("d/codex")),
			Copy{Manager: Mise}},
		"bun": {link(t, program(t, in(".bun/install/global", js)), in("e/codex")),
			Copy{Manager: Bun, Root: in(".bun"), Package: "@openai/codex"}},
		"pnpm":    {pnpm, Copy{Manager: PNPM, Root: in("pnpm"), Package: "@openai/codex"}},
		"pnpm 11": {pnpm11, Copy{Manager: PNPM, Root: in("pnpm11"), Package: "@openai/codex"}},
		"a Homebrew cask": {link(t, program(t, in("brew/Caskroom/codex/0.154.0/bin/codex")), in("f/codex")),
			Copy{Manager: Homebrew, Root: in("brew"), Package: "codex"}},
		"inside an app": {program(t, in("Applications/ChatGPT.app/Contents/Resources/codex")),
			Copy{Manager: App, AppName: "ChatGPT"}},
		"a project's dependency":    {link(t, program(t, in("work", js)), in("g/codex")), Copy{Manager: Unknown}},
		"a program of the person's": {program(t, in("h/codex")), Copy{Manager: Unknown}},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := Resolver{Home: home, Look: func(string) (string, error) { return test.launcher, nil }}.Resolve("codex")
			if err != nil {
				t.Fatal(err)
			}
			if got.Launcher != test.launcher || got.Program != test.launcher {
				t.Fatalf("launcher %q, program %q, want both %q", got.Launcher, got.Program, test.launcher)
			}
			got.Launcher, got.Program, got.Real = "", "", ""
			if got != test.want {
				t.Fatalf("got %+v, want %+v", got, test.want)
			}
		})
	}
}

func TestResolveGoesThroughAShim(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", "")
	mise := program(t, filepath.Join(home, "bin/mise"))
	shim := link(t, mise, filepath.Join(home, ".local/share/mise/shims/codex"))
	node := program(t, filepath.Join(home, ".local/share/mise/installs/node/24/lib/node_modules/@openai/codex/bin/codex.js"))
	installed := link(t, program(t, filepath.Join(home, ".codex/packages/standalone/releases/0.180.0-x/bin/codex")), filepath.Join(home, ".local/bin/codex"))
	r := Resolver{
		Home: home,
		Look: func(string) (string, error) { return shim, nil },
		PATH: filepath.Dir(shim) + string(os.PathListSeparator) + filepath.Dir(installed),
	}
	r.Which = func(manager, name string) (string, error) {
		if manager != "mise" || name != "codex" {
			t.Fatalf("asked %s for %s", manager, name)
		}
		return node, nil
	}
	if got, err := r.Resolve("codex"); err != nil || got.Program != node || got.Manager != NPM {
		t.Fatalf("active in mise: %+v, %v", got, err)
	}
	r.Which = func(string, string) (string, error) { return "", errors.New("codex is not currently active") }
	if got, err := r.Resolve("codex"); err != nil || got.Program != installed || got.Manager != Installer {
		t.Fatalf("not active in mise, so the next on PATH: %+v, %v", got, err)
	}
	r.PATH = filepath.Dir(shim)
	if got, err := r.Resolve("codex"); err == nil {
		t.Fatalf("nothing behind the shim, got %+v", got)
	}
}
