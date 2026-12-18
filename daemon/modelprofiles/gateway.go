package modelprofiles

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/listenhandoff"
	"github.com/daoleno/mewla/daemon/modelprofiles/translate"
)

// DefaultGatewayListenAddr is the stable machine-level Codex gateway
// endpoint. The takeover projection bakes this address into ~/.codex/config.toml
// exactly once; every daemon restart must bind the same address (or repair the
// projection) before takeover can claim active.
const DefaultGatewayListenAddr = "127.0.0.1:3425"

const (
	GatewayProtocolResponses = RouteProtocolResponses
	GatewayProtocolAnthropic = RouteProtocolAnthropicMessages
	// GatewayProtocolCodexTools covers the standalone endpoints behind Codex's
	// built-in image_gen and web.run tools. Their bodies name a tool model
	// (gpt-image-2) or none, so they go to the selected Codex connection
	// instead of being resolved by model.
	GatewayProtocolCodexTools = "codex_tools"
)

// MaxGatewayRequestBodyBytes is the loopback DoS ceiling for Codex request
// bodies. The gateway streams bytes through and does not parse JSON, so this
// is not a rewrite-buffer budget. Brain sessions with screenshot tool results
// routinely exceed the router's 8MiB cap.
const MaxGatewayRequestBodyBytes = 128 << 20

// GatewayProviderName is the Codex model_provider identity projected into the
// CLI's native config by takeover. It is also the provider table key.
const GatewayProviderName = "mewla-gateway"

// GatewayUpstream is the atomic upstream connection state of the machine-level
// gateway. It is derived from one Mewla Provider connection (profile) and never
// carries secrets.
type GatewayUpstream struct {
	ProfileID string
	// Name is the connection's name, for errors the person reads.
	Name string
	// ProviderID is the preset the connection came from; it selects the
	// request adapter its upstream needs (upstreamAdapters).
	ProviderID    string
	BaseURL       string
	Protocol      string
	AuthMode      string
	CredentialEnv string
	CredentialRef string
	// ImageModel replaces the model of Codex image_gen requests; empty
	// forwards them unchanged.
	ImageModel string
}

// GatewayRequestResolver selects a ready Provider from the request model id.
// It returns only secret-free connection state; Gateway resolves credentials
// privately at dispatch time.
type GatewayRequestResolver func(protocol, modelID string) (GatewayUpstream, error)

// Gateway is Mewla's stable loopback Codex endpoint. It proxies requests to the
// currently selected upstream connection, preserving the request bytes and
// client model exactly. Provider switching swaps the upstream atomically; the
// next request from every routed Codex process uses the new connection without
// CLI restart, Session kill/resume, or model substitution.
type Gateway struct {
	mu        sync.RWMutex
	upstream  GatewayUpstream
	creds     CredentialStore
	lookup    func(string) (string, bool)
	client    *http.Client
	maxBody   int64
	addr      string
	ln        net.Listener
	server    *http.Server
	statePath string
	ws        *wsConnRegistry
	resolve   GatewayRequestResolver
	// failover moves a model request from a failing connection to its
	// fallback (shared with the Session router).
	failover       *failover
	usage          *usageLog
	claudeStandIn  func(profileID, model string) (string, bool)
	listenFallback bool
	// requests counts HTTP model requests being answered now (a websocket
	// stays open across turns, so it is not one).
	requests atomic.Int64
	// token is the machine's gateway token (gateway_token.go). A gateway
	// without one answers nothing.
	token atomic.Pointer[GatewayToken]
	// refusals rate-limits the log line for refused requests.
	refusals refusalLog
}

// WithGatewayToken sets the token the gateway requires.
func WithGatewayToken(token GatewayToken) GatewayOption {
	return func(g *Gateway) { g.SetToken(token) }
}

// SetToken replaces the token the gateway requires (a rotation takes effect
// for the next request).
func (g *Gateway) SetToken(token GatewayToken) {
	if g == nil {
		return
	}
	copied := token
	g.token.Store(&copied)
}

// Token is the token the gateway requires (zero when none is loaded).
func (g *Gateway) Token() GatewayToken {
	if g == nil {
		return GatewayToken{}
	}
	if token := g.token.Load(); token != nil {
		return *token
	}
	return GatewayToken{}
}

// GatewayOption configures Gateway construction (tests).
type GatewayOption func(*Gateway)

// WithGatewayClient overrides the upstream HTTP client (tests).
func WithGatewayClient(client *http.Client) GatewayOption {
	return func(g *Gateway) {
		if client != nil {
			g.client = client
		}
	}
}

