package vdisplay

import (
	"bytes"
	"context"
	"testing"
)

// Pictures reuses two buffers: what it returned stays the caller's until the
// next call, a same picture keeps its number, and a changed one gets a new one.
func TestPicturesReuseBuffers(t *testing.T) {
	screen := []byte{1, 1, 1, 1}
	allocs := 0
	get := func(dst []byte) ([]byte, int, int) {
		if cap(dst) < len(screen) {
			allocs++
			dst = make([]byte, len(screen))
		}
		dst = dst[:len(screen)]
		copy(dst, screen)
		return dst, 1, 1
	}
	changed := make(chan struct{}, 1)
	next := Pictures(get, changed)
	ctx := context.Background()
	first, err := next(ctx, 0)
	if err != nil || first.Seq != 1 || !bytes.Equal(first.Pix, []byte{1, 1, 1, 1}) {
		t.Fatalf("first = %+v, %v", first, err)
	}
	for i := byte(2); i < 8; i++ {
		screen = []byte{i, i, i, i}
		select {
		case changed <- struct{}{}:
		default:
		}
		p, err := next(ctx, uint64(i-1))
		if err != nil || p.Seq != uint64(i) || !bytes.Equal(p.Pix, []byte{i, i, i, i}) {
			t.Fatalf("picture %d = %+v, %v", i, p, err)
		}
		// The same picture again: same number, still its bytes.
		again, _ := next(ctx, 0)
		if again.Seq != uint64(i) || !bytes.Equal(again.Pix, []byte{i, i, i, i}) {
			t.Fatalf("unchanged after %d = %+v", i, again)
		}
	}
	if allocs > 2 {
		t.Errorf("%d buffers made, want 2", allocs)
	}
}
