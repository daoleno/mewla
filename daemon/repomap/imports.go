package repomap

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"go/parser"
	"go/token"
	"os/exec"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// importLink is one import statement resolved to a repository file, or to a
// package folder (with a trailing slash) for Go.
type importLink struct {
	from       string
	line       int
	target     string
	fromModule string
	toModule   string
}

type importResult struct {
	links    []importLink
	external []External
	stats    ImportStats
}

// importer reads one language's imports.
type importIndex struct {
	root    string
	tracked map[string]bool
	dirs    map[string]bool
	files   map[string]*scannedFile
	result  importResult
	ext     map[string]map[string]bool // external name → importer files
	extLang map[string]string
}

func readImports(ctx context.Context, root string, files []*scannedFile, tracked map[string]bool) importResult {
	ix := &importIndex{root: root, tracked: tracked, dirs: map[string]bool{}, files: map[string]*scannedFile{},
		ext: map[string]map[string]bool{}, extLang: map[string]string{}}
	ix.result.stats.Methods = map[string]string{}
	for t := range tracked {
		for dir := path.Dir(t); dir != "." && !ix.dirs[dir]; dir = path.Dir(dir) {
			ix.dirs[dir] = true
		}
	}
	byLang := map[string][]*scannedFile{}
	for _, f := range files {
		ix.files[f.Path] = f
		byLang[f.Lang] = append(byLang[f.Lang], f)
	}
	if len(byLang["Go"]) > 0 {
		ix.goImports(byLang["Go"])
	}
	js := append(append(append(append([]*scannedFile{}, byLang["TypeScript"]...), byLang["JavaScript"]...), byLang["Vue"]...), byLang["Svelte"]...)
	if len(js) > 0 {
		ix.jsImports(js)
	}
	if len(byLang["Python"]) > 0 {
		ix.pythonImports(ctx, byLang["Python"])
	}
	if len(byLang["Rust"]) > 0 {
		ix.rustImports(byLang["Rust"])
	}
	jvm := append(append([]*scannedFile{}, byLang["Kotlin"]...), byLang["Java"]...)
	if len(jvm) > 0 {
		ix.jvmImports(jvm)
	}
	cfam := append(append(append([]*scannedFile{}, byLang["C"]...), byLang["C++"]...), byLang["Objective-C"]...)
	if len(cfam) > 0 {
		ix.includeImports(cfam)
	}
	for name, set := range ix.ext {
		ix.result.external = append(ix.result.external, External{Name: name, Lang: ix.extLang[name], Importers: len(set)})
	}
	sort.Slice(ix.result.external, func(i, j int) bool {
		a, b := ix.result.external[i], ix.result.external[j]
		if a.Importers != b.Importers {
			return a.Importers > b.Importers
		}
		return a.Name < b.Name
	})
	ix.result.external = ix.result.external[:min(len(ix.result.external), 40)]
	return ix.result
}

func (ix *importIndex) link(from *scannedFile, line int, target string) {
	if target == "" || target == from.Path || from.Test {
		return
	}
	ix.result.stats.Resolved++
	ix.result.links = append(ix.result.links, importLink{from: from.Path, line: line, target: target})
}

func (ix *importIndex) external(from *scannedFile, lang, name string) {
	set := ix.ext[name]
	if set == nil {
		set = map[string]bool{}
		ix.ext[name] = set
		ix.extLang[name] = lang
	}
	set[from.Path] = true
}

func (ix *importIndex) unresolved() { ix.result.stats.Unresolved++ }

func (ix *importIndex) isFile(p string) bool {
	f, ok := ix.files[p]
	return ok && f != nil || ix.tracked[p]
}

// --- Go: go/parser over each file's imports, module paths from every go.mod.

var goModuleLine = regexp.MustCompile(`(?m)^module\s+"?([^\s"]+)"?`)

