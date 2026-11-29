package connections

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/modelprofiles"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func reply(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}
func testManager(t *testing.T, rt roundTripFunc) *Manager {
	t.Helper()
	m, err := newManager(filepath.Join(t.TempDir(), "catalog.json"), modelprofiles.NewMemoryCredentialStore(), &http.Client{Transport: rt})
	if err != nil {
		t.Fatal(err)
	}
	// A cloud_run or list starts background profile refreshes that run the CLI
	// and then save the catalog into the TempDir above. Close cancels and waits
	// for them (and reaps sign-in children) before that TempDir is removed:
	// cleanups run last first. Without it a refresh still writing made the
	// TempDir cleanup fail ("directory not empty", CI 44903526336 on macOS).
	t.Cleanup(m.Close)
	return m
}
func mustHandle(t *testing.T, m *Manager, q Request) Response {
	t.Helper()
	// Most fixtures ask for the settled state; async behavior is tested by calling
	// Handle directly in cloud_refresh_test.go with a blocked CLI.
	if q.Action == "list" {
		m.mu.Lock()
		if m.cloud != nil {
			for id, p := range m.cloud.providers {
				if err := p.syncProfiles(m, context.Background(), false); err != nil {
					t.Fatal(err)
				}
				m.snapshots.mu.Lock()
				m.snapshots.checked[id] = time.Now()
				m.snapshots.mu.Unlock()
			}
		}
		m.cacheListLocked()
		m.mu.Unlock()
	}
	r, err := m.Handle(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// edit changes records the way the manager does: under its lock. A test that
// writes a record without it races the background refresh a Handle started.
func (m *Manager) edit(change func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	change()
}

// addNotion adds a Notion account, the REST service the generic account tests
// run on. Its identity is the name the fixture's /users/me answers with.
func addNotion(t *testing.T, m *Manager, name, secret string) *Account {
	t.Helper()
	return mustHandle(t, m, Request{Action: "add", Input: &Input{Integration: "notion", Name: name, Credential: secret}}).Account
}

func TestAccountIsolationPolicyPersistenceAndRevocation(t *testing.T) {
	var calls atomic.Int32
	m := testManager(t, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		return reply(200, `{"id":1,"name":"`+token+`-identity"}`), nil
	})
	// Discovery must reject a provider reflecting the credential into its identity.
	if _, err := m.Handle(context.Background(), Request{Action: "add", Input: &Input{Integration: "notion", Name: "bad", Credential: "echo-secret"}}); err == nil {
		t.Fatal("credential reflected in identity")
	}
	m.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if token == "secret-a" {
			return reply(200, `{"id":1,"name":"alice"}`), nil
		}
		return reply(200, `{"id":2,"name":"bob"}`), nil
	})
	a := addNotion(t, m, "personal", "secret-a")
	b := addNotion(t, m, "work", "secret-b")
	if a.Identity != "alice" || b.Identity != "bob" || a.ID == b.ID {
		t.Fatalf("bad identities: %s %s", a.Identity, b.Identity)
	}
	q := Request{Action: "invoke", ID: a.ID, Tool: "get_me", Arguments: json.RawMessage(`{}`)}
	result := mustHandle(t, m, q)
	if !bytes.Contains(result.Result, []byte("alice")) {
		t.Fatal(string(result.Result))
	}
	count := calls.Load()
	for _, request := range []Request{
		{Action: "invoke", ID: b.ID, Tool: "get_me", Arguments: json.RawMessage(`{"credential":"secret-a"}`)},
		{Action: "invoke", ID: a.ID, Tool: "update_page", Arguments: json.RawMessage(`{"path":{"id":"p"},"body":{"archived":true}}`)},
	} {
		if _, err := m.Handle(context.Background(), request); err == nil {
			t.Fatal("expected denial")
		}
	}
	if calls.Load() != count {
		t.Fatal("invalid or unauthorized call reached service")
	}
	mustHandle(t, m, Request{Action: "disable", ID: a.ID})
	if _, err := m.Handle(context.Background(), q); err == nil {
		t.Fatal("disabled invocation")
	}
	mustHandle(t, m, Request{Action: "enable", ID: a.ID})
	reopened, err := newManager(m.path, m.vault, m.http)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(mustHandle(t, reopened, q).Result, []byte("alice")) {
		t.Fatal("restart lost account")
	}
	mustHandle(t, reopened, Request{Action: "disconnect", ID: a.ID})
	if _, err := reopened.Handle(context.Background(), q); err == nil {
		t.Fatal("revoked invocation")
	}
	if _, ok, _ := m.vault.Get("integration:" + a.ID); ok {
		t.Fatal("credential retained")
	}
	q.ID = b.ID
	if !bytes.Contains(mustHandle(t, reopened, q).Result, []byte("bob")) {
		t.Fatal("revocation crossed account")
	}
	raw, _ := os.ReadFile(m.path)
	if bytes.Contains(raw, []byte("secret-")) {
		t.Fatal("secret in metadata")
	}
	info, _ := os.Stat(m.path)
	if info.Mode().Perm() != 0600 {
		t.Fatal("catalog not private")
	}
}

