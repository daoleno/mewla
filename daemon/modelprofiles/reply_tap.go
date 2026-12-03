package modelprofiles

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
)

// ReplyTap sees the model replies streaming back to a Session's agent through
// the gateway (Brain Chat's live text). OpenReply returns where to copy one
// reply's bytes, exactly as the agent gets them, or nil to leave the reply
// alone; Close ends it, whether it finished or was cut off.
type ReplyTap interface {
	OpenReply(sessionID string, header http.Header, body []byte) io.WriteCloser
}

// WithRouterReplyTap hands each Anthropic Messages reply to tap.
func WithRouterReplyTap(tap ReplyTap) RouterOption {
	return func(r *Router) { r.replyTap = tap }
}

// replyTee writes to the agent first and copies only what the agent was
// written. A reply that is not a plain event stream (an error, a compressed
// body) is not copied; a request the agent gave up on ends the copy at once.
type replyTee struct {
	http.ResponseWriter
	ctx    context.Context
	out    io.WriteCloser
	status int
	off    bool
	once   sync.Once
}

func newReplyTee(w http.ResponseWriter, ctx context.Context, out io.WriteCloser) *replyTee {
	return &replyTee{ResponseWriter: w, ctx: ctx, out: out}
}

func (t *replyTee) WriteHeader(code int) {
	if t.status == 0 {
		t.status = code
		h := t.Header()
		t.off = code != http.StatusOK || !strings.HasPrefix(h.Get("Content-Type"), "text/event-stream") ||
			strings.TrimSpace(h.Get("Content-Encoding")) != ""
	}
	t.ResponseWriter.WriteHeader(code)
}

func (t *replyTee) Write(b []byte) (int, error) {
	if t.status == 0 {
		t.WriteHeader(http.StatusOK)
	}
	n, err := t.ResponseWriter.Write(b)
	if err != nil || t.ctx.Err() != nil {
		t.close()
	} else if !t.off && n > 0 {
		_, _ = t.out.Write(b[:n])
	}
	return n, err
}

func (t *replyTee) Flush() {
	if f, ok := t.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (t *replyTee) Unwrap() http.ResponseWriter { return t.ResponseWriter }

// close ends the reply once. The reader takes it from any goroutine.
func (t *replyTee) close() { t.once.Do(func() { _ = t.out.Close() }) }

// watch ends the reply the moment the agent goes away (Esc), not when the
// handler next writes; the returned stop ends it when the handler returns.
func (t *replyTee) watch() (stop func()) {
	done := make(chan struct{})
	go func() {
		select {
		case <-t.ctx.Done():
		case <-done:
		}
		t.close()
	}()
	return func() { close(done) }
}
