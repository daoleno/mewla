package agentupkeep

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/agentcopy"
	"github.com/daoleno/mewla/daemon/atomicfile"
	"github.com/daoleno/mewla/daemon/hostdeps"
)

// Keeper keeps this computer's agents up to date.
type Keeper struct {
	agents  []*keeper
	resolve func(name string) (agentcopy.Copy, error) // tests replace it
}

// New returns a keeper with what the last one knew.
func New(opts Options) *Keeper {
	book, pass := openBook(opts.StateDir), new(sync.Mutex)
	k := &Keeper{resolve: agentcopy.Resolve}
	for _, kind := range kinds(opts.Mewla) {
		k.agents = append(k.agents, newKeeper(opts, kind, book, pass))
	}
	return k
}

func newKeeper(opts Options, kind kind, book *book, pass *sync.Mutex) *keeper {
	k := &keeper{
		kind: kind, opts: opts, book: book, passMu: pass, rec: book.records[kind.id],
		now: time.Now, identify: binaryDigest, resolve: agentcopy.Resolve, version: versionOf(kind.says),
		path: func() string { return hostdeps.UserPATH(os.Getenv("PATH")) },
		wake: make(chan struct{}, 1),
	}
	if cache, err := os.UserCacheDir(); err == nil {
		k.trials = filepath.Join(cache, "mewla", "agent-trials")
	}
	return k
}

func (k *Keeper) agent(id string) *keeper {
	for _, agent := range k.agents {
		if agent.id == id {
			return agent
		}
	}
	return nil
}

// Run keeps the agents up to date until ctx ends.
func (k *Keeper) Run(ctx context.Context) {
	var wait sync.WaitGroup
	for _, agent := range k.agents {
		wait.Go(func() { agent.Run(ctx) })
	}
	wait.Wait()
}

// Launching is called before a Session starts the agent: it waits for the end
// of an install that replaces it.
func (k *Keeper) Launching(ctx context.Context, id string) error {
	if agent := k.agent(id); agent != nil {
		return agent.launch(ctx)
	}
	return ctx.Err()
}

// Installing reports whether an agent is being replaced now.
func (k *Keeper) Installing() bool {
	for _, agent := range k.agents {
		if agent.Installing() {
			return true
		}
	}
	return false
}

// SetModels tells the keeper what the installed Codex lists, for Wanted.
func (k *Keeper) SetModels(models func() []string) { k.agent("codex").SetModels(models) }

// Wanted hears the model a Codex Session is started with. The other agents
// read their models from the network, not from their release.
func (k *Keeper) Wanted(model string) { k.agent("codex").Wanted(model) }

// Retry looks at every agent again now, for the page's Try again.
func (k *Keeper) Retry() {
	for _, agent := range k.agents {
		if agent.source != nil {
			agent.Retry()
		}
	}
}

// Agents are the agents installed on this computer, each with the version a
// Session started now would run, in Mewla's order.
func (k *Keeper) Agents(ctx context.Context) []Status {
	ids := hostdeps.AgentOrder()
	found := make([]*Status, len(ids))
	var wait sync.WaitGroup
	for i, id := range ids {
		wait.Go(func() {
			if agent := k.agent(id); agent != nil && agent.source != nil && runtime.GOOS != "windows" {
				found[i] = agent.shown(ctx)
			} else if copy, err := k.resolve(hostdeps.AgentCommand(id)); err == nil {
				path := hostdeps.UserPATH(os.Getenv("PATH"))
				found[i] = &Status{ID: id, Version: sayVersion(ctx, copy.Program, personEnv(path, filepath.Dir(copy.Program)))}
			}
		})
	}
	wait.Wait()
	list := []Status{}
	for _, status := range found {
		if status != nil {
			list = append(list, *status)
		}
	}
	return list
}

// book is what is kept of every agent between passes and restarts.
type book struct {
	path    string
	mu      sync.Mutex
	records map[string]record
}

func openBook(stateDir string) *book {
	b := &book{path: filepath.Join(stateDir, "agent-updates.json"), records: map[string]record{}}
	if raw, err := os.ReadFile(b.path); err == nil {
		records := map[string]record{}
		if json.Unmarshal(raw, &records) == nil {
			b.records = records
		}
	}
	return b
}

func (b *book) put(id string, r record) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.records[id] = r
	raw, err := json.MarshalIndent(b.records, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(b.path, append(raw, '\n'), 0o600)
}
