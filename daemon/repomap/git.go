package repomap

import (
	"bufio"
	"sort"
	"strconv"
	"strings"
	"time"
)

// historyWindowDays is how far back churn and authorship look, from the
// mapped commit's date (not from today, so a map of one commit is the same
// map whenever it is made).
const (
	historyWindowDays = 180
	recentDays        = 30
	maxWindowCommits  = 4000
)

type gitCommit struct {
	Commit
	when  time.Time
	files []string
}

type gitHistory struct {
	total   int
	shallow bool
	first   string
	last    string
	commits []gitCommit
}

func (g gitRunner) history(lastDate string) (*gitHistory, error) {
	h := &gitHistory{last: lastDate}
	if out, err := g.output("rev-list", "--count", "HEAD"); err == nil {
		h.total, _ = strconv.Atoi(strings.TrimSpace(out))
	}
	if out, err := g.output("rev-parse", "--is-shallow-repository"); err == nil {
		h.shallow = strings.TrimSpace(out) == "true"
	}
	if out, err := g.output("rev-list", "--max-parents=0", "HEAD"); err == nil {
		roots := strings.Fields(out)
		if len(roots) > 0 {
			if date, err := g.output("log", "-1", "--format=%cI", roots[len(roots)-1]); err == nil {
				h.first = strings.TrimSpace(date)
			}
		}
	}
	last, err := time.Parse(time.RFC3339, lastDate)
	if err != nil {
		return h, nil
	}
	since := last.AddDate(0, 0, -historyWindowDays).Format(time.RFC3339)
	out, err := g.output("log", "HEAD", "--no-merges", "--no-renames", "--since="+since,
		"--max-count="+strconv.Itoa(maxWindowCommits), "--name-only", "--format=%x1e%H%x1f%cI%x1f%aN%x1f%s")
	if err != nil {
		return h, err
	}
	scanner := bufio.NewScanner(strings.NewReader(out))
	scanner.Buffer(make([]byte, 1<<20), 16<<20)
	var current *gitCommit
	for scanner.Scan() {
		line := scanner.Text()
		if rest, ok := strings.CutPrefix(line, "\x1e"); ok {
			fields := strings.SplitN(rest, "\x1f", 4)
			if len(fields) != 4 {
				current = nil
				continue
			}
			when, _ := time.Parse(time.RFC3339, fields[1])
			h.commits = append(h.commits, gitCommit{Commit: Commit{SHA: fields[0], Date: fields[1], Author: fields[2], Subject: fields[3]}, when: when})
			current = &h.commits[len(h.commits)-1]
			continue
		}
		if current != nil && strings.TrimSpace(line) != "" {
			current.files = append(current.files, line)
		}
	}
	return h, nil
}

func applyHistory(facts *Facts, h *gitHistory) {
	files := map[string]*File{}
	for i := range facts.Files {
		files[facts.Files[i].Path] = &facts.Files[i]
	}
	modules := map[string]*Module{}
	for i := range facts.Modules {
		modules[facts.Modules[i].ID] = &facts.Modules[i]
	}
	last, _ := time.Parse(time.RFC3339, h.last)
	recentFrom := last.AddDate(0, 0, -recentDays)
	authors := map[string]int{}
	moduleAuthors := map[string]map[string]int{}
	fileCommits := map[string]int{}
	for i, c := range h.commits {
		authors[c.Author]++
		touched := map[string]bool{}
		for _, p := range c.files {
			f := files[p]
			if f == nil {
				continue
			}
			fileCommits[p]++
			touched[f.Module] = true
		}
		var touchedList []string
		for id := range touched {
			m := modules[id]
			if m == nil {
				continue
			}
			touchedList = append(touchedList, id)
			m.Commits++
			if !c.when.Before(recentFrom) {
				m.Recent++
			}
			if m.Last == "" || c.Date > m.Last {
				m.Last = c.Date
			}
			if moduleAuthors[id] == nil {
				moduleAuthors[id] = map[string]int{}
			}
			moduleAuthors[id][c.Author]++
		}
		sort.Strings(touchedList)
		h.commits[i].Modules = touchedList
	}
	for id, counts := range moduleAuthors {
		modules[id].Authors = topCounts(counts, 3)
	}
	g := &GitFacts{Commits: h.total, Shallow: h.shallow, First: h.first, Last: h.last,
		WindowDays: historyWindowDays, Window: len(h.commits), Authors: topCounts(authors, 8)}
	for _, c := range h.commits[:min(len(h.commits), 15)] {
		g.Recent = append(g.Recent, c.Commit)
	}
	facts.Git = g
	for p, n := range fileCommits {
		f := files[p]
		if f.Test {
			continue
		}
		facts.Hotspots = append(facts.Hotspots, Hotspot{Path: p, Module: f.Module, Commits: n, Code: f.Code, Score: n * f.Code})
	}
	sort.Slice(facts.Hotspots, func(i, j int) bool {
		a, b := facts.Hotspots[i], facts.Hotspots[j]
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		return a.Path < b.Path
	})
	facts.Hotspots = facts.Hotspots[:min(len(facts.Hotspots), 15)]
}

func topCounts(counts map[string]int, limit int) []Count {
	out := make([]Count, 0, len(counts))
	for name, n := range counts {
		out = append(out, Count{Name: name, Count: n})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Name < out[j].Name
	})
	return out[:min(len(out), limit)]
}

// changedFiles lists files changed between an earlier commit and the working
// tree, or
// false when the earlier commit is not in this history.
func (g gitRunner) changedFiles(from string) ([]string, bool) {
	if _, err := g.output("cat-file", "-e", from+"^{commit}"); err != nil {
		return nil, false
	}
	// Against the working tree, which is what the scan read: uncommitted
	// edits count as changes too.
	out, err := g.output("diff", "--name-only", "--no-renames", from)
	if err != nil {
		return nil, false
	}
	var files []string
	for _, line := range strings.Split(out, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			files = append(files, line)
		}
	}
	return files, true
}