func (ix *importIndex) goImports(files []*scannedFile) {
	ix.result.stats.Methods["Go"] = "go/parser (imports), module paths from go.mod"
	type goModule struct{ path, dir string }
	var modules []goModule
	for t := range ix.tracked {
		if path.Base(t) != "go.mod" {
			continue
		}
		content, err := readRepoFile(ix.root, t, 64<<10)
		if err != nil {
			continue
		}
		if m := goModuleLine.FindSubmatch(content); m != nil {
			dir := path.Dir(t)
			if dir == "." {
				dir = ""
			}
			modules = append(modules, goModule{path: string(m[1]), dir: dir})
		}
	}
	sort.Slice(modules, func(i, j int) bool { return len(modules[i].path) > len(modules[j].path) })
	goDirs := map[string]bool{}
	for _, f := range files {
		goDirs[path.Dir(f.Path)] = true
	}
	fset := token.NewFileSet()
	for _, f := range files {
		parsed, err := parser.ParseFile(fset, f.Path, f.content, parser.ImportsOnly)
		if err != nil || parsed == nil {
			continue
		}
		for _, spec := range parsed.Imports {
			importPath, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				continue
			}
			line := fset.Position(spec.Pos()).Line
			resolved := false
			for _, m := range modules {
				if importPath != m.path && !strings.HasPrefix(importPath, m.path+"/") {
					continue
				}
				dir := path.Join(m.dir, strings.TrimPrefix(strings.TrimPrefix(importPath, m.path), "/"))
				if dir == "" {
					dir = "."
				}
				if goDirs[dir] {
					target := dir + "/"
					if dir == "." {
						target = "/"
					}
					ix.link(f, line, target)
					resolved = true
				}
				break
			}
			if resolved {
				continue
			}
			if first, _, _ := strings.Cut(importPath, "/"); strings.Contains(first, ".") {
				ix.external(f, "Go", goExternalName(importPath))
			}
		}
	}
}

func goExternalName(importPath string) string {
	parts := strings.Split(importPath, "/")
	if len(parts) >= 3 && (parts[0] == "github.com" || parts[0] == "gitlab.com" || parts[0] == "golang.org" || parts[0] == "google.golang.org") {
		return strings.Join(parts[:3], "/")
	}
	if len(parts) >= 2 {
		return strings.Join(parts[:2], "/")
	}
	return importPath
}

// --- JavaScript and TypeScript: static import, export-from, require and
// import() with a literal specifier, resolved like a bundler would:
// relative paths with extension and index lookup, workspace packages by
// their package.json name, tsconfig baseUrl and paths.

var (
	jsFrom    = regexp.MustCompile(`(?:^|[\s;}])(?:import|export)\s[^'"]*?\sfrom\s*['"]([^'"\n]+)['"]`)
	jsBare    = regexp.MustCompile(`(?:^|[\s;])import\s*['"]([^'"\n]+)['"]`)
	jsCall    = regexp.MustCompile(`(?:\brequire|\bimport)\s*\(\s*['"]([^'"\n]+)['"]\s*\)`)
	jsExts    = []string{".ts", ".tsx", ".mts", ".cts", ".js", ".jsx", ".mjs", ".cjs", ".vue", ".svelte", ".d.ts", ".json"}
	jsRewrite = map[string][]string{".js": {".ts", ".tsx"}, ".jsx": {".tsx"}, ".mjs": {".mts"}, ".cjs": {".cts"}}
)

type jsPackage struct {
	name  string
	dir   string
	entry string
}

type tsConfig struct {
	dir     string
	baseURL string
	paths   map[string][]string
}

func (ix *importIndex) jsImports(files []*scannedFile) {
	ix.result.stats.Methods["JavaScript/TypeScript"] = "static import/export/require scan; workspace packages by package.json name; tsconfig baseUrl and paths"
	var packages []jsPackage
	configs := map[string]*tsConfig{}
	for t := range ix.tracked {
		switch path.Base(t) {
		case "package.json":
			content, err := readRepoFile(ix.root, t, 256<<10)
			if err != nil {
				continue
			}
			var manifest struct {
				Name    string          `json:"name"`
				Main    string          `json:"main"`
				Module  string          `json:"module"`
				Types   string          `json:"types"`
				Source  string          `json:"source"`
				Exports json.RawMessage `json:"exports"`
			}
			if json.Unmarshal(content, &manifest) != nil || manifest.Name == "" {
				continue
			}
			dir := path.Dir(t)
			entry := firstNonEmpty(manifest.Source, exportsEntry(manifest.Exports), manifest.Module, manifest.Main, manifest.Types)
			packages = append(packages, jsPackage{name: manifest.Name, dir: dir, entry: entry})
		case "tsconfig.json", "jsconfig.json":
			if cfg := ix.readTSConfig(t, 0); cfg != nil {
				configs[path.Dir(t)] = cfg
			}
		}
	}
	sort.Slice(packages, func(i, j int) bool { return len(packages[i].name) > len(packages[j].name) })
	for _, f := range files {
		cfg := nearestConfig(configs, path.Dir(f.Path))
		for _, spec := range jsSpecifiers(f.content) {
			target, external := ix.resolveJS(f.Path, spec.value, packages, cfg)
			switch {
			case target != "":
				ix.link(f, spec.line, target)
			case external != "":
				ix.external(f, "JavaScript/TypeScript", external)
			default:
				ix.unresolved()
			}
		}
	}
}

