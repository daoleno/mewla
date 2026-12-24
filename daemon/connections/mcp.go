package connections

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/shellquote"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// MaxCallTimeout bounds the longest plugin call, so the CLI can wait for it.
const MaxCallTimeout = 10 * time.Minute

// A remote MCP call waits at least this long, and longer when its arguments
// ask the service to wait (Onlora's wait_s), up to MaxCallTimeout.
const (
	mcpCallTimeout = 2 * time.Minute
	mcpWaitMargin  = 30 * time.Second
	// A service's own error text is passed on, cut to this many bytes.
	maxServiceErrorBytes = 2000
)

// isTransportError matches one of bearerTransport's fixed errors. The SDK
// keeps some transport errors only as text, so the message counts too.
func isTransportError(err, target error) bool {
	return err != nil && (errors.Is(err, target) || strings.Contains(err.Error(), target.Error()))
}

func usesMCP(r *record) bool {
	e := lookup(r.Account.Integration)
	return r.Account.AuthMethod == "mcp_oauth" || e != nil && e.TokenMCP
}

// ServiceError is an answer the service itself gave: a tool result marked
// isError or a JSON-RPC error (a feature switched off for a repository, a
// missing permission). It says nothing about the account's health, or about
// whether the service could be reached.
type ServiceError struct{ Service, Detail string }

func (e ServiceError) Error() string {
	if e.Detail == "" {
		return e.Service + " reported an error without details"
	}
	return e.Service + " reported an error: " + e.Detail
}

// toolUpdatedError is a call to a tool the service added, changed since the
// person allowed it, or removed. The call was not sent. It names the command
// that confirms every update waiting on the account, so one step clears them.
type toolUpdatedError struct {
	service, id, tool string
	added, removed    bool
	pending           []string
}

func (e toolUpdatedError) Error() string {
	if e.removed {
		return fmt.Sprintf("%s no longer offers the tool %q; the call was not sent. mewla connections get --id %s lists the tools it offers now", e.service, e.tool, e.id)
	}
	what := fmt.Sprintf("%s updated the tool %q since it was allowed", e.service, e.tool)
	if e.added {
		what = fmt.Sprintf("%s added the tool %q", e.service, e.tool)
	}
	msg := what + "; the call was not sent. It runs once the new version is confirmed in Extensions"
	// The CLI splits --tools on commas and trims each name.
	for _, name := range e.pending {
		if strings.Contains(name, ",") || strings.TrimSpace(name) != name {
			return msg
		}
	}
	if len(e.pending) == 0 {
		return msg
	}
	msg += " or with: mewla connections confirm-updates --id " + e.id + " --tools " + shellquote.Word(strings.Join(e.pending, ","))
	if len(e.pending) > 1 {
		msg += fmt.Sprintf(" (all %d tools waiting on this account; mewla connections updates --id %s shows them)", len(e.pending), e.id)
	}
	return msg
}

// timeoutError is a call that ran out of time after it was sent. The service
// may have done the work, so Mewla never retries it.
type timeoutError struct {
	service string
	after   time.Duration
}

func (e timeoutError) Error() string {
	return fmt.Sprintf("%s did not answer within %s; the request may already have run there. Mewla did not retry it. Check its state with a read tool (for example a job or project status) before calling it again", e.service, e.after.Round(time.Second))
}

func accountService(r *record) string {
	if e := lookup(r.Account.Integration); e == nil || !e.NamedByPerson {
		return serviceName(r.Account.Integration)
	}
	if r.Account.Name != "" {
		return r.Account.Name
	}
	return "The MCP service"
}

