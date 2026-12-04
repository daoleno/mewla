package repomap

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// maxFileBytes bounds one file read: a source file larger than this is almost
// always generated or data, and counts as generated.
const maxFileBytes = 1 << 20

// ScanOptions says what to scan.
type ScanOptions struct {
	Context context.Context
	// Root is the repository's working tree; Source is what the person named
	// (a path or a URL).
	Root   string
	Source string
	Now    func() time.Time
}

// skipDirs are folders that are never the repository's own code.
var skipDirs = map[string]bool{
	"node_modules": true, "vendor": true, "third_party": true, "third-party": true,
	"dist": true, "build": true, "out": true, "target": true, ".next": true, ".nuxt": true,
	".git": true, "__pycache__": true, ".venv": true, "venv": true, ".tox": true,
	"Pods": true, ".gradle": true, ".dart_tool": true, "coverage": true, ".turbo": true,
	"bower_components": true, ".yarn": true, ".pnpm-store": true, "DerivedData": true,
}

var lockFiles = map[string]bool{
	"package-lock.json": true, "yarn.lock": true, "pnpm-lock.yaml": true, "bun.lock": true, "bun.lockb": true,
	"Cargo.lock": true, "go.sum": true, "poetry.lock": true, "uv.lock": true, "Gemfile.lock": true,
	"composer.lock": true, "Package.resolved": true, "flake.lock": true,
}

// scannedFile is a file as read during the scan; content is kept only for
// source files whose imports are read.
type scannedFile struct {
	File
	lang      language
	generated bool
	content   []byte
}

// Scan observes a repository. It only reads: git runs without optional locks
// and no build tool runs.
func Scan(options ScanOptions) (*Facts, error) {
	ctx := options.Context
	if ctx == nil {
		ctx = context.Background()
	}
	root, err := filepath.Abs(options.Root)
	if err != nil {
		return nil, err
	}
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("%s is not a folder", root)
	}
	now := time.Now
	if options.Now != nil {
		now = options.Now
	}
	g := gitRunner{ctx: ctx, root: root}
	repo := RepoInfo{Name: filepath.Base(root), Root: root, Source: options.Source}
	if repo.Source == "" {
		repo.Source = root
	}
	var paths []string
	if top, err := g.output("rev-parse", "--show-toplevel"); err == nil && sameDir(strings.TrimSpace(top), root) {
		repo.Git = true
		paths, err = g.lsFiles()
		if err != nil {
			return nil, err
		}
		g.describe(&repo)
	} else {
		paths, err = walkFiles(root)
		if err != nil {
			return nil, err
		}
	}
	if repo.WebURL != "" {
		repo.Name = path.Base(repo.WebURL)
	}
	generatedAttr := map[string]bool{}
	if repo.Git {
		generatedAttr = g.linguistGenerated(paths)
	}
	files := readFiles(ctx, root, paths, generatedAttr)
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	facts := &Facts{Version: FactsVersion, GeneratedAt: now().UTC().Format(time.RFC3339), Repo: repo}
	tracked := make(map[string]bool, len(paths))
	for _, p := range paths {
		tracked[p] = true
	}
	var code, tests []*scannedFile
	langs := map[string]*LangStat{}
	for _, f := range files {
		if f.generated {
			facts.Totals.Generated++
			continue
		}
		if f.lang.config {
			continue
		}
		if f.Test {
			facts.Totals.TestFiles++
			facts.Totals.TestCode += f.Code
			tests = append(tests, f)
			continue
		}
		code = append(code, f)
		facts.Totals.Files++
		facts.Totals.Code += f.Code
		stat := langs[f.Lang]
		if stat == nil {
			stat = &LangStat{Name: f.Lang}
			langs[f.Lang] = stat
		}
		stat.Files++
		stat.Code += f.Code
	}
	facts.Totals.Languages = sortedLangs(langs)

	all := append(append([]*scannedFile{}, code...), tests...)
	imports := readImports(ctx, root, all, tracked)
	partition := partitionModules(code, imports.links)
	for _, f := range all {
		f.Module = partition.moduleOfFile(f.Path)
	}
	for i := range imports.links {
		link := &imports.links[i]
		link.fromModule, link.toModule = partition.moduleOfFile(link.from), partition.moduleOfTarget(link.target)
	}
	facts.Imports = imports.stats
	facts.External = imports.external
	facts.Modules = partition.modules(code, tests)
	facts.Edges = moduleEdges(imports.links, facts.Modules)
	facts.Central = centralFiles(imports.links, partition)
	facts.Manifests = readManifests(root, paths)
	facts.Entrypoints = entrypoints(code, facts.Manifests)
	facts.Deploy = deployFiles(paths)
	facts.Docs = docFiles(paths)
	for _, f := range all {
		facts.Files = append(facts.Files, f.File)
	}
	sort.Slice(facts.Files, func(i, j int) bool { return facts.Files[i].Path < facts.Files[j].Path })
	if repo.Git && repo.Commit != "" {
		history, err := g.history(repo.Date)
		if err == nil {
			applyHistory(facts, history)
		}
	}
	return facts, nil
}

