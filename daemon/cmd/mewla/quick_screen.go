package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"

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

	mu sync.Mutex
	on bool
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
	for _, agent := range q.screen.Agents() {
		if agent.Worker == host {
			return &server.QuickScreenActing{Since: agent.Since}
		}
	}
	return nil
}

// Stop is the person's Stop of Brain on their screen: it holds, so the rest of what Brain already sent doesn't
// run either, until the person asks Brain again (Asked) or turns the switch on again.
func (q *quickScreen) Stop() {
	if host := q.host(); q.screen != nil && host != "" {
		q.screen.HoldStop(host)
		q.screen.StopAgentFor(host)
	}
}

// Asked hears that the person sent worker a message: to Brain, that lets it use the screen again.
func (q *quickScreen) Asked(worker string) {
	if host := q.host(); q.screen != nil && host != "" && worker == host {
		q.screen.ReleaseStop(host)
	}
}

var _ server.QuickScreen = (*quickScreen)(nil)
