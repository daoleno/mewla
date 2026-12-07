package repomap

import (
	"bufio"
	"bytes"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
)

// Judgment is what the agent writes as map.json: the parts only reading the
// code can give. Every place it names is a Cite the renderer checks.
type Judgment struct {
	// Language is the language the text below is written in (a tag such as
	// "zh-CN"); the page's own labels follow it where it has them.
	Language string                `json:"language,omitempty"`
	Summary  Summary               `json:"summary"`
	Layers   []Layer               `json:"layers"`
	Modules  map[string]ModuleNote `json:"modules"`
	Flows    []Flow                `json:"flows"`
	Start    []StartItem           `json:"start"`
	Glossary []Term                `json:"glossary"`
}

type Summary struct {
	What   string   `json:"what"`
	Who    string   `json:"who"`
	Stack  []string `json:"stack"`
	Run    []Step   `json:"run"`
	Deploy []Step   `json:"deploy"`
}

// Step is a command or an action with where it is defined.
type Step struct {
	Text string `json:"text"`
	Cite
}

type Layer struct {
	Name    string   `json:"name"`
	Note    string   `json:"note"`
	Modules []string `json:"modules"`
}

type ModuleNote struct {
	Title   string    `json:"title"`
	Purpose string    `json:"purpose"`
	Key     []KeyFile `json:"key"`
}

type KeyFile struct {
	Why string `json:"why"`
	Cite
}

type Flow struct {
	Name    string     `json:"name"`
	Summary string     `json:"summary"`
	Steps   []FlowStep `json:"steps"`
}

type FlowStep struct {
	Module string `json:"module"`
	Text   string `json:"text"`
	Cite
}

type StartItem struct {
	Why string `json:"why"`
	Cite
}

type Term struct {
	Term    string `json:"term"`
	Meaning string `json:"meaning"`
	Cite
}

// CheckedCite is a citation after the check: Status ok, moved (the symbol
// was found on another line, Line is corrected), unchecked (no symbol given)
// or broken (Problem says why). Snippet holds the lines around it.
type CheckedCite struct {
	Cite
	Status    string   `json:"status"`
	Problem   string   `json:"problem,omitempty"`
	Was       int      `json:"was,omitempty"`
	SnipStart int      `json:"snip_start,omitempty"`
	Snippet   []string `json:"snippet,omitempty"`
}

// Problem is one thing in map.json to fix, by its JSON place.
type Problem struct {
	Where   string `json:"where"`
	Message string `json:"message"`
	Fatal   bool   `json:"fatal"`
}

var secretName = regexp.MustCompile(`(?i)(^|/)(\.env[^/]*|[^/]*secret[^/]*|[^/]*credential[^/]*|[^/]*\.pem|[^/]*\.key|id_rsa[^/]*|[^/]*\.p12|[^/]*token[^/]*\.json)$`)

// checker checks citations against the repository at the mapped commit's
// working tree, caching file lines.
type checker struct {
	root     string
	known    map[string]bool
	lines    map[string][]string
	problems []Problem
	counts   map[string]int
}

func newChecker(facts *Facts) *checker {
	known := map[string]bool{}
	for _, f := range facts.Files {
		known[f.Path] = true
	}
	for _, list := range [][]string{facts.Docs, facts.Deploy, facts.Entrypoints} {
		for _, p := range list {
			known[p] = true
		}
	}
	for _, m := range facts.Manifests {
		known[m.Path] = true
	}
	return &checker{root: facts.Repo.Root, known: known, lines: map[string][]string{}, counts: map[string]int{}}
}

func (c *checker) fileLines(file string) ([]string, error) {
	if lines, ok := c.lines[file]; ok {
		return lines, nil
	}
	content, err := readRepoFile(c.root, file, maxFileBytes)
	if err != nil {
		c.lines[file] = nil
		return nil, err
	}
	var lines []string
	scanner := bufio.NewScanner(bytes.NewReader(content))
	scanner.Buffer(make([]byte, 64<<10), maxFileBytes)
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
	}
	c.lines[file] = lines
	return lines, nil
}

func (c *checker) problem(where, message string, fatal bool) {
	c.problems = append(c.problems, Problem{Where: where, Message: message, Fatal: fatal})
}