func sameDir(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	ea, err1 := filepath.EvalSymlinks(a)
	eb, err2 := filepath.EvalSymlinks(b)
	if err1 != nil || err2 != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	return ea == eb
}

func sortedLangs(langs map[string]*LangStat) []LangStat {
	out := make([]LangStat, 0, len(langs))
	for _, stat := range langs {
		out = append(out, *stat)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Code != out[j].Code {
			return out[i].Code > out[j].Code
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// walkFiles lists a folder that is not a git working tree, skipping hidden
// and dependency folders.
func walkFiles(root string) ([]string, error) {
	var out []string
	err := filepath.WalkDir(root, func(p string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		name := entry.Name()
		if entry.IsDir() {
			if p != root && (strings.HasPrefix(name, ".") || skipDirs[name]) {
				return filepath.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err == nil {
			out = append(out, filepath.ToSlash(rel))
		}
		if len(out) > 200000 {
			return errors.New("more than 200000 files; name a smaller folder")
		}
		return nil
	})
	sort.Strings(out)
	return out, err
}

// excludedPath says whether a path is dependency, build output or a lock file.
func excludedPath(p string) bool {
	parts := strings.Split(p, "/")
	for _, part := range parts[:len(parts)-1] {
		if skipDirs[part] {
			return true
		}
	}
	base := parts[len(parts)-1]
	if lockFiles[base] {
		return true
	}
	lower := strings.ToLower(base)
	return strings.HasSuffix(lower, ".min.js") || strings.HasSuffix(lower, ".min.css") ||
		strings.HasSuffix(lower, ".bundle.js") || strings.HasSuffix(lower, ".map") ||
		strings.HasSuffix(lower, ".pb.go") || strings.HasSuffix(lower, "_pb2.py") ||
		strings.HasSuffix(lower, ".g.dart") || strings.HasSuffix(lower, ".generated.ts")
}

func readFiles(ctx context.Context, root string, paths []string, generatedAttr map[string]bool) []*scannedFile {
	type job struct {
		index int
		path  string
		lang  language
	}
	jobs := make(chan job)
	results := make([]*scannedFile, len(paths))
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobs {
				results[j.index] = readOne(root, j.path, j.lang, generatedAttr[j.path])
			}
		}()
	}
	for index, p := range paths {
		if ctx.Err() != nil {
			break
		}
		l, ok := languageFor(p)
		if !ok {
			continue
		}
		jobs <- job{index: index, path: p, lang: l}
	}
	close(jobs)
	wg.Wait()
	out := make([]*scannedFile, 0, len(paths))
	for _, f := range results {
		if f != nil {
			out = append(out, f)
		}
	}
	return out
}

func readOne(root, p string, l language, generated bool) *scannedFile {
	full := filepath.Join(root, filepath.FromSlash(p))
	info, err := os.Lstat(full)
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	f := &scannedFile{File: File{Path: p, Lang: l.name, Test: isTestPath(p)}, lang: l}
	if generated || excludedPath(p) || info.Size() > maxFileBytes {
		f.generated = true
		return f
	}
	content, err := os.ReadFile(full)
	if err != nil {
		return nil
	}
	if bytes.IndexByte(content[:min(len(content), 8000)], 0) >= 0 {
		return nil
	}
	if generatedHeader(content) {
		f.generated = true
		return f
	}
	f.Code, f.Lines = countLines(content, l)
	if !l.config {
		f.content = content
	}
	return f
}

// isTestPath recognizes test files by the conventions of their languages.
func isTestPath(p string) bool {
	base := path.Base(p)
	lower := strings.ToLower(base)
	for _, part := range strings.Split(path.Dir(p), "/") {
		switch part {
		case "test", "tests", "__tests__", "testdata", "spec", "e2e", "androidTest", "testing", "fixtures", "__mocks__":
			return true
		}
	}
	return strings.HasSuffix(base, "_test.go") || strings.Contains(lower, ".test.") || strings.Contains(lower, ".spec.") ||
		strings.HasPrefix(lower, "test_") && strings.HasSuffix(lower, ".py") || strings.HasSuffix(lower, "_test.py") ||
		strings.HasSuffix(base, "Test.kt") || strings.HasSuffix(base, "Test.java") || strings.HasSuffix(base, "Tests.swift") ||
		strings.HasSuffix(base, "_spec.rb") || strings.HasSuffix(base, "_test.rs")
}

// generatedHeader recognizes the generated-code markers tools write in a
// file's first lines.
func generatedHeader(content []byte) bool {
	head := content[:min(len(content), 1024)]
	lower := bytes.ToLower(head)
	return (bytes.Contains(head, []byte("Code generated")) && bytes.Contains(head, []byte("DO NOT EDIT"))) ||
		bytes.Contains(lower, []byte("@generated")) || bytes.Contains(lower, []byte("autogenerated by")) ||
		bytes.Contains(lower, []byte("this file is automatically generated")) ||
		bytes.Contains(lower, []byte("this file was generated by"))
}

// gitRunner runs read-only git commands in the repository.
type gitRunner struct {
	ctx  context.Context
	root string
}

func (g gitRunner) command(args ...string) *exec.Cmd {
	full := append([]string{"--no-optional-locks", "-c", "core.quotepath=off", "-C", g.root}, args...)
	cmd := exec.CommandContext(g.ctx, "git", full...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "LC_ALL=C")
	return cmd
}

func (g gitRunner) output(args ...string) (string, error) {
	var stderr bytes.Buffer
	cmd := g.command(args...)
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}

func (g gitRunner) lsFiles() ([]string, error) {
	out, err := g.output("ls-files", "-z", "--cached")
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, p := range strings.Split(out, "\x00") {
		if p != "" {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)
	return paths, nil
}

func (g gitRunner) describe(repo *RepoInfo) {
	if out, err := g.output("rev-parse", "HEAD"); err == nil {
		repo.Commit = strings.TrimSpace(out)
	}
	if out, err := g.output("rev-parse", "--abbrev-ref", "HEAD"); err == nil {
		repo.Branch = strings.TrimSpace(out)
	}
	if out, err := g.output("log", "-1", "--format=%cI"); err == nil {
		repo.Date = strings.TrimSpace(out)
	}
	if out, err := g.output("remote", "get-url", "origin"); err == nil {
		repo.Remote = redactRemote(strings.TrimSpace(out))
		repo.WebURL = webURL(repo.Remote)
	}
	if out, err := g.output("status", "--porcelain", "--untracked-files=no"); err == nil {
		repo.Dirty = strings.TrimSpace(out) != ""
	}
}

// redactRemote drops credentials from a remote URL.
func redactRemote(remote string) string {
	if scheme, rest, ok := strings.Cut(remote, "://"); ok {
		if at := strings.LastIndex(rest, "@"); at >= 0 && at < strings.IndexAny(rest+"/", "/") {
			rest = rest[at+1:]
		}
		return scheme + "://" + rest
	}
	return remote
}

// webURL is a remote's browsable https address on a known forge, or "".
func webURL(remote string) string {
	remote = strings.TrimSuffix(strings.TrimSuffix(remote, "/"), ".git")
	var host, repoPath string
	if scheme, rest, ok := strings.Cut(remote, "://"); ok {
		if scheme != "https" && scheme != "http" && scheme != "ssh" && scheme != "git" {
			return ""
		}
		host, repoPath, _ = strings.Cut(rest, "/")
		if at := strings.LastIndex(host, "@"); at >= 0 {
			host = host[at+1:]
		}
		host, _, _ = strings.Cut(host, ":")
	} else if at := strings.Index(remote, "@"); at >= 0 {
		host, repoPath, _ = strings.Cut(remote[at+1:], ":")
	}
	switch host {
	case "github.com", "gitlab.com", "codeberg.org", "bitbucket.org":
	default:
		return ""
	}
	if strings.Count(repoPath, "/") < 1 {
		return ""
	}
	return "https://" + host + "/" + repoPath
}

// linguistGenerated reads the repository's own linguist-generated and
// linguist-vendored attributes.
func (g gitRunner) linguistGenerated(paths []string) map[string]bool {
	out := map[string]bool{}
	gitattributes := false
	for _, p := range paths {
		if path.Base(p) == ".gitattributes" {
			gitattributes = true
			break
		}
	}
	if !gitattributes {
		return out
	}
	cmd := g.command("check-attr", "-z", "--stdin", "linguist-generated", "linguist-vendored")
	cmd.Stdin = strings.NewReader(strings.Join(paths, "\x00") + "\x00")
	raw, err := cmd.Output()
	if err != nil {
		return out
	}
	fields := strings.Split(string(raw), "\x00")
	for i := 0; i+2 < len(fields); i += 3 {
		if value := fields[i+2]; value == "set" || value == "true" {
			out[fields[i]] = true
		}
	}
	return out
}