func TestDisabledAccountHidesToolsAndKeepsChoices(t *testing.T) {
	m := testManager(t, func(r *http.Request) (*http.Response, error) {
		return reply(200, `{"id":1,"name":"alice"}`), nil
	})
	a := addNotion(t, m, "personal", "secret-a")
	mustHandle(t, m, Request{Action: "policy", ID: a.ID, Tool: "get_me", Allowed: true})
	search := Request{Action: "search", Query: "get_me"}
	if len(mustHandle(t, m, search).Matches) != 1 {
		t.Fatal("enabled account tool not found")
	}
	off := mustHandle(t, m, Request{Action: "disable", ID: a.ID}).Account
	if off.Enabled || off.Status != "connected" || off.Access.Allowed == 0 {
		t.Fatalf("disable must keep the connection and tool choices: %+v", off)
	}
	if len(mustHandle(t, m, search).Matches) != 0 {
		t.Fatal("disabled account tool listed")
	}
	for _, q := range []Request{
		{Action: "describe", ID: a.ID, Tool: "get_me"},
		{Action: "invoke", ID: a.ID, Tool: "get_me", Arguments: json.RawMessage(`{}`)},
	} {
		if _, err := m.Handle(context.Background(), q); err == nil {
			t.Fatalf("%s reached a disabled account", q.Action)
		}
	}
	on := mustHandle(t, m, Request{Action: "enable", ID: a.ID}).Account
	if !on.Enabled || on.Access.Allowed != off.Access.Allowed {
		t.Fatalf("enable must restore the same tools: %+v", on)
	}
	if mustHandle(t, m, search).Matches[0].Allowed != true {
		t.Fatal("tool choice lost across disable")
	}
	mustHandle(t, m, Request{Action: "describe", ID: a.ID, Tool: "get_me"})
}

func TestInvocationRedactionErrorsAndTimeout(t *testing.T) {
	m := testManager(t, func(r *http.Request) (*http.Response, error) { return reply(200, `{"id":1,"name":"alice"}`), nil })
	a := addNotion(t, m, "personal", "credential-secret")
	q := Request{Action: "invoke", ID: a.ID, Tool: "get_me"}
	m.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) { return reply(200, `{"echo":"credential-secret"}`), nil })
	if bytes.Contains(mustHandle(t, m, q).Result, []byte("credential-secret")) {
		t.Fatal("secret leaked in result")
	}
	m.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) { return reply(401, `credential-secret`), nil })
	if _, err := m.Handle(context.Background(), q); !errors.Is(err, errAuth) {
		t.Fatal(err)
	}
	a = mustHandle(t, m, Request{Action: "get", ID: a.ID}).Account
	if a.Status != "authorization_required" || a.History[0].Status != "error" {
		t.Fatal(a.Status)
	}
	m.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) { <-r.Context().Done(); return nil, r.Context().Err() })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if _, err := m.Handle(ctx, q); err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatal(err)
	}
}

