package agentmodels

import (
	"cmp"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/lazyre"
	"github.com/daoleno/mewla/daemon/logonce"
)

// Source is how one agent states the reasoning levels it takes. Only the way
// to ask is written here, never a level.
type Source struct {
	// Name is the agent as a refusal calls it.
	Name string
	// HelpFlag is the option whose own --help text lists its levels.
	HelpFlag string
	// Catalog is the command that prints the agent's model catalog, each model
	// with the levels it takes (Codex); FullCatalog asks past the program for
	// models a newer server list may have added.
	Catalog, FullCatalog []string
}

// Sources by provider. A provider without one is not known to say.
var Sources = map[string]Source{
	"codex":       {Name: "Codex", Catalog: []string{"debug", "models", "--bundled"}, FullCatalog: []string{"debug", "models"}},
	"claude":      {Name: "Claude Code", HelpFlag: "--effort"},
	"pi":          {Name: "Pi", HelpFlag: "--thinking"},
	"antigravity": {Name: "Antigravity", HelpFlag: "--effort"},
	"grok":        {Name: "Grok", HelpFlag: "--reasoning-effort"},
}

// Levels are the reasoning levels program takes for model ("" is any model),
// in its own order. An error says why they are not known: it cannot be asked,
// does not say, or does not list the model. Nothing then stands against a
// level.
func Levels(provider, program, model string) ([]string, error) {
	return levelsWithin(answerAge, provider, program, model)
}

func levelsWithin(maxAge time.Duration, provider, program, model string) ([]string, error) {
	source, ok := Sources[provider]
	if !ok {
		return nil, fmt.Errorf("Mewla does not know how to ask %q for its reasoning levels", provider)
	}
	if len(source.Catalog) > 0 {
		return catalogLevels(maxAge, program, source.Catalog, model)
	}
	raw, err := ask(maxAge, program, "--help")
	if err != nil {
		return nil, err
	}
	levels := HelpLevels(string(raw), source.HelpFlag)
	if len(levels) == 0 {
		return nil, fmt.Errorf("its --help lists no levels for %s", source.HelpFlag)
	}
	return levels, nil
}

// CheckLevel refuses a level that the running agent's own list leaves out,
// naming the levels it has. A level it lists, and any level when it cannot be
// asked, passes: the agent is the judge of that one. Only the form is checked
// here.
func CheckLevel(provider, program, model, level string) error {
	if level == "" {
		return nil
	}
	if !ValidLevel(level) {
		return fmt.Errorf("%q is not a reasoning level", level)
	}
	levels, err := Levels(provider, program, model)
	if err != nil || slices.Contains(levels, level) {
		return nil
	}
	// Never a no from an old answer, nor from the list inside the program when
	// the agent's server may have added to it.
	if levels, err = levelsWithin(refusalAge, provider, program, model); err != nil || slices.Contains(levels, level) {
		return nil
	}
	source := Sources[provider]
	if len(source.FullCatalog) > 0 {
		if added, _ := catalogLevels(refusalAge, program, source.FullCatalog, model); slices.Contains(added, level) {
			return nil
		}
	}
	what := source.Name
	if model != "" && len(source.Catalog) > 0 {
		what += " with " + model
	}
	return fmt.Errorf("%s has no reasoning level %q; it has: %s", what, level, strings.Join(levels, ", "))
}

var levelForm = lazyre.New(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

// ValidLevel checks the form of a level only: one plain word, so it can go on a
// command line, into a config value and into a request.
func ValidLevel(level string) bool { return levelForm.MatchString(level) }

// Model is one model of an agent's own catalog.
type Model struct {
	ID, Name string
	Levels   []string
	hidden   bool
}

// Models is the catalog program carries, without the models it hides; none,
// and no error, for an agent whose program does not print one.
func Models(provider, program string) ([]Model, error) {
	source := Sources[provider]
	if len(source.Catalog) == 0 {
		return nil, nil
	}
	models, err := catalogModels(answerAge, program, source.Catalog)
	return slices.DeleteFunc(models, func(m Model) bool { return m.hidden }), err
}

// catalogNotes logs a catalog Mewla cannot read, once per cause.
var catalogNotes logonce.Log

func catalogModels(maxAge time.Duration, program string, args []string) ([]Model, error) {
	raw, err := ask(maxAge, program, args...)
	if err != nil {
		return nil, err
	}
	var catalog struct {
		Models []struct {
			Slug       string `json:"slug"`
			Name       string `json:"display_name"`
			Visibility string `json:"visibility"`
			Levels     []struct {
				Effort string `json:"effort"`
			} `json:"supported_reasoning_levels"`
		} `json:"models"`
	}
	if err := json.Unmarshal(raw, &catalog); err != nil {
		err = fmt.Errorf("%s %s printed no catalog Mewla can read: %w", program, strings.Join(args, " "), err)
		catalogNotes.Note("agentmodels.catalog", err)
		return nil, err
	}
	catalogNotes.Note("agentmodels.catalog", nil)
	models := make([]Model, 0, len(catalog.Models))
	for _, entry := range catalog.Models {
		model := Model{ID: entry.Slug, Name: entry.Name, hidden: entry.Visibility == "hide"}
		for _, level := range entry.Levels {
			if name := strings.TrimSpace(level.Effort); name != "" {
				model.Levels = append(model.Levels, name)
			}
		}
		models = append(models, model)
	}
	return models, nil
}

// catalogLevels are model's levels in a Codex catalog; for no model, every
// level any listed model takes.
func catalogLevels(maxAge time.Duration, program string, args []string, model string) ([]string, error) {
	models, err := catalogModels(maxAge, program, args)
	if err != nil {
		return nil, err
	}
	var levels []string
	for _, entry := range models {
		if model != "" && entry.ID != model || model == "" && entry.hidden {
			continue
		}
		for _, level := range entry.Levels {
			if !slices.Contains(levels, level) {
				levels = append(levels, level)
			}
		}
	}
	if len(levels) == 0 {
		return nil, fmt.Errorf("its model catalog lists no levels for %s", cmp.Or(model, "any model"))
	}
	return levels, nil
}

var (
	// A help line that starts another option ends the one before.
	helpOption = lazyre.New(`^\s*(-\w,?\s*)?--?[A-Za-z]`)
	// "(low, medium, high)", "(none|low|medium)", ": off, minimal, low".
	helpList = lazyre.New(`[(:]\s*([A-Za-z0-9_-]+(?:\s*[|,]\s*[A-Za-z0-9_-]+)+)\s*(?:\)|$)`)
	helpSep  = lazyre.New(`\s*[|,]\s*`)
)

// listsOptions tells a help text from an error message.
func listsOptions(text string) bool {
	return slices.ContainsFunc(strings.Split(text, "\n"), helpOption.MatchString)
}

// HelpLevels reads the values an option lists in a --help text.
func HelpLevels(help, flag string) []string {
	head := regexp.MustCompile(`^\s*(-\w,?\s*)?` + regexp.QuoteMeta(flag) + `(\s|=|$)`)
	var text []string
	inside := false
	for _, line := range strings.Split(help, "\n") {
		if head.MatchString(line) {
			inside = true
			text = append(text, strings.TrimSpace(line))
			continue
		}
		if !inside {
			continue
		}
		if strings.TrimSpace(line) == "" || helpOption.MatchString(line) {
			break
		}
		text = append(text, strings.TrimSpace(line))
	}
	match := helpList.FindStringSubmatch(strings.Join(text, " "))
	if match == nil {
		return nil
	}
	return helpSep.Split(match[1], -1)
}
