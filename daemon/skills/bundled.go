package skills

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// Skills Mewla ships: each folder under bundled/ is one Skill, installed into
// the global Skills root of every agent this home has, so any agent Mewla
// starts (and any the person starts) can use it with no setup.
//
//go:embed bundled
var bundledFS embed.FS

// bundledMewlaToken in a bundled Skill's files is replaced by the command
// that runs this Mewla.
const bundledMewlaToken = "__MEWLA__"

// bundledMarker marks a Skill folder Mewla wrote; its content is the hash of
// what was written. A folder without it is the person's own and is never
// touched, and a marked folder whose files no longer match the hash was
// edited by the person and is left as it is.
const bundledMarker = ".mewla-bundled"

// BundledOptions says where to install.
type BundledOptions struct {
	Home string
	Env  EnvResolver
	// StateDir keeps the record of what was installed, so a Skill the person
	// removed is not put back.
	StateDir string
	// Mewla is the command a Skill runs Mewla with.
	Mewla string
}

// BundledResult is what happened to one Skill in one agent's root.
type BundledResult struct {
	Agent  Agent
	Skill  string
	Path   string
	Action string // installed, updated, current, kept (the person's own or edited), removed (by the person)
	Err    error
}

type bundledRecord struct {
	Installed map[string]string `json:"installed"`
}

// MewlaCommand is how a bundled Skill names this Mewla: "mewla" when that is
// this executable on PATH, else the executable's path, quoted when needed.
func MewlaCommand(executable string) string {
	if resolved, err := filepath.EvalSymlinks(executable); err == nil {
		executable = resolved
	}
	if found, err := exec.LookPath("mewla"); err == nil {
		if resolved, err := filepath.EvalSymlinks(found); err == nil && resolved == executable {
			return "mewla"
		}
	}
	if strings.ContainsAny(executable, " '\"$`\\") && filepath.Separator == '/' {
		return "'" + strings.ReplaceAll(executable, "'", `'\''`) + "'"
	}
	if strings.ContainsAny(executable, " ") {
		return `"` + executable + `"`
	}
	return executable
}

// bundledSkills reads the shipped Skills with the Mewla command filled in.
func bundledSkills(mewla string) (map[string]map[string][]byte, error) {
	out := map[string]map[string][]byte{}
	err := fs.WalkDir(bundledFS, "bundled", func(p string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		rel := strings.TrimPrefix(p, "bundled/")
		name, file, ok := strings.Cut(rel, "/")
		if !ok {
			return nil
		}
		content, err := bundledFS.ReadFile(p)
		if err != nil {
			return err
		}
		if out[name] == nil {
			out[name] = map[string][]byte{}
		}
		out[name][file] = []byte(strings.ReplaceAll(string(content), bundledMewlaToken, mewla))
		return nil
	})
	return out, err
}

func filesHash(files map[string][]byte) string {
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	h := sha256.New()
	for _, name := range names {
		fmt.Fprintf(h, "%s\x00%d\x00", name, len(files[name]))
		h.Write(files[name])
	}
	return hex.EncodeToString(h.Sum(nil))
}