// WithGatewayMaxBody overrides the streamed request-body safety ceiling (tests).
func WithGatewayMaxBody(n int64) GatewayOption {
	return func(g *Gateway) {
		if n > 0 {
			g.maxBody = n
		}
	}
}

func WithGatewayRequestResolver(resolve GatewayRequestResolver) GatewayOption {
	return func(g *Gateway) { g.resolve = resolve }
}

// WithGatewayClaudeStandIn sets how a Claude id the chosen Claude connection
// does not offer is replaced (see claudeStandIn).
// WithGatewayFailover moves model requests from a failing connection to its
// fallback (see failover).
func WithGatewayFailover(f *failover) GatewayOption {
	return func(g *Gateway) { g.failover = f }
}

// WithGatewayUsage keeps each model request's tokens and failures.
func WithGatewayUsage(l *usageLog) GatewayOption {
	return func(g *Gateway) { g.usage = l }
}

func WithGatewayClaudeStandIn(standIn func(profileID, model string) (string, bool)) GatewayOption {
	return func(g *Gateway) { g.claudeStandIn = standIn }
}

func WithGatewayListenFallback(enabled bool) GatewayOption {
	return func(g *Gateway) { g.listenFallback = enabled }
}

// NewGateway constructs the machine-level Codex gateway. addr is the stable
// loopback listen address (DefaultGatewayListenAddr in production).
func NewGateway(addr string, creds CredentialStore, opts ...GatewayOption) *Gateway {
	g := &Gateway{
		creds:          creds,
		client:         NewSafeHTTPClient(5 * time.Minute),
		maxBody:        MaxGatewayRequestBodyBytes,
		addr:           strings.TrimSpace(addr),
		statePath:      "",
		ws:             newWSConnRegistry(),
		listenFallback: true,
	}
	for _, opt := range opts {
		opt(g)
	}
	return g
}

// SetGatewayStatePath binds the durable gateway state file (listen address and
// upstream profile id) so restart restores the same endpoint.
func (g *Gateway) SetGatewayStatePath(path string) {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.statePath = strings.TrimSpace(path)
}

// Addr returns the configured listen address.
func (g *Gateway) Addr() string {
	if g == nil {
		return ""
	}
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.addr
}

// Listen binds the stable loopback address and serves the gateway. It fails
// closed when the address is taken (another daemon, or a stale takeover).
func (g *Gateway) Listen() error {
	if g == nil {
		return fmt.Errorf("%w: gateway not configured", ErrInvalid)
	}
	g.mu.Lock()
	if g.ln != nil {
		g.mu.Unlock()
		return nil
	}
	if g.addr == "" {
		g.mu.Unlock()
		return fmt.Errorf("%w: gateway listen address is required", ErrInvalid)
	}
	if err := validateGatewayListenAddr(g.addr); err != nil {
		g.mu.Unlock()
		return err
	}
	ln, err := listenhandoff.Listen("tcp", g.addr)
	if err != nil && g.listenFallback && isDefaultGatewayAddress(g.addr) {
		for port := 3426; port <= 3445 && err != nil; port++ {
			candidate := fmt.Sprintf("127.0.0.1:%d", port)
			ln, err = net.Listen("tcp", candidate)
			if err == nil {
				g.addr = candidate
			}
		}
	}
	if err != nil {
		g.mu.Unlock()
		return fmt.Errorf("%w: gateway listen %s: %v", ErrInvalid, g.addr, err)
	}
	// A restarted Gateway gets a fresh registry while handlers from this
	// listener retain this generation and cannot enroll in the replacement.
	registry := newWSConnRegistry()
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		g.serveHTTP(w, req, registry)
	}), ConnContext: gatewayConnContext}
	g.ln = ln
	g.server = server
	g.ws = registry
	statePath := g.statePath
	go func() {
		_ = server.Serve(ln)
	}()
	g.mu.Unlock()
	// Persist the actual address immediately. This is required when the
	// default port falls back so takeover repair never projects a stale port.
	if statePath != "" {
		_ = g.persistState()
	}
	return nil
}

// ActualAddr returns the bound listener address (useful when listening on :0
// in tests). Empty when not listening.
func (g *Gateway) ActualAddr() string {
	if g == nil {
		return ""
	}
	g.mu.RLock()
	defer g.mu.RUnlock()
	if g.ln == nil {
		return ""
	}
	return g.ln.Addr().String()
}

