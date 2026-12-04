package repomap

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"
)

// readRepoFile reads a repository file up to limit bytes, refusing a path
// that leaves the root.
func readRepoFile(root, rel string, limit int64) ([]byte, error) {
	rel = path.Clean(rel)
	if rel == ".." || strings.HasPrefix(rel, "../") || path.IsAbs(rel) {
		return nil, errors.New("outside the repository")
	}
	full := filepath.Join(root, filepath.FromSlash(rel))
	info, err := os.Lstat(full)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	f, err := os.Open(full)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, limit))
}

// readManifests reads the build manifests: their kind, name and scripts.
func readManifests(root string, paths []string) []Manifest {
	var out []Manifest
	for _, p := range paths {
		if excludedPath(p) {
			continue
		}
		base := path.Base(p)
		var m *Manifest
		switch base {
		case "package.json":
			m = readPackageJSON(root, p)
		case "go.mod":
			m = &Manifest{Path: p, Kind: "go.mod"}
			if content, err := readRepoFile(root, p, 64<<10); err == nil {
				if match := goModuleLine.FindSubmatch(content); match != nil {
					m.Name = string(match[1])
				}
			}
		case "Cargo.toml":
			m = &Manifest{Path: p, Kind: "cargo"}
			if content, err := readRepoFile(root, p, 128<<10); err == nil {
				if match := cargoPackage.FindSubmatch(content); match != nil {
					m.Name = string(match[1])
				}
			}
		case "pyproject.toml":
			m = readPyproject(root, p)
		case "setup.py", "requirements.txt", "Gemfile", "composer.json", "pom.xml", "build.gradle", "build.gradle.kts",
			"settings.gradle", "settings.gradle.kts", "Package.swift", "CMakeLists.txt", "deno.json", "pubspec.yaml", "mix.exs":
			m = &Manifest{Path: p, Kind: base}
		case "Makefile", "justfile", "Justfile", "Taskfile.yml":
			m = &Manifest{Path: p, Kind: "tasks", Scripts: makeTargets(root, p)}
		}
		if m != nil {
			out = append(out, *m)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return strings.Count(out[i].Path, "/") < strings.Count(out[j].Path, "/")
	})
	if len(out) > 60 {
		out = out[:60]
	}
	return out
}

func readPackageJSON(root, p string) *Manifest {
	content, err := readRepoFile(root, p, 256<<10)
	if err != nil {
		return nil
	}
	var parsed struct {
		Name       string            `json:"name"`
		Scripts    map[string]string `json:"scripts"`
		Workspaces any               `json:"workspaces"`
	}
	if json.Unmarshal(content, &parsed) != nil {
		return nil
	}
	m := &Manifest{Path: p, Kind: "package.json", Name: parsed.Name, Scripts: map[string]string{}}
	keys := make([]string, 0, len(parsed.Scripts))
	for k := range parsed.Scripts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys[:min(len(keys), 24)] {
		m.Scripts[k] = clip(parsed.Scripts[k], 160)
	}
	if parsed.Workspaces != nil {
		m.Kind = "package.json (workspaces)"
	}
	return m
}

func readPyproject(root, p string) *Manifest {
	m := &Manifest{Path: p, Kind: "pyproject"}
	content, err := readRepoFile(root, p, 128<<10)
	if err != nil {
		return m
	}
	var parsed struct {
		Project struct {
			Name    string            `toml:"name"`
			Scripts map[string]string `toml:"scripts"`
		} `toml:"project"`
		Tool struct {
			Poetry struct {
				Name    string            `toml:"name"`
				Scripts map[string]string `toml:"scripts"`
			} `toml:"poetry"`
		} `toml:"tool"`
	}
	if _, err := toml.Decode(string(content), &parsed); err != nil {
		return m
	}
	m.Name = firstNonEmpty(parsed.Project.Name, parsed.Tool.Poetry.Name)
	scripts := parsed.Project.Scripts
	if len(scripts) == 0 {
		scripts = parsed.Tool.Poetry.Scripts
	}
	if len(scripts) > 0 {
		m.Scripts = map[string]string{}
		for k, v := range scripts {
			m.Scripts[k] = clip(v, 160)
		}
	}
	return m
}

var makeTarget = regexp.MustCompile(`(?m)^([A-Za-z][\w\-\.]*)\s*:(?:[^=]|$)`)

func makeTargets(root, p string) map[string]string {
	content, err := readRepoFile(root, p, 128<<10)
	if err != nil {
		return nil
	}
	out := map[string]string{}
	for _, m := range makeTarget.FindAllSubmatch(content, 30) {
		out[string(m[1])] = ""
	}
	return out
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// entrypoints are files a program starts in: Go main packages' main.go,
// conventional entry files and package.json bin/main targets.
func entrypoints(files []*scannedFile, manifests []Manifest) []string {
	var out []string
	seen := map[string]bool{}
	add := func(p string) {
		if !seen[p] && len(out) < 40 {
			seen[p] = true
			out = append(out, p)
		}
	}
	for _, f := range files {
		if f.Test {
			continue
		}
		base := path.Base(f.Path)
		switch {
		case f.Lang == "Go" && strings.Contains(string(f.content[:min(len(f.content), 4096)]), "package main") && strings.Contains(string(f.content), "func main()"):
			add(f.Path)
		case base == "__main__.py" || base == "manage.py" || base == "main.rs" || base == "main.py" || base == "app.py":
			add(f.Path)
		case base == "main.ts" || base == "main.tsx" || base == "index.ts" && strings.Count(f.Path, "/") <= 2 || base == "server.ts" || base == "server.js" || base == "main.kt" || base == "App.tsx" || base == "main.swift":
			add(f.Path)
		}
	}
	_ = manifests
	sort.SliceStable(out, func(i, j int) bool { return strings.Count(out[i], "/") < strings.Count(out[j], "/") })
	return out
}

var deployNames = regexp.MustCompile(`(?i)(^|/)(dockerfile(\.[\w-]+)?|docker-compose[\w.-]*\.ya?ml|compose\.ya?ml|fly\.toml|vercel\.json|netlify\.toml|render\.yaml|procfile|app\.yaml|serverless\.ya?ml|kamal/[^/]+\.ya?ml|config/deploy[\w.-]*\.ya?ml|wrangler\.toml|railway\.json|\.github/workflows/[^/]+\.ya?ml|\.gitlab-ci\.yml|helm/.+/chart\.yaml|chart\.yaml|kustomization\.ya?ml|terraform/.+\.tf|goreleaser\.ya?ml|\.goreleaser\.ya?ml)$`)

func deployFiles(paths []string) []string {
	var out []string
	for _, p := range paths {
		if !excludedPath(p) && deployNames.MatchString(p) {
			out = append(out, p)
		}
	}
	return out[:min(len(out), 40)]
}

func docFiles(paths []string) []string {
	var out []string
	for _, p := range paths {
		base := strings.ToLower(path.Base(p))
		depth := strings.Count(p, "/")
		if excludedPath(p) {
			continue
		}
		if strings.HasPrefix(base, "readme") || base == "architecture.md" || base == "contributing.md" || base == "agents.md" || base == "claude.md" ||
			depth <= 1 && strings.HasPrefix(p, "docs/") && strings.HasSuffix(base, ".md") {
			out = append(out, p)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return strings.Count(out[i], "/") < strings.Count(out[j], "/") })
	return out[:min(len(out), 30)]
}