// cutText trims s to at most n bytes on a rune boundary.
func cutText(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

// mcpClient is one session's HTTP client. Production sessions of one account
// share a checked transport, so calls that follow each other (Watch reads a
// hundred in a row) reuse one connection; it leaves waiting to the call's
// deadline. The credential is the client's own, never the transport's.
func (m *Manager) mcpClient(r *record, secret string) (*http.Client, func()) {
	u, _ := url.Parse(r.Account.Endpoint)
	var client http.Client
	closeIdle := func() {}
	if m.networkOwned {
		port := u.Port()
		if port == "" {
			port = "443"
			if u.Scheme == "http" {
				port = "80"
			}
		}
		transport := m.mcpTransports.get(r.Account.ID, u.Hostname()+":"+port, r.Account.TrustedNetworks)
		client = http.Client{Transport: transport, CheckRedirect: noRedirects}
		closeIdle = transport.CloseIdleConnections
	} else {
		client = *m.http
		client.Timeout = 0
	}
	base := client.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	var headers map[string]string
	if e := lookup(r.Account.Integration); e != nil && e.MCP != nil && r.Account.Endpoint == e.MCP.Endpoint {
		headers = e.MCP.Headers
	}
	client.Transport = bearerTransport{base: base, secret: secret, origin: u.Scheme + "://" + u.Host, headers: headers}
	return &client, closeIdle
}

// setupError is a failed MCP setup step: the connection, the handshake or the
// tool list. Nothing has been called yet, so it is safe to try again. reason
// is fixed wording for the outage; msg is what the caller sees.
type setupError struct {
	msg, reason string
	network     bool
}

func (e setupError) Error() string { return e.msg }
func (e setupError) Unwrap() error {
	if e.network {
		return errNetwork
	}
	return nil
}

// setupFailure classifies an SDK error from one setup step. network and
// other are the messages' beginnings for a request that got no answer and for
// one the service refused.
func setupFailure(err error, network, other string) error {
	reason := setupReason(err)
	if isTransportError(err, errNetwork) {
		return setupError{msg: fmt.Sprintf("%s: %s (%s)", network, errNetwork, reason), reason: reason, network: true}
	}
	if reason == genericSetupReason {
		return setupError{msg: other + "; check that its endpoint still serves MCP", reason: reason}
	}
	return setupError{msg: fmt.Sprintf("%s (%s)", other, reason), reason: reason}
}

// dialMCP opens one session and judges nothing about the service: openMCP
// and mcpSession decide what a failure means. onToolsChanged runs when the
// service sends notifications/tools/list_changed on any of the session's
// streams.
func (m *Manager) dialMCP(ctx context.Context, r *record, secret string, onToolsChanged func()) (*mcp.ClientSession, error) {
	client, closeIdle := m.mcpClient(r, secret)
	options := &mcp.ClientOptions{}
	if onToolsChanged != nil {
		options.ToolListChangedHandler = func(context.Context, *mcp.ToolListChangedRequest) { onToolsChanged() }
	}
	c := mcp.NewClient(&mcp.Implementation{Name: "Mewla", Version: "1"}, options)
	session, err := c.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: r.Account.Endpoint, HTTPClient: client, MaxRetries: -1, DisableStandaloneSSE: true}, nil)
	if err != nil {
		closeIdle()
		// SDK errors carry status and JSON-RPC text, never the bearer header.
		if isTransportError(err, errAuth) {
			return nil, errAuth
		}
		if ctx.Err() != nil {
			return nil, safeError(ctx.Err())
		}
		return nil, setupFailure(err, "could not reach "+accountService(r), accountService(r)+" did not accept the MCP connection")
	}
	return session, nil
}

// mcpTransports keeps one checked transport per account. An idle connection
// closes by itself after 30 s, so an unused entry holds nothing open.
type mcpTransports struct {
	mu        sync.Mutex
	byAccount map[string]mcpTransport
}

type mcpTransport struct {
	// reach is the origin and trusted networks the transport was made for: a
	// change to either gets a new one, whose dials are checked against it.
	reach string
	*http.Transport
}

func (p *mcpTransports) get(id, origin string, networks []string) *http.Transport {
	reach := origin + "|" + strings.Join(networks, ",")
	p.mu.Lock()
	defer p.mu.Unlock()
	if t, ok := p.byAccount[id]; ok {
		if t.reach == reach {
			return t.Transport
		}
		t.CloseIdleConnections()
	}
	t := checkedTransport(origin, networks)
	t.DisableKeepAlives = false
	t.ResponseHeaderTimeout = 0
	t.MaxIdleConnsPerHost = 2
	t.IdleConnTimeout = 30 * time.Second
	if p.byAccount == nil {
		p.byAccount = map[string]mcpTransport{}
	}
	p.byAccount[id] = mcpTransport{reach, t}
	return t
}

