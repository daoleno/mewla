// Package codexctl is the Mewla daemon's live-control client for a running
// Codex 0.147 app server.
//
// Codex exposes exactly one supported external mechanism for mutating the
// model/reasoning-effort of a live native thread without restarting the
// process or entering conversation history: the app-server JSON-RPC method
// `thread/settings/update` (with the experimentalApi capability), followed by
// the authoritative `thread/settings/updated` notification carrying the
// applied ThreadSettings snapshot.
//
// This client speaks that protocol over the app-server control transport
// (WebSocket-over-unix-socket). It is deliberately narrow: initialize,
// thread resolution, thread/settings/update, and the applied-settings
// acknowledgement. It never injects terminal keystrokes and never fabricates
// TUI state.
package codexctl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// Method names on the Codex app-server JSON-RPC surface (camelCase).
const (
	methodInitialize        = "initialize"
	methodThreadLoadedList  = "thread/loaded/list"
	methodThreadList        = "thread/list"
	methodThreadResume      = "thread/resume"
	methodThreadSettingsUpd = "thread/settings/update"
	methodTurnStart         = "turn/start"
	methodTurnInterrupt     = "turn/interrupt"
	// The background-terminal calls are experimental in codex-cli 0.170.0
	// (generate-json-schema --experimental: ThreadBackgroundTerminals*). Mewla
	// never calls thread/backgroundTerminals/clean: it ends every turn's
	// terminals, and a Stop ends only its own turn's.
	methodBackgroundTerminalsList      = "thread/backgroundTerminals/list"
	methodBackgroundTerminalsTerminate = "thread/backgroundTerminals/terminate"
	notifThreadSettingsUpd             = "thread/settings/updated"
)

// Errors surfaced to callers (wrapped with detail).
var (
	ErrConnect    = errors.New("codex app-server connect")
	ErrProtocol   = errors.New("codex app-server protocol")
	ErrNoThread   = errors.New("codex app-server thread")
	ErrNoSettings = errors.New("codex app-server settings")
	ErrApply      = errors.New("codex thread settings apply")
)

// DefaultAckTimeout bounds the wait for the applied-settings acknowledgement
// after `thread/settings/update` succeeds. The RPC response only means the
// update was queued; the notification is the native applied-state proof.
const DefaultAckTimeout = 12 * time.Second

// Settings is the native applied thread-settings snapshot as reported by the
// `thread/settings/updated` notification.
type Settings struct {
	ThreadID      string
	Model         string
	ModelProvider string
	Effort        string // empty when the thread has no explicit effort
}

// Client is a live connection to one Codex app server control socket.
// A Client is safe for concurrent use; JSON-RPC responses are correlated by
// request id on a single reader pump.
type Client struct {
	conn         *websocket.Conn
	mu           sync.Mutex // write lock
	pending      map[string]chan rpcResponse
	notif        chan Notification
	serverReqs   chan ServerRequest
	closed       chan struct{}
	closeOnce    sync.Once
	closeErr     error
	nextID       uint64
	clientName   string
	resolveRetry time.Duration
}

// ServerRequest is a request the app server makes of its client and waits on:
// a command or file-change approval. Answer it with Respond using the same ID.
type ServerRequest struct {
	ID     json.RawMessage
	Method string
	Params json.RawMessage
}

// Notification is a server-pushed JSON-RPC notification.
type Notification struct {
	Method string
	Params json.RawMessage
}

