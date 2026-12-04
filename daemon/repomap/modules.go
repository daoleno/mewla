package repomap

import (
	"math"
	"path"
	"sort"
	"strconv"
	"strings"
)

// dirNode is one folder of counted source files.
type dirNode struct {
	path     string
	parent   *dirNode
	children map[string]*dirNode
	ownCode  int
	ownFiles int
	code     int
	files    []*scannedFile
	// importers is how many files outside this folder import something in it.
	importers int
	// weight ranks folders for their own box: code plus imports from outside.
	weight int
}

func (n *dirNode) child(name string) *dirNode {
	if c := n.children[name]; c != nil {
		return c
	}
	p := name
	if n.path != "" {
		p = n.path + "/" + name
	}
	c := &dirNode{path: p, parent: n, children: map[string]*dirNode{}}
	n.children[name] = c
	return c
}

func (n *dirNode) sortedChildren() []*dirNode {
	out := make([]*dirNode, 0, len(n.children))
	for _, c := range n.children {
		if c.code > 0 {
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].weight != out[j].weight {
			return out[i].weight > out[j].weight
		}
		return out[i].path < out[j].path
	})
	return out
}

// part is one module while the tree is being cut.
type part struct {
	id    string
	kind  string // dir, files, rest, file (one file) or other-files (a split folder's other files)
	nodes []*dirNode
	// paths are a file module's files, when the folder is split by file.
	paths []string
	code  int
	split bool // tried and kept whole
}

// partition is the final cut: which directory subtrees are which module.
type partition struct {
	root    *dirNode
	byFile  map[string]string // a file that is its own module
	byOwn   map[string]string // folder whose other direct files are an other-files module
	byDir   map[string]string // subtree root (dir/rest) → module
	ownDirs map[string]string // folder whose direct files are a "files" module
	order   []*part
}

// partitionModules cuts the folder tree into modules: it starts with the top
// level and keeps splitting the largest module into its subfolders while
// there are fewer modules than the repository's size calls for. Small
// subfolders of a split are folded into one "rest" module, and a folder that
// only holds one subfolder is looked through.
func partitionModules(files []*scannedFile, links []importLink) *partition {
	root := &dirNode{children: map[string]*dirNode{}}
	for _, f := range files {
		node := root
		dir := path.Dir(f.Path)
		if dir != "." {
			for _, name := range strings.Split(dir, "/") {
				node = node.child(name)
			}
		}
		node.ownCode += f.Code
		node.ownFiles++
		node.files = append(node.files, f)
		for n := node; n != nil; n = n.parent {
			n.code += f.Code
		}
	}
	total := max(root.code, 1)
	weighImporters(root, links, total)
	target := int(math.Round(math.Sqrt(float64(len(files))) * 0.8))
	target = min(max(target, 8), 44)
	limit := target * 7 / 4
	parts := splitNode(root, total, target, limit)
	for len(parts) < limit {
		best := -1
		for i, p := range parts {
			splittable := p.kind == "dir" && !p.split && len(p.nodes[0].sortedChildren()) > 0 || p.kind == "rest" && len(p.nodes) > 1
			if splittable && (best < 0 || p.code > parts[best].code) {
				best = i
			}
		}
		// Up to the target the largest module splits; past it, up to the
		// limit, only one still twice the average size.
		if best < 0 || parts[best].code*target < total/2 || len(parts) >= target && parts[best].code*target < 2*total {
			break
		}
		chosen := parts[best]
		if chosen.kind == "rest" {
			// Promote the largest folded folder to its own module.
			promoted := chosen.nodes[0]
			chosen.nodes = chosen.nodes[1:]
			chosen.code -= promoted.code
			parts = append(parts, &part{id: promoted.path, kind: "dir", nodes: []*dirNode{promoted}, code: promoted.code})
			if len(chosen.nodes) == 1 {
				chosen.kind, chosen.id = "dir", chosen.nodes[0].path
			}
			continue
		}
		children := splitNode(chosen.nodes[0], total, target, limit-len(parts)+1)
		if len(children) <= 1 {
			chosen.split = true
			continue
		}
		parts = append(append(parts[:best:best], children...), parts[best+1:]...)
	}
	parts = splitFlatFolders(parts, links, total, target, limit)
	p := &partition{root: root, byFile: map[string]string{}, byOwn: map[string]string{}, byDir: map[string]string{}, ownDirs: map[string]string{}}
	for _, part := range parts {
		switch part.kind {
		case "file":
			p.byFile[part.paths[0]] = part.id
		case "other-files":
			p.byOwn[part.nodes[0].path] = part.id
		case "files":
			p.ownDirs[part.nodes[0].path] = part.id
		default:
			for _, n := range part.nodes {
				p.byDir[n.path] = part.id
			}
		}
	}
	sort.SliceStable(parts, func(i, j int) bool { return parts[i].code > parts[j].code })
	p.order = parts
	return p
}

