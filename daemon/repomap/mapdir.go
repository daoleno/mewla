package repomap

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Files of one map folder.
const (
	FactsFile    = "facts.json"
	DigestFile   = "digest.md"
	JudgmentFile = "map.json"
	PageFile     = "index.html"
	// RenderFile records the commit the page (and so map.json) was last
	// rendered against: a refresh reports changes since then.
	RenderFile = "render.json"
	// SourceDir holds the clone of a repository named by URL.
	SourceDir = "source"
	// cloneDepth bounds a URL clone's history: enough for churn and
	// authorship over the history window of an active repository.
	cloneDepth = 600
)

var (
	shorthandRepo = regexp.MustCompile(`^(github\.com|gitlab\.com|codeberg\.org)/[\w.\-]+/[\w.\-]+$`)
	slugUnsafe    = regexp.MustCompile(`[^A-Za-z0-9._-]+`)
)

// Target is a repository to map: a folder, or a remote cloned into the map
// folder.
type Target struct {
	Source string
	URL    string
	Root   string
	Dir    string
}

// IsRemote says whether a source names a repository by URL.
func IsRemote(source string) bool {
	return strings.HasPrefix(source, "https://") || strings.HasPrefix(source, "http://") ||
		strings.HasPrefix(source, "git@") || strings.HasPrefix(source, "ssh://") || shorthandRepo.MatchString(source)
}

// Resolve finds a source's map folder under mapsRoot (or out, when given).
func Resolve(source, mapsRoot, out string) (Target, error) {
	source = strings.TrimSpace(source)
	if source == "" {
		return Target{}, errors.New("name a repository: a folder or a URL")
	}
	t := Target{Source: source}
	var slug string
	if IsRemote(source) {
		t.URL = source
		if shorthandRepo.MatchString(source) {
			t.URL = "https://" + source
		}
		t.URL = strings.TrimSuffix(strings.TrimSuffix(t.URL, "/"), ".git")
		parts := strings.Split(strings.TrimPrefix(strings.SplitN(t.URL, "://", 2)[len(strings.SplitN(t.URL, "://", 2))-1], "git@"), "/")
		name := parts[len(parts)-1]
		if len(parts) >= 2 {
			name = parts[len(parts)-2] + "-" + name
		}
		slug = slugFor(name, t.URL)
	} else {
		abs, err := filepath.Abs(source)
		if err != nil {
			return Target{}, err
		}
		if resolved, err := filepath.EvalSymlinks(abs); err == nil {
			abs = resolved
		}
		info, err := os.Stat(abs)
		if err != nil || !info.IsDir() {
			return Target{}, fmt.Errorf("%s is not a folder", abs)
		}
		t.Root = abs
		slug = slugFor(filepath.Base(abs), abs)
	}
	t.Dir = out
	if t.Dir == "" {
		t.Dir = filepath.Join(mapsRoot, slug)
	}
	abs, err := filepath.Abs(t.Dir)
	if err != nil {
		return Target{}, err
	}
	t.Dir = abs
	if canonical := canonicalPath(t.Dir); t.Root != "" && (canonical == t.Root || strings.HasPrefix(canonical, t.Root+string(filepath.Separator))) {
		return Target{}, fmt.Errorf("the map folder %s is inside the repository; a map never writes into the repository it maps", t.Dir)
	}
	if t.URL != "" {
		t.Root = filepath.Join(t.Dir, SourceDir)
	}
	return t, nil
}

// canonicalPath resolves the links of a path's longest existing ancestor, so
// a folder not made yet compares with resolved paths (macOS /var is a link).
func canonicalPath(p string) string {
	rest := ""
	for current := p; ; current = filepath.Dir(current) {
		if resolved, err := filepath.EvalSymlinks(current); err == nil {
			return filepath.Join(resolved, rest)
		}
		if filepath.Dir(current) == current {
			return p
		}
		rest = filepath.Join(filepath.Base(current), rest)
	}
}

func slugFor(name, identity string) string {
	sum := sha256.Sum256([]byte(identity))
	name = strings.Trim(slugUnsafe.ReplaceAllString(name, "-"), "-.")
	if name == "" {
		name = "repo"
	}
	return name + "-" + hex.EncodeToString(sum[:])[:8]
}

// Fetch clones a remote repository into its map folder, or brings an earlier
// clone to the remote's current default branch. It only writes inside the
// map folder.
func (t Target) Fetch(ctx context.Context) error {
	if t.URL == "" {
		return nil
	}
	if err := os.MkdirAll(t.Dir, 0o755); err != nil {
		return err
	}
	git := func(dir string, args ...string) error {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
		}
		return nil
	}
	depth := fmt.Sprintf("--depth=%d", cloneDepth)
	if _, err := os.Stat(filepath.Join(t.Root, ".git")); err == nil {
		if err := git(t.Root, "fetch", "--quiet", depth, "origin", "HEAD"); err != nil {
			return err
		}
		return git(t.Root, "reset", "--quiet", "--hard", "FETCH_HEAD")
	}
	return git(t.Dir, "clone", "--quiet", "--single-branch", "--no-tags", depth, t.URL, SourceDir)
}