type rpcRequest struct {
	ID     uint64          `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	ID     uint64          `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

// LiveControl is the native thread-settings mutation surface the server layer
// uses for the native-first runtime transaction. *Client implements it.
type LiveControl interface {
	// ResolveThread identifies the app server's primary native thread for the
	// session cwd.
	ResolveThread(ctx context.Context, cwd string) (string, error)
	// ApplySettings applies model+effort and waits for the native
	// thread/settings/updated acknowledgement; the returned revert re-applies
	// previousSettings best-effort.
	ApplySettings(ctx context.Context, threadID, model string, effort *string, previous Settings, ackTimeout time.Duration) (revert func(ctx context.Context) error, err error)
	// UpdateSettings sets a thread that has not run a turn yet (ThreadNotStarted).
	UpdateSettings(ctx context.Context, threadID, model string, effort *string) error
	Close() error
}

// DialOptions configures Open.
type DialOptions struct {
	// ClientName is advertised in initialize (must be a valid HTTP header
	// value; defaults to "mewla").
	ClientName string
	// AckTimeout bounds the applied-settings acknowledgement wait.
	AckTimeout time.Duration
	// DialTimeout bounds the socket connect + initialize handshake.
	DialTimeout time.Duration
	// ResolveRetryWindow bounds the thread-list flush retry in ResolveThread
	// (default 6s; tests may set 0 to disable retries).
	ResolveRetryWindow time.Duration
}

// Open dials the app-server control socket and performs the initialize
// handshake with the experimentalApi capability (required for
// thread/settings/update).
func Open(ctx context.Context, socketPath string, opts DialOptions) (*Client, error) {
	if strings.TrimSpace(socketPath) == "" {
		return nil, fmt.Errorf("%w: empty socket path", ErrConnect)
	}
	if opts.ClientName == "" {
		opts.ClientName = "mewla"
	}
	if opts.AckTimeout <= 0 {
		opts.AckTimeout = DefaultAckTimeout
	}
	dialTimeout := opts.DialTimeout
	if dialTimeout <= 0 {
		dialTimeout = 10 * time.Second
	}
	dialer := websocket.Dialer{
		HandshakeTimeout: dialTimeout,
		NetDial: func(network, addr string) (net.Conn, error) {
			return net.Dial("unix", socketPath)
		},
	}
	dialCtx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	conn, _, err := dialer.DialContext(dialCtx, "ws://mewla-codex-ctl/", http.Header{
		"User-Agent": []string{"mewla/" + opts.ClientName},
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %v", ErrConnect, socketPath, err)
	}
	resolveRetry := opts.ResolveRetryWindow
	if resolveRetry <= 0 {
		resolveRetry = 6 * time.Second
	}
	c := &Client{
		conn:         conn,
		pending:      map[string]chan rpcResponse{},
		notif:        make(chan Notification, 512),
		serverReqs:   make(chan ServerRequest, 64),
		closed:       make(chan struct{}),
		clientName:   opts.ClientName,
		resolveRetry: resolveRetry,
	}
	go c.readPump()
	if err := c.initialize(ctx); err != nil {
		_ = c.Close()
		return nil, err
	}
	return c, nil
}

// initialize performs the JSON-RPC initialize handshake declaring the
// experimentalApi capability.
func (c *Client) initialize(ctx context.Context) error {
	params := map[string]any{
		"clientInfo": map[string]any{
			"name":    c.clientName,
			"version": "1",
		},
		"capabilities": map[string]any{
			"experimentalApi": true,
		},
	}
	if _, err := c.call(ctx, methodInitialize, params); err != nil {
		return fmt.Errorf("%w: initialize: %v", ErrProtocol, err)
	}
	return nil
}

// Notifications returns the server-pushed notification stream. The channel is
// closed when the Client is closed.
func (c *Client) Notifications() <-chan Notification {
	return c.notif
}

// ServerRequests returns the requests the server waits on the client to
// answer. The channel is closed when the Client is closed.
func (c *Client) ServerRequests() <-chan ServerRequest {
	return c.serverReqs
}

// Respond answers a server request with a result.
func (c *Client) Respond(id json.RawMessage, result any) error {
	raw, err := json.Marshal(map[string]any{"id": id, "result": result})
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	select {
	case <-c.closed:
		return fmt.Errorf("%w: closed", ErrConnect)
	default:
	}
	return c.conn.WriteMessage(websocket.TextMessage, raw)
}

// Close terminates the connection. Safe to call multiple times.
func (c *Client) Close() error {
	c.closeOnce.Do(func() {
		c.mu.Lock()
		close(c.closed)
		conn := c.conn
		c.mu.Unlock()
		_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second))
		_ = conn.Close()
	})
	return c.Err()
}

// Err returns the terminal connection error once the read pump has stopped.
func (c *Client) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closeErr
}

