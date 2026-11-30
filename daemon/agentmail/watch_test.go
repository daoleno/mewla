package agentmail

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// The Agent Mail page updates while it is open: an address an agent makes
// from the command line (its own process, the same store) and its release
// are told to the daemon's watcher, which also wakes the fetch loop.
func TestWatchTellsChangesFromAnotherProcess(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "mail")
	daemon := &Runtime{Dir: dir}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	changes := make(chan struct{}, 8)
	go func() { _ = daemon.Watch(ctx, func() { changes <- struct{}{} }) }()
	time.Sleep(100 * time.Millisecond)

	// `mewla mail new` in an agent's shell: a Runtime of its own, the first address on this computer.
	cli := &Runtime{Dir: dir}
	if err := cli.init(); err != nil {
		t.Fatal(err)
	}
	defer cli.Close()
	now := time.Now().UnixMilli()
	if err := cli.store.putMailbox(ctx, Mailbox{Address: "sign-up-x1@mewlamail.com", CreatedMS: now, ExpiresMS: now + 7*86_400_000}); err != nil {
		t.Fatal(err)
	}
	expect := func(what string) {
		t.Helper()
		select {
		case <-changes:
		case <-time.After(5 * time.Second):
			t.Fatalf("no change told for %s", what)
		}
	}
	expect("a new address")
	select {
	case <-daemon.kick:
	default:
		t.Fatal("the fetch loop was not woken for the new address")
	}
	if err := cli.store.markReleased(ctx, "sign-up-x1@mewlamail.com", now+1); err != nil {
		t.Fatal(err)
	}
	expect("a release")
	// A write that changes nothing the page shows tells nothing.
	if err := cli.store.markReleased(ctx, "sign-up-x1@mewlamail.com", now+2); err != nil {
		t.Fatal(err)
	}
	select {
	case <-changes:
		t.Fatal("a write that changed nothing was told")
	case <-time.After(800 * time.Millisecond):
	}
}

// Agent Mail on again after a sign-in (the page's Sign in) is told: an open
// page stops offering Sign in. Watching made the mail directory, and an empty
// one is not a computer that used Agent Mail (its fetch loop asks nothing).
func TestWatchTellsTurnedOnAndAnEmptyDirIsUnused(t *testing.T) {
	state := t.TempDir()
	runtime := &Runtime{Dir: filepath.Join(state, "mail")}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	changes := make(chan struct{}, 8)
	go func() { _ = runtime.Watch(ctx, func() { changes <- struct{}{} }) }()
	time.Sleep(100 * time.Millisecond)
	if _, err := os.Stat(runtime.Dir); err != nil {
		t.Fatalf("mail directory not made: %v", err)
	}
	if runtime.used() {
		t.Fatal("an empty mail directory counts as used")
	}
	Backend{Runtime: runtime, StateDir: state}.TurnedOn()
	select {
	case <-changes:
	case <-time.After(5 * time.Second):
		t.Fatal("turned on was not told")
	}
}

// Signing in or out (here or with `mewla logout`) is told, though the account
// lives outside the watched mail directory.
func TestWatchTellsASignInOrOut(t *testing.T) {
	saved := watchAccountEvery
	watchAccountEvery = 50 * time.Millisecond
	defer func() { watchAccountEvery = saved }()
	var mu sync.Mutex
	signedIn := false
	runtime := &Runtime{Dir: filepath.Join(t.TempDir(), "mail"), SignedIn: func() bool { mu.Lock(); defer mu.Unlock(); return signedIn }}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	changes := make(chan struct{}, 8)
	go func() { _ = runtime.Watch(ctx, func() { changes <- struct{}{} }) }()
	time.Sleep(100 * time.Millisecond)
	for _, now := range []bool{true, false} {
		mu.Lock()
		signedIn = now
		mu.Unlock()
		select {
		case <-changes:
		case <-time.After(5 * time.Second):
			t.Fatalf("signed in = %v was not told", now)
		}
	}
}

func TestHealthSaysWhatStandsBetweenMailAndNewMail(t *testing.T) {
	state := t.TempDir()
	b := Backend{Runtime: &Runtime{Dir: filepath.Join(state, "mail")}, StateDir: state}
	if got := b.Health(); got != "signed_out" {
		t.Fatalf("no account = %q", got)
	}
	b.Runtime.setStatus(func(s *Status) { s.LastError = "reach mail service: connection refused" })
	if got := b.Health(); got != "signed_out" {
		t.Fatalf("signed out comes first = %q", got)
	}
}
