package repomap

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"html"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

//go:embed page.html
var pageTemplate string

type pageModule struct {
	Module
	Title     string    `json:"title,omitempty"`
	Purpose   string    `json:"purpose,omitempty"`
	Key       []pageKey `json:"key,omitempty"`
	Layer     int       `json:"layer"`
	LayerName string    `json:"layer_name,omitempty"`
}

type pageKey struct {
	Why  string       `json:"why"`
	Cite *CheckedCite `json:"cite"`
}

type pageStep struct {
	Text   string       `json:"text"`
	Module string       `json:"module,omitempty"`
	Cite   *CheckedCite `json:"cite,omitempty"`
}

type pageFlow struct {
	Name    string     `json:"name"`
	Summary string     `json:"summary"`
	Steps   []pageStep `json:"steps"`
}

type pageEdge struct {
	From   string       `json:"from"`
	To     string       `json:"to"`
	Count  int          `json:"count"`
	Sample *CheckedCite `json:"sample"`
}

type pageTerm struct {
	Term    string       `json:"term"`
	Meaning string       `json:"meaning"`
	Cite    *CheckedCite `json:"cite,omitempty"`
}

type pageData struct {
	Repo       RepoInfo `json:"repo"`
	Totals     Totals   `json:"totals"`
	RenderedAt string   `json:"rendered_at"`
	// Language is the language the page speaks ("en" or "zh-CN"); Chrome
	// holds the page's own labels for it, empty for English.
	Language string            `json:"language"`
	Chrome   map[string]string `json:"chrome,omitempty"`
	Summary  struct {
		What   string     `json:"what"`
		Who    string     `json:"who"`
		Stack  []string   `json:"stack"`
		Run    []pageStep `json:"run"`
		Deploy []pageStep `json:"deploy"`
	} `json:"summary"`
	Layers   []Layer           `json:"layers"`
	Modules  []pageModule      `json:"modules"`
	Edges    []pageEdge        `json:"edges"`
	Flows    []pageFlow        `json:"flows"`
	Start    []pageStep        `json:"start"`
	Glossary []pageTerm        `json:"glossary"`
	Hotspots []Hotspot         `json:"hotspots"`
	Git      *GitFacts         `json:"git,omitempty"`
	Imports  ImportStats       `json:"imports"`
	Methods  map[string]string `json:"methods"`
	Checks   map[string]int    `json:"checks"`
	Problems []Problem         `json:"problems"`
}

// RenderResult is what a render wrote and what map.json must still fix.
type RenderResult struct {
	Page     string
	Checks   map[string]int
	Problems []Problem
}

// Fatal counts the problems that make a claim on the page wrong.
func (r RenderResult) Fatal() int {
	n := 0
	for _, p := range r.Problems {
		if p.Fatal {
			n++
		}
	}
	return n
}

// Render checks map.json against the facts and the code and writes the page.
// The page is written even with problems: broken citations show as broken.
func Render(dir string, now time.Time) (RenderResult, error) {
	facts, err := LoadFacts(dir)
	if err != nil {
		return RenderResult{}, err
	}
	if facts == nil {
		return RenderResult{}, fmt.Errorf("no %s in %s: run mewla repo-map scan first", FactsFile, dir)
	}
	judgment, err := LoadJudgment(dir)
	if err != nil {
		return RenderResult{}, err
	}
	if judgment == nil {
		judgment = &Judgment{}
	}
	data, problems, checks := buildPage(facts, judgment, now)
	raw, err := json.Marshal(data)
	if err != nil {
		return RenderResult{}, err
	}
	title := facts.Repo.Name + " — " + chromeLabel(data.Chrome, "title_suffix", "repo map")
	page := strings.Replace(pageTemplate, `<html lang="en">`, `<html lang="`+data.Language+`">`, 1)
	page = strings.Replace(page, "__TITLE__", html.EscapeString(title), 1)
	page = strings.Replace(page, "__MAP_DATA__", string(raw), 1)
	pagePath := filepath.Join(dir, PageFile)
	if err := writeFileAtomic(pagePath, []byte(page)); err != nil {
		return RenderResult{}, err
	}
	record, _ := json.MarshalIndent(RenderRecord{Commit: facts.Repo.Commit, RenderedAt: data.RenderedAt, Checks: checks}, "", " ")
	if err := writeFileAtomic(filepath.Join(dir, RenderFile), record); err != nil {
		return RenderResult{}, err
	}
	_ = writeDigest(dir, facts)
	return RenderResult{Page: pagePath, Checks: checks, Problems: problems}, nil
}