// Close stops the gateway listener.
func (g *Gateway) Close() error {
	if g == nil {
		return nil
	}
	g.mu.Lock()
	ln := g.ln
	server := g.server
	registry := g.ws
	g.ln = nil
	g.server = nil
	g.mu.Unlock()
	if server != nil {
		_ = server.Close()
	}
	if ln != nil {
		_ = ln.Close()
	}
	if registry != nil {
		registry.closeAll(websocketCloseGoingAway, "gateway shutting down")
	}
	return nil
}

// InFlight is the number of model replies the gateway is passing: HTTP
// requests to their last byte, and responses in progress on its WebSockets.
func (g *Gateway) InFlight() int {
	if g == nil {
		return 0
	}
	g.mu.RLock()
	registry := g.ws
	g.mu.RUnlock()
	return int(g.requests.Load()) + registry.activeTurns()
}

// Drain is the gateway's part of Owner.Drain.
func (g *Gateway) Drain(ctx context.Context) DrainResult {
	if g == nil {
		return DrainResult{}
	}
	g.mu.RLock()
	ln, server, registry := g.ln, g.server, g.ws
	g.mu.RUnlock()
	if ln == nil {
		return DrainResult{}
	}
	return drainListener(ctx, ln, server, registry, func() int { return int(g.requests.Load()) })
}

// Listening reports whether the gateway listener is bound.
func (g *Gateway) Listening() bool {
	if g == nil {
		return false
	}
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.ln != nil
}

// SetUpstream atomically swaps the gateway's upstream connection. The next
// request uses the new connection; the running Codex processes are untouched.
func (g *Gateway) SetUpstream(upstream GatewayUpstream) {
	if g == nil {
		return
	}
	upstream = normalizeGatewayUpstream(upstream)
	g.mu.Lock()
	g.upstream = upstream
	g.mu.Unlock()
	_ = g.persistState()
}

// ClearUpstream removes the upstream; routed requests fail honestly until a
// Provider is selected.
func (g *Gateway) ClearUpstream() {
	if g == nil {
		return
	}
	g.mu.Lock()
	g.upstream = GatewayUpstream{}
	g.mu.Unlock()
	_ = g.persistState()
}

// Upstream returns the current upstream connection.
func (g *Gateway) Upstream() (GatewayUpstream, bool) {
	if g == nil {
		return GatewayUpstream{}, false
	}
	g.mu.RLock()
	defer g.mu.RUnlock()
	up := g.upstream
	return up, up.ProfileID != "" && up.BaseURL != ""
}

func normalizeGatewayUpstream(up GatewayUpstream) GatewayUpstream {
	up.ProfileID = normalizeSpace(up.ProfileID)
	up.BaseURL = normalizeSpace(up.BaseURL)
	up.Protocol = normalizeID(up.Protocol)
	up.AuthMode = normalizeID(up.AuthMode)
	up.CredentialEnv = normalizeSpace(up.CredentialEnv)
	up.CredentialRef = normalizeSpace(up.CredentialRef)
	up.ImageModel = normalizeSpace(up.ImageModel)
	return up
}

// GatewayUpstreamFromProfile derives the gateway upstream connection from a
// Mewla Provider profile. Secret-free.
func GatewayUpstreamFromProfile(profile Profile) GatewayUpstream {
	profile = normalizeProfile(profile)
	ref := normalizeSpace(profile.CredentialRef)
	if ref == "" {
		ref = CredentialRefFor(profile.ID)
	}
	return GatewayUpstream{
		ProfileID:     normalizeSpace(profile.ID),
		Name:          normalizeSpace(profile.Name),
		ProviderID:    normalizeID(profile.ProviderID),
		BaseURL:       normalizeSpace(profile.BaseURL),
		Protocol:      normalizeID(profile.Protocol),
		AuthMode:      normalizeID(profile.AuthMode),
		CredentialEnv: normalizeSpace(profile.CredentialEnv),
		CredentialRef: ref,
		ImageModel:    normalizeSpace(profile.ImageModel),
	}
}

// ServeHTTP implements the loopback gateway handler. Every /v1/* request is
// proxied to the selected upstream with the request body preserved exactly
// (model, effort, and client payload stay byte-identical), except the model of
// Codex image_gen requests when the Codex connection sets image_model.
func (g *Gateway) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if g == nil {
		writeRouteError(w, http.StatusServiceUnavailable, ErrInvalid)
		return
	}
	g.mu.RLock()
	registry := g.ws
	g.mu.RUnlock()
	g.serveHTTP(w, req, registry)
}