// LoadFacts reads a map folder's facts, or nil when there are none.
func LoadFacts(dir string) (*Facts, error) {
	raw, err := os.ReadFile(filepath.Join(dir, FactsFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var facts Facts
	if err := json.Unmarshal(raw, &facts); err != nil {
		return nil, fmt.Errorf("read %s: %w", FactsFile, err)
	}
	return &facts, nil
}

// LoadJudgment reads a map folder's map.json, or nil when there is none.
func LoadJudgment(dir string) (*Judgment, error) {
	raw, err := os.ReadFile(filepath.Join(dir, JudgmentFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var j Judgment
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&j); err != nil {
		return nil, fmt.Errorf("read %s: %w", JudgmentFile, err)
	}
	return &j, nil
}

func writeFileAtomic(path string, content []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".repo-map-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(content); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// ScanResult is what one scan did.
type ScanResult struct {
	Target    Target
	Facts     *Facts
	Unchanged bool
	Took      time.Duration
}

// Run scans a target into its map folder. A map of the same commit (clean
// working tree, same facts version) is kept as it is; otherwise facts.json
// and digest.md are written again, with what changed since the last map.
func Run(ctx context.Context, t Target, force bool) (ScanResult, error) {
	started := time.Now()
	if err := os.MkdirAll(t.Dir, 0o755); err != nil {
		return ScanResult{}, err
	}
	if err := t.Fetch(ctx); err != nil {
		return ScanResult{}, err
	}
	previous, _ := LoadFacts(t.Dir)
	facts, err := Scan(ScanOptions{Context: ctx, Root: t.Root, Source: t.Source})
	if err != nil {
		return ScanResult{}, err
	}
	result := ScanResult{Target: t, Facts: facts}
	if previous != nil && !force && previous.Version == FactsVersion && previous.Repo.Commit != "" &&
		previous.Repo.Commit == facts.Repo.Commit && !facts.Repo.Dirty && !previous.Repo.Dirty {
		result.Facts, result.Unchanged = previous, true
		result.Took = time.Since(started)
		return result, writeDigest(t.Dir, previous)
	}
	if previous != nil {
		since := previous
		if rendered := renderedCommit(t.Dir); rendered != "" && rendered != previous.Repo.Commit {
			since = &Facts{Version: previous.Version, Repo: RepoInfo{Commit: rendered}, Files: previous.Files, Modules: previous.Modules}
		}
		facts.Changes = changesSince(ctx, t.Root, since, facts)
	}
	raw, err := json.MarshalIndent(facts, "", " ")
	if err != nil {
		return ScanResult{}, err
	}
	if err := writeFileAtomic(filepath.Join(t.Dir, FactsFile), raw); err != nil {
		return ScanResult{}, err
	}
	result.Took = time.Since(started)
	return result, writeDigest(t.Dir, facts)
}

func changesSince(ctx context.Context, root string, previous, facts *Facts) *ChangeSince {
	change := &ChangeSince{From: previous.Repo.Commit}
	before, now := map[string]bool{}, map[string]bool{}
	for _, m := range previous.Modules {
		before[m.ID] = true
	}
	for _, m := range facts.Modules {
		now[m.ID] = true
		if !before[m.ID] {
			change.NewModules = append(change.NewModules, m.ID)
		}
	}
	for _, m := range previous.Modules {
		if !now[m.ID] {
			change.GoneModules = append(change.GoneModules, m.ID)
		}
	}
	if previous.Repo.Commit == "" || facts.Repo.Commit == "" {
		change.Full = true
		return change
	}
	files, ok := gitRunner{ctx: ctx, root: root}.changedFiles(previous.Repo.Commit)
	if !ok {
		change.Full = true
		return change
	}
	moduleOf := map[string]string{}
	for _, f := range facts.Files {
		moduleOf[f.Path] = f.Module
	}
	for _, f := range previous.Files {
		if _, ok := moduleOf[f.Path]; !ok {
			moduleOf[f.Path] = f.Module
		}
	}
	seen := map[string]bool{}
	change.Files = files
	for _, f := range files {
		if m := moduleOf[f]; m != "" && !seen[m] {
			seen[m] = true
			change.Modules = append(change.Modules, m)
		}
	}
	return change
}

// RenderRecord is render.json.
type RenderRecord struct {
	Commit     string         `json:"commit"`
	RenderedAt string         `json:"rendered_at"`
	Checks     map[string]int `json:"checks"`
}

func renderedCommit(dir string) string {
	raw, err := os.ReadFile(filepath.Join(dir, RenderFile))
	if err != nil {
		return ""
	}
	var record RenderRecord
	if json.Unmarshal(raw, &record) != nil {
		return ""
	}
	return record.Commit
}

func writeDigest(dir string, facts *Facts) error {
	judgment, err := LoadJudgment(dir)
	if err != nil {
		judgment = nil
	}
	return writeFileAtomic(filepath.Join(dir, DigestFile), []byte(Digest(dir, facts, judgment)))
}
