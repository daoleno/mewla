//go:build !windows

package computers_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/computers"
)

// What was piped into mewla computers run reaches the command there, so a
// token crosses without being an argument (which ps shows every user).
func TestARunGetsWhatWasPipedIn(t *testing.T) {
	t.Cleanup(computers.FastTimings())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	linux := newComputer(t, ctx, "linux")
	mac := newComputer(t, ctx, "mac")
	var started []string
	bind(linux, &started)
	bind(mac, &started)
	p := pairPhone(t, linux, mac)
	connectWithPhone(t, p, linux, mac)
	letUse(t, p, linux, mac)
	eventually(t, "channel up", func() bool { return linux.peer("mac").Online })
	callCtx, stop := context.WithTimeout(ctx, 20*time.Second)
	defer stop()
	result, err := linux.manager.Handle(callCtx, computers.Request{Action: "run", Computer: "mac", Argv: []string{"cat"}, Stdin: []byte("gho_not_an_argument\n")})
	if err != nil || result.Run == nil {
		t.Fatalf("run cat = %+v, %v", result, err)
	}
	if got := string(result.Run.Stdout); got != "gho_not_an_argument\n" {
		t.Fatalf("cat there printed %q, want what was piped in", got)
	}
}

// A command whose caller is gone (a killed mewla computers run) ends there
// too, with what it started.
func TestARunEndsWithItsCaller(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	linux, mac := newComputer(t, ctx, "linux"), newComputer(t, ctx, "mac")
	var started []string
	bind(linux, &started)
	bind(mac, &started)
	p := pairPhone(t, linux, mac)
	connectWithPhone(t, p, linux, mac)
	letUse(t, p, linux, mac)
	eventually(t, "channel up", func() bool { return linux.peer("mac").Online })
	dir := t.TempDir()
	begun, survived := filepath.Join(dir, "begun"), filepath.Join(dir, "survived")
	callCtx, hangUp := context.WithCancel(ctx)
	ended := make(chan error, 1)
	go func() {
		_, err := linux.manager.Handle(callCtx, computers.Request{Action: "run", Computer: "mac",
			Argv: []string{"sh", "-c", "touch " + begun + "; sleep 1.5; touch " + survived}})
		ended <- err
	}()
	eventually(t, "the command runs", func() bool { _, err := os.Stat(begun); return err == nil })
	hangUp()
	if err := <-ended; err == nil {
		t.Fatal("a run whose caller hung up says it finished")
	}
	time.Sleep(2 * time.Second)
	if _, err := os.Stat(survived); err == nil {
		t.Fatal("the command went on after its caller was gone")
	}
}
