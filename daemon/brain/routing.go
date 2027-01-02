package brain

import "path/filepath"

// routing.md is Brain's Worker routing guide. Workspace seeding updates
// untouched copies and preserves edits by Brain or the user.
const routingGuideName = "routing.md"

func (s *Store) routingGuidePath() string {
	return filepath.Join(s.WorkspacePath(), routingGuideName)
}

// RoutingGuidePath is the guide shared by Brain, judgments and scheduled actions.
func (s *Store) RoutingGuidePath() string { return s.routingGuidePath() }

const defaultRoutingGuide = `# Worker Routing

Read before every mewla worker spawn and pass -executor, -model and -reasoning. This is judgment guidance, not rules. Brain keeps it current: replace a line when the user states a preference, a new executor or model appears, or a Worker result shows a poor fit.

- Pick the executor and model by the task's nature and the user's preferences; mewla brain executors --json lists executors.
- Set reasoning by difficulty: low for mechanical edits, medium for routine work, high for design, debugging or cross-cutting changes; the top levels only for the hardest problems.
- Prefer the cheapest route that will succeed; a failed cheap attempt costs more than the right model once.
- Use each client's own ids: codex and claude take model names, pi takes provider/model. mewla brain executors --json lists each executor's models and the reasoning levels each takes, as the installed version has them.

| Task | Executor | Model | Reasoning |
| --- | --- | --- | --- |
| Tiny mechanical edit | pi | a fast, inexpensive model | low |
| Routine implementation | codex | client default | medium |
| Visual design, frontend, product copy | claude | client default | high |
| Hard design or debugging | claude | the strongest available | high |

Watch judgment, Work progress, Work acceptance and Scheduled action follow Brain's executor by default. Add a row for one of these tasks only when the user chooses an override.
`

// DefaultRoutingGuide is the routing.md a new workspace starts with.
func DefaultRoutingGuide() string { return defaultRoutingGuide }
