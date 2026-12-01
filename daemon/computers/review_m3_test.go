//go:build !windows

package computers_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/computers"
)

// Review M3: a read of a FIFO on the other computer is refused at once; it
// never holds the call, the channel or shutdown.
func TestReadOfAPipeIsRefusedAtOnce(t *testing.T) {
	t.Cleanup(computers.FastTimings())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	linux := newComputer(t, ctx, "linux")
	mac := newComputer(t, ctx, "mac")
	var spawns []string
	bind(linux, &spawns)
	bind(mac, &spawns)
	p := pairPhone(t, linux, mac)
	connectWithPhone(t, p, linux, mac)
	sayYes(t, p, linux, mac)
	eventually(t, "channel up", func() bool { return linux.peer("mac").Online })
	fifo := filepath.Join(t.TempDir(), "pipe")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	callCtx, stop := context.WithTimeout(ctx, 3*time.Second)
	defer stop()
	started := time.Now()
	var sink strings.Builder
	_, _, err := linux.manager.ReadFile(callCtx, "mac", fifo, &sink, 0)
	if err == nil || computers.ErrorCode(err) != "not_a_file" || time.Since(started) > 2*time.Second {
		t.Fatalf("read of a pipe = %v after %s; want a not_a_file refusal at once", err, time.Since(started).Round(time.Millisecond))
	}
	info, err := linux.manager.Stat(callCtx, "mac", fifo)
	if err != nil || info.Regular {
		t.Fatalf("stat of a pipe = %+v, %v", info, err)
	}
}

// Review M3: a call that never ends does not hold the computer's shutdown.
func TestAStuckCallDoesNotHoldShutdown(t *testing.T) {
	t.Cleanup(computers.FastTimings())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	linux := newComputer(t, ctx, "linux")
	mac := newComputer(t, ctx, "mac")
	release := make(chan struct{})
	entered := make(chan struct{}, 1)
	// Runs before the computers' own cleanups (which wait for Run).
	t.Cleanup(func() { close(release) })
	mac.manager.SetHandler("test.stuck", func(context.Context, computers.Peer, json.RawMessage) (any, error) {
		entered <- struct{}{}
		<-release // ignores its context, as a blocked read would
		return nil, nil
	})
	p := pairPhone(t, linux, mac)
	connectWithPhone(t, p, linux, mac)
	sayYes(t, p, linux, mac)
	eventually(t, "channel up", func() bool { return linux.peer("mac").Online })
	go func() {
		key, _, _ := linux.manager.PeerKey("mac")
		_ = linux.manager.Call(ctx, key, "test.stuck", map[string]any{}, nil)
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the call never reached the Mac")
	}
	mac.stopRun()
	mac.stop()
	select {
	case <-mac.stopped:
	case <-time.After(15 * time.Second):
		t.Fatal("the Mac's computers did not stop while a call was stuck")
	}
}
