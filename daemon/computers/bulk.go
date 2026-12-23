package computers

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// Everything two computers say to each other shares one stream, and whatever
// lies between them (a proxy, the relay) takes megabytes at once and hands
// them on at the link's pace. 12-23: eight 700 KB pieces to a Mac over a
// 100 KB/s relay path were all under way together, and every small request
// (uptime, a Worker's events, the ping) waited a minute behind them, also
// after the commands that sent them were gone.
//
// So a large call or answer crosses in parts, and only as many bytes are on
// their way at a time as the link delivers in about bulkDelay: a small frame
// goes between two parts and arrives that much later at most. The receiver
// says when each part arrived (a "got" frame), which is all the sender needs
// to know the pace. A large frame nobody waits for any more stops at its next
// part.
const (
	// bulkFrame is the size from which a frame crosses in parts.
	bulkFrame = 32 << 10
	// partBytes is one part: the most a small frame waits for on this side.
	partBytes = 16 << 10
	// bulkDelay is how much later than on an idle link a part may arrive
	// before fewer are sent at once.
	bulkDelay = 300 * time.Millisecond
	minWindow = 2 * partBytes
	maxWindow = 2 << 20
	// bulkTurns is how many large frames cross at once; more wait their turn.
	// Side by side they would share the link and all finish late.
	bulkTurns = 1
	// maxPartial is how many unfinished large frames a channel holds for the
	// other side. It is what a peer may count on, whatever its bulkTurns.
	maxPartial = 32
)

// A part is a binary message: the large frame's id, what this part is, then
// the bytes.
const (
	partIDBytes = 8
	partHeader  = partIDBytes + 1

	partMore = 0 // more parts follow
	partLast = 1 // the frame is complete
	partDrop = 2 // the sender gave up; forget the frame
)

type sentPart struct {
	size int
	at   time.Time
}

// bulkFlow is what one channel's large frames have on their way.
type bulkFlow struct {
	turns chan struct{}

	mu     sync.Mutex
	window int
	bytes  int // taken: on the way, or about to be written
	sent   []sentPart
	// fastest is the least time a part took: the link without a queue.
	fastest time.Duration
	// settle is how many parts were sent before the window last shrank;
	// their arrival says nothing about the new window.
	settle int
	moved  chan struct{} // closed when bytes went down
}

func newBulkFlow() *bulkFlow {
	return &bulkFlow{turns: make(chan struct{}, bulkTurns), window: 4 * partBytes, moved: make(chan struct{})}
}

// take waits until size more bytes may be on their way.
func (f *bulkFlow) take(ctx context.Context, closed <-chan struct{}, size int) error {
	for {
		f.mu.Lock()
		if f.bytes == 0 || f.bytes+size <= f.window {
			f.bytes += size
			f.mu.Unlock()
			return nil
		}
		moved := f.moved
		f.mu.Unlock()
		select {
		case <-moved:
		case <-ctx.Done():
			return ctx.Err()
		case <-closed:
			return websocket.ErrCloseSent
		}
	}
}

// wrote notes a part as it leaves; the caller holds the channel's write lock,
// so parts are noted in the order they arrive.
func (f *bulkFlow) wrote(size int) {
	f.mu.Lock()
	f.sent = append(f.sent, sentPart{size: size, at: time.Now()})
	f.mu.Unlock()
}

// got takes the news that the oldest n parts arrived, and fits the window to
// how long they took.
func (f *bulkFlow) got(n int, now time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for ; n > 0 && len(f.sent) > 0; n-- {
		part := f.sent[0]
		f.sent = f.sent[1:]
		full := f.bytes+partBytes > f.window
		f.bytes -= part.size
		took := now.Sub(part.at)
		if f.fastest == 0 || took < f.fastest {
			f.fastest = took
		}
		if f.settle > 0 {
			f.settle--
			continue
		}
		if took > f.fastest+bulkDelay {
			f.window = max(minWindow, f.window*3/4)
			f.settle = len(f.sent)
		} else if full {
			f.window = min(maxWindow, f.window+part.size)
		}
	}
	close(f.moved)
	f.moved = make(chan struct{})
}

// send writes a call or an answer: in parts when it is large and the other
// computer knows them, whole otherwise. It stops when ctx ends, with ctx's
// error and the channel still good; any other error means the channel is not.
func (c *peerConn) send(ctx context.Context, f frame) error {
	raw, err := json.Marshal(f)
	if err != nil {
		return err
	}
	if len(raw) < bulkFrame || !c.takesParts {
		return c.writeRaw(ctx, websocket.TextMessage, raw)
	}
	select {
	case c.bulk.turns <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	case <-c.closed:
		return websocket.ErrCloseSent
	}
	defer func() { <-c.bulk.turns }()
	message := make([]byte, partHeader, partHeader+partBytes)
	_, _ = rand.Read(message[:partIDBytes])
	for first := true; len(raw) > 0; first = false {
		size := min(partBytes, len(raw))
		if err := c.bulk.take(ctx, c.closed, size); err != nil {
			if ctx.Err() != nil && !first {
				message[partIDBytes] = partDrop
				if err := c.writeRaw(context.Background(), websocket.BinaryMessage, message[:partHeader]); err != nil {
					return err
				}
			}
			return err
		}
		message[partIDBytes] = partMore
		if size == len(raw) {
			message[partIDBytes] = partLast
		}
		message = append(message[:partHeader], raw[:size]...)
		raw = raw[size:]
		c.writeMu.Lock()
		c.bulk.wrote(size)
		err := c.writeLocked(websocket.BinaryMessage, message)
		c.writeMu.Unlock()
		if err != nil {
			return err
		}
	}
	return nil
}

// partials puts the other side's large frames together. Only the channel's
// read loop uses it.
type partials map[string][]byte

var errBadPart = errors.New("a part of a large message is damaged")

// add takes one part and returns the whole frame once it is complete.
func (p partials) add(message []byte) (whole []byte, counts bool, err error) {
	if len(message) < partHeader {
		return nil, false, errBadPart
	}
	id, kind, data := string(message[:partIDBytes]), message[partIDBytes], message[partHeader:]
	held, known := p[id]
	switch {
	case kind == partDrop:
		delete(p, id)
		return nil, false, nil
	case kind > partDrop, len(held)+len(data) > maxFrameBytes, !known && len(p) >= maxPartial:
		return nil, false, errBadPart
	case kind == partLast:
		delete(p, id)
		return append(held, data...), true, nil
	}
	p[id] = append(held, data...)
	return nil, true, nil
}
