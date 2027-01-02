package watch

import (
	"context"
	"encoding/json"
	"os/exec"
	"time"
)

// Asker lends Watch's way of asking a model to another judgment: the same
// print-mode run of the person's own agent CLI in an empty directory with no
// tools, hooks, MCP servers or saved session, the same schema-checked JSON
// answer, and the executor and model picked by its own routing.md row (for
// example "| Work progress | claude | sonnet | low |"). With a Host callback, an
// absent row follows Brain and an invalid row stops the run.
type Asker struct {
	judge *judge
}

// AskerOptions configures an Asker.
type AskerOptions struct {
	// Task is the routing.md row's Task cell prefix, such as "Work progress".
	Task string
	// RoutingPath is routing.md in the Brain workspace; empty means automatic.
	RoutingPath string
	// Workdir is the empty directory the CLI runs in.
	Workdir string
	// Preferred names the executor to try first (the Brain host's).
	Preferred func() string
	// Host identifies the selected agent, model and account together.
	Host func() HostChoice
	// Small uses a cheaper model on the same provider when available.
	Small bool
	// BudgetUSD caps one Claude run ("0.5"); empty keeps Watch's cap.
	BudgetUSD string
	// Effort is Claude's reasoning when the row names none ("low").
	Effort string
	// Model is Claude's model when the row names none ("opus"); empty keeps
	// Watch's. Other executors use their own default.
	Model string
	// Web requires native public search on the selected agent. No provider fallback.
	Web bool
	// SearchOnly leaves a Web run WebSearch alone: it opens no page itself.
	SearchOnly bool
	// Once: no two of its questions begin alike, so Claude Code is told to keep
	// none for the next: it keeps them for an hour, at twice the price of reading them.
	Once bool
	// Strict asks one executor only, the routed one or else the preferred: when
	// it fails the Ask fails with its cause, and no other agent answers instead.
	Strict bool
}

// NewAsker returns an Asker for one judgment.
func NewAsker(options AskerOptions) *Asker {
	return &Asker{judge: &judge{
		workdir:     options.Workdir,
		now:         func() time.Time { return time.Now().UTC() },
		preferred:   options.Preferred,
		lookPath:    exec.LookPath,
		routingPath: options.RoutingPath,
		routingTask: options.Task,
		budgetUSD:   options.BudgetUSD,
		effort:      options.Effort,
		web:         options.Web,
		host:        options.Host,
		small:       options.Small,
		searchOnly:  options.SearchOnly,
		strict:      options.Strict,
		once:        options.Once,
		model:       options.Model,
	}}
}

// Ask runs one judgment and returns its structured answer.
func (a *Asker) Ask(ctx context.Context, system, prompt, schema string) (json.RawMessage, Usage, error) {
	return a.judge.runAgents(ctx, system, prompt, schema)
}

// AskImages is Ask with pictures the model looks at. Claude reads them from a
// copy in a directory of their own; Codex is given them as images; Pi cannot
// be shown them here and fails.
func (a *Asker) AskImages(ctx context.Context, system, prompt, schema string, images []string) (json.RawMessage, Usage, error) {
	return a.judge.runAgentsWith(ctx, system, prompt, schema, images)
}

// Askable says why the next Ask would reach nobody, or nil: with no agent
// installed for it, or none that gets the web when it needs that. It asks nothing.
func (a *Asker) Askable() error {
	_, _, err := a.judge.selectAgents()
	return err
}

// Expected names the executor and model the next Ask would use first, and
// where that choice came from.
func (a *Asker) Expected() (executor, model string, routing Routing) {
	executor, model = a.judge.expected()
	_, routing = a.judge.routed()
	return executor, model, routing
}
