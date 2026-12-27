//go:build !windows

package agentupkeep

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/agentcopy"
)

func updateHome(t *testing.T) string {
	t.Helper()
	home := personHome(t)
	for _, name := range []string{"AGY_CLI_DISABLE_AUTO_UPDATE", "DISABLE_AUTOUPDATER", "DISABLE_UPDATES", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC", "CLAUDE_CODE_PACKAGE_MANAGER_AUTO_UPDATE", "CLAUDE_CONFIG_DIR", "HOMEBREW_NO_AUTO_UPDATE", "HOMEBREW_CASK_OPTS", "HOMEBREW_NO_INSTALL_FROM_API"} {
		t.Setenv(name, "")
	}
	swap(t, &managedClaude, []string{filepath.Join(home, "etc", "claude-code")})
	return home
}

func TestUserUpdateChoicesTakePrecedenceOverRetry(t *testing.T) {
	for _, tc := range []struct{ id, variable, file, value, reason string }{
		{"claude", "DISABLE_UPDATES", "", "", ReasonTurnedOff},
		{"claude", "DISABLE_AUTOUPDATER", "", "", ReasonTurnedOff},
		{"claude", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC", "", "", ReasonTurnedOff},
		{"claude", "CLAUDE_CONFIG_DIR", "", "", ReasonManaged},
		{"claude", "", ".claude/settings.json", `{"env":{"DISABLE_AUTOUPDATER":"1"}}`, ReasonTurnedOff},
		{"claude", "", ".claude.json", `{"autoUpdates":false}`, ReasonTurnedOff},
		{"claude", "", ".claude/settings.json", `{"requiredMaximumVersion":"2.1.354"}`, ReasonPinned},
		{"claude", "", ".claude/settings.json", `{"minimumVersion":"2.1.354"}`, ReasonPinned},
		{"claude", "", ".claude/settings.json", `{"autoUpdatesChannel":"custom"}`, ReasonManaged},
		{"claude", "", ".claude/settings.json", `{`, ReasonSettings},
		{"claude", "", "etc/claude-code/managed-settings.d/org.json", `{}`, ReasonManaged},
		{"agy", "AGY_CLI_DISABLE_AUTO_UPDATE", "", "", ReasonTurnedOff},
		{"agy", "", ".gemini/antigravity-cli/settings.json", `{"disableAutoUpdate":true}`, ReasonTurnedOff},
		{"agy", "", ".gemini/antigravity-cli/settings.json", `{"updateChannel":"managed"}`, ReasonManaged},
		{"agy", "", ".gemini/antigravity-cli/settings.json", `{"pinnedVersion":"1.6.3"}`, ReasonPinned},
		{"agy", "", ".gemini/antigravity-cli/settings.json", `bad`, ReasonSettings},
	} {
		t.Run(tc.id+" "+tc.variable+tc.file, func(t *testing.T) {
			home := updateHome(t)
			if tc.variable != "" {
				t.Setenv(tc.variable, "1")
			}
			if tc.file != "" {
				put(t, filepath.Join(home, tc.file), tc.value, 0600)
			}
			bin := filepath.Join(home, ".local", "bin")
			program := filepath.Join(bin, tc.id)
			put(t, program, selfUpdating("", "1.0.0", "exit 1"), 0755)
			k := ownKeeper(t, tc.id, home, bin)
			k.newest = func(context.Context) (string, error) { t.Fatal("asked for a release against policy"); return "", nil }
			k.Retry()
			k.Pass(context.Background())
			if got := k.status(); got.Reason != tc.reason || got.Version != "1.0.0" || asked(home) != "" {
				t.Fatalf("%+v, asked %q", got, asked(home))
			}
		})
	}
}

func TestNativeChannelAndOwnership(t *testing.T) {
	home := updateHome(t)
	settings := filepath.Join(home, ".claude", "settings.json")
	put(t, settings, `{"autoUpdatesChannel":"stable"}`, 0600)
	if channel, why := claudePreferences(agentcopy.Copy{}); channel != "stable" || why != nil {
		t.Fatal(channel, why)
	}
	for _, id := range []string{"agy", "claude"} {
		bin := filepath.Join(home, ".local", "bin")
		program := filepath.Join(bin, id)
		put(t, program, says("", "1.0.0"), 0755)
		k := ownKeeper(t, id, home, bin)
		c, err := k.resolve(id)
		if err != nil {
			t.Fatal(err)
		}
		if src, leave := k.source(c, bin); src != nil || leave == nil {
			t.Fatal("a custom launcher would be replaced")
		}
	}
	for _, manager := range []agentcopy.Manager{agentcopy.NPM, agentcopy.Bun, agentcopy.PNPM, agentcopy.App, agentcopy.Mise, agentcopy.Asdf, agentcopy.Volta, agentcopy.Unknown} {
		src, leave := claudeSource(agentcopy.Copy{Manager: manager, Package: "@anthropic-ai/claude-code"}, "")
		if src != nil || leave == nil || strings.Contains(leave.Command, "sudo") {
			t.Fatalf("%s: %+v", manager, leave)
		}
	}
}

func TestUnchangedNativeCopyGetsADayEvenAcrossRestarts(t *testing.T) {
	home := updateHome(t)
	site, _ := releases(t, "2.1.358", "")
	swap(t, &claudeChannelURL, site+"/%s")
	bin := filepath.Join(home, ".local", "bin")
	old := filepath.Join(home, ".local", "share", "claude", "versions", "2.1.354")
	put(t, old, "\x7fELF", 0755)
	if err := os.MkdirAll(bin, 0755); err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(bin, "claude")
	if err := os.Symlink(old, program); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	state := t.TempDir()
	version := "2.1.354"
	pass := func() *keeper {
		k := ownKeeper(t, "claude", home, bin)
		k.rec = openBook(state).records["claude"]
		k.book = openBook(state)
		k.version = func(context.Context, string, []string) (string, error) { return version, nil }
		k.now = func() time.Time { return now }
		k.opts.AtWork = func(string) bool { return true }
		k.Retry()
		k.Pass(context.Background())
		return k
	}
	if k := pass(); k.rec.BehindSince.IsZero() || k.status().Waiting {
		t.Fatal(k.rec)
	}
	now = now.Add(23 * time.Hour)
	if pass().status().Waiting {
		t.Fatal("asked the native updater too early")
	}
	now = now.Add(2 * time.Hour)
	if !pass().status().Waiting {
		t.Fatal("did not wait for running work after a day behind")
	}
	version = "2.1.358"
	if k := pass(); k.status().Waiting || !k.rec.BehindSince.IsZero() {
		t.Fatal("did not notice the native updater")
	}
}

func TestNativeUpdateNeverReplacesAChangedFile(t *testing.T) {
	home := updateHome(t)
	program := filepath.Join(home, ".local", "bin", "agy")
	put(t, program, "\x7fELF-old", 0755)
	put(t, filepath.Join(home, ".gemini", "antigravity-cli", "updater", "update.lock"), "", 0600)
	c := agentcopy.Copy{Manager: agentcopy.Installer, Launcher: program, Program: program, Real: program, Root: filepath.Dir(program)}
	src, leave := agySource(c, "")
	if leave != nil {
		t.Fatal(leave)
	}
	native := src.(*nativeUpdate)
	native.tried = filepath.Join(home, "tried")
	put(t, native.tried, "new", 0755)
	put(t, program+".user", "user", 0755)
	if err := os.Rename(program+".user", program); err != nil {
		t.Fatal(err)
	}
	if err := native.Install(context.Background(), "", "1.6.4"); err == nil {
		t.Fatal("replaced a user change")
	}
	if b, err := os.ReadFile(program); err != nil || string(b) != "user" {
		t.Fatal(string(b), err)
	}
}

func TestAntigravityBrainStaysOnTheRunningConversation(t *testing.T) {
	c := newBrainComputer()
	c.brain.Agent = "antigravity"
	k := New(Options{StateDir: t.TempDir(), Brain: func() (Brain, bool) { return c.brain, true }, MoveBrain: func(session, _ string) { c.moved <- session }}).agent("agy")
	k.resolve = func(string) (agentcopy.Copy, error) {
		t.Fatal("tried to move an unproven conversation")
		return agentcopy.Copy{}, errors.New("not reached")
	}
	k.followBrain(context.Background())
	c.movedNow(t, false, "without a signed-in resume")
}

func TestConcurrentNativeUpdateIsNotUndone(t *testing.T) {
	c := &computer{t: t, installed: "2.1.351", latest: "2.1.352"}
	k := c.keeper(t.TempDir())
	saved, err := keep(c.Keeps())
	if err != nil {
		t.Fatal(err)
	}
	copy := agentcopy.Copy{Launcher: c.file(), Program: c.file(), Real: c.file(), Manager: agentcopy.Installer}
	r := record{Copy: copy, Version: c.installed, Installing: &installing{Copy: copy, From: c.installed, To: c.latest, Kept: saved}}
	mustSucceed(t, k.keepRecord(r))
	c.put("2.1.358")
	k.check = func(context.Context, trial) (verdict, error) {
		t.Fatal("tested a concurrent update as our install")
		return verdict{}, nil
	}
	k.mend(context.Background(), k.path(), &r)
	if c.installed != "2.1.358" || r.Installing == nil || !present(saved.Dir) || r.Reason != ReasonRecovery || r.RetryAt.IsZero() {
		t.Fatalf("concurrent install disturbed: %+v", r)
	}
}

func TestExternalPrintAndUpdateCommandsHoldBackTheSwap(t *testing.T) {
	c := agentcopy.Copy{}
	for _, tc := range []struct {
		outside func(agentcopy.Copy, bool, string) hold
		argv    []string
	}{
		{claudeOutside, []string{"/bin/claude", "--print", "hello"}},
		{claudeOutside, []string{"claude", "update"}},
		{agyOutside, []string{"agy", "-p", "hello"}},
		{agyOutside, []string{"/brew/antigravity", "remote-control", "start"}},
	} {
		swap(t, &processes, func(match func([]string) bool) ([]process, bool) {
			if match(tc.argv) {
				return []process{{args: tc.argv}}, true
			}
			return nil, true
		})
		if tc.outside(c, false, "") != turn {
			t.Fatalf("missed %q", tc.argv)
		}
	}
}