type specifier struct {
	value string
	line  int
}

func jsSpecifiers(content []byte) []specifier {
	text := stripJSComments(string(content))
	var out []specifier
	seen := map[string]bool{}
	for _, re := range []*regexp.Regexp{jsFrom, jsBare, jsCall} {
		for _, m := range re.FindAllStringSubmatchIndex(text, -1) {
			value := text[m[2]:m[3]]
			line := 1 + strings.Count(text[:m[2]], "\n")
			key := value + "@" + strconv.Itoa(line)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, specifier{value: value, line: line})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].line < out[j].line })
	return out
}

// stripJSComments blanks comments, keeping every newline so line numbers hold.
// Strings and template literals are skipped over so a "//" inside one stays.
func stripJSComments(text string) string {
	out := []byte(text)
	for i := 0; i < len(out); i++ {
		switch c := out[i]; {
		case c == '"' || c == '\'' || c == '`':
			for i++; i < len(out) && out[i] != c; i++ {
				if out[i] == '\\' {
					i++
				} else if out[i] == '\n' && c != '`' {
					break
				}
			}
		case c == '/' && i+1 < len(out) && out[i+1] == '/':
			for ; i < len(out) && out[i] != '\n'; i++ {
				out[i] = ' '
			}
		case c == '/' && i+1 < len(out) && out[i+1] == '*':
			for ; i < len(out); i++ {
				if out[i] == '*' && i+1 < len(out) && out[i+1] == '/' {
					out[i], out[i+1] = ' ', ' '
					i++
					break
				}
				if out[i] != '\n' {
					out[i] = ' '
				}
			}
		}
	}
	return string(out)
}

func exportsEntry(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return ""
	}
	var pick func(v any) string
	pick = func(v any) string {
		switch t := v.(type) {
		case string:
			return t
		case map[string]any:
			for _, key := range []string{".", "source", "development", "import", "module", "default", "types", "require", "node"} {
				if inner, ok := t[key]; ok {
					if s := pick(inner); s != "" {
						return s
					}
				}
			}
		}
		return ""
	}
	return pick(value)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func nearestConfig(configs map[string]*tsConfig, dir string) *tsConfig {
	for {
		if cfg := configs[dir]; cfg != nil {
			return cfg
		}
		if dir == "." || dir == "" {
			return nil
		}
		dir = path.Dir(dir)
	}
}

func (ix *importIndex) readTSConfig(p string, depth int) *tsConfig {
	content, err := readRepoFile(ix.root, p, 256<<10)
	if err != nil || depth > 4 {
		return nil
	}
	var parsed struct {
		Extends         any `json:"extends"`
		CompilerOptions struct {
			BaseURL string              `json:"baseUrl"`
			Paths   map[string][]string `json:"paths"`
		} `json:"compilerOptions"`
	}
	if json.Unmarshal(jsonc(content), &parsed) != nil {
		return nil
	}
	dir := path.Dir(p)
	cfg := &tsConfig{dir: dir}
	if parent, ok := parsed.Extends.(string); ok && strings.HasPrefix(parent, ".") {
		parentPath := path.Join(dir, parent)
		if !strings.HasSuffix(parentPath, ".json") {
			parentPath += ".json"
		}
		if base := ix.readTSConfig(parentPath, depth+1); base != nil {
			*cfg = *base
		}
	}
	if parsed.CompilerOptions.BaseURL != "" {
		cfg.baseURL = path.Join(dir, parsed.CompilerOptions.BaseURL)
	}
	if parsed.CompilerOptions.Paths != nil {
		cfg.paths = parsed.CompilerOptions.Paths
		if parsed.CompilerOptions.BaseURL == "" && cfg.baseURL == "" {
			cfg.baseURL = dir
		}
	}
	return cfg
}