func (c *Client) readPump() {
	defer func() {
		c.mu.Lock()
		c.closeErr = errors.New("codex app-server connection closed")
		close(c.notif)
		close(c.serverReqs)
		for id, ch := range c.pending {
			select {
			case ch <- rpcResponse{Error: &rpcError{Code: -32000, Message: "connection closed"}}:
			default:
			}
			delete(c.pending, id)
		}
		c.mu.Unlock()
	}()
	for {
		_, raw, err := c.conn.ReadMessage()
		if err != nil {
			return
		}
		var envelope struct {
			ID     *json.RawMessage `json:"id"`
			Method string           `json:"method"`
			Result json.RawMessage  `json:"result"`
			Error  *rpcError        `json:"error"`
			Params json.RawMessage  `json:"params"`
		}
		if err := json.Unmarshal(raw, &envelope); err != nil {
			continue
		}
		if envelope.ID != nil && envelope.Method != "" {
			// The server asks and waits: its ids are its own, never a response
			// to one of ours.
			select {
			case c.serverReqs <- ServerRequest{ID: append(json.RawMessage(nil), *envelope.ID...), Method: envelope.Method, Params: envelope.Params}:
			default:
			}
			continue
		}
		if envelope.ID != nil {
			var id uint64
			if json.Unmarshal(*envelope.ID, &id) != nil {
				continue
			}
			c.mu.Lock()
			ch := c.pending[fmt.Sprintf("%d", id)]
			if ch != nil {
				select {
				case ch <- rpcResponse{ID: id, Result: envelope.Result, Error: envelope.Error}:
				default:
				}
				delete(c.pending, fmt.Sprintf("%d", id))
			}
			c.mu.Unlock()
			continue
		}
		if envelope.Method != "" {
			select {
			case c.notif <- Notification{Method: envelope.Method, Params: envelope.Params}:
			default:
			}
		}
	}
}

func (c *Client) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	select {
	case <-c.closed:
		c.mu.Unlock()
		return nil, fmt.Errorf("%w: closed", ErrConnect)
	default:
	}
	c.nextID++
	id := c.nextID
	ch := make(chan rpcResponse, 1)
	c.pending[fmt.Sprintf("%d", id)] = ch
	req := rpcRequest{ID: id, Method: method, Params: raw}
	if err := c.conn.WriteJSON(req); err != nil {
		delete(c.pending, fmt.Sprintf("%d", id))
		c.mu.Unlock()
		return nil, fmt.Errorf("%w: write: %v", ErrProtocol, err)
	}
	c.mu.Unlock()

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case resp := <-ch:
		if resp.Error != nil {
			return nil, &rpcCallError{Method: method, Code: resp.Error.Code, Message: resp.Error.Message}
		}
		return resp.Result, nil
	case <-c.closed:
		return nil, fmt.Errorf("%w: connection closed during %s", ErrConnect, method)
	}
}

// Rejected reports whether err is the server answering a call with an error:
// the call arrived and was refused, so nothing was done.
func Rejected(err error) bool {
	var refused *rpcCallError
	return errors.As(err, &refused)
}

type rpcCallError struct {
	Method  string
	Code    int
	Message string
}

func (e *rpcCallError) Error() string {
	return fmt.Sprintf("codex %s failed (code %d): %s", e.Method, e.Code, e.Message)
}

// LoadedThreadIDs lists thread ids currently loaded in the app server.
func (c *Client) LoadedThreadIDs(ctx context.Context) ([]string, error) {
	result, err := c.call(ctx, methodThreadLoadedList, map[string]any{})
	if err != nil {
		return nil, err
	}
	var payload struct {
		Data []string `json:"data"`
	}
	if err := json.Unmarshal(result, &payload); err != nil {
		return nil, fmt.Errorf("%w: thread/loaded/list: %v", ErrProtocol, err)
	}
	return payload.Data, nil
}

// ThreadInfo is the subset of a native Thread record needed for resolution.
type ThreadInfo struct {
	ID        string       `json:"id"`
	Cwd       string       `json:"cwd"`
	Status    ThreadStatus `json:"status"`
	ParentID  string       `json:"parentThreadId"`
	UpdatedAt int64        `json:"updatedAt"`
	Model     string       `json:"model"`
}

// ThreadStatus is a thread's state name. Older servers send it as a bare
// string, newer ones as an object carrying the name in "type".
type ThreadStatus string

func (s *ThreadStatus) UnmarshalJSON(raw []byte) error {
	var name string
	if err := json.Unmarshal(raw, &name); err == nil {
		*s = ThreadStatus(name)
		return nil
	}
	var object struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(raw, &object); err != nil {
		return err
	}
	*s = ThreadStatus(object.Type)
	return nil
}