// settle tells the outage state how a setup ended: the service answered
// (even to refuse the token), or it did not.
func (m *Manager) settle(ctx context.Context, r *record, err error) {
	var failure setupError
	switch {
	case err == nil, isTransportError(err, errAuth):
		m.outages.reached(r)
	case ctx.Err() == nil && errors.As(err, &failure):
		m.outages.failed(r, failure.reason)
	}
}

// mcpSession opens one session for a caller that sets up no tool list.
func (m *Manager) mcpSession(ctx context.Context, r *record, secret string, onToolsChanged func()) (*mcp.ClientSession, error) {
	if err := m.outages.gate(ctx, r); err != nil {
		return nil, err
	}
	s, err := m.dialMCP(ctx, r, secret, onToolsChanged)
	m.settle(ctx, r, err)
	return s, err
}

func listMCP(ctx context.Context, s *mcp.ClientSession) ([]Tool, error) {
	tools := []Tool{}
	cursor := ""
	seen := map[string]bool{}
	for page := 0; page < 10; page++ {
		result, err := s.ListTools(ctx, &mcp.ListToolsParams{Cursor: cursor})
		if err != nil {
			if isTransportError(err, errAuth) {
				return nil, errAuth
			}
			if isTransportError(err, errResponseTooLarge) {
				return nil, errors.New("MCP tool list exceeds 1 MB")
			}
			if ctx.Err() != nil {
				return nil, safeError(ctx.Err())
			}
			return nil, setupFailure(err, "MCP discovery failed", "MCP discovery failed")
		}
		for _, t := range result.Tools {
			if t.Name == "" || seen[t.Name] || len(t.Name) > 200 {
				return nil, errors.New("MCP returned invalid or duplicate tool names")
			}
			seen[t.Name] = true
			schema, err := json.Marshal(t.InputSchema)
			if err != nil || len(schema) > MaxToolSchemaBytes {
				return nil, fmt.Errorf("MCP tool %q schema is %d KB, over the %d KB limit", t.Name, len(schema)>>10, MaxToolSchemaBytes>>10)
			}
			tools = append(tools, Tool{Name: t.Name, Description: t.Description, InputSchema: schema})
			if len(tools) > MaxTools {
				return nil, errors.New("MCP exposes more than 200 tools; use a narrower endpoint")
			}
		}
		cursor = result.NextCursor
		if cursor == "" {
			sort.Slice(tools, func(i, j int) bool { return tools[i].Name < tools[j].Name })
			return tools, nil
		}
	}
	return nil, errors.New("MCP discovery pagination limit exceeded")
}

// openMCP opens a session and, with list, lists its tools. Both steps are safe to repeat,
// so a failed setup gets one quiet second attempt; nothing has been called
// yet. When that fails too, the service is recorded as failing (see outages),
// and the next background attempt waits for its backoff instead of calling.
func (m *Manager) openMCP(ctx context.Context, r *record, secret string, onToolsChanged func(), list bool) (*mcp.ClientSession, []Tool, error) {
	if err := m.outages.gate(ctx, r); err != nil {
		return nil, nil, err
	}
	for attempt := 0; ; attempt++ {
		s, err := m.dialMCP(ctx, r, secret, onToolsChanged)
		var tools []Tool
		if err == nil {
			if list {
				tools, err = listMCP(ctx, s)
			}
			if err == nil {
				m.outages.reached(r)
				return s, tools, nil
			}
			s.Close()
		}
		if ctx.Err() != nil {
			return nil, nil, safeError(ctx.Err())
		}
		var failure setupError
		if !errors.As(err, &failure) {
			m.settle(ctx, r, err)
			return nil, nil, err
		}
		if attempt == 1 || m.outages.open(r) {
			m.outages.failed(r, failure.reason)
			return nil, nil, err
		}
	}
}

