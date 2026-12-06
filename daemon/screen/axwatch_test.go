package screen

import (
	"context"
	"testing"
	"time"
)

func TestWaitQuietReturnsFalseWithoutEvents(t *testing.T) {
	events := make(chan struct{})
	start := time.Now()
	saw, err := waitQuiet(context.Background(), events, 20*time.Millisecond, 30*time.Millisecond, time.Second)
	if err != nil || saw || time.Since(start) > 200*time.Millisecond {
		t.Fatalf("saw %v err %v after %v", saw, err, time.Since(start))
	}
}

func TestWaitQuietWaitsForTheBurstToEnd(t *testing.T) {
	// Measured from the burst's own events, not from the start: the first event is queued
	// before the wait (a runner that ran the sender late once lost it to the 40 ms first
	// window, 12-06), and the burst's 5 ms gaps leave the 250 ms quiet window a wide margin.
	const quiet = 250 * time.Millisecond
	events := make(chan struct{}, 16)
	events <- struct{}{}
	lastSent := make(chan time.Time, 1)
	go func() {
		var sent time.Time
		for i := 0; i < 4; i++ {
			time.Sleep(5 * time.Millisecond)
			sent = time.Now() // before the send: the wait cannot see the event earlier
			events <- struct{}{}
		}
		lastSent <- sent
	}()
	saw, err := waitQuiet(context.Background(), events, 40*time.Millisecond, quiet, 10*time.Second)
	returned := time.Now()
	last := <-lastSent
	if err != nil || !saw || returned.Sub(last) < quiet || returned.Sub(last) > quiet+2*time.Second {
		t.Fatalf("saw %v err %v, returned %v after the burst's last event", saw, err, returned.Sub(last))
	}
}

func TestWaitQuietGivesUpAtMaxAndOnCancel(t *testing.T) {
	events := make(chan struct{}, 1)
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case events <- struct{}{}:
				time.Sleep(5 * time.Millisecond)
			case <-stop:
				return
			}
		}
	}()
	start := time.Now()
	saw, _ := waitQuiet(context.Background(), events, 20*time.Millisecond, 30*time.Millisecond, 120*time.Millisecond)
	if !saw || time.Since(start) > 400*time.Millisecond {
		t.Fatalf("never-quiet app: saw %v after %v", saw, time.Since(start))
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := waitQuiet(ctx, make(chan struct{}), time.Second, time.Second, time.Second); err == nil {
		t.Fatal("cancel must end the wait")
	}
}
