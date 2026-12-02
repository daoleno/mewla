package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/atomicfile"
	"github.com/daoleno/mewla/daemon/screen"
	"github.com/daoleno/mewla/daemon/server"
)

// quickScreenFile keeps Screen in Quick Chat's switch (Settings → Labs), off until the person turns it on.
const quickScreenFile = "quick-screen.json"

// quickScreen is Screen in Quick Chat on a Mac: Quick Chat reads the window the person opened it over, and Brain's
// Host gets the person's screen (mewla_computer) and acts there, where they see it: the apps it works in stay on
// their screen. Only the person's Stop ends it; their own keys and clicks never do.
type quickScreen struct {
	path   string
	screen *screen.Service
	// host is Brain's Host Session (its MEWLA_WORKER_ID), "" while none.
	host func() string
	// changed is told when the switch moves: the Host's launch gains or loses the screen.
	changed func(on bool)
	// turn says whether Brain's Host is answering the person now (its foreground turn).
	turn func() bool
	// notify tells the apps the state when it changed (Server.QuickScreenChanged).
	notify func()

	mu sync.Mutex
	on bool
	// task is the person's last ask of Brain, in one line: what the run card says Brain works on.
	task string
	// turnSeen is the start of the screen session a turn of Brain's ran in: that turn's end ends the run.
	turnSeen time.Time
}

// quickRunQuiet ends a run of Brain's on the screen outside any turn of its (Work it does on its own) once it
// stopped acting for this long.
var quickRunQuiet = 10 * time.Second

// quickRunTick is how often a run is looked at: the run card leaves within it once Brain's turn ends.
const quickRunTick = 300 * time.Millisecond

// run follows Brain on the screen for as long as the daemon runs.
func (q *quickScreen) run() {
	for range time.Tick(quickRunTick) {
		q.tick()
	}
}

// tick ends Brain's run on the screen when the turn it ran in ended (or, outside a turn, when it went quiet), so
// the run card, the outline and the cat's dot go at once, and tells the apps what changed.
func (q *quickScreen) tick() {
	if host := q.host(); q.screen != nil && host != "" {
		if agent, ok := q.agent(host); ok {
			running := q.turn != nil && q.turn()
			q.mu.Lock()
			if running {
				q.turnSeen = agent.Since
			}
			ended := !running && (q.turnSeen.Equal(agent.Since) || time.Since(agent.LastUse) > quickRunQuiet)
			q.mu.Unlock()
			if ended {
				q.screen.EndAgentFor(host)
			}
		}
	}
	if q.notify != nil {
		q.notify()
	}
}

func (q *quickScreen) agent(host string) (screen.AgentState, bool) {
	for _, agent := range q.screen.Agents() {
		if agent.Worker == host {
			return agent, true
		}
	}
	return screen.AgentState{}, false
}

func newQuickScreen(stateDir string, s *screen.Service, host func() string) *quickScreen {
	q := &quickScreen{path: filepath.Join(stateDir, quickScreenFile), screen: s, host: host}
	if data, err := os.ReadFile(q.path); err == nil {
		var saved struct {
			Enabled bool `json:"enabled"`
		}
		if json.Unmarshal(data, &saved) == nil {
			q.on = saved.Enabled
		}
	}
	return q
}

func (q *quickScreen) Enabled() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.on
}

func (q *quickScreen) SetEnabled(on bool) (bool, error) {
	q.mu.Lock()
	was := q.on
	if was != on {
		data, _ := json.Marshal(struct {
			Enabled bool `json:"enabled"`
		}{on})
		if err := atomicfile.Write(q.path, data, 0o600); err != nil {
			q.mu.Unlock()
			return was, err
		}
		q.on = on
	}
	changed := q.changed
	q.mu.Unlock()
	if was != on {
		if !on {
			q.Stop()
		} else if host := q.host(); q.screen != nil && host != "" {
			q.screen.ReleaseStop(host)
		}
		if changed != nil {
			changed(on)
		}
	}
	return on, nil
}

func (q *quickScreen) Read(ctx context.Context) (screen.Glance, error) {
	if q.screen == nil {
		return screen.Glance{}, errors.New("this computer's screen can't be read")
	}
	return q.screen.Glance(ctx)
}

// onScreen says worker is Brain's Host while the switch is on: it acts where the person sees it.
func (q *quickScreen) onScreen(worker string) bool {
	host := q.host()
	return worker != "" && host != "" && worker == host && q.Enabled()
}

func (q *quickScreen) Acting() *server.QuickScreenActing {
	host := q.host()
	if q.screen == nil || host == "" {
		return nil
	}
	agent, ok := q.agent(host)
	if !ok {
		return nil
	}
	q.mu.Lock()
	acting := &server.QuickScreenActing{Since: agent.Since, Task: q.task, Steps: agent.Steps}
	q.mu.Unlock()
	if r := agent.Target; !r.Empty() {
		acting.Target = &server.QuickScreenRect{X: r.Min.X, Y: r.Min.Y, Width: r.Dx(), Height: r.Dy()}
	}
	return acting
}

// Stop is the person's Stop of Brain on their screen: it holds, so the rest of what Brain already sent doesn't
// run either, until the person asks Brain again (Asked) or turns the switch on again.
func (q *quickScreen) Stop() {
	if host := q.host(); q.screen != nil && host != "" {
		q.screen.HoldStop(host)
		q.screen.StopAgentFor(host)
	}
}

// Asked hears that the person sent worker a message: to Brain, that lets it use the screen again, and the message
// is what a run of it works on.
func (q *quickScreen) Asked(worker, text string) {
	host := q.host()
	if host == "" || worker != host {
		return
	}
	if q.screen != nil {
		q.screen.ReleaseStop(host)
	}
	q.mu.Lock()
	q.task = taskLine(text)
	q.mu.Unlock()
}

// taskLine is a message's first line, cut to fit the run card.
func taskLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	line = strings.Join(strings.Fields(line), " ")
	if runes := []rune(line); len(runes) > 120 {
		line = string(runes[:119]) + "…"
	}
	return line
}

var _ server.QuickScreen = (*quickScreen)(nil)