// ListThreads returns native threads whose session cwd matches exactly.
func (c *Client) ListThreads(ctx context.Context, cwd string, limit int) ([]ThreadInfo, error) {
	if limit <= 0 {
		limit = 50
	}
	params := map[string]any{
		"cwd":   cwd,
		"limit": limit,
	}
	result, err := c.call(ctx, methodThreadList, params)
	if err != nil {
		return nil, err
	}
	var payload struct {
		Data []ThreadInfo `json:"data"`
	}
	if err := json.Unmarshal(result, &payload); err != nil {
		return nil, fmt.Errorf("%w: thread/list: %v", ErrProtocol, err)
	}
	return payload.Data, nil
}

// ResolveThread identifies the app server's primary native thread for a
// session cwd. Loaded threads of this app server are preferred; the store
// listing can lag the in-memory registration by a moment after a turn, so the
// listing is retried briefly. An empty cwd resolves the single loaded
// non-subagent thread when unambiguous.
func (c *Client) ResolveThread(ctx context.Context, cwd string) (string, error) {
	loaded, err := c.LoadedThreadIDs(ctx)
	if err != nil {
		return "", err
	}
	if len(loaded) == 0 {
		return "", fmt.Errorf("%w: no native thread loaded", ErrNoThread)
	}
	// A per-session app server loads exactly the pane's threads; a single
	// loaded thread IS the pane's primary thread — no listing round-trip and
	// no flush-retry delay (the monitor attach path depends on this being
	// fast).
	if len(loaded) == 1 {
		return loaded[0], nil
	}
	// Multiple loaded threads (e.g. an open side conversation): the thread
	// store can flush a moment after threads go live in memory; retry the
	// cwd-filtered listing briefly before falling back.
	deadline := time.Now().Add(c.resolveRetry)
	for {
		candidates, listErr := c.listLoadedThreads(ctx, cwd, loaded)
		if listErr == nil && len(candidates) > 0 {
			return pickPrimaryThread(candidates), nil
		}
		if !time.Now().Before(deadline) {
			break
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
	// Fallback: a per-session app server loads exactly the pane's threads;
	// a single loaded thread is the pane's primary thread.
	if len(loaded) == 1 {
		return loaded[0], nil
	}
	return "", fmt.Errorf("%w: %d loaded threads for cwd %s (thread listing unavailable)", ErrNoThread, len(loaded), cwd)
}

// listLoadedThreads returns the cwd-filtered store listing restricted to the
// currently loaded thread ids.
func (c *Client) listLoadedThreads(ctx context.Context, cwd string, loaded []string) ([]ThreadInfo, error) {
	listed, err := c.ListThreads(ctx, cwd, 50)
	if err != nil {
		return nil, err
	}
	byID := map[string]bool{}
	for _, id := range loaded {
		byID[id] = true
	}
	candidates := make([]ThreadInfo, 0, len(listed))
	for _, t := range listed {
		if byID[t.ID] {
			candidates = append(candidates, t)
		}
	}
	return candidates, nil
}

// pickPrimaryThread ranks candidates: main (non-subagent) threads before
// subagents, active before idle, most recently updated first.
func pickPrimaryThread(candidates []ThreadInfo) string {
	sort.SliceStable(candidates, func(i, j int) bool {
		ai, aj := threadRank(candidates[i]), threadRank(candidates[j])
		if ai != aj {
			return ai > aj
		}
		return candidates[i].UpdatedAt > candidates[j].UpdatedAt
	})
	for _, t := range candidates {
		if t.ParentID == "" && t.Status != "notLoaded" {
			return t.ID
		}
	}
	return candidates[0].ID
}

func threadRank(t ThreadInfo) int {
	switch strings.ToLower(string(t.Status)) {
	case "active":
		return 3
	case "idle":
		return 2
	default:
		return 1
	}
}

// ApplySettings mutates the live native thread model + reasoning effort via
// `thread/settings/update` and blocks until the `thread/settings/updated`
// notification acknowledges the exact applied settings. The returned revert
// closure re-applies previousSettings best-effort (idempotent; safe to call
// once).
//
// Effort semantics match Codex 0.147 exactly: the native wire value "none"
// (ReasoningEffort::None, shown as "default" in the TUI footer) is the
// supported representation of "model default effort" — it is what the TUI
// itself sends when the user picks the default. A nil effort therefore maps
// to `"effort": "none"` rather than omitting the field: omission leaves the
// thread's current effort unchanged, which would acknowledge a state Mewla's
// projection cannot hold.
//
// The applied-settings notification is delivered only to connections attached
// to the thread, so the client first attaches with the native `thread/resume`
// path (the same attach the TUI uses to reconnect to a running thread — it
// does not restart the thread or lose context).
func (c *Client) ApplySettings(ctx context.Context, threadID, model string, effort *string, previousSettings Settings, ackTimeout time.Duration) (revert func(ctx context.Context) error, err error) {
	if strings.TrimSpace(threadID) == "" {
		return nil, fmt.Errorf("%w: thread id required", ErrApply)
	}
	if strings.TrimSpace(model) == "" {
		return nil, fmt.Errorf("%w: model required", ErrApply)
	}
	if err := c.AttachThread(ctx, threadID); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrApply, err)
	}
	params := map[string]any{
		"threadId": threadID,
		"model":    model,
	}
	if effort != nil && strings.TrimSpace(*effort) != "" {
		params["effort"] = strings.TrimSpace(*effort)
	} else {
		// Mewla's "model default" is the native ReasoningEffort::None.
		params["effort"] = "none"
	}
	if _, err := c.call(ctx, methodThreadSettingsUpd, params); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrApply, err)
	}
	if err := c.waitSettingsAck(ctx, threadID, model, effort, ackTimeout); err != nil {
		return nil, err
	}
	revert = func(revertCtx context.Context) error {
		return c.applySettingsOnly(revertCtx, threadID, previousSettings.Model, effortPtrOrNil(previousSettings.Effort))
	}
	return revert, nil
}