func (m *Manager) discoverMCP(ctx context.Context, r *record, secret string) ([]Tool, error) {
	s, tools, err := m.openMCP(ctx, r, secret, nil, true)
	if err != nil {
		return nil, err
	}
	s.Close()
	return tools, nil
}

// mcpOutcome is one remote call. Tools is the service's current tool list
// when Mewla got one, so the caller can adopt it under the manager lock.
type mcpOutcome struct {
	Result []byte
	Tools  []Tool
	// Relist: the service refused the request itself (an unknown tool, other
	// arguments), so the list the call relied on may be out of date.
	Relist bool
	Err    error
}

// callMCP runs one tool call on a snapshot of the account. It never touches
// manager state. The tool is called only if the service still describes it
// exactly as the person allowed it: the list is read first, except with
// listed, when the caller holds one recent enough (see ReadTool).
func (m *Manager) callMCP(ctx context.Context, r *record, secret string, t Tool, args map[string]any, timeout time.Duration, listed bool) mcpOutcome {
	var changed atomic.Bool
	s, current, err := m.openMCP(ctx, r, secret, func() { changed.Store(true) }, !listed)
	if err != nil {
		return mcpOutcome{Err: err}
	}
	out := mcpOutcome{Tools: current}
	found, offered := listed, false
	for _, tool := range current {
		if tool.Name == t.Name {
			offered = true
			found = fingerprint(tool) == fingerprint(t)
		}
	}
	if !found {
		s.Close()
		out.Err = toolUpdatedError{service: accountService(r), id: r.Account.ID, tool: t.Name, removed: !offered}
		return out
	}
	result, err := s.CallTool(ctx, &mcp.CallToolParams{Name: t.Name, Arguments: args})
	// Closing waits for notifications that arrived with the answer.
	s.Close()
	if changed.Load() && ctx.Err() == nil {
		// The service announced new tools while this call ran.
		if again, listErr := m.discoverMCP(ctx, r, secret); listErr == nil {
			out.Tools = again
		}
	}
	switch {
	case ctx.Err() != nil:
		out.Err = timeoutError{accountService(r), timeout}
		if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
			out.Err = safeError(ctx.Err())
		}
	case err != nil:
		out.Err = mcpCallError(r, err)
		out.Relist = errors.As(out.Err, new(ServiceError))
	case result.IsError:
		out.Err = ServiceError{accountService(r), resultText(result)}
	default:
		out.Result, out.Err = json.Marshal(result)
	}
	return out
}

// mcpCallError keeps a JSON-RPC error's code and message, which the service
// wrote for the caller. Transport errors keep only a fixed message.
func mcpCallError(r *record, err error) error {
	if isTransportError(err, errAuth) {
		return errAuth
	}
	var wire *jsonrpc.Error
	// -32005 is the SDK's "rejected by transport": the HTTP request failed.
	if errors.As(err, &wire) && wire.Code != -32005 {
		return ServiceError{accountService(r), cutText(fmt.Sprintf("%s (JSON-RPC %d)", wire.Message, wire.Code), maxServiceErrorBytes)}
	}
	logger.Warn("plugin call failed", applog.Err(err), slog.String("integration", r.Account.Integration))
	if isTransportError(err, errNetwork) || wire != nil {
		return transientError{fmt.Sprintf("the connection to %s broke during the call; the request may already have run there. Mewla did not retry it. Check its state before calling it again", accountService(r))}
	}
	return fmt.Errorf("%s returned an answer Mewla could not read; the request may already have run there. Check its state before calling it again", accountService(r))
}

// resultText is the text a service put in an error result.
func resultText(result *mcp.CallToolResult) string {
	var parts []string
	for _, content := range result.Content {
		if text, ok := content.(*mcp.TextContent); ok && strings.TrimSpace(text.Text) != "" {
			parts = append(parts, text.Text)
		}
	}
	if len(parts) == 0 && result.StructuredContent != nil {
		if raw, err := json.Marshal(result.StructuredContent); err == nil {
			parts = append(parts, string(raw))
		}
	}
	return cutText(strings.Join(parts, "\n"), maxServiceErrorBytes)
}