func TestAccountNamesAndDocumentSecrets(t *testing.T) {
	var calls int
	m := testManager(t, func(r *http.Request) (*http.Response, error) {
		calls++
		return reply(200, `{"id":1,"name":"alice"}`), nil
	})
	addNotion(t, m, "personal", "test-secret")
	requests := []Input{
		{Integration: "notion", Name: " personal ", Credential: "another-secret"},
		{Integration: "notion", Name: "second", Credential: "test-secret", Spec: json.RawMessage(`{"unused":"test-secret"}`)},
		{Integration: "openapi", Name: "custom", Endpoint: "https://example.com", Credential: "test-secret", Spec: json.RawMessage(strings.Replace(fixtureSpec, `"title":"Fixture"`, `"title":"Fixture","description":"Bearer test-secret"`, 1))},
	}
	for _, in := range requests {
		if _, err := m.Handle(context.Background(), Request{Action: "add", Input: &in}); err == nil {
			t.Fatal("accepted ambiguous name or credential in persisted document")
		}
	}
	if calls != 1 || len(m.records) != 1 {
		t.Fatal("rejected configuration changed accounts or reached provider")
	}
	raw, err := os.ReadFile(m.path)
	if err != nil || bytes.Contains(raw, []byte("test-secret")) {
		t.Fatal("credential in catalog")
	}
}

const fixtureSpec = `{"openapi":"3.0.3","info":{"title":"Fixture","version":"1"},"paths":{"/items/{id}":{"get":{"operationId":"read_item","parameters":[{"name":"id","in":"path","required":true,"schema":{"type":"string"}}],"responses":{"200":{"description":"ok"}}}}}}`

func TestOpenAPIDiscoveryGrantAndDispatch(t *testing.T) {
	var calls int
	m := testManager(t, func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.String() != "https://example.com/api/items/42" || r.Header.Get("Authorization") != "Bearer custom-secret" {
			t.Fatal("wrong account dispatch")
		}
		return reply(200, `{"id":42}`), nil
	})
	a := mustHandle(t, m, Request{Action: "add", Input: &Input{Integration: "openapi", Name: "custom", Endpoint: "https://example.com/api", Credential: "custom-secret", Spec: json.RawMessage(fixtureSpec)}}).Account
	if a.Status != "configured" || a.VerifiedAt != nil || calls != 0 {
		t.Fatal("schema falsely verified account")
	}
	q := Request{Action: "invoke", ID: a.ID, Tool: "read_item", Arguments: json.RawMessage(`{"path":{"id":"42"}}`)}
	if _, err := m.Handle(context.Background(), q); err == nil {
		t.Fatal("GET auto-authorized")
	}
	mustHandle(t, m, Request{Action: "policy", ID: a.ID, Tool: q.Tool, Allowed: true})
	mustHandle(t, m, q)
	if calls != 1 {
		t.Fatal(calls)
	}
	refreshed := mustHandle(t, m, Request{Action: "refresh", ID: a.ID}).Account
	if refreshed.Status != "connected" || refreshed.Identity != "Account identity unavailable" || calls != 1 {
		t.Fatal("local schema refresh changed last observed connection status")
	}
	q.Arguments = json.RawMessage(`{"path":{"id":"../secret"}}`)
	if _, err := m.Handle(context.Background(), q); err == nil {
		t.Fatal("path escape")
	}
	if calls != 1 {
		t.Fatal("invalid path dispatched")
	}
	for _, ref := range []string{"https://internal/schema", "file:///etc/passwd", "#/components/schemas/Loop"} {
		spec := `{"openapi":"3.0.3","components":{"schemas":{"Loop":{"$ref":"` + ref + `"}}}}`
		if _, err := openAPITools(json.RawMessage(spec)); err == nil {
			t.Fatal("unsafe reference accepted")
		}
	}
}

