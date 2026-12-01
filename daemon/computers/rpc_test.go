package computers_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/computers"
)

// Either computer can call the other over the channel one of them dialed,
// a call can call back while it is being served, and a dropped channel fails
// the waiting call as offline, not as an answer.
func TestCallsRunBothWaysOverOneChannel(t *testing.T) {
	t.Cleanup(computers.FastTimings())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	linux := newComputer(t, ctx, "linux")
	mac := newComputer(t, ctx, "mac")
	release := make(chan struct{})
	mac.manager.SetHandler("echo", func(ctx context.Context, peer computers.Peer, args json.RawMessage) (any, error) {
		var in string
		_ = json.Unmarshal(args, &in)
		// Call back into the caller while serving it.
		var back string
		if err := mac.manager.Call(ctx, peer.Key, "upper", in, &back); err != nil {
			return nil, err
		}
		return back + " from " + peer.Name, nil
	})
	mac.manager.SetHandler("refuse", func(context.Context, computers.Peer, json.RawMessage) (any, error) {
		return nil, computers.CodedError("executor_not_ready", "codex is not signed in on this Mac")
	})
	mac.manager.SetHandler("hold", func(ctx context.Context, _ computers.Peer, _ json.RawMessage) (any, error) {
		<-release
		return "late", nil
	})
	linux.manager.SetHandler("upper", func(_ context.Context, _ computers.Peer, args json.RawMessage) (any, error) {
		var in string
		_ = json.Unmarshal(args, &in)
		return in + "!", nil
	})
	p := pairPhone(t, linux, mac)
	connectWithPhone(t, p, linux, mac)
	eventually(t, "channel up", func() bool { return linux.peer("mac").Online && mac.peer("linux").Online })

	callCtx, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	var got string
	if err := linux.manager.CallComputer(callCtx, "mac", "echo", "hi", &got); err != nil || got != "hi! from linux" {
		t.Fatalf("echo = %q, %v", got, err)
	}
	err := linux.manager.CallComputer(callCtx, "mac", "refuse", nil, nil)
	if computers.ErrorCode(err) != "executor_not_ready" || err.Error() != "codex is not signed in on this Mac" {
		t.Fatalf("refusal = %v (code %q)", err, computers.ErrorCode(err))
	}
	if err := linux.manager.CallComputer(callCtx, "mac", "nope", nil, nil); computers.ErrorCode(err) != "unknown_method" {
		t.Fatalf("unknown method = %v", err)
	}
	// The other direction, on the same channel.
	if err := mac.manager.CallComputer(callCtx, "linux", "upper", "x", &got); err != nil || got != "x!" {
		t.Fatalf("mac→linux = %q, %v", got, err)
	}

	done := make(chan error, 1)
	go func() { done <- linux.manager.CallComputer(ctx, "mac", "hold", nil, nil) }()
	time.Sleep(100 * time.Millisecond)
	mac.stop()
	select {
	case err := <-done:
		if !computers.IsOffline(err) {
			t.Fatalf("dropped channel = %v, want offline", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("call still waiting after the channel dropped")
	}
	close(release)
	eventually(t, "channel down", func() bool { return !linux.peer("mac").Online })
	if err := linux.manager.CallComputer(ctx, "mac", "echo", "hi", nil); !computers.IsOffline(err) {
		t.Fatalf("offline call = %v", err)
	}
}