// splitNode is a folder's modules one level down: each subfolder (looked
// through while it only holds one subfolder), the folder's own files, and
// the small subfolders folded together.
func splitNode(n *dirNode, total, target, slots int) []*part {
	small := total / (target * 5)
	var kept []*dirNode
	var rest []*dirNode
	for _, c := range n.sortedChildren() {
		for c.ownFiles == 0 {
			kids := c.sortedChildren()
			if len(kids) != 1 {
				break
			}
			c = kids[0]
		}
		if c.weight < small {
			rest = append(rest, c)
		} else {
			kept = append(kept, c)
		}
	}
	// Keep the split within the free slots: the smallest kept folders fold too.
	room := max(slots-1, 2)
	if n.ownFiles > 0 {
		room--
	}
	if len(rest) > 0 {
		room--
	}
	if len(kept) > room {
		rest = append(append([]*dirNode{}, kept[room:]...), rest...)
		kept = kept[:room]
	}
	sort.SliceStable(rest, func(i, j int) bool { return rest[i].weight > rest[j].weight })
	var parts []*part
	for _, c := range kept {
		parts = append(parts, &part{id: c.path, kind: "dir", nodes: []*dirNode{c}, code: c.code})
	}
	if n.ownFiles > 0 {
		id := n.path + "/(files)"
		if n.path == "" {
			id = "(root)"
		}
		parts = append(parts, &part{id: id, kind: "files", nodes: []*dirNode{n}, code: n.ownCode})
	}
	restCode := 0
	for _, c := range rest {
		restCode += c.code
	}
	switch len(rest) {
	case 0:
	case 1:
		parts = append(parts, &part{id: rest[0].path, kind: "dir", nodes: rest, code: restCode})
	default:
		id := n.path + "/(other)"
		if n.path == "" {
			id = "(other)"
		}
		parts = append(parts, &part{id: id, kind: "rest", nodes: rest, code: restCode})
	}
	return parts
}