func (g *Gateway) serveHTTP(w http.ResponseWriter, req *http.Request, registry *wsConnRegistry) {
	if g == nil {
		writeRouteError(w, http.StatusServiceUnavailable, ErrInvalid)
		return
	}
	if !isLoopbackRemoteAddr(req.RemoteAddr) {
		writeRouteError(w, http.StatusForbidden, ErrRouteAdmissionDenied)
		return
	}
	// A path the gateway does not serve is a 404 before the token check:
	// nothing is forwarded, and Claude Code's start-up probe (/api/hello,
	// sent without its custom headers) is not logged as a refusal.
	protocol, endpointOK := gatewayProtocolForPath(req.URL.Path)
	if !endpointOK {
		writeRouteError(w, http.StatusNotFound, ErrRoutePathMismatch)
		return
	}
	if !g.admit(w, req) {
		return
	}
	upstream, ok := g.Upstream()
	if !ok && g.resolve == nil {
		// Honest connection failure: never silently bypass to an old upstream.
		writeRouteError(w, http.StatusServiceUnavailable, fmt.Errorf("%w: gateway has no selected Provider", ErrNoProviderSelected))
		return
	}
	if !isWebSocketUpgrade(req) {
		g.requests.Add(1)
		defer g.requests.Add(-1)
	}
	// Codex Responses-over-WebSocket: transparently proxy the Upgrade to the
	// current Provider connection with credentials injected and every frame
	// forwarded byte-for-byte (never a local 501 → WS/HTTPS fallback warning).
	// The upstream must reach 101 before this side completes its handshake;
	// any upstream failure is an honest HTTP error.
	if isWebSocketUpgrade(req) {
		if protocol != GatewayProtocolResponses {
			writeRouteError(w, http.StatusNotImplemented, ErrRouteWebSocket)
			return
		}
		// A Provider that does not speak Responses is translated per
		// request over HTTP; 426 sends Codex there.
		if selected, ok := g.Upstream(); ok && apiOfProtocol(selected.Protocol) != translate.APIResponses {
			writeRouteError(w, http.StatusUpgradeRequired, ErrRouteWebSocket)
			return
		}
		resolve := func(turn bool) (wsProxyTarget, error) {
			selected, selectedOK := g.Upstream()
			if !selectedOK {
				return wsProxyTarget{}, ErrUpstreamInvalid
			}
			target, targetErr := gatewayUpstreamRequestURL(selected.BaseURL, req.URL)
			if targetErr != nil {
				return wsProxyTarget{}, ErrUpstreamInvalid
			}
			wsURL, wsErr := wsUpstreamURL(target)
			if wsErr != nil {
				return wsProxyTarget{}, ErrUpstreamInvalid
			}
			headers := buildWebSocketUpstreamHeaders(req.Header)
			if authErr := applyGatewayAuth(headers, selected, req.Header, g.lookup, g.creds); authErr != nil {
				return wsProxyTarget{}, ErrCredentialNotReady
			}
			proxied := wsProxyTarget{
				key: strings.Join([]string{selected.ProfileID, selected.BaseURL, selected.AuthMode, selected.CredentialEnv, selected.CredentialRef}, "\x00"),
				url: wsURL, headers: headers,
			}
			if turn && g.usage != nil {
				proxied.usage = newUsageTurn(g.usage, ClientCodex, selected.ProfileID)
			}
			return proxied, nil
		}
		proxyWebSocketToUpstream(req.Context(), w, req, resolve, registry)
		return
	}
	if req.Method != http.MethodPost {
		writeRouteError(w, http.StatusMethodNotAllowed, ErrRouteMethodMismatch)
		return
	}
	maxBody := g.maxBody
	if maxBody <= 0 {
		maxBody = MaxGatewayRequestBodyBytes
	}
	// Reject a declared oversize body before opening the upstream request.
	// Unknown-length (chunked) bodies are still capped while streaming.
	if req.ContentLength > maxBody {
		writeRouteError(w, http.StatusRequestEntityTooLarge, ErrRequestBodyTooLarge)
		return
	}

	var bodyBytes []byte
	var err error
	if req.Body != nil && req.ContentLength != 0 {
		bodyBytes, err = io.ReadAll(http.MaxBytesReader(w, req.Body, maxBody))
		if err != nil {
			writeRouteError(w, http.StatusRequestEntityTooLarge, ErrRequestBodyTooLarge)
			return
		}
	}
	agentModel := "" // as the agent asked, before any stand-in
	if g.resolve != nil && protocol == GatewayProtocolCodexTools {
		upstream, err = g.resolve(protocol, "")
		if err != nil {
			writeGatewayResolutionError(w, "", err)
			return
		}
	} else if g.resolve != nil && req.Method == http.MethodPost {
		// The model is read from the plain body; a compressed one still
		// goes on as it came.
		modelBody := bodyBytes
		if encoding := req.Header.Get("Content-Encoding"); encoding != "" {
			if plain, _, decodeErr := decodeBodyEncoding(encoding, bodyBytes, maxBody); decodeErr == nil {
				modelBody = plain
			}
		}
		modelID, parseErr := gatewayModelID(modelBody)
		if parseErr != nil {
			writeRouteError(w, http.StatusBadRequest, ErrRequestBodyMalformed)
			return
		}
		agentModel = modelID
		if normalized, ok := normalizeClaudeContextModel(modelID); ok && protocol == GatewayProtocolAnthropic {
			agentModel = normalized
		}
		upstream, err = g.resolve(protocol, modelID)
		if err != nil {
			writeGatewayResolutionError(w, modelID, err)
			return
		}
		// Claude Code marks its one-million context choice with a "[1m]"
		// model suffix that no Provider serves; drop it exactly as the
		// per-session router does. Every other byte passes through.
		if protocol == GatewayProtocolAnthropic {
			if normalized, ok := normalizeClaudeContextModel(modelID); ok {
				if bodyBytes, err = rewriteRequestModel(bodyBytes, normalized); err != nil {
					writeRouteError(w, http.StatusBadRequest, ErrRequestBodyMalformed)
					return
				}
				req.ContentLength = int64(len(bodyBytes))
			}
		}
	}
	if upstream.BaseURL == "" {
		writeRouteError(w, http.StatusServiceUnavailable, ErrUpstreamInvalid)
		return
	}
	sentModel := agentModel
	if protocol == GatewayProtocolAnthropic && g.claudeStandIn != nil && len(bodyBytes) > 0 {
		if model, err := gatewayModelID(bodyBytes); err == nil {
			if normalized, ok := normalizeClaudeContextModel(model); ok {
				model = normalized
			}
			if standIn, ok := g.claudeStandIn(upstream.ProfileID, model); ok {
				sentModel = standIn
				logger.Debug("model stands in for one the connection does not offer", "stand_in", standIn, "model", model, "connection", upstream.Name)
				if bodyBytes, err = rewriteRequestModel(bodyBytes, standIn); err != nil {
					writeRouteError(w, http.StatusBadRequest, ErrRequestBodyMalformed)
					return
				}
				req.ContentLength = int64(len(bodyBytes))
			}
		}
	}
	if protocol == GatewayProtocolAnthropic && len(bodyBytes) > 0 && req.Header.Get("Content-Encoding") == "" {
		if dropped := dropClaudeBillingLine(bodyBytes); len(dropped) != len(bodyBytes) {
			bodyBytes = dropped
			req.ContentLength = int64(len(bodyBytes))
		}
	}
	clientAPI := map[string]string{GatewayProtocolAnthropic: translate.APIAnthropic, GatewayProtocolResponses: translate.APIResponses}[protocol]
	var usage *usageRecorder
	if g.usage != nil && clientAPI != "" && !strings.HasSuffix(req.URL.Path, "/count_tokens") {
		usage = newUsageRecorder(w, g.usage, usageAgent(clientAPI == translate.APIAnthropic), upstream.ProfileID)
		usage.asked = sentModel
		w = usage
		defer usage.finish()
	}
	// A model request may go to the connection's fallback: straight away
	// while the connection rests, or when it fails before the agent heard
	// anything.
	moveable := g.failover != nil && clientAPI != "" && req.Method == http.MethodPost && len(bodyBytes) > 0 && !strings.HasSuffix(req.URL.Path, "/count_tokens")
	via := forwardVia{client: g.client, creds: g.creds, lookup: g.lookup}
	moved := func() (failoverRequest, bool) {
		plain, _, err := decodeBodyEncoding(req.Header.Get("Content-Encoding"), bodyBytes, maxBody)
		if err != nil {
			// Already opened on the way (the history strip or an adapter).
			if trimmed := bytes.TrimSpace(bodyBytes); len(trimmed) == 0 || trimmed[0] != '{' {
				return failoverRequest{}, false
			}
			plain = bodyBytes
		}
		return failoverRequest{from: upstream, clientAPI: clientAPI, apiPath: req.URL.Path, body: plain, model: agentModel, inbound: req.Header}, true
	}
	failure := func(status int, header http.Header, raw []byte, err error) bool {
		if !moveable {
			return false
		}
		r, ok := moved()
		return ok && g.failover.fromFailure(req.Context(), w, via, r, status, header, raw, err)
	}
	if moveable && g.failover.resting(upstream.ProfileID) {
		if r, ok := moved(); ok && g.failover.send(req.Context(), w, via, r) {
			return
		}
	}
	// A Provider that speaks another API than the agent: the request is
	// translated and the reply comes back in the agent's API.
	if upstreamAPI := apiOfProtocol(upstream.Protocol); clientAPI != "" && clientAPI != upstreamAPI && translate.Supported(clientAPI, upstreamAPI) {
		plain, _, decodeErr := decodeBodyEncoding(req.Header.Get("Content-Encoding"), bodyBytes, maxBody)
		if decodeErr != nil {
			writeRouteError(w, http.StatusBadRequest, ErrRequestBodyMalformed)
			return
		}
		if strings.HasSuffix(req.URL.Path, "/count_tokens") {
			writeEstimatedTokenCount(w, plain)
			return
		}
		inbound := req.Header
		translatedForward{
			client: g.client, clientAPI: clientAPI, upstreamAPI: upstreamAPI,
			baseURL: upstream.BaseURL, provider: upstream.Name, inbound: inbound, body: plain,
			applyAuth: func(h http.Header) error { return applyGatewayAuth(h, upstream, inbound, g.lookup, g.creds) },
			answered: func(status int) {
				if moveable && status >= 200 && status < 300 {
					g.failover.rests.ok(upstream.ProfileID)
				}
			},
			failover: failure,
		}.serve(req.Context(), w)
		return
	}
	// The request adapter the Provider's upstream needs runs here as it does
	// on Session routes (DeepSeek's Responses endpoint takes a subset of what
	// Codex sends): a Codex started in a plain terminal gets the same fit.
	decodedEncoding := false
	if adapt := upstreamAdapters[upstream.ProviderID].Responses; protocol == GatewayProtocolResponses && adapt != nil && len(bodyBytes) > 0 {
		plain, decoded, decodeErr := decodeBodyEncoding(req.Header.Get("Content-Encoding"), bodyBytes, maxBody)
		if decodeErr != nil {
			writeRouteError(w, http.StatusBadRequest, ErrRequestBodyMalformed)
			return
		}
		adapted, adaptErr := adapt(plain)
		if adaptErr != nil {
			if errors.Is(adaptErr, ErrResponsesFeatureUnsupported) {
				writeRouteError(w, http.StatusBadRequest, forProvider(adaptErr, upstream.Name, ""))
				return
			}
			writeRouteError(w, http.StatusBadRequest, ErrRequestBodyMalformed)
			return
		}
		bodyBytes, decodedEncoding = adapted, decoded
		req.ContentLength = int64(len(bodyBytes))
	}
	// An upstream that speaks the agent's own API must not see what a
	// translated Provider left in the agent's history (Codex Sessions come
	// this way too while the takeover is on).
	if api := clientAPI; api != "" && api == apiOfProtocol(upstream.Protocol) && len(bodyBytes) > 0 {
		encoding := req.Header.Get("Content-Encoding")
		if decodedEncoding {
			encoding = ""
		}
		if plain, decoded, decodeErr := decodeBodyEncoding(encoding, bodyBytes, maxBody); decodeErr == nil {
			// Compressed bytes go on as they came unless something was
			// left out; then the plain body goes, without the encoding.
			if cleaned := translate.NativeHistory(api, plain); len(cleaned) != len(plain) {
				bodyBytes, decodedEncoding = cleaned, decodedEncoding || decoded
				req.ContentLength = int64(len(bodyBytes))
			}
		}
	}
	target, err := gatewayUpstreamRequestURL(upstream.BaseURL, req.URL)
	if err != nil {
		writeRouteError(w, http.StatusBadGateway, ErrUpstreamInvalid)
		return
	}

	body := io.Reader(http.NoBody)
	if bodyBytes != nil {
		body = bytes.NewReader(bodyBytes)
	}
	// A connection's image_model replaces the model Codex's image_gen names
	// (always gpt-image-2). The splice reads around the buffered body, and
	// tool endpoints are never retried, so the body is not copied again.
	if protocol == GatewayProtocolCodexTools && isCodexImageModelPath(req.URL.Path) {
		contentType := req.Header.Get("Content-Type")
		if upstream.ImageModel == "" {
			logger.Debug("codex image model unchanged", "path", req.URL.Path, "content_type", contentType)
		} else {
			splice, spliceErr := imageModelSplice(bodyBytes, req.Header, upstream.ImageModel)
			if spliceErr != nil {
				logger.Warn("codex image model rewrite failed", "path", req.URL.Path, "content_type", contentType, applog.Err(spliceErr))
				writeRouteError(w, http.StatusBadRequest, ErrRequestBodyMalformed)
				return
			}
			logger.Debug("codex image model replaced", "path", req.URL.Path, "content_type", contentType, "from", firstNonEmpty(splice.from, "(none)"), "to", upstream.ImageModel)
			body = splice.reader(bodyBytes)
			req.ContentLength = splice.length(bodyBytes)
		}
	}
	upReq, err := http.NewRequestWithContext(req.Context(), req.Method, target, body)
	if err != nil {
		writeRouteError(w, http.StatusBadGateway, ErrUpstreamInvalid)
		return
	}
	copyInboundHeaders(upReq.Header, req.Header)
	if decodedEncoding {
		upReq.Header.Del("Content-Encoding")
	}
	if usage != nil {
		// The reply is read for its usage: the transport takes and undoes
		// the compression itself.
		upReq.Header.Del("Accept-Encoding")
	}
	if err := applyGatewayAuth(upReq.Header, upstream, req.Header, g.lookup, g.creds); err != nil {
		writeRouteError(w, http.StatusBadGateway, forProvider(ErrCredentialNotReady, upstream.Name, ""))
		return
	}
	if req.ContentLength >= 0 {
		upReq.ContentLength = req.ContentLength
		if req.ContentLength > 0 {
			upReq.Header.Set("Content-Length", fmt.Sprintf("%d", req.ContentLength))
		}
	}
	// Body bytes and Content-Encoding are forwarded as-is. The rewriting
	// router decodes at the edge; the gateway must not.

	// Image generation is billed per call: a 5xx may still have produced an
	// image upstream, so tool endpoints are never replayed.
	resp, err := sendUpstream(g.client, upReq, bodyBytes, protocol != GatewayProtocolCodexTools)
	if err != nil {
		if failure(0, nil, nil, err) {
			return
		}
		status, typed := classifyUpstreamDoError(err)
		writeRouteError(w, status, forProvider(typed, upstream.Name, upstreamReachReason(err)))
		return
	}
	defer resp.Body.Close()
	if moveable && resp.StatusCode >= 400 {
		if failure(resp.StatusCode, resp.Header, peekFailure(resp), nil) {
			return
		}
	} else if moveable && resp.StatusCode < 300 {
		g.failover.rests.ok(upstream.ProfileID)
	}
	copySafeResponseHeaders(w.Header(), resp.Header)
	w.WriteHeader(resp.StatusCode)
	if err := streamCopyFlush(w, resp.Body); err != nil {
		return
	}
}

