package computers_test

import (
	"context"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/computers"
	"github.com/daoleno/mewla/daemon/watcher"
)

// 12-11: a Worker's start lost in a link drop failed the spawn, though the
// link was back seconds later. It is asked again once the link is back; a
// computer that already started it answers with the same Worker, not a
// second one. The answer to the first start is the part lost: the Mac had
// started the Session and once kept it as its own, idle for good, beside the
// second one the repeat started (five such on a Mac by 23:00).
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
	if !computers.IsRemoteWorkerID(spawned.ID) || len(started) != 1 {
		t.Fatalf("spawned %+v after %d starts", spawned, len(started))
	}
	// The same spawn asked again (its answer lost) is the same Worker.
	again, err := linux.manager.Spawn(callCtx, "mac", computers.SpawnRequest{Executor: "claude", Cwd: "/w", Name: "w", Key: "spawn-1"})
	if err != nil || again.ID != spawned.ID || len(started) != 1 {
		t.Fatalf("asked again: %+v %v (%d starts)", again, err, len(started))
	}
	// The one Session there is the owner's, and stays past the grace that
	// closes a Session nobody owns.
	time.Sleep(2 * time.Second)
	if lent := computers.LentWorkers(mac.manager); len(lent) != 1 || lent[spawned.ID] {
		t.Fatalf("the Mac runs %v for linux, want only %s, owned", lent, spawned.ID)
	}
}

// A start the owner gave up on (its link stayed down past the spawn's time)
// leaves a Session there that the owner never heard of. Once the owner says
// it has no such Worker, the Session is closed after a grace, not kept idle
// as that computer's own.
func TestASessionItsOwnerNeverHeardOfIsClosed(t *testing.T) {
	t.Cleanup(computers.FastTimings())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	linux := newComputer(t, ctx, "linux")
	mac := newComputer(t, ctx, "mac")
	bind(linux, new([]string))
	mac.watcher = watcher.New(time.Second)
	starts := 0
	mac.manager.Bind(mac.watcher, &fakeLedger{}, func(_ context.Context, from string, req computers.SpawnRequest) (computers.Spawned, error) {
		starts++
		mac.stop() // the answer is lost, and the link stays down
		return computers.Spawned{Session: lentSession, Name: req.Name, Command: "claude", Cwd: req.Cwd}, nil
	})
	p := pairPhone(t, linux, mac)
	connectWithPhone(t, p, linux, mac)
	letUse(t, p, linux, mac)
	eventually(t, "channel up", func() bool { return linux.peer("mac").Online && linux.peer("mac").Caps != nil })

	callCtx, stop := context.WithTimeout(ctx, time.Second)
	_, err := linux.manager.Spawn(callCtx, "mac", computers.SpawnRequest{Executor: "claude", Cwd: "/w", Name: "w", Key: "spawn-1"})
	stop()
	if err == nil {
		t.Fatal("a start whose answer was lost and whose link stayed down succeeded")
	}
	if lent := computers.LentWorkers(mac.manager); len(lent) != 1 || starts != 1 {
		t.Fatalf("the Mac runs %v after %d starts, want the one start kept for a repeat", lent, starts)
	}
	mac.restart()
	eventually(t, "channel back", func() bool { return linux.peer("mac").Online })
	// The Session there runs on, and what it does goes to its owner.
	mac.watcher.ApplyRemoteEvent(watcher.SessionEvent{Type: "worker_metadata_change", WorkerID: lentSession,
		Worker: &classifier.Worker{ID: lentSession, Name: "w", State: classifier.StateRunning}})
	eventually(t, "the owner says it has no such Worker", func() bool {
		for _, disowned := range computers.LentWorkers(mac.manager) {
			return disowned
		}
		return false
	})
	eventually(t, "the Session nobody owns is closed", func() bool { return len(computers.LentWorkers(mac.manager)) == 0 })
}

// An owner that asks for the start again within the grace (its repeat came
// after the Mac heard "no such Worker") gets that Worker, and it stays.
func TestASessionAskedForAgainWithinTheGraceStays(t *testing.T) {
	t.Cleanup(computers.FastTimings())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	linux := newComputer(t, ctx, "linux")
	mac := newComputer(t, ctx, "mac")
	bind(linux, new([]string))
	mac.watcher = watcher.New(time.Second)
	starts := 0
	mac.manager.Bind(mac.watcher, &fakeLedger{}, func(_ context.Context, from string, req computers.SpawnRequest) (computers.Spawned, error) {
		starts++
		mac.stop()
		return computers.Spawned{Session: lentSession, Name: req.Name, Command: "claude", Cwd: req.Cwd}, nil
	})
	p := pairPhone(t, linux, mac)
	connectWithPhone(t, p, linux, mac)
	letUse(t, p, linux, mac)
	eventually(t, "channel up", func() bool { return linux.peer("mac").Online && linux.peer("mac").Caps != nil })
	callCtx, stop := context.WithTimeout(ctx, time.Second)
	_, _ = linux.manager.Spawn(callCtx, "mac", computers.SpawnRequest{Executor: "claude", Cwd: "/w", Name: "w", Key: "spawn-1"})
	stop()
	mac.restart()
	eventually(t, "channel back", func() bool { return linux.peer("mac").Online })
	mac.watcher.ApplyRemoteEvent(watcher.SessionEvent{Type: "worker_metadata_change", WorkerID: lentSession,
		Worker: &classifier.Worker{ID: lentSession, Name: "w", State: classifier.StateRunning}})
	eventually(t, "disowned", func() bool {
		for _, disowned := range computers.LentWorkers(mac.manager) {
			return disowned
		}
		return false
	})

	callCtx, stop = context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	spawned, err := linux.manager.Spawn(callCtx, "mac", computers.SpawnRequest{Executor: "claude", Cwd: "/w", Name: "w", Key: "spawn-1"})
	if err != nil || starts != 1 {
		t.Fatalf("asked again within the grace: %+v %v (%d starts)", spawned, err, starts)
	}
	time.Sleep(2 * time.Second)
	if lent := computers.LentWorkers(mac.manager); len(lent) != 1 || lent[spawned.ID] {
		t.Fatalf("after the grace the Mac runs %v, want %s kept", lent, spawned.ID)
	}
}