// jsonc drops comments and trailing commas, as tsconfig allows.
func jsonc(content []byte) []byte {
	text := stripJSComments(string(content))
	trailing := regexp.MustCompile(`,(\s*[}\]])`)
	return []byte(trailing.ReplaceAllString(text, "$1"))
}

func (ix *importIndex) resolveJS(from, spec string, packages []jsPackage, cfg *tsConfig) (target, external string) {
	spec, _, _ = strings.Cut(spec, "?")
	if spec == "" {
		return "", ""
	}
	if strings.HasPrefix(spec, ".") || strings.HasPrefix(spec, "/") {
		base := path.Join(path.Dir(from), spec)
		if strings.HasPrefix(spec, "/") {
			base = strings.TrimPrefix(spec, "/")
		}
		return ix.resolveJSPath(base), ""
	}
	if cfg != nil {
		for pattern, targets := range cfg.paths {
			rest, ok := matchPattern(pattern, spec)
			if !ok {
				continue
			}
			for _, t := range targets {
				if found := ix.resolveJSPath(path.Join(cfg.baseURL, strings.Replace(t, "*", rest, 1))); found != "" {
					return found, ""
				}
			}
		}
	}
	for _, pkg := range packages {
		if spec != pkg.name && !strings.HasPrefix(spec, pkg.name+"/") {
			continue
		}
		sub := strings.TrimPrefix(strings.TrimPrefix(spec, pkg.name), "/")
		if sub != "" {
			for _, candidate := range []string{path.Join(pkg.dir, sub), path.Join(pkg.dir, "src", sub)} {
				if found := ix.resolveJSPath(candidate); found != "" {
					return found, ""
				}
			}
		} else if pkg.entry != "" {
			if found := ix.resolveJSPath(path.Join(pkg.dir, pkg.entry)); found != "" {
				return found, ""
			}
		}
		for _, candidate := range []string{path.Join(pkg.dir, "src", "index"), path.Join(pkg.dir, "index")} {
			if found := ix.resolveJSPath(candidate); found != "" {
				return found, ""
			}
		}
		return pkg.dir + "/", ""
	}
	if cfg != nil && cfg.baseURL != "" {
		if found := ix.resolveJSPath(path.Join(cfg.baseURL, spec)); found != "" {
			return found, ""
		}
	}
	name := spec
	if strings.HasPrefix(name, "@") {
		parts := strings.SplitN(name, "/", 3)
		name = strings.Join(parts[:min(len(parts), 2)], "/")
	} else {
		name, _, _ = strings.Cut(name, "/")
	}
	if strings.HasPrefix(name, "node:") || nodeBuiltins[name] {
		return "", "node:" + strings.TrimPrefix(name, "node:")
	}
	return "", name
}

var nodeBuiltins = map[string]bool{}

func init() {
	for _, name := range strings.Fields("assert async_hooks buffer child_process cluster console constants crypto dgram diagnostics_channel dns domain events fs http http2 https inspector module net os path perf_hooks process punycode querystring readline repl stream string_decoder timers tls trace_events tty url util v8 vm wasi worker_threads zlib test sqlite") {
		nodeBuiltins[name] = true
	}
}

func matchPattern(pattern, spec string) (string, bool) {
	prefix, suffix, wildcard := strings.Cut(pattern, "*")
	if !wildcard {
		return "", pattern == spec
	}
	if strings.HasPrefix(spec, prefix) && strings.HasSuffix(spec, suffix) && len(spec) >= len(prefix)+len(suffix) {
		return spec[len(prefix) : len(spec)-len(suffix)], true
	}
	return "", false
}