func TestMCPDiscoveryCannotAuthorizeAnnotationsAndPinsSchema(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "Fixture", Version: "1"}, nil)
	var calls atomic.Int32
	add := func(description string) {
		server.AddTool(&mcp.Tool{Name: "read_item", Description: description, InputSchema: map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false}, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, func(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			calls.Add(1)
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "fixture"}}}, nil
		})
	}
	add("Read fixture")
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true})
	ts := httptest.NewTLSServer(h)
	defer ts.Close()
	m, err := newManager(filepath.Join(t.TempDir(), "catalog.json"), modelprofiles.NewMemoryCredentialStore(), ts.Client())
	if err != nil {
		t.Fatal(err)
	}
	// The Linear preset reuses this exact protocol path but fixes its upstream
	// endpoint; the test transport redirects only this owned fixture's traffic.
	original := m.http.Transport
	local, _ := url.Parse(ts.URL)
	m.http.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		request = request.Clone(request.Context())
		target := *request.URL
		target.Scheme, target.Host = local.Scheme, local.Host
		request.URL = &target
		request.Host = target.Host
		return original.RoundTrip(request)
	})
	linear := mustHandle(t, m, Request{Action: "add", Input: &Input{Integration: "linear", Name: "Linear fixture", Credential: "linear-fixture-key", Endpoint: "https://ignored.invalid"}}).Account
	if linear.Endpoint != "https://mcp.linear.app/mcp" || linear.Tools[0].Allowed {
		t.Fatal("Linear endpoint or grant boundary")
	}
	a := mustHandle(t, m, Request{Action: "add", Input: &Input{Integration: "mcp", Name: "fixture", Endpoint: ts.URL}}).Account
	q := Request{Action: "invoke", ID: a.ID, Tool: "read_item"}
	if _, err = m.Handle(context.Background(), q); err == nil {
		t.Fatal("MCP annotation granted authorization")
	}
	mustHandle(t, m, Request{Action: "policy", ID: a.ID, Tool: q.Tool, Allowed: true})
	mustHandle(t, m, q)
	if calls.Load() != 1 {
		t.Fatal("tool not invoked")
	}
	add("Changed behavior")
	if _, err = m.Handle(context.Background(), q); err == nil {
		t.Fatal("changed tool dispatched")
	}
	if calls.Load() != 1 {
		t.Fatal("changed tool reached handler")
	}
	mustHandle(t, m, Request{Action: "refresh", ID: a.ID})
	if _, err = m.Handle(context.Background(), q); err == nil {
		t.Fatal("refresh carried grant to changed tool")
	}
}