func effortPtrOrNil(effort string) *string {
	effort = strings.TrimSpace(effort)
	if effort == "" {
		return nil
	}
	return &effort
}

// AttachThread subscribes this connection to the native thread using the
// `thread/resume` path (listener attach; no restart, no context loss). This is
// required to receive thread-scoped notifications such as
// thread/settings/updated.
func (c *Client) AttachThread(ctx context.Context, threadID string) error {
	if strings.TrimSpace(threadID) == "" {
		return fmt.Errorf("%w: thread id required", ErrApply)
	}
	if _, err := c.call(ctx, methodThreadResume, map[string]any{
		"threadId": threadID,
	}); err != nil {
		return fmt.Errorf("%w: attach: %v", ErrApply, err)
	}
	return nil
}

// ResumeThread attaches to the native thread and returns the authoritative
// current settings carried by the ThreadResumeResponse (model + effort).
func (c *Client) ResumeThread(ctx context.Context, threadID string) (NativeSettings, error) {
	if strings.TrimSpace(threadID) == "" {
		return NativeSettings{}, fmt.Errorf("%w: thread id required", ErrApply)
	}
	result, err := c.call(ctx, methodThreadResume, map[string]any{
		"threadId": threadID,
	})
	if err != nil {
		return NativeSettings{}, err
	}
	var payload struct {
		Model           string `json:"model"`
		ReasoningEffort string `json:"reasoningEffort"`
	}
	if err := json.Unmarshal(result, &payload); err != nil {
		return NativeSettings{}, fmt.Errorf("%w: thread/resume: %v", ErrProtocol, err)
	}
	return NativeSettings{
		ThreadID: threadID,
		Model:    strings.TrimSpace(payload.Model),
		Effort:   normalizeNativeEffort(payload.ReasoningEffort),
	}, nil
}

// UpdateSettings sends thread/settings/update without attaching or waiting
// for the acknowledgement: the way to set a thread that has not run a turn
// yet, which has no rollout for thread/resume to attach to (the
// acknowledgement goes only to attached connections). The thread's first
// turn then runs on it. A nil effort is the model's default.
func (c *Client) UpdateSettings(ctx context.Context, threadID, model string, effort *string) error {
	if strings.TrimSpace(threadID) == "" {
		return fmt.Errorf("%w: thread id required", ErrApply)
	}
	return c.applySettingsOnly(ctx, threadID, model, effort)
}

