package watch

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/applog/applogtest"
	"github.com/daoleno/mewla/daemon/connections"
	"github.com/daoleno/mewla/daemon/diag"
)

// stuckExternal answers no read until released, whatever its context says: a
// plugin's MCP session that waits on the network to close (12-11: the Linear
// read took 4-6 s to end after the daemon stopped).
type stuckExternal struct {
	fakeExternal
	called  chan struct{}
	release chan struct{}
}

func (s *stuckExternal) ReadTool(context.Context, string, string, map[string]any) (connections.ReadResult, error) {
	select {
	case s.called <- struct{}{}:
	default:
	}
	<-s.release
	return connections.ReadResult{}, context.Canceled
}

// The daemon's stop (every restart of the owner's dev daemon) does not wait for
// an outbound read Watch has in flight: phones are without the daemon until the
// next one listens. What only lives in memory, the daemon's problem reports, is
// still kept; the read itself is redone by the next start (its cursor moves only
// after an answer).
func TestRunStopsWithoutWaitingForAnOutboundRead(t *testing.T) {
	home := t.TempDir()
	gitRepo(t, filepath.Join(home, "work", "perpetuo"), "git@github.com:acme/perpetuo.git")
	collector, store := newTestCollector(t, home)
	collector.runtimeSeq = diag.Last()
	applogtest.Capture(t)
	if _, ok := store.ProjectForCWD(filepath.Join(home, "work", "perpetuo"), time.Now()); !ok {
		t.Fatal("no project")
	}
	stuck := &stuckExternal{called: make(chan struct{}, 1), release: make(chan struct{})}
	// The pass left behind ends before the next test reads diag.
	defer func() {
		close(stuck.release)
		collector.pass.Lock()
		collector.pass.Unlock()
	}()
	collector.external = stuck
	restore := setStartupDelay(time.Millisecond)
	defer restore()

	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() {
		_ = collector.Run(ctx)
		close(stopped)
	}()
	select {
	case <-stuck.called:
	case <-time.After(5 * time.Second):
		t.Fatal("the pass never read the plugin")
	}
	diag.Report("test.stop", diag.SeverityError, "gamma", "reported while a read hung")
	cancel()
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("Run waited for the outbound read to end")
	}
	if signals := store.Signals(Filter{Source: SourceRuntime}); len(signals) == 0 || signals[len(signals)-1].Refs["pattern"] != "test.stop gamma" {
		t.Fatalf("the report made while the read hung was not kept: %+v", signals)
	}
}

func setStartupDelay(delay time.Duration) func() {
	previous := startupDelay
	startupDelay = delay
	return func() { startupDelay = previous }
}
