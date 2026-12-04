// Package repomap turns a repository into exact, repeatable facts (files,
// lines of code, modules, the import graph between them, git history) and
// renders those facts plus an agent's judgment (layers, flows, explanations)
// as one self-contained HTML page. The facts are observed; everything the
// agent writes is marked inferred and every claim it makes cites file:line,
// which the renderer checks against the code.
package repomap

// FactsVersion changes when the scan observes differently (its shape, the
// module cut): a map made by another version is scanned again, even at the
// same commit, and the refresh lists the modules that moved.
const FactsVersion = 2

// Facts is what a scan observed, written as facts.json beside the page.
type Facts struct {
	Version     int          `json:"version"`
	GeneratedAt string       `json:"generated_at"`
	Repo        RepoInfo     `json:"repo"`
	Totals      Totals       `json:"totals"`
	Files       []File       `json:"files"`
	Modules     []Module     `json:"modules"`
	Edges       []Edge       `json:"edges"`
	Central     []Central    `json:"central"`
	External    []External   `json:"external,omitempty"`
	Imports     ImportStats  `json:"imports"`
	Manifests   []Manifest   `json:"manifests,omitempty"`
	Entrypoints []string     `json:"entrypoints,omitempty"`
	Deploy      []string     `json:"deploy,omitempty"`
	Docs        []string     `json:"docs,omitempty"`
	Git         *GitFacts    `json:"git,omitempty"`
	Hotspots    []Hotspot    `json:"hotspots,omitempty"`
	Changes     *ChangeSince `json:"changes,omitempty"`
}

type RepoInfo struct {
	Name   string `json:"name"`
	Root   string `json:"root"`
	Source string `json:"source"`
	Commit string `json:"commit,omitempty"`
	Branch string `json:"branch,omitempty"`
	Date   string `json:"date,omitempty"`
	Remote string `json:"remote,omitempty"`
	// WebURL is the remote's browsable https address (GitHub, GitLab,
	// Codeberg), for blob links at Commit.
	WebURL string `json:"web_url,omitempty"`
	Dirty  bool   `json:"dirty,omitempty"`
	Git    bool   `json:"git"`
}

type Totals struct {
	Files     int        `json:"files"`
	Code      int        `json:"code"`
	TestFiles int        `json:"test_files"`
	TestCode  int        `json:"test_code"`
	Generated int        `json:"generated_files"`
	Languages []LangStat `json:"languages"`
}

type LangStat struct {
	Name  string `json:"name"`
	Files int    `json:"files"`
	Code  int    `json:"code"`
}

// File is one counted source file. Generated and vendored files are counted
// in Totals.Generated only.
type File struct {
	Path   string `json:"path"`
	Lang   string `json:"lang"`
	Code   int    `json:"code"`
	Lines  int    `json:"lines"`
	Module string `json:"module"`
	Test   bool   `json:"test,omitempty"`
}

// Module is a box on the map: a directory subtree (Kind "dir"), the files
// directly in a directory whose subfolders are their own modules ("files"),
// or several small sibling subtrees folded together ("rest").
type Module struct {
	ID       string     `json:"id"`
	Kind     string     `json:"kind"`
	Paths    []string   `json:"paths"`
	Files    int        `json:"files"`
	Code     int        `json:"code"`
	TestCode int        `json:"test_code,omitempty"`
	Langs    []LangStat `json:"langs"`
	TopFiles []string   `json:"top_files"`
	In       int        `json:"in"`
	Out      int        `json:"out"`
	Commits  int        `json:"commits,omitempty"`
	Recent   int        `json:"recent,omitempty"`
	Authors  []Count    `json:"authors,omitempty"`
	Last     string     `json:"last,omitempty"`
}

// Edge is one module importing another: Count imports between them, Sample the
// first one found (file:line and what it imports).
type Edge struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Count  int    `json:"count"`
	Sample Cite   `json:"sample"`
	Target string `json:"target"`
}

// Cite is a place in the code: a repository path, a 1-based line and,
// written by the agent, a symbol the line holds.
type Cite struct {
	File   string `json:"file"`
	Line   int    `json:"line,omitempty"`
	Symbol string `json:"symbol,omitempty"`
}

// Central is a file (or a Go package directory) many files import.
type Central struct {
	Path      string `json:"path"`
	Module    string `json:"module"`
	Importers int    `json:"importers"`
}

type External struct {
	Name      string `json:"name"`
	Lang      string `json:"lang"`
	Importers int    `json:"importers"`
}

type ImportStats struct {
	Methods    map[string]string `json:"methods"`
	Resolved   int               `json:"resolved"`
	Unresolved int               `json:"unresolved"`
}

type Manifest struct {
	Path    string            `json:"path"`
	Kind    string            `json:"kind"`
	Name    string            `json:"name,omitempty"`
	Scripts map[string]string `json:"scripts,omitempty"`
}

type GitFacts struct {
	Commits    int      `json:"commits"`
	Shallow    bool     `json:"shallow,omitempty"`
	First      string   `json:"first,omitempty"`
	Last       string   `json:"last,omitempty"`
	WindowDays int      `json:"window_days"`
	Window     int      `json:"window_commits"`
	Authors    []Count  `json:"authors"`
	Recent     []Commit `json:"recent"`
}

type Count struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

type Commit struct {
	SHA     string   `json:"sha"`
	Date    string   `json:"date"`
	Author  string   `json:"author"`
	Subject string   `json:"subject"`
	Modules []string `json:"modules,omitempty"`
}

// Hotspot is a file that is both large and often changed: Score is its
// commits in the window times its code lines.
type Hotspot struct {
	Path    string `json:"path"`
	Module  string `json:"module"`
	Commits int    `json:"commits"`
	Code    int    `json:"code"`
	Score   int    `json:"score"`
}

// ChangeSince is what changed between the last map's commit and this one.
type ChangeSince struct {
	From    string   `json:"from"`
	Files   []string `json:"files"`
	Modules []string `json:"modules"`
	// NewModules and GoneModules are module IDs this scan has that the last
	// had not, and the other way round (the cut moves as the code grows).
	NewModules  []string `json:"new_modules,omitempty"`
	GoneModules []string `json:"gone_modules,omitempty"`
	// Full is set when the earlier map cannot be compared (another facts
	// version, a commit no longer in the history).
	Full bool `json:"full,omitempty"`
}
