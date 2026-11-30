package server

import (
	"context"
	"image"
	"testing"
	"time"
)

// A phone turned back and forth while a layout is under way gets the shape it ends in: the layout under way, then
// the last shape asked for, and none of the ones between.
func TestTurnsDuringALayoutCollapseToTheLastShape(t *testing.T) {
	portrait, landscape := image.Pt(411, 782), image.Pt(915, 411)
	r := newReshaper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan image.Point)
	release := make(chan struct{})
	var made []image.Point
	done := make(chan struct{})
	go func() {
		r.run(ctx, portrait, func(want image.Point) {
			made = append(made, want)
			started <- want
			<-release
		})
		close(done)
	}()
	r.offer(landscape)
	<-started // the first layout is under way
	r.offer(portrait)
	r.offer(landscape)
	r.offer(portrait) // the shape the phone ends in
	r.offer(landscape)
	r.offer(portrait)
	release <- struct{}{}
	// portrait is what the screen has after landscape, so asking for it again after it ends is a layout, once.
	select {
	case got := <-started:
		if got != portrait {
			t.Fatalf("the second layout was %v, want %v", got, portrait)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the last shape was never made")
	}
	release <- struct{}{}
	cancel()
	<-done
	if len(made) != 2 {
		t.Errorf("layouts made = %v, want the one under way and the last shape", made)
	}
}

// The shape the screen has is not made again.
func TestTheShapeTheScreenHasIsNotMadeAgain(t *testing.T) {
	portrait := image.Pt(411, 782)
	r := newReshaper()
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	done := make(chan struct{})
	go func() {
		r.run(ctx, portrait, func(image.Point) { calls++ })
		close(done)
	}()
	r.offer(portrait)
	time.Sleep(50 * time.Millisecond)
	cancel()
	<-done
	if calls != 0 {
		t.Errorf("made %d layouts for the shape the screen already had", calls)
	}
}
