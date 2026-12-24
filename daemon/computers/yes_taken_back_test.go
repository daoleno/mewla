package computers_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/computers"
	"github.com/daoleno/mewla/daemon/watcher"
)

// The person takes the yes back while the other computer has a Worker's
// terminal open here: that stream ends at once, nothing it asks of the Worker
// is served again, not after a new yes either, and the Worker is not closed:
// it is this computer's own from then on.
func TestAYesTakenBackEndsTheHoldOnWorkersAlreadyStarted(t *testing.T) {
	t.Cleanup(computers.FastTimings())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	linux := newComputer(t, ctx, "linux")
	mac := newComputer(t, ctx, "mac")
	var started []string
	bind(linux, &started)
	bind(mac, &started)
	reading, released, sent := make(chan string, 4), make(chan string, 4), make(chan string, 4)
	mac.manager.SetSessionHooks(computers.SessionHooks{
		View:        func(string) json.RawMessage { return json.RawMessage(`{}`) },
		BeforeInput: func(session string) { sent <- session },
		Released:    func(session string) { released <- session },
	})
	mac.manager.HandleLent(computers.MethodTerminalRead, func(ctx context.Context, call computers.LentCall) (any, error) {
		reading <- call.Session
		<-ctx.Done() // a quiet screen
		return map[string]string{"output": "said after the yes was taken back"}, nil
	})
	mac.manager.HandleLent(computers.MethodTerminal, func(_ context.Context, call computers.LentCall) (any, error) {
		sent <- call.Session
		return nil, nil
	})
	p := pairPhone(t, linux, mac)
	connectWithPhone(t, p, linux, mac)
	letUse(t, p, linux, mac)
	eventually(t, "channel up", func() bool { return linux.peer("mac").Online })
	callCtx, stop := context.WithTimeout(ctx, 20*time.Second)
	defer stop()
	spawned, err := linux.manager.Spawn(callCtx, "mac", computers.SpawnRequest{Executor: "claude", Cwd: "/w", Name: "w"})
	if err != nil {
		t.Fatal(err)
	}
	if owner := mac.manager.LentOwner(lentSession); owner == "" {
		t.Fatal("the mac does not know whose Worker it runs")
	}
	type ended struct {
		got map[string]string
		err error
	}
	stream := make(chan ended, 1)
	go func() {
		var got map[string]string
		err := linux.manager.CallLent(callCtx, spawned.ID, computers.MethodTerminalRead, nil, &got)
		stream <- ended{got, err}
	}()
	if session := <-reading; session != lentSession {
		t.Fatalf("read %q", session)
	}

	if _, err := mac.manager.Handle(callCtx, computers.Request{Action: "allow", ExpectedDaemonID: linux.auth.DaemonID(), Deny: true}); err != nil {
		t.Fatal(err)
	}
	select {
	case end := <-stream:
		if computers.ErrorCode(end.err) != "not_found" || len(end.got) != 0 {
			t.Fatalf("the open stream ended with %v, %v", end.got, end.err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the open stream went on")
	}
	select {
	case session := <-released:
		if session != lentSession {
			t.Fatalf("released %q", session)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("what was open for the other computer was not closed")
	}
	if owner := mac.manager.LentOwner(lentSession); owner != "" {
		t.Fatalf("the Worker is still %s's", owner)
	}
	eventually(t, "linux hears that its Worker is gone, and why", func() bool {
		err := linux.manager.CallLent(callCtx, spawned.ID, computers.MethodTerminal, nil, nil)
		return computers.ErrorCode(err) == "not_allowed" && strings.Contains(err.Error(), "no longer lets this computer use it")
	})

	refused := func(when, code string) {
		t.Helper()
		for _, method := range []string{computers.MethodTerminalRead, computers.MethodTerminal} {
			if err := linux.manager.CallComputer(callCtx, "mac", method, map[string]any{"id": spawned.ID}, nil); computers.ErrorCode(err) != code {
				t.Fatalf("%s: %s was answered %v", when, method, err)
			}
		}
		for _, method := range []string{watcher.RemoteSendInput, watcher.RemoteSendKey, watcher.RemoteCapture, watcher.RemoteKill} {
			var reply watcher.RemoteReply
			err := linux.manager.CallComputer(callCtx, "mac", "worker.session", map[string]any{"id": spawned.ID, "method": method}, &reply)
			if err != nil || !errors.Is(reply.Fault.Err(), watcher.ErrSessionEnded) {
				t.Fatalf("%s: %s was answered %v, %v", when, method, err, reply.Fault.Err())
			}
		}
		select {
		case <-sent:
			t.Fatalf("%s: something reached the Worker", when)
		case <-reading:
			t.Fatalf("%s: something was read of the Worker", when)
		default:
		}
	}
	refused("without a yes", "not_allowed")
	letUse(t, p, linux, mac)
	refused("after a new yes", "not_found")
}