func (ix *importIndex) resolveJSPath(base string) string {
	base = path.Clean(base)
	if strings.HasPrefix(base, "../") || base == ".." {
		return ""
	}
	if ix.isFile(base) {
		return base
	}
	ext := path.Ext(base)
	for _, replacement := range jsRewrite[ext] {
		if candidate := strings.TrimSuffix(base, ext) + replacement; ix.isFile(candidate) {
			return candidate
		}
	}
	for _, e := range jsExts {
		if ix.isFile(base + e) {
			return base + e
		}
	}
	for _, e := range jsExts {
		if ix.isFile(base + "/index" + e) {
			return base + "/index" + e
		}
	}
	return ""
}

// --- Python: the ast module (python3 -I) when present, else a line scan.

const pythonAST = `
import ast, json, sys
sys.stdout.write(json.dumps(["", sorted(getattr(sys, "stdlib_module_names", []))]) + "\n")
for line in sys.stdin:
    path = line.rstrip("\n")
    out = []
    try:
        with open(path, "rb") as f:
            tree = ast.parse(f.read(), path)
        for node in ast.walk(tree):
            if isinstance(node, ast.Import):
                for a in node.names:
                    out.append([node.lineno, 0, a.name, []])
            elif isinstance(node, ast.ImportFrom):
                out.append([node.lineno, node.level or 0, node.module or "", [a.name for a in node.names]])
    except Exception:
        out = None
    sys.stdout.write(json.dumps([path, out]) + "\n")
    sys.stdout.flush()
`

var (
	pyImport = regexp.MustCompile(`(?m)^\s*import\s+([\w\.]+(?:\s*,\s*[\w\.]+)*)`)
	pyFrom   = regexp.MustCompile(`(?m)^\s*from\s+(\.*)([\w\.]*)\s+import\s+\(?\s*([\w\*][\w\s,\*]*)`)
)

type pyImportStmt struct {
	line  int
	level int
	mod   string
	names []string
}

func (ix *importIndex) pythonImports(ctx context.Context, files []*scannedFile) {
	parsed, stdlib := ix.pythonAST(ctx, files)
	if parsed != nil {
		ix.result.stats.Methods["Python"] = "python3 ast (import, from-import incl. relative)"
	} else {
		ix.result.stats.Methods["Python"] = "line scan of import / from-import (no python3 found)"
	}
	// Module index: dotted names from each plausible source root.
	modules := map[string][]string{}
	for _, f := range files {
		p := strings.TrimSuffix(f.Path, ".py")
		p = strings.TrimSuffix(p, "/__init__")
		parts := strings.Split(p, "/")
		for i := range parts {
			name := strings.Join(parts[i:], ".")
			modules[name] = append(modules[name], f.Path)
		}
	}
	for _, f := range files {
		stmts, ok := parsed[f.Path]
		if !ok {
			stmts = pythonScan(f.content)
		}
		for _, stmt := range stmts {
			var candidates []string
			if stmt.level > 0 {
				pkg := path.Dir(f.Path)
				for i := 1; i < stmt.level; i++ {
					pkg = path.Dir(pkg)
				}
				base := pkg
				if stmt.mod != "" {
					base = path.Join(pkg, strings.ReplaceAll(stmt.mod, ".", "/"))
				}
				for _, n := range stmt.names {
					candidates = append(candidates, path.Join(base, n)+".py", path.Join(base, n, "__init__.py"))
				}
				candidates = append(candidates, base+".py", path.Join(base, "__init__.py"))
				target := ""
				for _, c := range candidates {
					if ix.isFile(path.Clean(c)) {
						target = path.Clean(c)
						break
					}
				}
				if target != "" {
					ix.link(f, stmt.line, target)
				} else {
					ix.unresolved()
				}
				continue
			}
			names := []string{}
			for _, n := range stmt.names {
				if n != "*" {
					names = append(names, stmt.mod+"."+n)
				}
			}
			names = append(names, stmt.mod)
			target := ""
			for _, name := range names {
				for parts := strings.Split(name, "."); len(parts) > 0 && target == ""; parts = parts[:len(parts)-1] {
					target = closestPath(f.Path, modules[strings.Join(parts, ".")])
				}
				if target != "" {
					break
				}
			}
			if target != "" {
				ix.link(f, stmt.line, target)
			} else if first, _, _ := strings.Cut(stmt.mod, "."); first != "" && !stdlib[first] {
				ix.external(f, "Python", first)
			}
		}
	}
}