// waitArguments name an argument that asks the service to hold the request
// open, in seconds unless the name ends in _ms.
var waitArguments = []string{"wait_s", "wait_seconds", "wait", "timeout_s", "timeout_seconds", "timeout", "wait_ms", "timeout_ms"}

// mcpTimeout is how long one call may take: never less than what the call
// asks the service to wait (or the schema's default wait), plus a margin.
func mcpTimeout(t Tool, args map[string]any) time.Duration {
	var schema struct {
		Properties map[string]struct {
			Default any `json:"default"`
		} `json:"properties"`
	}
	_ = json.Unmarshal(t.InputSchema, &schema)
	timeout := mcpCallTimeout
	for _, name := range waitArguments {
		value, ok := args[name].(float64)
		if !ok {
			value, ok = schema.Properties[name].Default.(float64)
		}
		if !ok || value <= 0 {
			continue
		}
		unit := time.Second
		if strings.HasSuffix(name, "_ms") {
			unit = time.Millisecond
		}
		if value > float64(MaxCallTimeout/unit) {
			return MaxCallTimeout
		}
		if wait := time.Duration(value*float64(unit)) + mcpWaitMargin; wait > timeout {
			timeout = wait
		}
	}
	return min(timeout, MaxCallTimeout)
}

// invokeMCPAccount runs one MCP tool call. The manager lock is held only to
// check the call and to record its outcome, so calls run side by side and a
// slow one never holds up the others. handled is false for other accounts.
func (m *Manager) invokeMCPAccount(parent context.Context, q Request) (Response, bool, error) {
	m.mu.Lock()
	r, ok := m.records[q.ID]
	if !ok || m.isPending(q.ID) || !usesMCP(r) {
		m.mu.Unlock()
		return Response{}, false, nil
	}
	if !offersTool(r, q.Tool) {
		// The service may have added it since the list was last read.
		m.mu.Unlock()
		_ = m.syncRemoteTools(parent, q.ID, true, 20*time.Second)
		m.mu.Lock()
		if r, ok = m.records[q.ID]; !ok || m.isPending(q.ID) {
			m.mu.Unlock()
			return Response{}, true, errors.New("plugin account not found")
		}
	}
	t, args, err := checkInvoke(r, q)
	secret := ""
	if err == nil {
		prep, cancel := context.WithTimeout(parent, 20*time.Second)
		secret, err = m.accountToken(prep, r)
		cancel()
		if e := lookup(r.Account.Integration); err == nil && secret == "" && e != nil && e.NeedsCredential {
			err = errAuth
		}
	}
	if err != nil {
		if isTransportError(err, errAuth) {
			recordFailure(r, err)
			m.event(r, q.Tool, err)
			_ = m.save()
		}
		m.mu.Unlock()
		return Response{}, true, err
	}
	snapshot := r.detached()
	sensitive := m.sensitiveValues(r, secret)
	m.mu.Unlock()

	timeout := mcpTimeout(t, args)
	// A person's or Brain's call always goes out, and doubles as the probe
	// that finds the service back.
	ctx, cancel := context.WithTimeout(foreground(parent), timeout)
	defer cancel()
	out := m.callMCP(ctx, &snapshot, secret, t, args, timeout, false)

	m.mu.Lock()
	defer m.mu.Unlock()
	result, err := m.finishMCP(q.ID, q.Tool, sensitive, out, true)
	if err != nil {
		return Response{}, true, err
	}
	return Response{Result: result}, true, nil
}