// ThreadNotStarted reports a thread/resume refusal for a thread that has not
// run a turn yet (Codex writes its rollout with the first one).
func ThreadNotStarted(err error) bool {
	return err != nil && strings.Contains(err.Error(), "no rollout found")
}

// applySettingsOnly sends thread/settings/update without waiting for the
// applied-settings acknowledgement (used by best-effort rollback). A nil
// effort maps to the native model-default value "none", exactly like
// ApplySettings.
func (c *Client) applySettingsOnly(ctx context.Context, threadID, model string, effort *string) error {
	params := map[string]any{
		"threadId": threadID,
		"model":    model,
	}
	if effort != nil && strings.TrimSpace(*effort) != "" {
		params["effort"] = strings.TrimSpace(*effort)
	} else {
		params["effort"] = "none"
	}
	if _, err := c.call(ctx, methodThreadSettingsUpd, params); err != nil {
		return fmt.Errorf("%w: %v", ErrApply, err)
	}
	return nil
}

// waitSettingsAck waits for the applied-settings notification matching the
// requested thread/model/effort. The native snapshot is the ack: the RPC
// response only means the update was queued.
func (c *Client) waitSettingsAck(ctx context.Context, threadID, model string, effort *string, timeout time.Duration) error {
	if timeout <= 0 {
		timeout = DefaultAckTimeout
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("%w: %v", ErrNoSettings, ctx.Err())
		case <-timer.C:
			return fmt.Errorf("%w: no thread/settings/updated ack within %s (thread %s model %s)", ErrNoSettings, timeout, threadID, model)
		case n, ok := <-c.notif:
			if !ok {
				return fmt.Errorf("%w: connection closed before ack", ErrNoSettings)
			}
			if n.Method != notifThreadSettingsUpd {
				continue
			}
			var payload struct {
				ThreadID string `json:"threadId"`
				Settings struct {
					Model         string `json:"model"`
					ModelProvider string `json:"modelProvider"`
					Effort        string `json:"effort"`
				} `json:"threadSettings"`
			}
			if err := json.Unmarshal(n.Params, &payload); err != nil {
				continue
			}
			if payload.ThreadID != threadID {
				continue
			}
			if strings.TrimSpace(payload.Settings.Model) != strings.TrimSpace(model) {
				continue
			}
			appliedEffort := strings.TrimSpace(payload.Settings.Effort)
			if effort != nil && strings.TrimSpace(*effort) != "" {
				if appliedEffort != strings.TrimSpace(*effort) {
					continue
				}
			} else if appliedEffort != "" && normalizeEffort(appliedEffort) != "none" {
				// Model-default request: the applied effort must be the native
				// "none" (or an absent/null effort).
				continue
			}
			return nil
		}
	}
}

// normalizeEffort trims and lowercases a native effort value.
func normalizeEffort(effort string) string {
	return strings.ToLower(strings.TrimSpace(effort))
}

