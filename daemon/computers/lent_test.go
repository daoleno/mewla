package computers_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/computers"
	"github.com/daoleno/mewla/daemon/watcher"
)

// Only the computer that lent a Worker is given its Session: another paired
// one hears that there is none. What the running computer's server says of it
// reaches the owner, and a computer whose Mewla is too old says it shares
// nothing, so the owner keeps to the captured screen.
func TestALentSessionIsSharedWithItsOwnerOnly(t *testing.T) {
	t.Cleanup(computers.FastTimings())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	linux := newComputer(t, ctx, "linux")
	mac := newComputer(t, ctx, "mac")
	other := newComputer(t, ctx, "other")
	old := newComputer(t, ctx, "old")
	var started []string
	for _, c := range []*computer{linux, mac, other, old} {
		bind(c, &started)
	}
	before := make(chan string, 4)
	for _, c := range []*computer{linux, mac, other} {
		c.manager.SetSessionHooks(computers.SessionHooks{
			View: func(session string) json.RawMessage {
				return json.RawMessage(`{"provider":"claude","at":"` + session + `"}`)
			},
			BeforeInput: func(session string) { before <- session },
		})
		c.manager.HandleLent(computers.MethodThread, func(_ context.Context, call computers.LentCall) (any, error) {
			return map[string]string{"session": call.Session, "id": call.ID, "said": string(call.Args)}, nil
		})
	}
	computers.PredatesSharing(old.manager)
	p := pairPhone(t, linux, mac, other, old)
	connectWithPhone(t, p, linux, mac)
	letUse(t, p, linux, mac)
	connectWithPhone(t, p, linux, old)
	letUse(t, p, linux, old)
	connectWithPhone(t, p, other, mac)
	letUse(t, p, other, mac)
	oldID := old.auth.DaemonID()[:12] // the phone's helper names them all "mac"
	eventually(t, "channels up", func() bool {
		_, view, err := linux.manager.PeerKey(oldID)
		return err == nil && view.Online && other.peer("mac").Online
	})
	callCtx, stop := context.WithTimeout(ctx, 20*time.Second)
	defer stop()
	spawned, err := linux.manager.Spawn(callCtx, mac.auth.DaemonID()[:12], computers.SpawnRequest{Executor: "claude", Cwd: "/w", Name: "w"})
	if err != nil {
		t.Fatal(err)
	}

	var got map[string]string
	if err := linux.manager.CallLent(callCtx, spawned.ID, computers.MethodThread, "hi", &got); err != nil {
		t.Fatal(err)
	}
	if got["session"] != lentSession || got["id"] != spawned.ID || got["said"] != `"hi"` {
		t.Fatalf("the owner was answered %v", got)
	}
	err = other.manager.CallComputer(callCtx, "mac", computers.MethodThread, map[string]any{"id": spawned.ID}, nil)
	if computers.ErrorCode(err) != "not_found" {
		t.Fatalf("a computer that did not lend it was answered: %v", err)
	}

	mac.manager.LentChanged(&classifier.Worker{ID: lentSession, Name: "w"})
	eventually(t, "the view reaches the owner", func() bool {
		view, ok := linux.manager.RemoteView(spawned.ID)
		return ok && view.Shares && view.Online && !view.Outdated && strings.Contains(string(view.View), `"provider":"claude"`)
	})
	if view, _ := linux.manager.RemoteView(spawned.ID); strings.Contains(string(view.View), lentSession) || !strings.Contains(string(view.View), spawned.ID) {
		t.Fatalf("the view names the other computer's id: %s", view.View)
	}
	_ = linux.watcher.SendInput(spawned.ID, "hello")
	select {
	case session := <-before:
		if session != lentSession {
			t.Fatalf("before input of %q", session)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the held model pick is not made before an owner's message")
	}

	there, err := linux.manager.Spawn(callCtx, oldID, computers.SpawnRequest{Executor: "claude", Cwd: "/w", Name: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if view, ok := linux.manager.RemoteView(there.ID); !ok || view.Shares || !view.Outdated {
		t.Fatalf("an older Mewla: %+v", view)
	}
	var reply watcher.RemoteReply
	if err := linux.manager.CallComputer(callCtx, oldID, "worker.session", map[string]any{"id": there.ID, "method": watcher.RemoteCapture}, &reply); err != nil {
		t.Fatalf("its screen is captured as before: %v", err)
	}

	// Away, it is still known what it shares.
	mac.stop()
	eventually(t, "away", func() bool { view, _ := linux.manager.RemoteView(spawned.ID); return !view.Online })
	if view, _ := linux.manager.RemoteView(spawned.ID); !view.Shares || view.Outdated || view.QuietSince.IsZero() {
		t.Fatalf("away: %+v", view)
	}
}