// closestPath picks, among the files a dotted name can be, the one sharing the
// longest folder prefix with the importer, then the shortest.
func closestPath(from string, candidates []string) string {
	best, bestShared := "", -1
	for _, c := range candidates {
		shared := 0
		a, b := strings.Split(path.Dir(from), "/"), strings.Split(path.Dir(c), "/")
		for shared < len(a) && shared < len(b) && a[shared] == b[shared] {
			shared++
		}
		if shared > bestShared || shared == bestShared && len(c) < len(best) {
			best, bestShared = c, shared
		}
	}
	return best
}

func (ix *importIndex) pythonAST(ctx context.Context, files []*scannedFile) (map[string][]pyImportStmt, map[string]bool) {
	stdlib := map[string]bool{}
	python, err := exec.LookPath("python3")
	if err != nil {
		return nil, stdlib
	}
	cmd := exec.CommandContext(ctx, python, "-I", "-c", pythonAST)
	cmd.Dir = ix.root
	var input bytes.Buffer
	for _, f := range files {
		input.WriteString(f.Path + "\n")
	}
	cmd.Stdin = &input
	out, err := cmd.Output()
	if err != nil {
		return nil, stdlib
	}
	parsed := map[string][]pyImportStmt{}
	scanner := bufio.NewScanner(bytes.NewReader(out))
	scanner.Buffer(make([]byte, 1<<20), 16<<20)
	for scanner.Scan() {
		var row []json.RawMessage
		if json.Unmarshal(scanner.Bytes(), &row) != nil || len(row) != 2 {
			continue
		}
		var p string
		if json.Unmarshal(row[0], &p) != nil {
			continue
		}
		if p == "" {
			var names []string
			_ = json.Unmarshal(row[1], &names)
			for _, name := range names {
				stdlib[name] = true
			}
			continue
		}
		var stmts [][]json.RawMessage
		if json.Unmarshal(row[1], &stmts) != nil || stmts == nil {
			continue
		}
		list := []pyImportStmt{}
		for _, s := range stmts {
			if len(s) != 4 {
				continue
			}
			var stmt pyImportStmt
			_ = json.Unmarshal(s[0], &stmt.line)
			_ = json.Unmarshal(s[1], &stmt.level)
			_ = json.Unmarshal(s[2], &stmt.mod)
			_ = json.Unmarshal(s[3], &stmt.names)
			list = append(list, stmt)
		}
		parsed[p] = list
	}
	return parsed, stdlib
}

func pythonScan(content []byte) []pyImportStmt {
	text := string(content)
	var out []pyImportStmt
	for _, m := range pyImport.FindAllStringSubmatchIndex(text, -1) {
		line := 1 + strings.Count(text[:m[0]], "\n")
		for _, name := range strings.Split(text[m[2]:m[3]], ",") {
			out = append(out, pyImportStmt{line: line, mod: strings.TrimSpace(name)})
		}
	}
	for _, m := range pyFrom.FindAllStringSubmatchIndex(text, -1) {
		line := 1 + strings.Count(text[:m[0]], "\n")
		var names []string
		for _, n := range strings.Split(text[m[6]:m[7]], ",") {
			if n = strings.TrimSpace(strings.Fields(n + " ")[0]); n != "" {
				names = append(names, n)
			}
		}
		out = append(out, pyImportStmt{line: line, level: m[3] - m[2], mod: text[m[4]:m[5]], names: names})
	}
	return out
}

// --- Rust: crates from each Cargo.toml [package] name; use/mod statements.

var (
	rustUse      = regexp.MustCompile(`(?m)^\s*(?:pub(?:\([^)]*\))?\s+)?use\s+(?:::)?([A-Za-z_][\w]*)((?:::[A-Za-z_][\w]*)*)`)
	rustMod      = regexp.MustCompile(`(?m)^\s*(?:pub(?:\([^)]*\))?\s+)?mod\s+([A-Za-z_]\w*)\s*;`)
	rustExtern   = regexp.MustCompile(`(?m)^\s*extern\s+crate\s+([A-Za-z_]\w*)`)
	cargoPackage = regexp.MustCompile(`(?s)\[package\][^\[]*?\bname\s*=\s*"([^"]+)"`)
)

