//go:build !windows

package agentupkeep

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/agentcopy"
)

func TestLaunchGateFailsClosedOnTimeoutCancellationAndPendingRecovery(t *testing.T) {
	agents := New(Options{StateDir: t.TempDir()})
	k := agents.agent("claude")
	k.beginInstall(agentcopy.Copy{}, true)
	wait, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()
	if err := agents.Launching(wait, "claude"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	stopped, stop := context.WithCancel(context.Background())
	stop()
	if err := agents.Launching(stopped, "claude"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := agents.Launching(context.Background(), "codex"); err != nil {
		t.Fatal(err)
	}
	if err := k.keepRecord(record{Installing: &installing{From: "2.1.351", To: "2.1.358"}}); err != nil {
		t.Fatal(err)
	}
	k.finishInstall(stopped, &record{})
	if err := k.Launching(); err == nil {
		t.Fatal("cancelled install released its version")
	}
	restarted := New(agents.agent("claude").opts).agent("claude")
	if err := restarted.Launching(); err == nil {
		t.Fatal("pending recovery released its version")
	}
	if err := restarted.keepRecord(record{}); err != nil {
		t.Fatal(err)
	}
	if err := restarted.Launching(); err != nil {
		t.Fatal(err)
	}
}

func TestLateFinalCheckOnlyReleasesRestoredCodex(t *testing.T) {
	h, k, _ := codexThatUpdates(t, becomes("codex-cli ", "0.181.0"))
	ready, finish, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	k.check = func(ctx context.Context, tr trial) (verdict, error) {
		if saysNow(tr.Program) != "codex-cli 0.181.0" {
			return verdict{Version: "0.180.0"}, nil
		}
		close(ready)
		select {
		case <-finish:
		case <-time.After(3 * time.Second):
		}
		return verdict{}, errors.New("reject installed version")
	}
	go func() { defer close(done); k.Pass(context.Background()) }()
	select {
	case <-ready:
	case <-done:
		t.Fatal("did not reach final check")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := k.launch(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Error("timed out launch was allowed", err)
	}
	waiter := make(chan error, 1)
	go func() { waiter <- k.Launching() }()
	close(finish)
	if err := <-waiter; err != nil {
		t.Error(err)
	}
	if k.Installing() || h.says() != "0.177.4" {
		t.Error("opened the rejected copy")
	}
	<-done
	if k.rec.Skipped != "0.181.0" {
		t.Fatal(k.rec)
	}
}