func buildPage(facts *Facts, j *Judgment, now time.Time) (pageData, []Problem, map[string]int) {
	c := newChecker(facts)
	c.checkModules(facts, j)
	var data pageData
	data.Repo, data.Totals, data.RenderedAt = facts.Repo, facts.Totals, now.UTC().Format(time.RFC3339)
	data.Language = pageLanguage(j.Language)
	data.Chrome = chromeTable(data.Language)
	data.Summary.What, data.Summary.Who, data.Summary.Stack = j.Summary.What, j.Summary.Who, j.Summary.Stack
	for i, s := range j.Summary.Run {
		data.Summary.Run = append(data.Summary.Run, pageStep{Text: s.Text, Cite: c.check(fmt.Sprintf("summary.run[%d]", i), s.Cite, false)})
	}
	for i, s := range j.Summary.Deploy {
		data.Summary.Deploy = append(data.Summary.Deploy, pageStep{Text: s.Text, Cite: c.check(fmt.Sprintf("summary.deploy[%d]", i), s.Cite, false)})
	}

	known := map[string]bool{}
	for _, m := range facts.Modules {
		known[m.ID] = true
	}
	layerOf := map[string]int{}
	for _, layer := range j.Layers {
		kept := Layer{Name: layer.Name, Note: layer.Note}
		for _, id := range layer.Modules {
			if _, dup := layerOf[id]; known[id] && !dup {
				layerOf[id] = len(data.Layers)
				kept.Modules = append(kept.Modules, id)
			}
		}
		if len(kept.Modules) > 0 {
			data.Layers = append(data.Layers, kept)
		}
	}
	var other []string
	for _, m := range facts.Modules {
		if _, ok := layerOf[m.ID]; !ok {
			other = append(other, m.ID)
		}
	}
	if len(other) > 0 {
		name := chromeLabel(data.Chrome, "layer_other", "Other")
		if len(data.Layers) == 0 {
			name = chromeLabel(data.Chrome, "layer_modules", "Modules")
		}
		for _, id := range other {
			layerOf[id] = len(data.Layers)
		}
		data.Layers = append(data.Layers, Layer{Name: name, Modules: other})
	}
	ids := make([]string, 0, len(j.Modules))
	for id := range j.Modules {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	keys := map[string][]pageKey{}
	for _, id := range ids {
		for i, k := range j.Modules[id].Key {
			if cc := c.check(fmt.Sprintf("modules[%q].key[%d]", id, i), k.Cite, true); cc != nil {
				keys[id] = append(keys[id], pageKey{Why: k.Why, Cite: cc})
			}
		}
	}
	for _, m := range facts.Modules {
		note := j.Modules[m.ID]
		layer := layerOf[m.ID]
		data.Modules = append(data.Modules, pageModule{Module: m, Title: note.Title, Purpose: note.Purpose, Key: keys[m.ID],
			Layer: layer, LayerName: data.Layers[layer].Name})
	}
	moduleOf := map[string]string{}
	for _, f := range facts.Files {
		moduleOf[f.Path] = f.Module
	}
	lines := map[string]int{}
	for _, f := range facts.Files {
		lines[f.Path] = f.Lines
	}
	for _, e := range facts.Edges {
		// An observed arrow's sample is a fact: shown with its lines, not counted as a claim.
		sample := &CheckedCite{Cite: e.Sample, Status: "ok"}
		if fileLines, err := c.fileLines(e.Sample.File); err == nil && e.Sample.Line > 0 && e.Sample.Line <= len(fileLines) {
			start := max(e.Sample.Line-2, 1)
			sample.SnipStart = start
			for _, line := range fileLines[start-1 : min(e.Sample.Line+3, len(fileLines))] {
				sample.Snippet = append(sample.Snippet, clip(strings.ReplaceAll(line, "\t", "  "), 180))
			}
		}
		data.Edges = append(data.Edges, pageEdge{From: e.From, To: e.To, Count: e.Count, Sample: sample})
	}
	for i, f := range j.Flows {
		flow := pageFlow{Name: f.Name, Summary: f.Summary}
		for k, s := range f.Steps {
			cc := c.check(fmt.Sprintf("flows[%d] %q step %d", i, f.Name, k+1), s.Cite, true)
			module := s.Module
			if module == "" && cc != nil {
				module = moduleOf[cc.File]
			}
			flow.Steps = append(flow.Steps, pageStep{Text: s.Text, Module: module, Cite: cc})
		}
		data.Flows = append(data.Flows, flow)
	}
	for i, s := range j.Start {
		data.Start = append(data.Start, pageStep{Text: s.Why, Cite: c.check(fmt.Sprintf("start[%d]", i), s.Cite, true)})
	}
	for i, t := range j.Glossary {
		data.Glossary = append(data.Glossary, pageTerm{t.Term, t.Meaning, c.check(fmt.Sprintf("glossary[%d] %q", i, t.Term), t.Cite, false)})
	}
	data.Hotspots, data.Git, data.Imports, data.Methods = facts.Hotspots, facts.Git, facts.Imports, facts.Imports.Methods
	for _, key := range []string{"ok", "moved", "unchecked", "broken"} {
		if _, ok := c.counts[key]; !ok {
			c.counts[key] = 0
		}
	}
	data.Checks, data.Problems = c.counts, c.problems
	if data.Problems == nil {
		data.Problems = []Problem{}
	}
	if data.Flows == nil {
		data.Flows = []pageFlow{}
	}
	if data.Start == nil {
		data.Start = []pageStep{}
	}
	if data.Hotspots == nil {
		data.Hotspots = []Hotspot{}
	}
	if data.Edges == nil {
		data.Edges = []pageEdge{}
	}
	if data.Glossary == nil {
		data.Glossary = []pageTerm{}
	}
	return data, c.problems, c.counts
}