// StartTurn submits a user message to a thread and returns the id of the turn
// it started. clientMessageID comes back on the message's userMessage item, so
// the caller can tell its own message from any other. notes are what Codex is
// told beside the message, by name, on Mewla's word and not as the person's:
// they take the place of the thread's earlier ones, an empty map clears them,
// and nil leaves them.
func (c *Client) StartTurn(ctx context.Context, threadID, clientMessageID, text string, notes map[string]string) (turnID string, err error) {
	params := map[string]any{
		"threadId": threadID,
		"input":    []map[string]any{{"type": "text", "text": text}},
	}
	if text == "" {
		// Notes alone: the thread gets no message.
		params["input"] = []map[string]any{}
	}
	if clientMessageID != "" {
		params["clientUserMessageId"] = clientMessageID
	}
	if notes != nil {
		entries := map[string]any{}
		for name, value := range notes {
			entries[name] = map[string]string{"kind": "application", "value": value}
		}
		params["additionalContext"] = entries
	}
	result, err := c.call(ctx, methodTurnStart, params)
	if err != nil {
		return "", err
	}
	var parsed struct {
		Turn struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	if err := json.Unmarshal(result, &parsed); err != nil || parsed.Turn.ID == "" {
		return "", fmt.Errorf("%w: turn/start returned no turn id", ErrProtocol)
	}
	return parsed.Turn.ID, nil
}

// InterruptTurn stops a running turn; the turn then completes as interrupted.
func (c *Client) InterruptTurn(ctx context.Context, threadID, turnID string) error {
	_, err := c.call(ctx, methodTurnInterrupt, map[string]any{"threadId": threadID, "turnId": turnID})
	return err
}

// BackgroundTerminal is one command the thread still runs after the tool call
// that started it returned (a unified-exec process). ItemID is the
// commandExecution item that started it.
type BackgroundTerminal struct {
	ItemID    string `json:"itemId"`
	ProcessID string `json:"processId"`
	Command   string `json:"command"`
}

// backgroundTerminalsPages bounds the pages one list reads.
const backgroundTerminalsPages = 50

// ListBackgroundTerminals returns every background terminal of the thread,
// reading all pages.
func (c *Client) ListBackgroundTerminals(ctx context.Context, threadID string) ([]BackgroundTerminal, error) {
	var out []BackgroundTerminal
	cursor := ""
	for page := 0; page < backgroundTerminalsPages; page++ {
		params := map[string]any{"threadId": threadID}
		if cursor != "" {
			params["cursor"] = cursor
		}
		result, err := c.call(ctx, methodBackgroundTerminalsList, params)
		if err != nil {
			return nil, err
		}
		var parsed struct {
			Data       []BackgroundTerminal `json:"data"`
			NextCursor *string              `json:"nextCursor"`
		}
		if err := json.Unmarshal(result, &parsed); err != nil {
			return nil, fmt.Errorf("%w: %s: %v", ErrProtocol, methodBackgroundTerminalsList, err)
		}
		out = append(out, parsed.Data...)
		if parsed.NextCursor == nil || *parsed.NextCursor == "" || *parsed.NextCursor == cursor {
			return out, nil
		}
		cursor = *parsed.NextCursor
	}
	return out, nil
}

// TerminateBackgroundTerminal ends one background terminal of the thread.
// terminated is the server's answer: false when it had no such process.
func (c *Client) TerminateBackgroundTerminal(ctx context.Context, threadID, processID string) (terminated bool, err error) {
	result, err := c.call(ctx, methodBackgroundTerminalsTerminate, map[string]any{"threadId": threadID, "processId": processID})
	if err != nil {
		return false, err
	}
	var parsed struct {
		Terminated bool `json:"terminated"`
	}
	if err := json.Unmarshal(result, &parsed); err != nil {
		return false, fmt.Errorf("%w: %s: %v", ErrProtocol, methodBackgroundTerminalsTerminate, err)
	}
	return parsed.Terminated, nil
}

// Attach subscribes this connection to the thread's messages and returns the
// thread as the server describes it (the ThreadResumeResponse's thread
// object) and the reasoning level it is set to. It fails before the thread's
// first turn has written its rollout.
func (c *Client) Attach(ctx context.Context, threadID string) (thread json.RawMessage, effort string, err error) {
	if strings.TrimSpace(threadID) == "" {
		return nil, "", fmt.Errorf("%w: thread id required", ErrNoThread)
	}
	result, err := c.call(ctx, methodThreadResume, map[string]any{"threadId": threadID})
	if err != nil {
		return nil, "", err
	}
	var parsed struct {
		Thread          json.RawMessage `json:"thread"`
		ReasoningEffort string          `json:"reasoningEffort"`
	}
	if err := json.Unmarshal(result, &parsed); err != nil || len(parsed.Thread) == 0 {
		return nil, "", fmt.Errorf("%w: thread/resume returned no thread", ErrProtocol)
	}
	return parsed.Thread, strings.TrimSpace(parsed.ReasoningEffort), nil
}

// ActiveThreads counts the loaded threads with a turn under way, one that
// waits on an approval or sleeps included: a server that restarts ends them.
func (c *Client) ActiveThreads(ctx context.Context) (int, error) {
	ids, err := c.LoadedThreadIDs(ctx)
	if err != nil {
		return 0, err
	}
	active := 0
	for _, id := range ids {
		raw, err := c.call(ctx, "thread/read", map[string]any{"threadId": id, "includeTurns": false})
		if err != nil {
			return 0, err
		}
		thread, err := parseThread(raw)
		if err != nil {
			return 0, err
		}
		if threadRank(ThreadInfo{Status: ThreadStatus(thread.State)}) == 3 {
			active++
		}
	}
	return active, nil
}