// splitFlatFolders gives the largest files of a big folder with no
// subfolders their own boxes, where files are the language's modules (not
// Go, whose package is the folder): a flat crate or package is otherwise one
// box with no arrows.
func splitFlatFolders(parts []*part, links []importLink, total, target, limit int) []*part {
	importers := map[string]map[string]bool{}
	for _, link := range links {
		if importers[link.target] == nil {
			importers[link.target] = map[string]bool{}
		}
		importers[link.target][link.from] = true
	}
	perImporter := total / max(len(links), 1) / 2
	var out []*part
	for i, p := range parts {
		n := p.nodes[0]
		flat := p.kind == "files" || p.kind == "dir" && len(n.sortedChildren()) == 0
		goCode := 0
		for _, f := range n.files {
			if f.Lang == "Go" {
				goCode += f.Code
			}
		}
		// A flat folder holding a third of the code may go past the limit: its
		// files are the repository's structure.
		slots := max(limit-(len(parts)-i)-len(out)+1, 14)
		if !flat || len(n.files) < 4 || n.ownCode*3 < total || goCode*2 > n.ownCode || slots < 4 {
			out = append(out, p)
			continue
		}
		files := append([]*scannedFile{}, n.files...)
		// A file many siblings name counts like an average file per importer.
		average := max(n.ownCode/len(n.files), perImporter)
		weight := func(f *scannedFile) int { return f.Code + len(importers[f.Path])*average/4 }
		sort.SliceStable(files, func(a, b int) bool {
			if weight(files[a]) != weight(files[b]) {
				return weight(files[a]) > weight(files[b])
			}
			return files[a].Path < files[b].Path
		})
		keep := min(slots-1, 16, len(files)-1)
		for _, f := range files[:keep] {
			out = append(out, &part{id: f.Path, kind: "file", nodes: []*dirNode{n}, paths: []string{f.Path}, code: f.Code})
		}
		restCode := 0
		var restPaths []string
		for _, f := range files[keep:] {
			restCode += f.Code
			restPaths = append(restPaths, f.Path)
		}
		id := n.path + "/(other files)"
		if n.path == "" {
			id = "(other files)"
		}
		out = append(out, &part{id: id, kind: "other-files", nodes: []*dirNode{n}, paths: restPaths, code: restCode})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].code > out[j].code })
	return out
}

// weighImporters counts, for every folder, the files outside it that import
// into it, and weighs the folder by its code plus a share of the repository's
// code per importer: a small package half the code imports is a module.
func weighImporters(root *dirNode, links []importLink, total int) {
	nodes := map[string]*dirNode{}
	var walk func(n *dirNode)
	walk = func(n *dirNode) {
		nodes[n.path] = n
		for _, c := range n.children {
			walk(c)
		}
	}
	walk(root)
	seen := map[string]map[string]bool{}
	for _, link := range links {
		dir := strings.TrimSuffix(link.target, "/")
		if !strings.HasSuffix(link.target, "/") {
			dir = path.Dir(link.target)
		}
		if dir == "." {
			dir = ""
		}
		for current := dir; current != ""; current = parentDir(current) {
			if link.from == current || strings.HasPrefix(link.from, current+"/") {
				break
			}
			set := seen[current]
			if set == nil {
				set = map[string]bool{}
				seen[current] = set
			}
			set[link.from] = true
		}
	}
	files := max(len(links), 1)
	perImporter := total / files / 2
	for p, n := range nodes {
		n.importers = len(seen[p])
		n.weight = n.code + n.importers*perImporter
	}
}

func parentDir(dir string) string {
	if index := strings.LastIndexByte(dir, '/'); index >= 0 {
		return dir[:index]
	}
	return ""
}

// moduleOfDir is the module a file directly in dir belongs to.
func (p *partition) moduleOfDir(dir string) string {
	if dir == "." {
		dir = ""
	}
	if id, ok := p.byOwn[dir]; ok {
		return id
	}
	if id, ok := p.ownDirs[dir]; ok {
		return id
	}
	for current := dir; ; {
		if id, ok := p.byDir[current]; ok {
			return id
		}
		if current == "" {
			return ""
		}
		if index := strings.LastIndexByte(current, '/'); index >= 0 {
			current = current[:index]
		} else {
			current = ""
		}
	}
}

func (p *partition) moduleOfFile(file string) string {
	if id, ok := p.byFile[file]; ok {
		return id
	}
	return p.moduleOfDir(path.Dir(file))
}