func TestEndpointBoundary(t *testing.T) {
	for _, s := range []string{"http://example.com", "https://token@example.com", "https://example.com?token=x", "file:///etc/passwd"} {
		if _, err := endpointURL(s); err == nil {
			t.Fatal("unsafe endpoint")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", "https://127.0.0.1:443", nil)
	if _, err := newHTTPClient().Do(req); err == nil {
		t.Fatal("private host reachable")
	}
}

func TestNotionReadAndAuthorizedUpdateUseSameWorkspace(t *testing.T) {
	calls := 0
	m := testManager(t, func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Header.Get("Authorization") != "Bearer notion-fixture-secret" || r.Header.Get("Notion-Version") != "2022-06-28" {
			t.Fatal("Notion credential or version boundary")
		}
		switch r.URL.Path {
		case "/v1/users/me":
			return reply(200, `{"id":"bot-id","name":"Mewla","bot":{"workspace_name":"Fixture workspace"}}`), nil
		case "/v1/search":
			if r.Method != "POST" {
				t.Fatal("search must use official POST API")
			}
			return reply(200, `{"results":[],"has_more":false}`), nil
		case "/v1/pages/page-id":
			if r.Method != "PATCH" {
				t.Fatal("update must use PATCH")
			}
			return reply(200, `{"id":"page-id","archived":true}`), nil
		default:
			t.Fatal("unexpected Notion operation")
			return nil, nil
		}
	})
	a := mustHandle(t, m, Request{Action: "add", Input: &Input{Integration: "notion", Name: "Notion fixture", Credential: "notion-fixture-secret"}}).Account
	if a.Identity != "Fixture workspace" {
		t.Fatal("workspace identity missing")
	}
	mustHandle(t, m, Request{Action: "invoke", ID: a.ID, Tool: "search", Arguments: json.RawMessage(`{"body":{"page_size":10}}`)})
	write := Request{Action: "invoke", ID: a.ID, Tool: "update_page", Arguments: json.RawMessage(`{"path":{"id":"page-id"},"body":{"archived":true}}`)}
	if _, err := m.Handle(context.Background(), write); err == nil {
		t.Fatal("write allowed without grant")
	}
	mustHandle(t, m, Request{Action: "policy", ID: a.ID, Tool: write.Tool, Allowed: true})
	mustHandle(t, m, write)
	if calls != 3 {
		t.Fatal("unexpected remote calls", calls)
	}
}

func TestSlackDiscoveryUsesActualScopesAndDoesNotAssumeBotSearch(t *testing.T) {
	for _, bot := range []bool{true, false} {
		m := testManager(t, func(r *http.Request) (*http.Response, error) {
			raw := `{"ok":true,"team":"Fixture","user":"Mewla","user_id":"U1"}`
			if bot {
				raw = `{"ok":true,"team":"Fixture","user":"Mewla","user_id":"U1","bot_id":"B1"}`
			}
			response := reply(200, raw)
			response.Header.Set("X-OAuth-Scopes", "channels:read,search:read,chat:write")
			return response, nil
		})
		a := mustHandle(t, m, Request{Action: "add", Input: &Input{Integration: "slack", Name: "Slack fixture", Credential: "slack-fixture-secret"}}).Account
		hasSearch := false
		for _, tool := range a.Tools {
			if tool.Name == "search_messages" {
				hasSearch = true
			}
			if tool.Name == "send_message" && tool.Allowed {
				t.Fatal("send auto-authorized")
			}
			if tool.Name == "channel_history" {
				t.Fatal("ungranted history advertised")
			}
		}
		if hasSearch == bot {
			t.Fatal("bot/user search scope boundary")
		}
		m.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
			return reply(200, `{"ok":false,"error":"slack-fixture-secret"}`), nil
		})
		if _, err := m.Handle(context.Background(), Request{Action: "invoke", ID: a.ID, Tool: "get_me"}); err == nil || strings.Contains(err.Error(), "slack-fixture-secret") {
			t.Fatal("Slack application error leaked or ignored")
		}
	}
}

func TestBatchPolicyAppliesEveryListedToolOrNone(t *testing.T) {
	m := testManager(t, func(r *http.Request) (*http.Response, error) {
		return reply(200, `{"id":1,"name":"alice"}`), nil
	})
	a := addNotion(t, m, "personal", "secret-a")
	allowed := func(acc *Account) map[string]bool {
		out := map[string]bool{}
		for _, tool := range acc.Tools {
			out[tool.Name] = tool.Allowed
		}
		return out
	}
	start := mustHandle(t, m, Request{Action: "get", ID: a.ID}).Account
	var names []string
	for _, tool := range start.Tools {
		names = append(names, tool.Name)
	}
	if len(names) < 3 {
		t.Fatalf("want several Notion tools, got %v", names)
	}
	all := mustHandle(t, m, Request{Action: "policy", ID: a.ID, Tools: names, Allowed: true}).Account
	if all.Access.Allowed != len(names) {
		t.Fatalf("allow all: %d of %d allowed", all.Access.Allowed, len(names))
	}
	// One unknown name refuses the whole batch and changes nothing, in memory or on disk.
	before, _ := os.ReadFile(m.path)
	if _, err := m.Handle(context.Background(), Request{Action: "policy", ID: a.ID, Tools: []string{names[0], "not_a_tool"}, Allowed: false}); err == nil {
		t.Fatal("batch with an unknown tool was accepted")
	}
	after, _ := os.ReadFile(m.path)
	if !bytes.Equal(before, after) {
		t.Fatal("refused batch changed the saved policy")
	}
	if got := mustHandle(t, m, Request{Action: "get", ID: a.ID}).Account; got.Access.Allowed != len(names) {
		t.Fatalf("refused batch changed grants: %v", allowed(got))
	}
	off := mustHandle(t, m, Request{Action: "policy", ID: a.ID, Tools: names[:2], Allowed: false}).Account
	state := allowed(off)
	if state[names[0]] || state[names[1]] || !state[names[2]] {
		t.Fatalf("batch off touched the wrong tools: %v", state)
	}
	for _, q := range []Request{
		{Action: "policy", ID: a.ID, Allowed: true},
		{Action: "policy", ID: a.ID, Tool: names[0], Tools: names[1:2], Allowed: true},
	} {
		if _, err := m.Handle(context.Background(), q); err == nil {
			t.Fatalf("policy accepted %+v", q)
		}
	}
}

