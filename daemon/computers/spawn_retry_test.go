package computers_test

import (
	"context"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/computers"
	"github.com/daoleno/mewla/daemon/watcher"
)

// 12-11: a Worker's start lost in a link drop failed the spawn, though the
// link was back seconds later. It is asked again once the link is back; a
// computer that already started it answers with the same Worker, not a
// second one.
func TestAWorkerStartLostInALinkDropIsAskedAgainOnce(t *testing.T) {
	t.Cleanup(computers.FastTimings())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	linux := newComputer(t, ctx, "linux")
	mac := newComputer(t, ctx, "mac")
	bind(linux, new([]string))
	var started []string
	dropped := false
	mac.watcher = watcher.New(time.Second)
	mac.manager.Bind(mac.watcher, &fakeLedger{}, func(_ context.Context, from string, req computers.SpawnRequest) (computers.Spawned, error) {
		started = append(started, from)
		if !dropped {
			// The link drops while the first start is under way.
			dropped = true
			mac.stop()
			go func() { time.Sleep(300 * time.Millisecond); mac.restart() }()
			time.Sleep(200 * time.Millisecond)
		}
		return computers.Spawned{Session: lentSession, Name: req.Name, Command: "claude", Cwd: req.Cwd}, nil
	})
	p := pairPhone(t, linux, mac)
	connectWithPhone(t, p, linux, mac)
	letUse(t, p, linux, mac)
	eventually(t, "channel up", func() bool { return linux.peer("mac").Online && linux.peer("mac").Caps != nil })

	callCtx, stop := context.WithTimeout(ctx, 20*time.Second)
	defer stop()
	spawned, err := linux.manager.Spawn(callCtx, "mac", computers.SpawnRequest{Executor: "claude", Cwd: "/w", Name: "w", Key: "spawn-1"})
	if err != nil {
		t.Fatalf("a start lost in a drop: %v", err)
	}
	if !computers.IsRemoteWorkerID(spawned.ID) || len(started) != 2 {
		t.Fatalf("spawned %+v after %d starts", spawned, len(started))
	}
	// The same spawn asked again (its answer lost) is the same Worker.
	again, err := linux.manager.Spawn(callCtx, "mac", computers.SpawnRequest{Executor: "claude", Cwd: "/w", Name: "w", Key: "spawn-1"})
	if err != nil || again.ID != spawned.ID || len(started) != 2 {
		t.Fatalf("asked again: %+v %v (%d starts)", again, err, len(started))
	}
}
