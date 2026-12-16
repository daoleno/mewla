package computers

import (
	"context"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/actor"
	"github.com/daoleno/mewla/daemon/auth"
)

// A Session on this computer invites, writes the rules and removes a computer
// with no person; each is kept with which Session and when, and a restart
// keeps it. What the person does is not kept as a Session's.
func TestASessionsComputerChangesAreKept(t *testing.T) {
	dir := t.TempDir()
	authManager, err := auth.NewManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	m, err := NewManager(Options{StateDir: dir, Auth: authManager, Name: "here", Addresses: func() []string { return []string{"https://here.example"} }})
	if err != nil {
		t.Fatal(err)
	}
	by := actor.Actor{Session: "mh-9", Name: "codex"}
	ctx := context.Background()

	// Rules.
	rules := "Ask before the screen."
	if _, err := m.Handle(ctx, Request{Action: "rules", Rules: &rules, By: by, Asker: "Session mh-9"}); err != nil {
		t.Fatal(err)
	}
	got, err := m.Handle(ctx, Request{Action: "rules"})
	if err != nil || got.RulesSession != by || got.RulesBy != "Session codex, "+time.Now().Local().Format("Jan 2") {
		t.Fatalf("rules by = %+v %q err=%v", got.RulesSession, got.RulesBy, err)
	}
	if _, err := m.Handle(ctx, Request{Action: "rules", Rules: &rules, Asker: "this computer's shell"}); err != nil {
		t.Fatal(err)
	}
	if got, _ = m.Handle(ctx, Request{Action: "rules"}); !got.RulesSession.IsZero() {
		t.Fatalf("the person's rules say a Session wrote them: %+v", got.RulesSession)
	}

	// An outbound computer a Session adds and another Session removes.
	m.mu.Lock()
	m.state.Peers = append(m.state.Peers, outboundPeer{Name: "mac", DaemonID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", DeviceID: "computer-aaaaaaaaaaaaaaaa", AddedAt: time.Now().UTC(), AddedBy: by})
	m.mu.Unlock()
	listed, err := m.Handle(ctx, Request{Action: "list"})
	if err != nil || len(listed.Computers) != 1 || listed.Computers[0].AddedBy != by {
		t.Fatalf("list = %+v err=%v", listed.Computers, err)
	}
	if _, err := m.Handle(ctx, Request{Action: "remove", Computer: "mac", By: actor.Actor{Session: "mh-10", Name: "claude"}}); err != nil {
		t.Fatal(err)
	}
	authReloaded, err := auth.NewManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	again, err := NewManager(Options{StateDir: dir, Auth: authReloaded, Name: "here"})
	if err != nil {
		t.Fatal(err)
	}
	listed, err = again.Handle(ctx, Request{Action: "list"})
	if err != nil || len(listed.Computers) != 0 || len(listed.Removed) != 1 || listed.Removed[0].Name != "mac" || listed.Removed[0].RemovedBy.Session != "mh-10" || listed.Removed[0].RemovedAt.IsZero() {
		t.Fatalf("after remove: %+v removed=%+v err=%v", listed.Computers, listed.Removed, err)
	}
}