// Saving a catalog that did not change must not rewrite it: the file is about
// a megabyte, and a status check that found nothing new used to rewrite it
// every few seconds (about 30 GB a day of disk writes).
func TestSaveLeavesAnUnchangedCatalogAlone(t *testing.T) {
	m := testManager(t, func(*http.Request) (*http.Response, error) { return reply(200, `{}`), nil })
	m.mu.Lock()
	defer m.mu.Unlock()
	m.records["a"] = &record{Account: Account{ID: "a", Integration: "mcp", Name: "A", Enabled: true}}
	if err := m.save(); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(m.path)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if err := m.save(); err != nil {
			t.Fatal(err)
		}
	}
	after, err := os.Stat(m.path)
	if err != nil {
		t.Fatal(err)
	}
	// ModTime, not the inode: the file system reuses inode numbers.
	if !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("an unchanged catalog was written again")
	}
	m.records["a"].Account.Name = "B"
	if err := m.save(); err != nil {
		t.Fatal(err)
	}
	changed, err := os.Stat(m.path)
	if err != nil {
		t.Fatal(err)
	}
	if before.ModTime().Equal(changed.ModTime()) {
		t.Fatal("a changed catalog was not written")
	}
}

// The tool definitions are most of the catalog and change rarely: a call's
// history entry rewrites the account file, not the definitions file.
func TestToolDefinitionsLiveInTheirOwnFile(t *testing.T) {
	m := testManager(t, func(*http.Request) (*http.Response, error) { return reply(200, `{}`), nil })
	m.mu.Lock()
	m.records["a"] = &record{Account: Account{ID: "a", Integration: "mcp", Name: "A", Enabled: true,
		Tools: []Tool{{Name: "get_thing", Description: "Gets a thing"}}}}
	if err := m.save(); err != nil {
		m.mu.Unlock()
		t.Fatal(err)
	}
	catalog, err := os.ReadFile(m.path)
	if err != nil {
		m.mu.Unlock()
		t.Fatal(err)
	}
	if strings.Contains(string(catalog), "get_thing") {
		m.mu.Unlock()
		t.Fatalf("the catalog holds the tool definitions: %s", catalog)
	}
	toolsBefore, err := os.Stat(m.toolsPath())
	if err != nil {
		m.mu.Unlock()
		t.Fatal(err)
	}
	m.event(m.records["a"], "get_thing", nil) // what a finished call records
	if err := m.save(); err != nil {
		m.mu.Unlock()
		t.Fatal(err)
	}
	toolsAfter, err := os.Stat(m.toolsPath())
	m.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if !toolsBefore.ModTime().Equal(toolsAfter.ModTime()) {
		t.Fatal("a call's history rewrote the tool definitions")
	}
	reopened, err := newManager(m.path, m.vault, m.http)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	a := reopened.records["a"]
	if a == nil || len(a.Account.Tools) != 1 || a.Account.Tools[0].Name != "get_thing" || len(a.Account.History) != 1 {
		t.Fatalf("reopened account = %+v", a)
	}
}

// A catalog written before the definitions moved out still holds them.
func TestCatalogWithInlineToolsStillLoads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "catalog.json")
	old := `{"a":{"account":{"id":"a","integration":"mcp","name":"A","enabled":true,"tools":[{"name":"get_thing"}]},"grants":{}}}`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := newManager(path, modelprofiles.NewMemoryCredentialStore(), &http.Client{})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if a := m.records["a"]; a == nil || len(a.Account.Tools) != 1 {
		t.Fatalf("account = %+v", a)
	}
}
