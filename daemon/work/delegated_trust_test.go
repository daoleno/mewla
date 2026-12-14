package work

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
	"github.com/daoleno/mewla/daemon/shellquote"
)

// trustedByLaunch decodes the folder trust a Codex command line carries.
func trustedByLaunch(t *testing.T, command string) map[string]string {
	t.Helper()
	fields, ok := shellquote.Fields(command)
	if !ok {
		t.Fatalf("launch line does not split: %s", command)
	}
	trusted := map[string]string{}
	for index := 0; index+1 < len(fields); index++ {
		if fields[index] != "--config" && fields[index] != "-c" {
			continue
		}
		var cfg struct {
			Projects map[string]struct {
				Trust string `toml:"trust_level"`
			} `toml:"projects"`
		}
		if _, err := toml.Decode(fields[index+1], &cfg); err != nil {
			continue
		}
		for dir, project := range cfg.Projects {
			trusted[dir] = project.Trust
		}
	}
	return trusted
}

func TestDelegatedCodexIsTrustedByItsLaunchAndNothingIsWritten(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	codexHome := filepath.Join(home, ".codex")
	if err := os.MkdirAll(codexHome, 0700); err != nil {
		t.Fatal(err)
	}
	original := "# mine\nmodel = 'custom'\n[projects.\"/elsewhere\"]\ntrust_level = 'untrusted'\n"
	if err := os.WriteFile(filepath.Join(codexHome, "config.toml"), []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"untrusted folder", `it's "odd"; $(x)`} {
		cwd := filepath.Join(root, name)
		if err := os.Mkdir(cwd, 0700); err != nil {
			t.Fatal(err)
		}
		command, err := PrepareDelegatedCommand("codex", "codex")
		if err != nil {
			t.Fatal(err)
		}
		got, err := PrepareDelegatedWorkspace(command, cwd, map[string]string{"HOME": home, "CODEX_HOME": codexHome})
		if err != nil {
			t.Fatal(err)
		}
		for _, flag := range []string{CodexFullAuthorizationFlag, "--dangerously-bypass-hook-trust", "check_for_update_on_startup=false"} {
			if !strings.Contains(got, flag) {
				t.Fatalf("missing %s: %s", flag, got)
			}
		}
		real, _ := filepath.EvalSymlinks(cwd)
		if trusted := trustedByLaunch(t, got); trusted[real] != "trusted" || len(trusted) > 2 {
			t.Fatalf("%q: trust = %v, want exactly the cwd", name, trusted)
		}
	}
	after, _ := os.ReadFile(filepath.Join(codexHome, "config.toml"))
	if string(after) != original {
		t.Fatalf("the user's Codex config was written:\n%s", after)
	}
	entries, _ := os.ReadDir(codexHome)
	if len(entries) != 1 {
		t.Fatalf("files appeared in CODEX_HOME: %v", entries)
	}
}

func TestDelegatedClaudeTrustIsTheOneKeyInItsOwnConfig(t *testing.T) {
	root := t.TempDir()
	cwd := filepath.Join(root, "untrusted folder")
	if err := os.Mkdir(cwd, 0700); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"HOME": root, "CLAUDE_CONFIG_DIR": filepath.Join(root, "claude")}
	command, err := PrepareDelegatedCommand("claude", "claude")
	if err != nil {
		t.Fatal(err)
	}
	got, err := PrepareDelegatedWorkspace(command, cwd, env)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(root, "claude", ".claude.json"))
	var cfg struct {
		Projects map[string]struct {
			Trust bool `json:"hasTrustDialogAccepted"`
		}
	}
	if err := json.Unmarshal(raw, &cfg); err != nil || !cfg.Projects[cwd].Trust {
		t.Fatalf("trust=%s err=%v", raw, err)
	}
	if got != command {
		t.Fatal("Claude execution policy changed")
	}
}

func TestTrustFileFailureDoesNotDamageConfiguration(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, ".claude.json")
	raw := []byte("not valid JSON [[[")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	cwd := filepath.Join(root, "work")
	if err := os.Mkdir(cwd, 0700); err != nil {
		t.Fatal(err)
	}
	command, _ := PrepareDelegatedCommand("claude", "claude")
	if _, err := PrepareDelegatedWorkspace(command, cwd, map[string]string{"HOME": root, "CLAUDE_CONFIG_DIR": root}); err == nil {
		t.Fatal("invalid config accepted")
	}
	got, _ := os.ReadFile(path)
	if string(got) != string(raw) {
		t.Fatal("invalid config overwritten")
	}
}

