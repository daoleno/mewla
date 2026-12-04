package repomap

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

// Digest is the facts as the agent reads them: compact, every number
// observed, with what map.json still lacks or now cites stale code.
func Digest(dir string, facts *Facts, j *Judgment) string {
	var b strings.Builder
	w := func(format string, args ...any) { fmt.Fprintf(&b, format, args...) }
	r := facts.Repo
	w("# Repo facts: %s", r.Name)
	if r.Commit != "" {
		w(" @ %s", short(r.Commit))
	}
	w("\n\nObserved by `mewla repo-map scan` (exact, repeatable). Nothing here is a guess.\n\n")
	w("- Repository: %s\n", r.Root)
	if r.Source != r.Root {
		w("- Source: %s\n", r.Source)
	}
	if r.WebURL != "" {
		w("- Web: %s\n", r.WebURL)
	}
	if r.Branch != "" {
		w("- Branch: %s, commit date %s", r.Branch, r.Date)
		if r.Dirty {
			w(" (working tree has uncommitted changes; the map reads the working tree)")
		}
		w("\n")
	}
	w("- Map folder: %s — write %s here, then run `mewla repo-map render %s`\n", dir, JudgmentFile, dir)
	t := facts.Totals
	w("- %d source files, %d code lines (plus %d test files, %d test lines; %d generated or vendored files left out)\n",
		t.Files, t.Code, t.TestFiles, t.TestCode, t.Generated)
	var langs []string
	for _, l := range t.Languages[:min(len(t.Languages), 8)] {
		langs = append(langs, fmt.Sprintf("%s %d%%", l.Name, percent(l.Code, t.Code)))
	}
	w("- Languages: %s\n", strings.Join(langs, ", "))
	var methods []string
	for lang, method := range facts.Imports.Methods {
		methods = append(methods, lang+": "+method)
	}
	sort.Strings(methods)
	w("- Imports: %d resolved, %d unresolved. %s\n", facts.Imports.Resolved, facts.Imports.Unresolved, strings.Join(methods, "; "))
	if g := facts.Git; g != nil {
		w("- History: %d commits", g.Commits)
		if g.Shallow {
			w(" (shallow clone)")
		}
		w(", first %s, last %s; %d commits in the %d days before the last\n", day(g.First), day(g.Last), g.Window, g.WindowDays)
	}

	if c := facts.Changes; c != nil {
		w("\n## Changed since the last map (%s)\n\n", short(c.From))
		if c.Full {
			w("The last map cannot be compared to this one: review every part of %s.\n", JudgmentFile)
		} else if len(c.Files) == 0 {
			w("No file changed.\n")
		} else {
			w("%d files changed, in modules: %s\n\n", len(c.Files), strings.Join(c.Modules, ", "))
			for _, f := range c.Files[:min(len(c.Files), 60)] {
				w("- %s\n", f)
			}
			if len(c.Files) > 60 {
				w("- … %d more\n", len(c.Files)-60)
			}
		}
	}
	if c := facts.Changes; c != nil && (len(c.NewModules) > 0 || len(c.GoneModules) > 0) {
		w("\nThe module cut changed. New modules: %s. Gone modules: %s. Place the new ones in layers with notes, and drop the gone ones from %s.\n",
			orNone(c.NewModules), orNone(c.GoneModules), JudgmentFile)
	}
	if j == nil {
		w("\n## %s\n\nNot written yet.\n", JudgmentFile)
	} else {
		stale := staleParts(facts, j)
		w("\n## %s\n\nWritten: %d layers, %d module notes, %d flows, %d start files, %d terms.\n", JudgmentFile,
			len(j.Layers), len(j.Modules), len(j.Flows), len(j.Start), len(j.Glossary))
		if len(stale) > 0 {
			w("\nParts that cite changed files or changed modules; re-read the code they cite and update only these:\n\n")
			for _, s := range stale {
				w("- %s\n", s)
			}
		}
		if missing := unnotedModules(facts, j); len(missing) > 0 {
			w("\nModules with no note or layer yet: %s\n", strings.Join(missing, ", "))
		}
	}

	w("\n## Manifests\n\n")
	for _, m := range facts.Manifests[:min(len(facts.Manifests), 30)] {
		w("- %s (%s", m.Path, m.Kind)
		if m.Name != "" {
			w(", %s", m.Name)
		}
		w(")")
		if len(m.Scripts) > 0 {
			keys := make([]string, 0, len(m.Scripts))
			for k := range m.Scripts {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			var parts []string
			for _, k := range keys[:min(len(keys), 14)] {
				if v := m.Scripts[k]; v != "" {
					parts = append(parts, fmt.Sprintf("%s: `%s`", k, clip(v, 90)))
				} else {
					parts = append(parts, k)
				}
			}
			w(" — %s", strings.Join(parts, "; "))
		}
		w("\n")
	}
	list := func(title string, items []string) {
		if len(items) == 0 {
			return
		}
		w("\n## %s\n\n", title)
		for _, item := range items {
			w("- %s\n", item)
		}
	}
	list("Entrypoints", facts.Entrypoints)
	list("Deploy and CI files", facts.Deploy)
	list("Docs", facts.Docs)

	w("\n## Modules (largest first)\n\nIDs are fixed by the scan; use them as they are in %s. in/out = modules importing it / it imports.\n\n", JudgmentFile)
	w("| module | kind | files | code | tests | in | out | commits (30d) | top files |\n|---|---|---|---|---|---|---|---|---|\n")
	for _, m := range facts.Modules {
		top := make([]string, 0, 3)
		for _, f := range m.TopFiles[:min(len(m.TopFiles), 3)] {
			top = append(top, strings.TrimPrefix(f, commonDir(m)))
		}
		w("| %s | %s | %d | %d | %d | %d | %d | %d (%d) | %s |\n", m.ID, m.Kind, m.Files, m.Code, m.TestCode, m.In, m.Out, m.Commits, m.Recent, strings.Join(top, ", "))
	}
	for _, m := range facts.Modules {
		if m.Kind == "rest" {
			w("\n%s folds: %s\n", m.ID, strings.Join(m.Paths, ", "))
		}
	}

	w("\n## Module imports (observed arrows, most imports first)\n\n")
	for _, e := range facts.Edges[:min(len(facts.Edges), 90)] {
		w("- %s → %s ×%d (e.g. %s:%d imports %s)\n", e.From, e.To, e.Count, e.Sample.File, e.Sample.Line, e.Target)
	}
	if len(facts.Edges) > 90 {
		w("- … %d more arrows in facts.json\n", len(facts.Edges)-90)
	}
	w("\n## Most imported (files, or Go packages ending in /)\n\n")
	for _, c := range facts.Central[:min(len(facts.Central), 20)] {
		w("- %s — %d importing files\n", c.Path, c.Importers)
	}
	if len(facts.External) > 0 {
		var ext []string
		for _, e := range facts.External[:min(len(facts.External), 25)] {
			ext = append(ext, fmt.Sprintf("%s (%d)", e.Name, e.Importers))
		}
		w("\n## External imports (importing files)\n\n%s\n", strings.Join(ext, ", "))
	}
	if len(facts.Hotspots) > 0 {
		w("\n## Hotspots (commits in window × code lines)\n\n")
		for _, h := range facts.Hotspots[:min(len(facts.Hotspots), 12)] {
			w("- %s — %d commits, %d lines\n", h.Path, h.Commits, h.Code)
		}
	}
	if g := facts.Git; g != nil {
		var authors []string
		for _, a := range g.Authors {
			authors = append(authors, fmt.Sprintf("%s (%d)", a.Name, a.Count))
		}
		w("\n## Authors in window\n\n%s\n\n## Recent commits\n\n", strings.Join(authors, ", "))
		for _, c := range g.Recent[:min(len(g.Recent), 12)] {
			w("- %s %s %s — %s\n", short(c.SHA), day(c.Date), c.Author, clip(c.Subject, 110))
		}
	}
	return b.String()
}

func orNone(list []string) string {
	if len(list) == 0 {
		return "none"
	}
	return strings.Join(list, ", ")
}

func commonDir(m Module) string {
	if len(m.Paths) == 1 && m.Paths[0] != "" {
		return m.Paths[0] + "/"
	}
	return ""
}

func percent(part, whole int) int {
	if whole == 0 {
		return 0
	}
	return int(float64(part)*100/float64(whole) + 0.5)
}

func short(sha string) string {
	if len(sha) > 9 {
		return sha[:9]
	}
	return sha
}

func day(date string) string {
	if len(date) >= 10 {
		return date[:10]
	}
	return date
}

// staleParts are map.json places citing a changed file or set in a changed
// module.
func staleParts(facts *Facts, j *Judgment) []string {
	c := facts.Changes
	if c == nil || c.Full {
		return nil
	}
	changed := map[string]bool{}
	for _, f := range c.Files {
		changed[f] = true
	}
	changedModules := map[string]bool{}
	for _, m := range c.Modules {
		changedModules[m] = true
	}
	var out []string
	cites := func(where string, cite Cite) {
		if changed[filepath.ToSlash(cite.File)] {
			out = append(out, fmt.Sprintf("%s cites %s", where, cite.File))
		}
	}
	for i, s := range j.Summary.Run {
		cites(fmt.Sprintf("summary.run[%d]", i), s.Cite)
	}
	for i, s := range j.Summary.Deploy {
		cites(fmt.Sprintf("summary.deploy[%d]", i), s.Cite)
	}
	ids := make([]string, 0, len(j.Modules))
	for id := range j.Modules {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		note := j.Modules[id]
		if changedModules[id] {
			out = append(out, fmt.Sprintf("modules[%q] (module changed: check its title and purpose)", id))
		}
		for i, k := range note.Key {
			cites(fmt.Sprintf("modules[%q].key[%d]", id, i), k.Cite)
		}
	}
	for i, flow := range j.Flows {
		for k, step := range flow.Steps {
			cites(fmt.Sprintf("flows[%d] %q step %d", i, flow.Name, k+1), step.Cite)
		}
	}
	for i, s := range j.Start {
		cites(fmt.Sprintf("start[%d]", i), s.Cite)
	}
	for i, term := range j.Glossary {
		cites(fmt.Sprintf("glossary[%d] %q", i, term.Term), term.Cite)
	}
	return out
}

func unnotedModules(facts *Facts, j *Judgment) []string {
	placed := map[string]bool{}
	for _, l := range j.Layers {
		for _, id := range l.Modules {
			placed[id] = true
		}
	}
	var out []string
	for _, m := range facts.Modules {
		if _, ok := j.Modules[m.ID]; !ok || !placed[m.ID] {
			out = append(out, m.ID)
		}
	}
	return out
}