// readSkillFolder reads a Skill folder's regular files but the marker, or
// false when it holds anything else (a link, a folder too deep, a huge file).
func readSkillFolder(dir string) (map[string][]byte, bool) {
	files := map[string][]byte{}
	ok := true
	_ = filepath.WalkDir(dir, func(p string, entry fs.DirEntry, err error) error {
		if err != nil {
			ok = false
			return fs.SkipAll
		}
		if p == dir {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		rel = filepath.ToSlash(rel)
		if entry.IsDir() {
			return nil
		}
		if rel == bundledMarker {
			return nil
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 || len(files) > 64 {
			ok = false
			return fs.SkipAll
		}
		content, err := os.ReadFile(p)
		if err != nil {
			ok = false
			return fs.SkipAll
		}
		files[rel] = content
		return nil
	})
	return files, ok
}

// agentHome is the folder an agent keeps its settings in; a Skill is only
// installed for an agent whose home exists (the agent is installed and ran).
func agentHome(skillsRoot string) string { return filepath.Dir(skillsRoot) }

// InstallBundled installs or updates the shipped Skills in every present
// agent's global Skills root. It never touches a folder it did not write, a
// folder the person edited, or a Skill the person removed.
func InstallBundled(options BundledOptions) []BundledResult {
	env := options.Env
	if env == nil {
		env = osEnvResolver()
	}
	skills, err := bundledSkills(options.Mewla)
	if err != nil {
		return []BundledResult{{Err: err}}
	}
	recordPath := filepath.Join(options.StateDir, "skills", "bundled.json")
	record := bundledRecord{Installed: map[string]string{}}
	if raw, err := os.ReadFile(recordPath); err == nil {
		_ = json.Unmarshal(raw, &record)
		if record.Installed == nil {
			record.Installed = map[string]string{}
		}
	}
	names := make([]string, 0, len(skills))
	for name := range skills {
		names = append(names, name)
	}
	sort.Strings(names)
	var results []BundledResult
	changed := false
	seenRoots := map[string]bool{}
	for _, agent := range supportedAgents {
		root := globalSkillsDir(Adapters[agent], options.Home, env)
		if seenRoots[root] {
			continue
		}
		seenRoots[root] = true
		if info, err := os.Stat(agentHome(root)); err != nil || !info.IsDir() {
			continue
		}
		for _, name := range names {
			files := skills[name]
			want := filesHash(files)
			target := filepath.Join(root, name)
			result := BundledResult{Agent: agent, Skill: name, Path: target}
			result.Action, result.Err = installOne(root, target, files, want, record.Installed[target] != "")
			if result.Action == "installed" || result.Action == "updated" || result.Action == "current" {
				if record.Installed[target] != want {
					record.Installed[target] = want
					changed = true
				}
			}
			results = append(results, result)
		}
	}
	if changed {
		if raw, err := json.MarshalIndent(record, "", " "); err == nil {
			if err := os.MkdirAll(filepath.Dir(recordPath), 0o700); err == nil {
				tmp := recordPath + ".tmp"
				if os.WriteFile(tmp, raw, 0o600) == nil {
					_ = os.Rename(tmp, recordPath)
				}
			}
		}
	}
	return results
}

func installOne(root, target string, files map[string][]byte, want string, installedBefore bool) (string, error) {
	info, err := os.Lstat(target)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if installedBefore {
			return "removed", nil
		}
		if err := writeSkillFolder(root, target, files, want); err != nil {
			return "", err
		}
		return "installed", nil
	case err != nil:
		return "", err
	case !info.IsDir():
		return "kept", nil
	}
	marker, err := os.ReadFile(filepath.Join(target, bundledMarker))
	if err != nil {
		return "kept", nil
	}
	written := strings.TrimSpace(string(marker))
	have, ok := readSkillFolder(target)
	if !ok || filesHash(have) != written {
		return "kept", nil
	}
	if written == want {
		if info.Mode().Perm() == 0o700 {
			// Written private by an earlier Mewla.
			_ = os.Chmod(target, 0o755)
		}
		return "current", nil
	}
	if err := writeSkillFolder(root, target, files, want); err != nil {
		return "", err
	}
	return "updated", nil
}

// writeSkillFolder writes the Skill beside its place and swaps it in, so an
// agent reading the root never sees half a Skill.
func writeSkillFolder(root, target string, files map[string][]byte, hash string) error {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	staging, err := os.MkdirTemp(root, "."+filepath.Base(target)+".mewla-new-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	// MkdirTemp makes a private folder; a Skill is read like the root around it.
	if err := os.Chmod(staging, 0o755); err != nil {
		return err
	}
	for name, content := range files {
		dest := filepath.Join(staging, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return err
		}
		mode := os.FileMode(0o644)
		if path.Ext(name) == ".sh" {
			mode = 0o755
		}
		if err := os.WriteFile(dest, content, mode); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(staging, bundledMarker), []byte(hash+"\n"), 0o644); err != nil {
		return err
	}
	if _, err := os.Lstat(target); err == nil {
		old := filepath.Join(root, "."+filepath.Base(target)+".mewla-old-"+hash[:8])
		_ = os.RemoveAll(old)
		if err := os.Rename(target, old); err != nil {
			return err
		}
		defer os.RemoveAll(old)
	}
	return os.Rename(staging, target)
}
