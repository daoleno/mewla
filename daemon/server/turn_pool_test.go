package server

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/link"
)

func waitPool(t *testing.T, p *turnPool, n int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		p.mu.Lock()
		got, filling := len(p.ready), p.filling
		p.mu.Unlock()
		if got == n && !filling {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("pool holds %d (filling %t), want %d", got, filling, n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// A view's credentials come from those asked for ahead, so its offer does not wait on the relay; the pool fills again
// behind it.
func TestTURNCredentialsAreAskedForAhead(t *testing.T) {
	var asked atomic.Int32
	slow := make(chan struct{})
	p := &turnPool{fetch: func(ctx context.Context) (link.TURNCredentials, error) {
		n := asked.Add(1)
		if n > 2 {
			<-slow // asks after the first two stand for a relay that is slow now
		}
		return link.TURNCredentials{Username: string(rune('a' + n - 1)), ExpiresAt: time.Now().Add(12 * time.Hour)}, nil
	}}
	p.warm()
	waitPool(t, p, turnPoolSize)
	if asked.Load() != 2 {
		t.Fatalf("asked %d times to fill, want 2", asked.Load())
	}
	start := time.Now()
	first, err := p.take(context.Background())
	if err != nil || first.Username != "a" {
		t.Fatalf("take = %+v %v, want the first kept credential", first, err)
	}
	second, _ := p.take(context.Background())
	if second.Username != "b" || time.Since(start) > 100*time.Millisecond {
		t.Fatalf("take = %+v after %s, want the second at once", second, time.Since(start))
	}
	close(slow)
	waitPool(t, p, turnPoolSize)
}

func TestTURNPoolSkipsCredentialsAboutToExpireAndAsksWhenEmpty(t *testing.T) {
	var asked atomic.Int32
	p := &turnPool{fetch: func(ctx context.Context) (link.TURNCredentials, error) {
		asked.Add(1)
		return link.TURNCredentials{Username: "fresh", ExpiresAt: time.Now().Add(12 * time.Hour)}, nil
	}}
	p.ready = []link.TURNCredentials{{Username: "old", ExpiresAt: time.Now().Add(10 * time.Minute)}}
	got, err := p.take(context.Background())
	if err != nil || got.Username != "fresh" {
		t.Fatalf("take = %+v %v, want a fresh one", got, err)
	}
	waitPool(t, p, turnPoolSize)
}

func TestTURNPoolWithoutARelayStaysEmpty(t *testing.T) {
	var asked atomic.Int32
	p := &turnPool{fetch: func(ctx context.Context) (link.TURNCredentials, error) {
		asked.Add(1)
		return link.TURNCredentials{}, errors.New("not registered with a relay")
	}}
	p.warm()
	waitPool(t, p, 0)
	if _, err := p.take(context.Background()); err == nil {
		t.Fatal("take without a relay gave a credential")
	}
	waitPool(t, p, 0)
	if asked.Load() != 2 {
		t.Fatalf("asked %d times, want once for the warm and once for the take", asked.Load())
	}
}
