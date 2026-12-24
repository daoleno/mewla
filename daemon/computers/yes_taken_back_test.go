package computers_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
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

	if name := linux.manager.RefusedBy(spawned.ID); name != "mac" {
		t.Fatalf("linux does not know who took it back: %q", name)
	}
	if err := linux.watcher.SendInputWithReceipt(spawned.ID, "hello", "r1"); watcher.InputOutcomeFromError(err) != watcher.InputNotSubmitted || !strings.Contains(err.Error(), "no longer lets this computer use it") {
		t.Fatalf("a message was refused with %v", err)
	}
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

// The second review of #175: the other direction was added as well, nothing
// was taken back, and every running Worker was gone from the computer that
// started it, for good. A link that is only added ends no yes.
func TestTheOtherDirectionAddedKeepsTheWorkers(t *testing.T) {
	t.Cleanup(computers.FastTimings())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	linux := newComputer(t, ctx, "linux")
	mac := newComputer(t, ctx, "mac")
	var started []string
	bind(linux, &started)
	bind(mac, &started)
	mac.manager.HandleLent(computers.MethodTerminal, func(context.Context, computers.LentCall) (any, error) { return nil, nil })
	p := pairPhone(t, linux, mac)
	connectWithPhone(t, p, linux, mac)
	letUse(t, p, linux, mac)
	eventually(t, "channel up", func() bool { return linux.peer("mac").Online })
	callCtx, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	spawned, err := linux.manager.Spawn(callCtx, "mac", computers.SpawnRequest{Executor: "claude", Cwd: "/w", Name: "w"})
	if err != nil {
		t.Fatal(err)
	}
	works := func() error {
		return linux.manager.CallLent(callCtx, spawned.ID, computers.MethodTerminal, nil, nil)
	}

	connectWithPhone(t, p, mac, linux)
	outbound := "out:" + linux.auth.DaemonID()
	eventually(t, "the second channel", func() bool { online, _ := mac.manager.Online(outbound); return online })
	mac.manager.LentChanged(&classifier.Worker{ID: lentSession, Name: "w"}) // what looked at the hold, and ended it
	if err := works(); err != nil {
		t.Fatalf("after the second link: %v", err)
	}
	if mac.manager.LentOwner(lentSession) == "" {
		t.Fatal("the Worker was taken from linux")
	}
	if _, err := linux.manager.Handle(callCtx, computers.Request{Action: "run", Computer: mac.auth.DaemonID(), Argv: []string{"true"}}); err != nil {
		t.Fatalf("the yes ended with the second link: %v", err)
	}

	// The person can still take it back, by the start of its id though that
	// is listed twice now.
	if _, err := mac.manager.Handle(callCtx, computers.Request{Action: "allow", Computer: linux.auth.DaemonID()[:12], Deny: true}); err != nil {
		t.Fatal(err)
	}
	if err := works(); err == nil || mac.manager.LentOwner(lentSession) != "" {
		t.Fatalf("taken back, it is still linux's: %v", err)
	}
	if _, err := mac.manager.Handle(callCtx, computers.Request{Action: "remove", Computer: linux.auth.DaemonID()[:12]}); err != nil {
		t.Fatal(err)
	}
	if mac.manager.Known(outbound) || mac.manager.Known(computers.InboundKeyOf(linux.auth.DaemonID())) {
		t.Fatal("removed, one direction is left")
	}
}

// A yes that does not fit the links any more refuses for now, and takes
// nothing from anyone: said again, the Worker is its owner's as before.
func TestALapsedYesRefusesUntilItIsSaidAgain(t *testing.T) {
	t.Cleanup(computers.FastTimings())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	linux := newComputer(t, ctx, "linux")
	mac := newComputer(t, ctx, "mac")
	var started []string
	bind(linux, &started)
	bind(mac, &started)
	mac.manager.HandleLent(computers.MethodTerminal, func(context.Context, computers.LentCall) (any, error) { return nil, nil })
	p := pairPhone(t, linux, mac)
	connectWithPhone(t, p, linux, mac)
	letUse(t, p, linux, mac)
	eventually(t, "channel up", func() bool { return linux.peer("mac").Online })
	callCtx, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	spawned, err := linux.manager.Spawn(callCtx, "mac", computers.SpawnRequest{Executor: "claude", Cwd: "/w", Name: "w"})
	if err != nil {
		t.Fatal(err)
	}
	computers.LapseYes(mac.manager, linux.auth.DaemonID())
	if err := linux.manager.CallLent(callCtx, spawned.ID, computers.MethodTerminal, nil, nil); computers.ErrorCode(err) != computers.CodeNotAllowed {
		t.Fatalf("a lapsed yes: %v", err)
	}
	mac.manager.LentChanged(&classifier.Worker{ID: lentSession, Name: "w"})
	if presence, err := linux.watcher.ProbeSession(spawned.ID); err == nil || presence != watcher.SessionPresenceUnknown {
		t.Fatalf("a Worker that is there was said to be %v (%v)", presence, err)
	}
	if mac.manager.LentOwner(lentSession) == "" {
		t.Fatal("the Worker was taken from linux")
	}
	letUse(t, p, linux, mac)
	if err := linux.manager.CallLent(callCtx, spawned.ID, computers.MethodTerminal, nil, nil); err != nil {
		t.Fatalf("after the new yes: %v", err)
	}
}
