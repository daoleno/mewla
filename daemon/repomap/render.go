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

// The page's own words (headings, labels, the footer) are English, one
// source. A map written for a person in another language says so in
// map.json's language field; for the languages below the page swaps those
// words, the rest stays English. Keys name the labels in page.html.
const (
	langEnglish = "en"
	langZhCN    = "zh-CN"
)

// pageLanguage maps map.json's language to the language the page speaks.
// Missing or unknown means English.
func pageLanguage(language string) string {
	switch strings.ToLower(strings.ReplaceAll(strings.TrimSpace(language), "_", "-")) {
	case "zh", "zh-cn", "zh-hans", "zh-hans-cn":
		return langZhCN
	}
	return langEnglish
}

// chromeTable is the label table for a page language; nil for English.
func chromeTable(lang string) map[string]string {
	if lang == langZhCN {
		return chromeZhCN
	}
	return nil
}

var chromeZhCN = map[string]string{
	"title_suffix":        "代码地图",
	"layer_other":         "其他",
	"layer_modules":       "模块",
	"eyebrow":             "代码仓库地图",
	"tab_overview":        "概览",
	"tab_architecture":    "架构",
	"tab_flows":           "流程",
	"tab_change":          "变化",
	"tab_start":           "从哪读起",
	"switch_theme":        "切换主题",
	"badge_observed":      "实测",
	"badge_inferred":      "推断",
	"cite_moved":          " — 已从第 {n} 行改正",
	"open":                "打开 ↗",
	"not_verified":        "未验证：{why}",
	"meta_commit":         "提交于 {date}",
	"meta_mapped":         "生成于 {date}",
	"meta_dirty":          "工作区有未提交的改动",
	"lang_other":          "其他",
	"stat_code":           "代码行",
	"stat_files":          "源文件",
	"stat_modules":        "模块",
	"stat_commits":        "提交",
	"stat_commits_recent": "提交（近期）",
	"stat_authors":        "位作者，近 {d} 天",
	"stat_tests":          "测试代码行",
	"h_what":              "这是什么",
	"no_summary":          "还没有写概述。",
	"h_run":               "怎么跑",
	"h_ship":              "怎么发布",
	"h_arch":              "架构",
	"arch_lede":           "方块是模块，大小按代码行数。箭头是模块之间真实的引用：导入，以及 Rust 里一个文件用到另一个文件的类型。分层和名字是读代码得来的。点一个方块看看。",
	"panel_empty":         "点一个模块，看它做什么、有哪些关键文件、谁在用它。",
	"box_n":               "{lines} 行 · {files} 个文件",
	"key_in":              "用到所选模块",
	"key_out":             "被所选模块用到",
	"key_edge":            "其他引用（宽屏）",
	"none":                "无。",
	"more":                "…还有 {n} 个",
	"close":               "关闭",
	"kv_code":             "代码行",
	"kv_files":            "文件",
	"kv_tests":            "测试行",
	"kv_commits":          "提交",
	"kv_commits_w":        "近 {d} 天提交",
	"kv_recent":           "近 30 天",
	"kv_last":             "最近改动",
	"folds":               "合并了这些小目录",
	"key_files":           "关键文件",
	"used_by":             "被谁用（{n}）",
	"uses":                "用到谁（{n}）",
	"largest":             "最大的文件",
	"who_works":           "谁在这里改",
	"h_flows":             "关键流程",
	"flows_lede":          "一步一步看会发生什么，每一步都标了代码位置。点位置可以看那几行。",
	"no_flows":            "还没有写流程。",
	"h_change":            "哪里常改",
	"change_lede":         "来自 git 历史：地图所在提交之前的 {d} 天，共 {n} 个提交。",
	"no_git":              "不是 git 仓库，没有历史。",
	"h_hot":               "热点：改得多，文件也大",
	"hot_n":               "{c} 次提交 · {l} 行",
	"h_busy":              "最活跃的模块（全部 / 近 30 天）",
	"h_recent":            "最近动态",
	"people_note":         "统计窗口内的提交数。想看某个模块：到「架构」里点它的方块。",
	"h_start":             "从哪读起",
	"start_lede":          "按顺序读这些文件。",
	"no_start":            "还没有写阅读清单。",
	"h_gloss":             "术语表",
	"foot_observed":       "实测",
	"foot_obs_1":          "的内容（大小、箭头、历史）来自 ",
	"foot_obs_2":          "，对应提交 {c}。",
	"this_tree":           "当前工作区",
	"foot_inferred":       "推断",
	"foot_inf":            "的文字（名字、分层、流程、解释）由智能体读代码写成；它引用的每个位置都对照代码检查过。",
	"foot_checks":         "共检查 {total} 处引用：{ok} 处准确，{moved} 处已改到符号所在的行，{unchecked} 处没有符号可查，{broken} 处失效。",
	"foot_imports":        "导入：{r} 个已解析，{u} 个未解析。{methods}",
}

func chromeLabel(table map[string]string, key, english string) string {
	if v, ok := table[key]; ok {
		return v
	}
	return english
}
