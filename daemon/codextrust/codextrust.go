// Package codextrust spells Codex's per-launch folder trust.
//
// Codex asks whether a folder is trusted before it loads that folder's own
// config and hooks. The answer normally lives in the user's
// ~/.codex/config.toml; a launch can carry it instead as a config override, so
// Mewla never has to write the user's file. The override must be an inline
// table: the dotted form (-c 'projects."<path>".trust_level=...') is accepted
// but not honoured by Codex 0.163 for a path.
//
// When Codex runs as a TUI attached to an app-server of its own (--remote),
// the app-server is the process that loads folder config and decides about the
// folder; the TUI only shows its question. The override therefore has to reach
// the app-server's command line as well, which Forwarded is for.
//
// Codex 0.172 asks that app-server about a folder whenever its thread would run
// with full access (--dangerously-bypass-approvals-and-sandbox), and its TUI
// stops on "Trust this folder?" until someone answers, even for a folder with
// no config of its own. A hidden launch nobody watches (Brain's host) answers
// it per launch with UntrustedFlag, the answer that grants nothing, and only
// while the person's Codex config holds no decision for that folder
// (Recorded): a decision they made is left to Codex.
package codextrust

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/daoleno/mewla/daemon/shellquote"
)

const key = "projects"

// Value is the TOML inline table that marks each directory trusted. Keys are
// JSON strings, which are valid TOML basic strings.
func Value(dirs ...string) string { return value("trusted", dirs...) }

func value(level string, dirs ...string) string {
	sorted := append([]string(nil), dirs...)
	sort.Strings(sorted)
	var out strings.Builder
	out.WriteString(key + "={")
	for index, dir := range sorted {
		if index > 0 {
			out.WriteString(",")
		}
		name, _ := json.Marshal(dir)
		out.Write(name)
		out.WriteString(`={trust_level="` + level + `"}`)
	}
	out.WriteString("}")
	return out.String()
}

// Flag is the launch option carrying Value, ready to append to a command line.
func Flag(dirs ...string) string { return flag(Value(dirs...)) }

func flag(value string) string { return "--config " + shellquote.Word(value) }

// UntrustedFlag is the launch option that answers Codex's folder question for
// this launch only with "not trusted": the folders' own config, hooks and exec
// policies stay off, as for a folder Codex never asked about, and nothing is
// saved. It trusts nothing.
func UntrustedFlag(dirs ...string) string { return flag(value("untrusted", dirs...)) }

// Recorded says whether the Codex config at configPath holds a trust decision
// (any trust_level) for one of dirs, spelled exactly. A missing file holds
// none. It only reads the file. An unreadable or unparsable file is an error:
// the caller then cannot know and adds nothing.
func Recorded(configPath string, dirs ...string) (bool, error) {
	levels, err := Levels(configPath)
	if err != nil {
		return false, err
	}
	for _, dir := range dirs {
		if levels[dir] != "" {
			return true, nil
		}
	}
	return false, nil
}

// Levels is every folder decision the Codex config at configPath records:
// trust_level by folder, spelled as the file spells it. A missing file records
// none. It only reads the file; an unreadable or unparsable one is an error
// (Codex itself refuses to start on either).
func Levels(configPath string) (map[string]string, error) {
	raw, err := os.ReadFile(configPath)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	var config struct {
		Projects map[string]struct {
			TrustLevel string `toml:"trust_level"`
		} `toml:"projects"`
	}
	if _, err := toml.Decode(string(raw), &config); err != nil {
		return nil, err
	}
	levels := make(map[string]string, len(config.Projects))
	for dir, project := range config.Projects {
		if level := strings.TrimSpace(project.TrustLevel); level != "" {
			levels[dir] = level
		}
	}
	return levels, nil
}

// Refused says whether level is the "untrusted" Codex saves when a person
// declines to trust a folder.
func Refused(level string) bool { return strings.EqualFold(strings.TrimSpace(level), "untrusted") }

// ProjectRoot is the folder whose decision Codex applies to dir when dir has
// none of its own: the working tree of the git repository dir is in, the main
// one for a linked worktree (the parent of `git rev-parse --git-common-dir`,
// its real path). It is "" outside a repository or when the repository's own
// files cannot be read. It reads only .git files; it never runs git.
func ProjectRoot(dir string) string {
	for current := filepath.Clean(dir); ; {
		dotGit := filepath.Join(current, ".git")
		if info, err := os.Stat(dotGit); err == nil {
			common := dotGit
			if !info.IsDir() {
				raw, err := os.ReadFile(dotGit)
				if err != nil {
					return ""
				}
				gitDir, ok := strings.CutPrefix(strings.TrimSpace(string(raw)), "gitdir:")
				if !ok {
					return ""
				}
				gitDir = strings.TrimSpace(gitDir)
				if !filepath.IsAbs(gitDir) {
					gitDir = filepath.Join(current, gitDir)
				}
				common = gitDir
				if raw, err := os.ReadFile(filepath.Join(gitDir, "commondir")); err == nil {
					common = strings.TrimSpace(string(raw))
					if !filepath.IsAbs(common) {
						common = filepath.Join(gitDir, common)
					}
				}
			}
			if real, err := filepath.EvalSymlinks(common); err == nil {
				common = real
			}
			return filepath.Dir(common)
		}
		parent := filepath.Dir(current)
		if parent == current {
			return ""
		}
		current = parent
	}
}

// Forwarded returns, as launch options to append to an app-server command, the
// trust overrides that a Codex TUI command line already carries. It returns
// "" when there are none, and for a command it cannot split.
func Forwarded(tuiArgs string) string {
	fields, ok := shellquote.Fields(tuiArgs)
	if !ok {
		return ""
	}
	var out strings.Builder
	for index := 0; index+1 < len(fields); index++ {
		if (fields[index] == "--config" || fields[index] == "-c") && strings.HasPrefix(fields[index+1], key+"={") {
			out.WriteString(" " + flag(fields[index+1]))
		}
	}
	return out.String()
}
