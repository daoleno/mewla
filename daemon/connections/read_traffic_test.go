package connections

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"testing"
	"time"
)

// rpcCounter counts the JSON-RPC methods a manager sends.
type rpcCounter struct {
	mu    sync.Mutex
	count map[string]int
}

func (c *rpcCounter) wrap(next roundTripFunc) roundTripFunc {
	return func(r *http.Request) (*http.Response, error) {
		if r.Body != nil {
			raw, _ := io.ReadAll(r.Body)
			r.Body.Close()
			r.Body = io.NopCloser(bytes.NewReader(raw))
			var msg struct{ Method string }
			if json.Unmarshal(raw, &msg) == nil && msg.Method != "" {
				c.mu.Lock()
				c.count[msg.Method]++
				c.mu.Unlock()
			}
		}
		return next(r)
	}
}

func (c *rpcCounter) take() map[string]int {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.count
	c.count = map[string]int{}
	return out
}

// GitHub's tool list is 159 KB. Watch reads about a hundred things a pass, and
// listing the tools before each cost 3.5 GiB a day.
func TestRoutineReadsDoNotListToolsEachTime(t *testing.T) {
	f := newGitHubFixture(t, "octo")
	counter := &rpcCounter{count: map[string]int{}}
	m := testManager(t, counter.wrap(f.route(nil)))
	a := addGitHub(t, m, "work", "gh-token")
	mustHandle(t, m, Request{Action: "permissions", ID: a.ID, Group: "read", Allowed: true})
	args := map[string]any{"method": "list_workflow_runs", "owner": "acme", "repo": "x"}
	read := func() {
		t.Helper()
		if _, err := m.ReadTool(context.Background(), a.ID, "actions_list", args); err != nil {
			t.Fatal(err)
		}
	}
	age := func(d time.Duration) {
		m.mu.Lock()
		m.toolsSeen[a.ID] = time.Now().Add(-d)
		m.mu.Unlock()
	}

	age(2 * readToolsFresh)
	counter.take()
	for range 20 {
		read()
	}
	if got := counter.take(); got["tools/list"] != 1 || got["tools/call"] != 20 {
		t.Fatalf("20 routine reads sent %v", got)
	}

	// A person's or Brain's call still checks the list every time.
	for range 2 {
		if _, err := m.Handle(context.Background(), Request{Action: "invoke", ID: a.ID, Tool: "actions_list", Arguments: json.RawMessage(`{"method":"list_workflow_runs","owner":"acme","repo":"x"}`)}); err != nil {
			t.Fatal(err)
		}
	}
	if got := counter.take(); got["tools/list"] != 2 || got["tools/call"] != 2 {
		t.Fatalf("2 calls sent %v", got)
	}

	// The service no longer knows the tool: the next read lists again, and
	// then says what happened without calling.
	f.server.RemoveTools("actions_list")
	if _, err := m.ReadTool(context.Background(), a.ID, "actions_list", args); err == nil {
		t.Fatal("a removed tool answered")
	}
	if got := counter.take(); got["tools/list"] != 0 {
		t.Fatalf("sent %v", got)
	}
	_, _ = m.ReadTool(context.Background(), a.ID, "actions_list", args)
	if got := counter.take(); got["tools/list"] != 1 || got["tools/call"] != 0 {
		t.Fatalf("after the refusal sent %v", got)
	}
}

// Calls of one account share a connection; another account, or the same one
// with other trusted networks, never does.
func TestMCPTransportIsSharedPerAccount(t *testing.T) {
	m := testManager(t, nil)
	m.networkOwned = true
	base := func(id string, networks ...string) http.RoundTripper {
		client, _ := m.mcpClient(&record{Account: Account{ID: id, Integration: "github", Endpoint: githubMCP, TrustedNetworks: networks}}, "token")
		return client.Transport.(bearerTransport).base
	}
	first := base("a")
	if base("a") != first {
		t.Error("a second call opened its own transport")
	}
	if base("b") == first {
		t.Error("two accounts share a connection")
	}
	if trusted := base("a", "10.0.0.0/8"); trusted == first || base("a") == trusted {
		t.Error("a transport outlived the networks it was checked for")
	}
}