// finishMCP records a finished call on its account, looked up again: it may
// have been changed or disconnected while the call ran. A tool list the
// service sent is adopted. Only a failure to reach or sign in to the service
// marks the account; the service's own answers and tool updates do not.
func (m *Manager) finishMCP(id, tool string, sensitive []string, out mcpOutcome, record bool) ([]byte, error) {
	result, err := out.Result, out.Err
	if err == nil && !json.Valid(result) {
		err = errors.New("integration returned invalid JSON")
	}
	if err == nil && len(result) > MaxResultBytes {
		err = errors.New("integration result exceeds 1 MiB")
	}
	var service ServiceError
	if errors.As(err, &service) {
		service.Detail = string(redactValues([]byte(service.Detail), sensitive))
		err = service
	}
	if err == nil {
		result = redactValues(result, sensitive)
	}
	r := m.records[id]
	if r == nil || r.Account.Status == "disconnected" {
		return result, err
	}
	if out.Tools != nil {
		m.adoptTools(r, out.Tools)
	}
	var updated toolUpdatedError
	if errors.As(err, &updated) && !updated.removed {
		updated.pending = updatedNames(r)
		err = updated
	}
	if !record {
		// A routine read leaves status alone, except that an answer proves
		// the service is reachable and takes this sign-in: a failure or an
		// expiry it was marked with is over.
		healed := err == nil && (r.Account.Status == "error" || r.Account.Status == "authorization_required")
		if healed {
			recordSuccess(r)
		}
		if out.Tools != nil || healed {
			_ = m.save()
		}
		return result, err
	}
	if err == nil {
		recordSuccess(r)
		now := time.Now().UTC()
		r.Account.VerifiedAt = &now
	} else {
		// Only a lost sign-in or a service that takes no session marks the
		// account; the service's own answers, tool updates, timeouts and
		// outages do not (see statusAfterFailure).
		recordFailure(r, err)
	}
	history := err
	if errors.As(err, &service) {
		history = errors.New(cutText(service.Error(), 300))
	}
	m.event(r, tool, history)
	if saveErr := m.save(); saveErr != nil {
		return nil, errors.New("call finished but history could not be saved; inspect before retrying")
	}
	return result, err
}

// Identity is optional in MCP. Only call a reviewed identity operation on a
// fixed official resource, using its discovered structured input contract.
func (m *Manager) officialMCPIdentity(ctx context.Context, r *record, secret string, tools []Tool) string {
	e := lookup(r.Account.Integration)
	if e == nil || e.MCP == nil || e.MCP.Identity == "" {
		return ""
	}
	for _, tool := range tools {
		if tool.Name != e.MCP.Identity || toolGroup(r, tool) != "read" {
			continue
		}
		args := map[string]any{}
		if len(e.MCP.IdentityArgs) > 0 {
			var schema struct {
				Properties map[string]json.RawMessage `json:"properties"`
			}
			if json.Unmarshal(tool.InputSchema, &schema) != nil {
				continue
			}
			usable := true
			for name, value := range e.MCP.IdentityArgs {
				if schema.Properties[name] == nil {
					usable = false
				}
				args[name] = value
			}
			if !usable {
				continue
			}
		}
		out := m.callMCP(ctx, r, secret, tool, args, 0, false)
		if out.Err != nil {
			return ""
		}
		var result struct {
			Structured map[string]any `json:"structuredContent"`
			Content    []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		}
		if json.Unmarshal(out.Result, &result) != nil {
			return ""
		}
		identity := func(value map[string]any) string {
			if nested, ok := value["user"].(map[string]any); ok {
				value = nested
			}
			// login is GitHub's account name; id is a number there, so a
			// name-less account is still named.
			for _, key := range []string{"login", "email", "name", "id"} {
				switch name := value[key].(type) {
				case string:
					if len(name) > 0 && len(name) <= 200 {
						return name
					}
				case float64:
					if key == "id" && name > 0 {
						return strconv.FormatInt(int64(name), 10)
					}
				}
			}
			return ""
		}
		if value := identity(result.Structured); value != "" {
			return value
		}
		for _, content := range result.Content {
			if content.Type == "text" {
				var value map[string]any
				if json.Unmarshal([]byte(content.Text), &value) == nil {
					if name := identity(value); name != "" {
						return name
					}
				}
			}
		}
	}
	return ""
}
