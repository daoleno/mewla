package server

import (
	"context"
	"image"
)

// reshaper makes a phone's desktop again when the phone turns. The shapes it is offered wait in one place: a turn
// that comes while a layout is under way replaces the turn waiting, so a phone turned back and forth gets the
// shape it ends in and not a queue of layouts; the shape the screen already has is not made again.
type reshaper struct {
	next chan image.Point
}

func newReshaper() *reshaper { return &reshaper{next: make(chan image.Point, 1)} }

// offer is the shape the phone asks for now.
func (r *reshaper) offer(want image.Point) {
	select {
	case <-r.next:
	default:
	}
	select {
	case r.next <- want:
	default:
	}
}

// run makes each offered shape, one at a time, until ctx ends; current is the shape the screen has.
func (r *reshaper) run(ctx context.Context, current image.Point, apply func(image.Point)) {
	for {
		select {
		case <-ctx.Done():
			return
		case want := <-r.next:
			if want == current {
				continue
			}
			current = want
			apply(want)
		}
	}
}