// check verifies one citation. A file with no line is a file reference; a
// line with a symbol must hold the symbol within three lines, else the
// nearest line that holds it is taken and reported as moved.
func (c *checker) check(where string, cite Cite, required bool) *CheckedCite {
	cite.File = strings.TrimPrefix(path.Clean(strings.TrimSpace(strings.ReplaceAll(cite.File, "\\", "/"))), "./")
	if cite.File == "" || cite.File == "." {
		if required {
			c.problem(where, "no file cited", true)
			c.counts["broken"]++
		}
		return nil
	}
	out := &CheckedCite{Cite: cite, Status: "ok"}
	broken := func(message string) *CheckedCite {
		out.Status, out.Problem = "broken", message
		c.problem(where, cite.File+": "+message, true)
		c.counts["broken"]++
		return out
	}
	if secretName.MatchString(cite.File) {
		return broken("cites a secret-looking file; cite the code that reads it instead")
	}
	lines, err := c.fileLines(cite.File)
	if err != nil {
		return broken("file not found in the repository")
	}
	if cite.Line < 0 || cite.Line > len(lines) {
		return broken(fmt.Sprintf("line %d is past the end (%d lines)", cite.Line, len(lines)))
	}
	symbol := strings.TrimSpace(cite.Symbol)
	if cite.Line == 0 && symbol == "" {
		c.counts["ok"]++
		return out
	}
	if symbol != "" {
		if cite.Line == 0 || !holds(lines, cite.Line, symbol, 3) {
			found := nearest(lines, cite.Line, symbol)
			if found == 0 {
				return broken(fmt.Sprintf("symbol %q is not in this file", symbol))
			}
			if cite.Line != 0 {
				out.Status, out.Was = "moved", cite.Line
				c.problem(where, fmt.Sprintf("%s: %q is at line %d, not %d (corrected)", cite.File, symbol, found, cite.Line), false)
				c.counts["moved"]++
			} else {
				c.counts["ok"]++
			}
			out.Line = found
		} else {
			// Within reach: point at the line that holds the symbol.
			if exact := nearest(lines[max(cite.Line-4, 0):min(cite.Line+3, len(lines))], 4-max(4-cite.Line, 0), symbol); exact != 0 {
				if fixed := max(cite.Line-4, 0) + exact; fixed != cite.Line {
					out.Line = fixed
					c.counts["nudged"]++
				}
			}
			c.counts["ok"]++
		}
	} else {
		out.Status = "unchecked"
		c.problem(where, cite.File+": line cited without a symbol, so it cannot be checked", false)
		c.counts["unchecked"]++
	}
	start := max(out.Line-3, 1)
	end := min(out.Line+7, len(lines))
	out.SnipStart = start
	for _, line := range lines[start-1 : end] {
		out.Snippet = append(out.Snippet, clip(strings.ReplaceAll(line, "\t", "  "), 180))
	}
	return out
}

func holds(lines []string, line int, symbol string, within int) bool {
	for i := max(line-within, 1); i <= min(line+within, len(lines)); i++ {
		if strings.Contains(lines[i-1], symbol) {
			return true
		}
	}
	return false
}

func nearest(lines []string, line int, symbol string) int {
	best, bestDistance := 0, 0
	for i, text := range lines {
		if !strings.Contains(text, symbol) {
			continue
		}
		distance := i + 1 - line
		if distance < 0 {
			distance = -distance
		}
		if best == 0 || distance < bestDistance {
			best, bestDistance = i+1, distance
		}
	}
	return best
}

// checkModules reports layers and flows naming modules the facts do not have,
// and modules no layer places.
func (c *checker) checkModules(facts *Facts, j *Judgment) {
	known := map[string]bool{}
	for _, m := range facts.Modules {
		known[m.ID] = true
	}
	placed := map[string]bool{}
	for i, layer := range j.Layers {
		for _, id := range layer.Modules {
			if !known[id] {
				c.problem(fmt.Sprintf("layers[%d].modules", i), fmt.Sprintf("%q is not a module of this map", id), true)
				continue
			}
			if placed[id] {
				c.problem(fmt.Sprintf("layers[%d].modules", i), fmt.Sprintf("%q is in two layers", id), true)
			}
			placed[id] = true
		}
	}
	var missing []string
	for _, m := range facts.Modules {
		if !placed[m.ID] {
			missing = append(missing, m.ID)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		c.problem("layers", "modules in no layer (shown under Other): "+strings.Join(missing, ", "), false)
	}
	for id := range j.Modules {
		if !known[id] {
			c.problem("modules", fmt.Sprintf("%q is not a module of this map", id), true)
		}
	}
	for i, flow := range j.Flows {
		for k, step := range flow.Steps {
			if step.Module != "" && !known[step.Module] {
				c.problem(fmt.Sprintf("flows[%d].steps[%d].module", i, k), fmt.Sprintf("%q is not a module of this map", step.Module), true)
			}
		}
	}
}
