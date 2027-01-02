package screencast

import (
	"context"
	"encoding/binary"
	"sync/atomic"
	"testing"
	"time"
)

type countedSource struct{ calls atomic.Int32 }

func (c *countedSource) Next(ctx context.Context, _ uint64) (Picture, error) {
	c.calls.Add(1)
	<-ctx.Done()
	return Picture{}, ctx.Err()
}

func TestStandbyAttachesExactlyOneFreshView(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var src countedSource
	var n atomic.Int32
	input := func([]byte) error { n.Add(1); return nil }
	gate := NewStandby(640, 480)
	s, err := Start(ctx, Config{Standby: gate, Source: &src, Input: input, Signal: func(any) {}, LoopbackOnly: true, NewEncoder: func(int) (Encoder, error) { return nopEncoder{}, nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	key := func(i uint32) { s.reliable(append(binary.BigEndian.AppendUint32(nil, i), 4, 1, 0, 0, 0, 0, 0, 65)) }
	move := func(i uint32) { s.move(append(binary.BigEndian.AppendUint32(nil, i), 0, 2, 0, 3)) }
	key(1)
	move(2)
	if n.Load() != 0 || src.calls.Load() != 0 || gate.Written() != 0 {
		t.Fatal("idle peer consumed display or input")
	}
	hide, err := s.Attach(&src, input, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Attach(&src, input, nil, 0); err == nil {
		t.Fatal("accepted overlapping views")
	}
	key(3)
	hide()
	hide()
	key(4)
	move(5)
	if n.Load() != 1 || src.calls.Load() != 1 {
		t.Fatalf("first grant %d %d", n.Load(), src.calls.Load())
	}
	hide, err = s.Attach(&src, input, nil, 5)
	if err != nil {
		t.Fatal(err)
	}
	key(4)
	move(5)
	key(6)
	move(7)
	hide()
	if n.Load() != 3 || src.calls.Load() != 2 {
		t.Fatalf("stale input or missing view, %d %d", n.Load(), src.calls.Load())
	}
	s.Close()
	if _, e := s.Attach(&src, input, nil, 7); e == nil {
		t.Fatal("revived a closed peer")
	}
}