// modules lists the modules, largest first, with their counts.
func (p *partition) modules(files, tests []*scannedFile) []Module {
	index := map[string]*Module{}
	langs := map[string]map[string]*LangStat{}
	var out []*Module
	for _, part := range p.order {
		m := &Module{ID: part.id, Kind: part.kind}
		if part.paths != nil {
			m.Paths = part.paths
		} else {
			for _, n := range part.nodes {
				m.Paths = append(m.Paths, n.path)
			}
		}
		index[part.id] = m
		langs[part.id] = map[string]*LangStat{}
		out = append(out, m)
	}
	byModule := map[string][]*scannedFile{}
	for _, f := range files {
		m := index[f.Module]
		if m == nil {
			continue
		}
		m.Files++
		m.Code += f.Code
		stat := langs[f.Module][f.Lang]
		if stat == nil {
			stat = &LangStat{Name: f.Lang}
			langs[f.Module][f.Lang] = stat
		}
		stat.Files++
		stat.Code += f.Code
		byModule[f.Module] = append(byModule[f.Module], f)
	}
	for _, f := range tests {
		if m := index[f.Module]; m != nil {
			m.TestCode += f.Code
		}
	}
	result := make([]Module, 0, len(out))
	for _, m := range out {
		if m.Files == 0 {
			continue
		}
		m.Langs = sortedLangs(langs[m.ID])
		top := byModule[m.ID]
		sort.Slice(top, func(i, j int) bool {
			if top[i].Code != top[j].Code {
				return top[i].Code > top[j].Code
			}
			return top[i].Path < top[j].Path
		})
		for _, f := range top[:min(len(top), 5)] {
			m.TopFiles = append(m.TopFiles, f.Path)
		}
		result = append(result, *m)
	}
	sort.SliceStable(result, func(i, j int) bool { return result[i].Code > result[j].Code })
	return result
}

// moduleEdges folds file imports into module arrows.
func moduleEdges(links []importLink, modules []Module) []Edge {
	known := map[string]bool{}
	for _, m := range modules {
		known[m.ID] = true
	}
	type key struct{ from, to string }
	edges := map[key]*Edge{}
	var order []key
	for _, link := range links {
		if link.fromModule == link.toModule || !known[link.fromModule] || !known[link.toModule] {
			continue
		}
		k := key{link.fromModule, link.toModule}
		edge := edges[k]
		if edge == nil {
			edge = &Edge{From: k.from, To: k.to, Sample: Cite{File: link.from, Line: link.line}, Target: link.target}
			edges[k] = edge
			order = append(order, k)
		}
		edge.Count++
	}
	out := make([]Edge, 0, len(order))
	for _, k := range order {
		out = append(out, *edges[k])
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		if out[i].From != out[j].From {
			return out[i].From < out[j].From
		}
		return out[i].To < out[j].To
	})
	degree := map[string][2]int{}
	for _, e := range out {
		d := degree[e.From]
		d[1]++
		degree[e.From] = d
		d = degree[e.To]
		d[0]++
		degree[e.To] = d
	}
	for i := range modules {
		modules[i].In, modules[i].Out = degree[modules[i].ID][0], degree[modules[i].ID][1]
	}
	return out
}

// centralFiles are the files (or Go packages) most other files import.
func centralFiles(links []importLink, p *partition) []Central {
	importers := map[string]map[string]bool{}
	for _, link := range links {
		if link.from == link.target {
			continue
		}
		set := importers[link.target]
		if set == nil {
			set = map[string]bool{}
			importers[link.target] = set
		}
		set[link.from] = true
	}
	out := make([]Central, 0, len(importers))
	for target, set := range importers {
		if len(set) < 2 {
			continue
		}
		out = append(out, Central{Path: target, Module: p.moduleOfTarget(target), Importers: len(set)})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Importers != out[j].Importers {
			return out[i].Importers > out[j].Importers
		}
		return out[i].Path < out[j].Path
	})
	return out[:min(len(out), 30)]
}

// moduleOfTarget is the module of an import target: a file, or a folder
// (a Go package) given with a trailing slash.
func (p *partition) moduleOfTarget(target string) string {
	if dir, ok := strings.CutSuffix(target, "/"); ok {
		return p.moduleOfDir(dir)
	}
	return p.moduleOfFile(target)
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return strconv.Itoa(n) + " " + word + "s"
}
