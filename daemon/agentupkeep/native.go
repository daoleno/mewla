package agentupkeep

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/daoleno/mewla/daemon/agentcopy"
)

var (
	errInstallChanged = errors.New("the installation changed while trying the update")
	errManualUpdate   = errors.New("the target release already exists")
	claudeChannelURL  = "https://downloads.claude.ai/claude-code-releases/%s"
	agyManifestURL    = "https://antigravity-cli-auto-updater-974169037036.us-central1.run.app/manifests/" + runtime.GOOS + "_" + runtime.GOARCH + ".json"
)

func claudeRelease(ctx context.Context, channel string) (string, error) {
	raw, err := fetch(ctx, fmt.Sprintf(claudeChannelURL, channel), 4096)
	if err != nil {
		return "", err
	}
	version := strings.TrimSpace(string(raw))
	if !stable(version) {
		return "", errors.New("Claude Code names no release")
	}
	return version, nil
}

func claudeLatest(ctx context.Context) (string, error) {
	channel, leave := claudePreferences(agentcopy.Copy{})
	if leave != nil {
		return "", errors.New("Claude Code's update channel is not known")
	}
	return claudeRelease(ctx, channel)
}

func agyLatest(ctx context.Context) (string, error) { return releaseAt(ctx, agyManifestURL) }

// A native updater is run on a disposable installation. Both commands write
// state, and Claude will also change the installation method in .claude.json.
// Only the exact file checked there goes into the existing installation.
type nativeUpdate struct {
	copy          agentcopy.Copy
	name, channel string
	original      os.FileInfo
	tried, target string
}

func nativeSource(c agentcopy.Copy, name, channel string) (source, *left) {
	unmanaged := &left{Code: ReasonOtherTool}
	home := homeDir()
	if home == "" || c.Program != filepath.Join(home, ".local", "bin", name) || c.Launcher != c.Program {
		return nil, unmanaged
	}
	info, err := os.Stat(c.Real)
	if err != nil || !info.Mode().IsRegular() {
		return nil, unmanaged
	}
	if name == "claude" {
		if filepath.Dir(c.Real) != filepath.Join(home, ".local", "share", "claude", "versions") || !stable(filepath.Base(c.Real)) || (configured("XDG_DATA_HOME") && personSets("XDG_DATA_HOME") != filepath.Join(home, ".local", "share")) {
			return nil, unmanaged
		}
	} else {
		// A custom launcher at ~/.local/bin/agy belongs to its author. Require
		// evidence of the native updater, and never replace a script or a link.
		if c.Real != c.Program {
			return nil, unmanaged
		}
		lock, err := os.Lstat(filepath.Join(home, ".gemini", "antigravity-cli", "updater", "update.lock"))
		if err != nil || !lock.Mode().IsRegular() {
			if nativeProgram(c.Real) {
				return nil, &left{Code: ReasonOtherTool, Command: "agy update"}
			}
			return nil, unmanaged
		}
	}
	if !nativeProgram(c.Real) {
		return nil, unmanaged
	}
	s := &nativeUpdate{copy: c, name: name, channel: channel, original: info}
	if !writable(filepath.Dir(c.Program)) || !writable(filepath.Dir(c.Real)) || !writable(c.Real) {
		return nil, &left{Code: ReasonNotWritable}
	}
	return s, nil
}

func nativeProgram(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var magic [4]byte
	if _, err = f.Read(magic[:]); err != nil {
		return false
	}
	switch string(magic[:]) {
	case "\x7fELF", "\xcf\xfa\xed\xfe", "\xca\xfe\xba\xbe", "\xca\xfe\xba\xbf":
		return true
	}
	return false
}

func (s *nativeUpdate) Command() string { return s.name + " update" }
func (*nativeUpdate) Tidy()             {}
func (s *nativeUpdate) Keeps() (string, []string) {
	paths := []string{s.copy.Program}
	if s.target != "" {
		paths = append(paths, s.target)
	}
	return s.copy.Root, paths
}

func (s *nativeUpdate) Latest(ctx context.Context) (string, error) {
	if s.name == "claude" {
		return claudeRelease(ctx, s.channel)
	}
	return agyLatest(ctx)
}

func (s *nativeUpdate) Stage(ctx context.Context, dir, version string) (string, error) {
	home := filepath.Join(dir, "install")
	bin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		return "", err
	}
	program := filepath.Join(bin, s.name)
	old := program
	if s.name == "claude" {
		s.target = filepath.Join(filepath.Dir(s.copy.Real), version)
		if present(s.target) {
			return "", errManualUpdate
		}
		old = filepath.Join(home, ".local", "share", "claude", "versions", filepath.Base(s.copy.Real))
		if err := os.MkdirAll(filepath.Dir(old), 0700); err != nil {
			return "", err
		}
		if err := os.Symlink(old, program); err != nil {
			return "", err
		}
		if err := os.Mkdir(filepath.Join(home, ".claude"), 0700); err != nil {
			return "", err
		}
		if err := os.WriteFile(filepath.Join(home, ".claude", "settings.json"), []byte(fmt.Sprintf(`{"autoUpdatesChannel":%q}`, s.channel)), 0600); err != nil {
			return "", err
		}
	}
	if err := copyFile(s.copy.Real, old, 0755); err != nil {
		return "", err
	}
	env := trialEnv(home, bin+":/usr/bin:/bin", "DISABLE_TELEMETRY=1")
	if _, err := tool(ctx, installTimeout, env, program, "update"); err != nil {
		return "", err
	}
	tried, err := filepath.EvalSymlinks(program)
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(tried, home+"/") || !nativeProgram(tried) {
		return "", errors.New("the updater did not leave a native program in its trial folder")
	}
	s.tried = tried
	return program, nil
}

func (s *nativeUpdate) Install(_ context.Context, _ string, version string) error {
	current, err := os.Stat(s.copy.Program)
	if err != nil || !os.SameFile(current, s.original) || s.tried == "" || !stable(version) {
		return errInstallChanged
	}
	if s.name == "agy" {
		return moveInto(s.tried, s.copy.Program)
	}
	// Never overwrite a release that appeared during the trial. The old file
	// remains in versions. A rollback restores its link and removes our file.
	target := s.target
	if target != filepath.Join(filepath.Dir(s.copy.Real), version) || present(target) {
		return errManualUpdate
	}
	file, err := os.CreateTemp(filepath.Dir(target), ".mewla-claude-*")
	if err != nil {
		return err
	}
	tmp := file.Name()
	defer os.Remove(tmp)
	if err := file.Close(); err != nil {
		return err
	}
	if err := moveInto(s.tried, tmp); err != nil {
		return err
	}
	if err := os.Link(tmp, target); err != nil {
		if errors.Is(err, os.ErrExist) {
			return errInstallChanged
		}
		return err
	}
	if err := relink(target, s.copy.Program); err != nil {
		_ = os.Remove(target)
		return err
	}
	return nil
}

// These updates need the trial's files or its verified cask metadata.
// Never fall through to an unscoped invocation of the original command.
func isolatedUpdate(src source) bool {
	switch src.(type) {
	case *nativeUpdate, *agentCask:
		return true
	}
	return false
}

func sameSource(before, after source) bool {
	switch a := before.(type) {
	case *nativeUpdate:
		b, ok := after.(*nativeUpdate)
		return ok && a.channel == b.channel && os.SameFile(a.original, b.original)
	case *agentCask:
		b, ok := after.(*agentCask)
		return ok && a.installed == b.installed && a.cask == b.cask
	}
	return false
}