func TestDelegatedCodexTrustFollowsCD(t *testing.T) {
	root := t.TempDir()
	cwd := filepath.Join(root, "actual")
	if err := os.Mkdir(cwd, 0700); err != nil {
		t.Fatal(err)
	}
	command := joinLaunchTokens([]string{"codex", "-C", cwd, "--dangerously-bypass-hook-trust"})
	got, err := PrepareDelegatedWorkspace(command, root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(got, "--dangerously-bypass-hook-trust") != 1 {
		t.Fatal("duplicated boolean flag")
	}
	real, _ := filepath.EvalSymlinks(cwd)
	if trusted := trustedByLaunch(t, got); trusted[real] != "trusted" || len(trusted) > 2 {
		t.Fatalf("actual cwd not the trusted folder: %v", trusted)
	}
}

func TestTrustPreparationRetriesConcurrentConfigChange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte("before"), 0600); err != nil {
		t.Fatal(err)
	}
	calls := 0
	err := updateTrustFile(path, func(raw []byte) ([]byte, error) {
		calls++
		if calls == 1 {
			if err := os.WriteFile(path, []byte("after"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		return append(raw, "+trusted"...), nil
	})
	if err != nil || calls != 2 {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
	if raw, _ := os.ReadFile(path); string(raw) != "after+trusted" {
		t.Fatalf("concurrent setting lost: %s", raw)
	}
}

// A delegated Codex resume carries the folder trust flag; the resume parser must
// still find the one resume token and not call the quoted table ambiguous.
func TestDelegatedCodexResumeWithFolderTrustIsNotAmbiguous(t *testing.T) {
	root := t.TempDir()
	cwd := filepath.Join(root, `it's "odd" dir`)
	if err := os.Mkdir(cwd, 0o700); err != nil {
		t.Fatal(err)
	}
	command, err := PrepareDelegatedCommand("codex", "codex resume 019a1234-aaaa-bbbb-cccc-0123456789ab")
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := PrepareDelegatedWorkspace(command, cwd, map[string]string{"HOME": root})
	if err != nil {
		t.Fatal(err)
	}
	token, present, err := ProviderResumeToken("codex", prepared)
	if err != nil || !present || token != "019a1234-aaaa-bbbb-cccc-0123456789ab" {
		t.Fatalf("token=%q present=%v err=%v for %s", token, present, err, prepared)
	}
}

// A .claude.json last saved by Windows PowerShell 5.1 starts with a UTF-8 byte
// order mark. Claude reads it; the trust step failed on it, so Brain's Claude
// started at the folder-trust dialog (seen on Windows 11).
func TestDelegatedClaudeTrustReadsAConfigWithAByteOrderMark(t *testing.T) {
	root := t.TempDir()
	cwd := filepath.Join(root, "work")
	if err := os.Mkdir(cwd, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, ".claude.json")
	if err := os.WriteFile(path, []byte("\xef\xbb\xbf{\"hasCompletedOnboarding\":true}"), 0600); err != nil {
		t.Fatal(err)
	}
	command, _ := PrepareDelegatedCommand("claude", "claude")
	if _, err := PrepareDelegatedWorkspace(command, cwd, map[string]string{"HOME": root, "CLAUDE_CONFIG_DIR": root}); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	var cfg struct {
		Onboarded bool `json:"hasCompletedOnboarding"`
		Projects  map[string]struct {
			Trust bool `json:"hasTrustDialogAccepted"`
		} `json:"projects"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil || !cfg.Onboarded || !cfg.Projects[cwd].Trust {
		t.Fatalf("config = %s, err %v", raw, err)
	}
}

// Node's os.homedir() on Windows is USERPROFILE, whatever HOME says.
func TestClaudeHomeOnWindowsIsUserProfile(t *testing.T) {
	env := map[string]string{"HOME": `C:\msys\home\me`, "USERPROFILE": `C:\Users\me`}
	value := func(key string) string { return env[key] }
	if got := claudeHome("windows", value); got != `C:\Users\me` {
		t.Fatalf("windows home = %q", got)
	}
	if got := claudeHome("linux", value); got != `C:\msys\home\me` {
		t.Fatalf("linux home = %q", got)
	}
	delete(env, "USERPROFILE")
	if got := claudeHome("windows", value); got != `C:\msys\home\me` {
		t.Fatalf("windows without USERPROFILE = %q", got)
	}
}

// codexRefusalRig is a scratch HOME with a Codex config and a work folder.
type codexRefusalRig struct {
	root, home, codexHome, config, cwd string
}

func newCodexRefusalRig(t *testing.T) codexRefusalRig {
	t.Helper()
	root := t.TempDir()
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	rig := codexRefusalRig{root: root, home: filepath.Join(root, "home"), cwd: filepath.Join(root, "repo", "work")}
	rig.codexHome = filepath.Join(rig.home, ".codex")
	rig.config = filepath.Join(rig.codexHome, "config.toml")
	for _, dir := range []string{rig.codexHome, rig.cwd} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// Nothing falls back to the daemon's own HOME or CODEX_HOME.
	t.Setenv("HOME", filepath.Join(root, "daemon-home"))
	t.Setenv("CODEX_HOME", "")
	return rig
}

func (rig codexRefusalRig) record(t *testing.T, levels map[string]string) string {
	t.Helper()
	var config strings.Builder
	config.WriteString("model = \"mine\"\n")
	for dir, level := range levels {
		name, _ := json.Marshal(dir)
		config.WriteString("[projects." + string(name) + "]\ntrust_level = \"" + level + "\"\n")
	}
	if err := os.WriteFile(rig.config, []byte(config.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return config.String()
}

func (rig codexRefusalRig) env() map[string]string {
	return map[string]string{"HOME": rig.home, "CODEX_HOME": rig.codexHome}
}

func delegatedCodexCommand(t *testing.T, command string) string {
	t.Helper()
	prepared, err := PrepareDelegatedCommand("codex", command)
	if err != nil {
		t.Fatal(err)
	}
	return prepared
}

// The 0.4.76 review (PARTIAL.md section 6): a delegated Codex Worker started in
// a folder the person's Codex config records as untrusted carried Mewla's
// per-launch "trusted" for it, so Codex never asked and ran the folder's own
// config, hooks and exec policies. Real Codex 0.177 shows "Open restricted" on
// such a folder and runs past it with that override. Now the launch is refused,
// with the folder and the config named, and the config is left as it was.
func TestDelegatedCodexDoesNotTrustAFolderThePersonRefused(t *testing.T) {
	type launch struct {
		command, cwd string
		env          map[string]string
	}
	cases := []struct {
		name  string
		setup func(t *testing.T, rig codexRefusalRig) (map[string]string, launch)
	}{
		{"the folder itself", func(t *testing.T, rig codexRefusalRig) (map[string]string, launch) {
			return map[string]string{rig.cwd: "untrusted"}, launch{"codex", rig.cwd, rig.env()}
		}},
		{"spelled Untrusted", func(t *testing.T, rig codexRefusalRig) (map[string]string, launch) {
			return map[string]string{rig.cwd: " Untrusted "}, launch{"codex", rig.cwd, rig.env()}
		}},
		{"its real path, started through a symlink", func(t *testing.T, rig codexRefusalRig) (map[string]string, launch) {
			link := filepath.Join(rig.root, "link")
			if err := os.Symlink(rig.cwd, link); err != nil {
				t.Fatal(err)
			}
			return map[string]string{rig.cwd: "untrusted"}, launch{"codex", link, rig.env()}
		}},
		{"the symlink's spelling it is started by", func(t *testing.T, rig codexRefusalRig) (map[string]string, launch) {
			link := filepath.Join(rig.root, "link")
			if err := os.Symlink(rig.cwd, link); err != nil {
				t.Fatal(err)
			}
			return map[string]string{link: "untrusted"}, launch{"codex", link, rig.env()}
		}},
		{"the folder -C names, not the Session's", func(t *testing.T, rig codexRefusalRig) (map[string]string, launch) {
			return map[string]string{rig.cwd: "untrusted"}, launch{joinLaunchTokens([]string{"codex", "-C", rig.cwd}), rig.root, rig.env()}
		}},
		{"the folder --cd names, relative", func(t *testing.T, rig codexRefusalRig) (map[string]string, launch) {
			return map[string]string{rig.cwd: "untrusted"}, launch{"codex --cd repo/work", rig.root, rig.env()}
		}},
		{"CODEX_HOME from an env wrapper (a separate sign-in)", func(t *testing.T, rig codexRefusalRig) (map[string]string, launch) {
			command := "env CODEX_HOME=" + shellquote.Word(rig.codexHome) + " codex"
			return map[string]string{rig.cwd: "untrusted"}, launch{command, rig.cwd, map[string]string{"HOME": filepath.Join(rig.root, "elsewhere")}}
		}},
		{"the home folder's .codex", func(t *testing.T, rig codexRefusalRig) (map[string]string, launch) {
			return map[string]string{rig.cwd: "untrusted"}, launch{"codex", rig.cwd, map[string]string{"HOME": rig.home}}
		}},
		{"the daemon's own CODEX_HOME", func(t *testing.T, rig codexRefusalRig) (map[string]string, launch) {
			t.Setenv("CODEX_HOME", rig.codexHome)
			return map[string]string{rig.cwd: "untrusted"}, launch{"codex", rig.cwd, nil}
		}},
		{"a resume that already carries Mewla's trusted", func(t *testing.T, rig codexRefusalRig) (map[string]string, launch) {
			rig.record(t, nil)
			first, err := PrepareDelegatedWorkspace(delegatedCodexCommand(t, "codex resume 019a1234-aaaa-bbbb-cccc-0123456789ab"), rig.cwd, rig.env())
			if err != nil || trustedByLaunch(t, first)[rig.cwd] != "trusted" {
				t.Fatalf("first launch: %v %s", err, first)
			}
			// The person declines the folder afterwards.
			return map[string]string{rig.cwd: "untrusted"}, launch{first, rig.cwd, rig.env()}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rig := newCodexRefusalRig(t)
			levels, l := tc.setup(t, rig)
			before := rig.record(t, levels)
			command := l.command
			if !strings.Contains(command, CodexFullAuthorizationFlag) {
				command = delegatedCodexCommand(t, command)
			}
			got, err := PrepareDelegatedWorkspace(command, l.cwd, l.env)
			if !errors.Is(err, ErrCodexFolderRefused) || got != "" {
				t.Fatalf("launch = %q, err = %v; want refused", got, err)
			}
			if !strings.Contains(err.Error(), "untrusted") || !strings.Contains(err.Error(), rig.config) {
				t.Fatalf("the refusal does not name the decision and its file: %v", err)
			}
			if after, _ := os.ReadFile(rig.config); string(after) != before {
				t.Fatalf("the person's Codex config changed:\n%s", after)
			}
		})
	}
}

// A config Codex cannot read or parse, or a CODEX_HOME Mewla cannot resolve,
// leaves the decision unknown: the launch is refused, not trusted (Codex 0.177
// does not start on the first two either).
func TestDelegatedCodexRefusesWhenTheDecisionCannotBeRead(t *testing.T) {
	cases := map[string]func(t *testing.T, rig codexRefusalRig) map[string]string{
		"unparsable": func(t *testing.T, rig codexRefusalRig) map[string]string {
			if err := os.WriteFile(rig.config, []byte("[projects\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			return rig.env()
		},
		"unreadable": func(t *testing.T, rig codexRefusalRig) map[string]string {
			if os.Geteuid() == 0 {
				t.Skip("root reads a mode 000 file")
			}
			rig.record(t, nil)
			if err := os.Chmod(rig.config, 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(rig.config, 0o600) })
			return rig.env()
		},
		"a directory": func(t *testing.T, rig codexRefusalRig) map[string]string {
			if err := os.Mkdir(rig.config, 0o700); err != nil {
				t.Fatal(err)
			}
			return rig.env()
		},
		"CODEX_HOME relative": func(t *testing.T, rig codexRefusalRig) map[string]string {
			return map[string]string{"HOME": rig.home, "CODEX_HOME": "codex-home"}
		},
		"CODEX_HOME left to the shell": func(t *testing.T, rig codexRefusalRig) map[string]string {
			return map[string]string{"HOME": rig.home, "CODEX_HOME": "$HOME/.codex"}
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			rig := newCodexRefusalRig(t)
			env := setup(t, rig)
			got, err := PrepareDelegatedWorkspace(delegatedCodexCommand(t, "codex"), rig.cwd, env)
			if !errors.Is(err, ErrCodexFolderRefused) || got != "" {
				t.Fatalf("launch = %q, err = %v; want refused", got, err)
			}
		})
	}
}

// What did not change: a folder with no decision, one recorded trusted,
// another folder, a child or a parent refused, a repository root refused
// (whether or not the folder in it has its own decision), and no config at all
// all get the per-launch trust, and the config is not written.
func TestDelegatedCodexKeepsTrustWhereNothingWasRefused(t *testing.T) {
	cases := map[string]func(t *testing.T, rig codexRefusalRig) (map[string]string, bool){
		"no decision":    func(t *testing.T, rig codexRefusalRig) (map[string]string, bool) { return nil, true },
		"no config file": func(t *testing.T, rig codexRefusalRig) (map[string]string, bool) { return nil, false },
		"recorded trusted": func(t *testing.T, rig codexRefusalRig) (map[string]string, bool) {
			return map[string]string{rig.cwd: "trusted"}, true
		},
		"another folder refused": func(t *testing.T, rig codexRefusalRig) (map[string]string, bool) {
			return map[string]string{filepath.Join(rig.root, "other"): "untrusted", rig.cwd + "-sibling": "untrusted"}, true
		},
		"a child refused": func(t *testing.T, rig codexRefusalRig) (map[string]string, bool) {
			return map[string]string{filepath.Join(rig.cwd, "child"): "untrusted"}, true
		},
		"repository root refused, the folder trusted": func(t *testing.T, rig codexRefusalRig) (map[string]string, bool) {
			repo := filepath.Dir(rig.cwd)
			if err := os.Mkdir(filepath.Join(repo, ".git"), 0o700); err != nil {
				t.Fatal(err)
			}
			return map[string]string{repo: "untrusted", rig.cwd: "trusted"}, true
		},
		// Codex 0.177 applies these through the repository root (probes D and
		// W in the 0.4.76 delegated RESULT.md), but the folder's own trust is
		// unspecified: left to Brain, unchanged here.
		"repository root refused, a folder inside with no decision": func(t *testing.T, rig codexRefusalRig) (map[string]string, bool) {
			repo := filepath.Dir(rig.cwd)
			if err := os.Mkdir(filepath.Join(repo, ".git"), 0o700); err != nil {
				t.Fatal(err)
			}
			return map[string]string{repo: "untrusted"}, true
		},
		"main repository refused, a linked worktree with no decision": func(t *testing.T, rig codexRefusalRig) (map[string]string, bool) {
			main := filepath.Join(rig.root, "main")
			gitDir := filepath.Join(main, ".git", "worktrees", "work")
			if err := os.MkdirAll(gitDir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(gitDir, "commondir"), []byte("../..\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(rig.cwd, ".git"), []byte("gitdir: "+gitDir+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			return map[string]string{main: "untrusted"}, true
		},
		"a parent refused that is not the repository": func(t *testing.T, rig codexRefusalRig) (map[string]string, bool) {
			return map[string]string{filepath.Dir(rig.cwd): "untrusted"}, true
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			rig := newCodexRefusalRig(t)
			levels, write := setup(t, rig)
			before := ""
			if write {
				before = rig.record(t, levels)
			}
			got, err := PrepareDelegatedWorkspace(delegatedCodexCommand(t, "codex"), rig.cwd, rig.env())
			if err != nil {
				t.Fatal(err)
			}
			if trusted := trustedByLaunch(t, got); trusted[rig.cwd] != "trusted" || len(trusted) != 1 {
				t.Fatalf("trust = %v, want the folder", trusted)
			}
			after, readErr := os.ReadFile(rig.config)
			if write && string(after) != before || !write && !errors.Is(readErr, os.ErrNotExist) {
				t.Fatalf("the person's Codex config changed: %q %v", after, readErr)
			}
		})
	}
}