func isDefaultGatewayAddress(addr string) bool {
	return strings.TrimSpace(addr) == DefaultGatewayListenAddr
}

func validateGatewayListenAddr(addr string) error {
	host, portText, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return fmt.Errorf("%w: gateway listen address %q: %v", ErrInvalid, addr, err)
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	if ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("%w: gateway must bind loopback address", ErrInvalid)
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 0 || port > 65535 {
		return fmt.Errorf("%w: gateway listen port %q is invalid", ErrInvalid, portText)
	}
	return nil
}

func gatewayProtocolForPath(path string) (string, bool) {
	switch path {
	case "/v1/responses":
		return GatewayProtocolResponses, true
	case "/v1/messages", "/v1/messages/count_tokens":
		return GatewayProtocolAnthropic, true
	case "/v1/images/generations", "/v1/images/edits", "/v1/alpha/search":
		return GatewayProtocolCodexTools, true
	default:
		return "", false
	}
}

func gatewayModelID(body []byte) (string, error) {
	if len(body) == 0 {
		return "", fmt.Errorf("model is required")
	}
	var payload struct {
		Model string `json:"model"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return "", err
	}
	model := strings.TrimSpace(payload.Model)
	if model == "" || len(model) > MaxModelIDLength {
		return "", fmt.Errorf("model is required")
	}
	return model, nil
}

func writeGatewayResolutionError(w http.ResponseWriter, modelID string, err error) {
	switch {
	case errors.Is(err, ErrCredentialNotReady):
		writeRouteError(w, http.StatusBadGateway, err)
	case errors.Is(err, ErrNotFound):
		// No Codex connection offers the model: name it, as the Session
		// router does.
		writeModelRefusal(w, modelID, "", false)
	case errors.Is(err, ErrConflict):
		writeRouteError(w, http.StatusBadRequest, err)
	case errors.Is(err, ErrModelUnsupported):
		writeRouteError(w, http.StatusNotFound, err)
	default:
		writeRouteError(w, http.StatusBadRequest, err)
	}
}

// applyGatewayAuth injects the upstream credential per AuthMode. It mirrors the
// router's auth semantics; env values and stored secrets never leave the
// request header mutation.
func applyGatewayAuth(dst http.Header, upstream GatewayUpstream, inbound http.Header, lookup func(string) (string, bool), store CredentialStore) error {
	mode := normalizeID(upstream.AuthMode)
	if mode == "" {
		mode = AuthModeNone
	}
	switch mode {
	case AuthModeNone:
		return nil
	case AuthModeBearerEnv:
		token, err := resolveProviderSecret(upstream.CredentialRef, upstream.CredentialEnv, store, lookup)
		if err != nil {
			return err
		}
		dst.Set("Authorization", "Bearer "+token)
		return nil
	case AuthModeXAPIKeyEnv:
		token, err := resolveProviderSecret(upstream.CredentialRef, upstream.CredentialEnv, store, lookup)
		if err != nil {
			return err
		}
		dst.Set("X-Api-Key", token)
		return nil
	case AuthModeNativePassthrough:
		// Codex is projected with requires_openai_auth = false, so passthrough
		// relies on the client sending its own native auth headers. When they
		// are absent the upstream rejects honestly.
		if value := inbound.Get("Authorization"); value != "" {
			dst.Set("Authorization", value)
		}
		if value := inbound.Get("X-Api-Key"); value != "" {
			dst.Set("X-Api-Key", value)
		}
		if value := inbound.Get("Api-Key"); value != "" {
			dst.Set("Api-Key", value)
		}
		return nil
	default:
		return fmt.Errorf("%w: unknown auth_mode", ErrInvalid)
	}
}

// gatewayUpstreamRequestURL joins the Provider base URL with the inbound
// /v1/... path + query, mirroring UpstreamRequestURL semantics so a base that
// already ends in /v1 is not duplicated (Profile bases routinely carry /v1).
func gatewayUpstreamRequestURL(base string, reqURL *url.URL) (string, error) {
	if !strings.HasPrefix(reqURL.Path, "/v1/") {
		target, err := url.Parse(normalizeSpace(base))
		if err != nil || target.Scheme == "" || target.Host == "" {
			return "", ErrUpstreamInvalid
		}
		target.Path = strings.TrimRight(target.Path, "/") + reqURL.Path
		target.RawQuery = reqURL.RawQuery
		target.Fragment = ""
		return target.String(), nil
	}
	target, err := UpstreamRequestURL(normalizeSpace(base), reqURL.Path)
	if err != nil {
		return "", err
	}
	return withRawQuery(target, reqURL.RawQuery)
}

// gatewayStateDocument is the durable gateway state: the stable listen address
// and the selected upstream profile id (never secrets, never the upstream URL —
// restart resolves the profile from the Provider catalog).
type gatewayStateDocument struct {
	ListenAddr        string `json:"listen_addr"`
	UpstreamProfileID string `json:"upstream_profile_id,omitempty"`
}

func (g *Gateway) persistState() error {
	if g == nil {
		return nil
	}
	g.mu.RLock()
	path := g.statePath
	upstream := g.upstream
	addr := g.addr
	g.mu.RUnlock()
	if path == "" {
		return nil
	}
	doc := gatewayStateDocument{ListenAddr: addr, UpstreamProfileID: upstream.ProfileID}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomicFile(path, raw, 0o600)
}

// LoadGatewayState reads the durable gateway state.
func LoadGatewayState(path string) (listenAddr, upstreamProfileID string, err error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", "", nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", "", nil
		}
		return "", "", err
	}
	var doc gatewayStateDocument
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&doc); err != nil {
		return "", "", fmt.Errorf("%w: gateway state: %v", ErrRouteSnapshotInvalid, err)
	}
	return strings.TrimSpace(doc.ListenAddr), strings.TrimSpace(doc.UpstreamProfileID), nil
}