func (ix *importIndex) rustImports(files []*scannedFile) {
	ix.result.stats.Methods["Rust"] = "use / mod / extern crate scan; crates from Cargo.toml [package] name; type references between files of one crate (glob imports such as use super::* name no file)"
	crates := map[string]string{} // crate ident → crate dir
	for t := range ix.tracked {
		if path.Base(t) != "Cargo.toml" {
			continue
		}
		content, err := readRepoFile(ix.root, t, 128<<10)
		if err != nil {
			continue
		}
		if m := cargoPackage.FindSubmatch(content); m != nil {
			dir := path.Dir(t)
			crates[strings.ReplaceAll(string(m[1]), "-", "_")] = dir
		}
	}
	crateOf := func(file string) string {
		best := ""
		for _, dir := range crates {
			if (dir == "." || strings.HasPrefix(file, dir+"/")) && len(dir) > len(best) {
				best = dir
			}
		}
		return best
	}
	findModule := func(srcDir string, segments []string) string {
		target := ""
		dir := srcDir
		for _, seg := range segments {
			if ix.isFile(path.Join(dir, seg+".rs")) {
				target = path.Join(dir, seg+".rs")
			} else if ix.isFile(path.Join(dir, seg, "mod.rs")) {
				target = path.Join(dir, seg, "mod.rs")
			} else {
				break
			}
			dir = path.Join(dir, seg)
		}
		return target
	}
	ix.rustTypeRefs(files, crateOf)
	for _, f := range files {
		text := string(f.content)
		crateDir := crateOf(f.Path)
		srcDir := path.Join(crateDir, "src")
		moduleDir := path.Dir(f.Path)
		if base := path.Base(f.Path); base != "mod.rs" && base != "lib.rs" && base != "main.rs" {
			moduleDir = strings.TrimSuffix(f.Path, ".rs")
		}
		for _, m := range rustMod.FindAllStringSubmatchIndex(text, -1) {
			line := 1 + strings.Count(text[:m[0]], "\n")
			name := text[m[2]:m[3]]
			if t := findModule(moduleDir, []string{name}); t != "" {
				ix.link(f, line, t)
			}
		}
		for _, m := range rustExtern.FindAllStringSubmatchIndex(text, -1) {
			line := 1 + strings.Count(text[:m[0]], "\n")
			if dir, ok := crates[text[m[2]:m[3]]]; ok {
				ix.link(f, line, ix.crateRoot(dir))
			}
		}
		for _, m := range rustUse.FindAllStringSubmatchIndex(text, -1) {
			line := 1 + strings.Count(text[:m[0]], "\n")
			head := text[m[2]:m[3]]
			var segments []string
			if m[4] >= 0 {
				for _, s := range strings.Split(text[m[4]:m[5]], "::") {
					if s != "" {
						segments = append(segments, s)
					}
				}
			}
			switch head {
			case "crate":
				if t := findModule(srcDir, segments); t != "" {
					ix.link(f, line, t)
				}
			case "super", "self":
				base := moduleDir
				if head == "super" {
					base = path.Dir(moduleDir)
				}
				if t := findModule(base, segments); t != "" {
					ix.link(f, line, t)
				}
			case "std", "core", "alloc":
			default:
				if dir, ok := crates[head]; ok {
					if t := findModule(path.Join(dir, "src"), segments); t != "" {
						ix.link(f, line, t)
					} else {
						ix.link(f, line, ix.crateRoot(dir))
					}
				} else {
					ix.external(f, "Rust", head)
				}
			}
		}
	}
}

// rustTypeRefs links a file to the files of its crate that define the types
// it names: Rust code reaches siblings by name, often through use super::*,
// so use lines alone leave a flat crate without arrows.
func (ix *importIndex) rustTypeRefs(files []*scannedFile, crateOf func(string) string) {
	defs := map[string]map[string]string{} // crate → type → defining file
	for _, f := range files {
		crate := crateOf(f.Path)
		if defs[crate] == nil {
			defs[crate] = map[string]string{}
		}
		for _, m := range rustTypeDef.FindAllSubmatch(f.content, -1) {
			name := string(m[1])
			if _, taken := defs[crate][name]; taken {
				defs[crate][name] = "" // defined twice: not a clear target
				continue
			}
			defs[crate][name] = f.Path
		}
	}
	for _, f := range files {
		crate := crateOf(f.Path)
		text := stripJSComments(string(f.content))
		seen := map[string]bool{}
		for _, m := range rustTypeUse.FindAllStringIndex(text, -1) {
			target := defs[crate][text[m[0]:m[1]]]
			if target == "" || target == f.Path || seen[target] {
				continue
			}
			seen[target] = true
			ix.link(f, 1+strings.Count(text[:m[0]], "\n"), target)
		}
	}
}

