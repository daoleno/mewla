package modelprofiles

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

type recordingTap struct {
	mu      sync.Mutex
	session string
	got     bytes.Buffer
	closed  chan struct{}
	once    sync.Once
}

func (t *recordingTap) OpenReply(sessionID string, header http.Header, body []byte) io.WriteCloser {
	t.session = sessionID
	return t
}

func (t *recordingTap) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.got.Write(p)
}

func (t *recordingTap) Close() error {
	t.once.Do(func() { close(t.closed) })
	return nil
}

func tappedRoute(t *testing.T, tap ReplyTap, serve http.HandlerFunc) string {
	t.Helper()
	upstream := newFakeUpstream(t, serve)
	table := NewRouteTable()
	profile := routedClaude(upstream.URL, "claude-sonnet-4-6", "claude-sonnet-4-6")
	state, err := table.BindLaunch("mh-host", profile, 1, verifiedAuth(profile))
	if err != nil {
		t.Fatal(err)
	}
	opts := []RouterOption{}
	if tap != nil {
		opts = append(opts, WithRouterReplyTap(tap))
	}
	srv := newFakeUpstream(t, NewRouter(table, opts...).ServeHTTP)
	root, err := LoopbackClaudeRootURL(srv.Listener.Addr().String(), state.Binding.RouteID)
	if err != nil {
		t.Fatal(err)
	}
	return root + "/v1/messages"
}

const tapRequest = `{"model":"claude-sonnet-4-6","stream":true,"max_tokens":8,"messages":[{"role":"user","content":"hi"}]}`

// Brain Chat's live text reads a reply exactly as the agent got it, from the
// route's Session, and the read ends with the reply.
func TestReplyTapSeesTheReplyTheAgentGot(t *testing.T) {
	sse := strings.Repeat("event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"hello \"}}\n\n", 50)
	tap := &recordingTap{closed: make(chan struct{})}
	url := tappedRoute(t, tap, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(sse))
	})
	resp, err := http.Post(url, "application/json", strings.NewReader(tapRequest))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	select {
	case <-tap.closed:
	case <-time.After(5 * time.Second):
		t.Fatal("the reply never ended")
	}
	tap.mu.Lock()
	defer tap.mu.Unlock()
	if string(got) != sse || tap.got.String() != sse || tap.session != "mh-host" {
		t.Fatalf("agent got %d bytes, tap %d, session %q", len(got), tap.got.Len(), tap.session)
	}
}

// Esc: the agent drops the reply; the read ends then, not when the upstream
// next writes.
func TestReplyTapEndsWhenTheAgentGoesAway(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	tap := &recordingTap{closed: make(chan struct{})}
	url := tappedRoute(t, tap, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("data: {\"type\":\"message_start\",\"message\":{\"id\":\"m\"}}\n\n"))
		w.(http.Flusher).Flush()
		<-release
	})
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(tapRequest))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 64)
	_, _ = resp.Body.Read(buf)
	cancel()
	_ = resp.Body.Close()
	select {
	case <-tap.closed:
	case <-time.After(3 * time.Second):
		t.Fatal("the read outlived the agent")
	}
}

// With no tap the route answers as before.
func TestNoReplyTapLeavesTheRouteAlone(t *testing.T) {
	url := tappedRoute(t, nil, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {}\n\n"))
	})
	resp, err := http.Post(url, "application/json", strings.NewReader(tapRequest))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(got) != "data: {}\n\n" {
		t.Fatalf("got %q", got)
	}
}