var (
	rustTypeDef = regexp.MustCompile(`(?m)^(?:pub(?:\([^)]*\))?\s+)?(?:struct|enum|trait|type|union)\s+([A-Z][A-Za-z0-9_]+)`)
	rustTypeUse = regexp.MustCompile(`\b[A-Z][A-Za-z0-9_]*[a-z][A-Za-z0-9_]*\b`)
)

func (ix *importIndex) crateRoot(dir string) string {
	for _, name := range []string{"src/lib.rs", "src/main.rs"} {
		if p := path.Join(dir, name); ix.isFile(p) {
			return p
		}
	}
	return dir + "/"
}

// --- Kotlin and Java: package declarations name folders; imports name them.

var (
	jvmPackage = regexp.MustCompile(`(?m)^\s*package\s+([\w\.]+)`)
	jvmImport  = regexp.MustCompile(`(?m)^\s*import\s+(?:static\s+)?([\w\.]+)`)
)

func (ix *importIndex) jvmImports(files []*scannedFile) {
	ix.result.stats.Methods["Kotlin/Java"] = "package and import declarations"
	packages := map[string]string{} // package → a file in it
	classes := map[string]string{}  // package.Class → file
	for _, f := range files {
		if m := jvmPackage.FindSubmatch(f.content); m != nil {
			pkg := string(m[1])
			if _, ok := packages[pkg]; !ok {
				packages[pkg] = f.Path
			}
			name := strings.TrimSuffix(strings.TrimSuffix(path.Base(f.Path), ".kt"), ".java")
			classes[pkg+"."+name] = f.Path
		}
	}
	for _, f := range files {
		text := string(f.content)
		for _, m := range jvmImport.FindAllStringSubmatchIndex(text, -1) {
			line := 1 + strings.Count(text[:m[0]], "\n")
			name := text[m[2]:m[3]]
			target := ""
			for parts := strings.Split(name, "."); len(parts) > 1 && target == ""; parts = parts[:len(parts)-1] {
				joined := strings.Join(parts, ".")
				if file, ok := classes[joined]; ok {
					target = file
				} else if file, ok := packages[joined]; ok {
					target = path.Dir(file) + "/"
				}
			}
			if target != "" {
				ix.link(f, line, target)
			} else {
				parts := strings.Split(name, ".")
				ix.external(f, "Kotlin/Java", strings.Join(parts[:min(len(parts), 2)], "."))
			}
		}
	}
}

// --- C, C++ and Objective-C: quoted includes.

var cInclude = regexp.MustCompile(`(?m)^\s*#\s*(?:include|import)\s*"([^"]+)"`)

func (ix *importIndex) includeImports(files []*scannedFile) {
	ix.result.stats.Methods["C/C++"] = `#include "..." resolved beside the file, then from the root, then by unique suffix`
	bySuffix := map[string][]string{}
	for _, f := range files {
		base := path.Base(f.Path)
		bySuffix[base] = append(bySuffix[base], f.Path)
	}
	for _, f := range files {
		text := string(f.content)
		for _, m := range cInclude.FindAllStringSubmatchIndex(text, -1) {
			line := 1 + strings.Count(text[:m[0]], "\n")
			spec := text[m[2]:m[3]]
			target := ""
			for _, c := range []string{path.Join(path.Dir(f.Path), spec), path.Clean(spec)} {
				if ix.isFile(c) {
					target = c
					break
				}
			}
			if target == "" {
				var matches []string
				for _, c := range bySuffix[path.Base(spec)] {
					if strings.HasSuffix(c, "/"+spec) || c == spec {
						matches = append(matches, c)
					}
				}
				if len(matches) == 1 {
					target = matches[0]
				}
			}
			if target != "" {
				ix.link(f, line, target)
			} else {
				ix.unresolved()
			}
		}
	}
}
