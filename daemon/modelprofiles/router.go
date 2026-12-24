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
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/daoleno/mewla/daemon/codexctl"
	"github.com/daoleno/mewla/daemon/logonce"
	"github.com/daoleno/mewla/daemon/modelprofiles/translate"
)

// Router is the Mewla-owned same-protocol loopback routing runtime.
type Router struct {
	table   *RouteTable
	client  *http.Client
	lookup  func(string) (string, bool)
	creds   CredentialStore
	maxBody int64
	// models resolves a route's connection to its synced model catalog for the
	// local GET /v1/models surface. Nil means the surface is unavailable.
	models       func(profileID string) ([]ProviderModelEntry, error)
	modelCatalog func(profileID string) (RouteModelCatalog, error)
	modelRefresh func(profileID string) (RouteModelCatalog, error)
	// modelSwitch applies a model/effect identity carried with Codex's reserved
	// explicit model-switch contextual signal, or with an authoritative native
	// settings snapshot for fragment-less changes.
	modelSwitch func(routeID, modelID, effort string, effortPresent bool) error
	// switchLog reports a failed native-settings convergence once per distinct
	// failure; the request still proceeds on the authoritative binding.
	switchLog logonce.Log
	// nativeSettings returns the authoritative applied native thread settings
	// for a route (persistent app-server subscription snapshot). Nil disables
	// fragment-less native convergence.
	nativeSettings func(routeID string) (codexctl.NativeSettings, bool)
	// ws tracks hijacked Responses WebSocket connections so shutdown tears
	// them down deterministically.
	ws *wsConnRegistry
	// replyTap sees the Anthropic Messages replies (Brain Chat's live text).
	replyTap ReplyTap
	// thinking remembers which Anthropic thinking signatures each upstream
	// issued, so switched routes forward only thinking the new upstream can
	// verify.
	thinking *issuedThinkingLedger
	// failover moves a request from a failing connection to its fallback.
	failover *failover
	// usage keeps what each connection's model requests used.
	usage *usageLog
	// active counts HTTP model requests from arrival to their last byte.
	active atomic.Int64
}

// RouteModelCatalog describes the catalog available for request preflight.
// Entries from bundled/local fallbacks are useful for presentation but are not
// authoritative enough to reject an Agent's custom model.
type RouteModelCatalog struct {
	Entries  []ProviderModelEntry
	Reliable bool
	// Connection is the connection's display name, used only to word a
	// refusal; it is never a credential or URL.
	Connection string
	// VendorAlias is the vendor prefix of a catalog that names a vendor's own
	// models under it ("openai/" on the OpenRouter preset). It is set only for
	// a connection confirmed to be that preset, never guessed from a URL or a
	// model list.
	VendorAlias string
}

// RouterOption configures Router construction.
type RouterOption func(*Router)

// WithRouterLookup overrides credential resolution (tests).
func WithRouterLookup(lookup func(string) (string, bool)) RouterOption {
	return func(r *Router) {
		if lookup != nil {
			r.lookup = lookup
		}
	}
}

// WithRouterCredentials installs the Provider credential store for route auth.
func WithRouterCredentials(store CredentialStore) RouterOption {
	return func(r *Router) {
		r.creds = store
	}
}

// WithRouterMaxBody overrides the bounded request body size (tests).
func WithRouterMaxBody(n int64) RouterOption {
	return func(r *Router) {
		if n > 0 {
			r.maxBody = n
		}
	}
}

// WithRouterModelCatalog installs the resolver for the local GET /v1/models
// surface. It receives the route binding's connection id and must return the
// synced (discovery-cache) model entries for that connection.
func WithRouterModelCatalog(models func(profileID string) ([]ProviderModelEntry, error)) RouterOption {
	return func(r *Router) {
		r.models = models
	}
}

// WithRouterModelRefresh installs the one-shot live rediscovery the preflight
// runs when a reliable catalog does not list the requested model. The
// returned catalog is the post-refresh view; a non-nil error means the
// upstream list could not be fetched and the catalog is last-known-good.
func WithRouterModelRefresh(refresh func(profileID string) (RouteModelCatalog, error)) RouterOption {
	return func(r *Router) { r.modelRefresh = refresh }
}

// WithRouterReliableModelCatalog installs the request-preflight catalog
// resolver. Reliable catalogs come from live/LKG discovery or explicit
// exposed policy; unreliable fallback rows remain display-only.
func WithRouterReliableModelCatalog(models func(profileID string) (RouteModelCatalog, error)) RouterOption {
	return func(r *Router) { r.modelCatalog = models }
}

// WithRouterModelSwitch installs the explicit Terminal /model mutation path.
func WithRouterModelSwitch(apply func(routeID, modelID, effort string, effortPresent bool) error) RouterOption {
	return func(r *Router) {
		r.modelSwitch = apply
	}
}

// WithRouterNativeSettings installs the authoritative native thread-settings
// source (the live-control app-server subscription snapshot). With it, a
// fragment-less request whose model/effort differs from the binding is
// checked against the native thread before deciding converge vs normalize.
// WithRouterFailover moves model requests from a failing connection to its
// fallback (see failover).
func WithRouterFailover(f *failover) RouterOption {
	return func(r *Router) { r.failover = f }
}

// WithRouterUsage keeps each model request's tokens and failures.
func WithRouterUsage(l *usageLog) RouterOption {
	return func(r *Router) { r.usage = l }
}

func WithRouterNativeSettings(lookup func(routeID string) (codexctl.NativeSettings, bool)) RouterOption {
	return func(r *Router) {
		r.nativeSettings = lookup
	}
}

// NewRouter constructs a loopback routing runtime over table.
func NewRouter(table *RouteTable, opts ...RouterOption) *Router {
	r := &Router{
		table:    table,
		client:   NewSafeHTTPClient(5 * time.Minute),
		maxBody:  MaxRouteRequestBodyBytes,
		ws:       newWSConnRegistry(),
		thinking: newIssuedThinkingLedger(),
	}
	for _, opt := range opts {
		opt(r)
	}
	return r
}

// InFlight is how many model replies the Router is passing now: HTTP
// requests from arrival to their last byte, and responses in progress on its
// WebSocket connections.
func (r *Router) InFlight() int {
	if r == nil {
		return 0
	}
	return int(r.active.Load()) + r.ws.activeTurns()
}

// CloseWebSocketConnections drops every hijacked Responses WebSocket
// connection. Called by Owner.Close after the HTTP server shutdown so no
// long-lived socket survives the daemon process teardown; hijacked
// connections are not covered by http.Server.Shutdown.
func (r *Router) CloseWebSocketConnections() {
	if r == nil || r.ws == nil {
		return
	}
	r.ws.closeAll(websocketCloseGoingAway, "mewla daemon shutting down")
}

func (r *Router) credentialLookup() func(string) (string, bool) {
	if r != nil && r.lookup != nil {
		return r.lookup
	}
	if r != nil && r.table != nil {
		return r.table.credentialLookup
	}
	return lookupEnv
}

// Handler returns the HTTP handler for loopback admission.
func (r *Router) Handler() http.Handler {
	return http.HandlerFunc(r.ServeHTTP)
}

// ServeHTTP implements http.Handler.
func (r *Router) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if r == nil || r.table == nil {
		writeRouteError(w, http.StatusServiceUnavailable, ErrRouteNotFound)
		return
	}
	if !isLoopbackRemoteAddr(req.RemoteAddr) {
		writeRouteError(w, http.StatusForbidden, ErrRouteAdmissionDenied)
		return
	}

	parsed, err := ParseRouteRequestPath(req.URL.Path)
	if err != nil {
		writeRouteError(w, http.StatusNotFound, ErrRoutePathMismatch)
		return
	}
	if isWebSocketUpgrade(req) {
		r.serveRouteWebSocket(w, req, parsed)
		return
	}
	// From here until the last byte of the reply: a restart drains it.
	r.active.Add(1)
	defer r.active.Add(-1)

	// GET /v1/models is the local catalog surface; every other admitted
	// endpoint is a POST request path.
	if parsed.Endpoint == EndpointModels {
		if req.Method != http.MethodGet {
			writeRouteError(w, http.StatusMethodNotAllowed, ErrRouteMethodMismatch)
			return
		}
	} else if req.Method != http.MethodPost {
		writeRouteError(w, http.StatusMethodNotAllowed, ErrRouteMethodMismatch)
		return
	}

	binding, flightToken, err := r.table.BeginRouteFlight(parsed.RouteID)
	if err != nil {
		writeRouteError(w, http.StatusNotFound, ErrRouteNotFound)
		return
	}
	completed := false
	defer func() {
		if !completed {
			_ = r.table.EndRouteFlight(parsed.RouteID, flightToken, false)
		}
	}()

	if !EndpointAllowedForProtocol(binding.RouteProtocol, parsed.Endpoint) {
		writeRouteError(w, http.StatusBadRequest, ErrRouteProtocolMismatch)
		return
	}

	// The local model catalog is served from the synced discovery cache of the
	// route's connection; nothing is forwarded upstream and no live discovery
	// is triggered. The flight lease is released by the deferred end (no
	// opaque-history marking: nothing upstream ran).
	if parsed.Endpoint == EndpointModels {
		r.serveLocalModels(w, binding)
		return
	}
	modelRequest := parsed.Endpoint == EndpointAnthropicMessages || parsed.Endpoint == EndpointResponses
	var usage *usageRecorder
	if r.usage != nil && modelRequest {
		usage = newUsageRecorder(w, r.usage, usageAgent(parsed.Endpoint == EndpointAnthropicMessages), binding.ProfileID)
		w = usage
		defer usage.finish()
	}

	inboundAuth := captureInboundAuth(req.Header)

	body, decodedEncoding, err := readBoundedBody(req, r.maxBody)
	if err != nil {
		if errors.Is(err, ErrRequestBodyTooLarge) {
			writeRouteError(w, http.StatusRequestEntityTooLarge, ErrRequestBodyTooLarge)
			return
		}
		writeRouteError(w, http.StatusBadRequest, ErrRequestBodyMalformed)
		return
	}
	if parsed.Endpoint == EndpointAnthropicMessages && r.replyTap != nil {
		if out := r.replyTap.OpenReply(binding.SessionID, req.Header, body); out != nil {
			// Under the usage recorder, which failover finds by its type.
			var under http.ResponseWriter = w
			if usage != nil {
				under = usage.ResponseWriter
			}
			tee := newReplyTee(under, req.Context(), out)
			if usage != nil {
				usage.ResponseWriter = tee
			} else {
				w = tee
			}
			defer tee.watch()()
		}
	}
	rewritten := body
	agentModel := "" // as the agent asked, before any stand-in
	side := false
	if len(body) > 0 && (parsed.Endpoint == EndpointResponses || parsed.Endpoint == EndpointAnthropicMessages || parsed.Endpoint == EndpointAnthropicCountTokens) {
		requestModel, modelErr := requestModelFromBody(body)
		if modelErr != nil {
			writeRouteError(w, http.StatusBadRequest, ErrRequestBodyMalformed)
			return
		}
		if requestModel == "" {
			writeRouteError(w, http.StatusBadRequest, ErrModelUnsupported)
			return
		}
		if parsed.Endpoint == EndpointAnthropicMessages || parsed.Endpoint == EndpointAnthropicCountTokens {
			side = claudeSideCall(req.Header, body)
			if normalizedModel, ok := normalizeClaudeContextModel(requestModel); ok {
				requestModel = normalizedModel
				rewritten, err = rewriteRequestModel(rewritten, requestModel)
				if err != nil {
					writeRouteError(w, http.StatusBadRequest, ErrRequestBodyMalformed)
					return
				}
			}
		}
		agentModel = requestModel
		aliasedFrom := ""                      // the agent's own name for a model answered by its alias
		var servedEntries []ProviderModelEntry // the connection's list that served the model
		if r.modelCatalog != nil || r.models != nil {
			catalog := RouteModelCatalog{}
			var catalogErr error
			if r.modelCatalog != nil {
				catalog, catalogErr = r.modelCatalog(binding.ProfileID)
			} else {
				catalog.Entries, catalogErr = r.models(binding.ProfileID)
				catalog.Reliable = true
			}
			if catalogErr != nil && !errors.Is(catalogErr, ErrNotFound) {
				writeRouteError(w, http.StatusServiceUnavailable, catalogErr)
				return
			}
			if catalog.Reliable && len(catalog.Entries) > 0 {
				served := catalogServesModel(catalog, requestModel)
				// Codex's own configured model is the bare name ("gpt-6.3-astra");
				// OpenRouter lists that model as openai/gpt-6.3-astra. Only that
				// same-named alias, listed by the connection, stands in. It is
				// tried against the list at hand first, so a request does not
				// cost a refresh of a long upstream list.
				standInAlias := func() (ok, failed bool) {
					if parsed.Endpoint != EndpointResponses || catalog.VendorAlias == "" || strings.Contains(requestModel, "/") {
						return false, false
					}
					alias := catalog.VendorAlias + requestModel
					if !catalogServesModel(catalog, alias) {
						return false, false
					}
					if rewritten, err = rewriteRequestModel(rewritten, alias); err != nil {
						return false, true
					}
					logger.Debug("model stands in for its vendor-prefixed alias", "route", binding.RouteID, "alias", alias, "model", requestModel, "connection", catalog.Connection)
					aliasedFrom, requestModel = requestModel, alias
					return true, false
				}
				if !served {
					var failed bool
					if served, failed = standInAlias(); failed {
						writeRouteError(w, http.StatusBadRequest, ErrRequestBodyMalformed)
						return
					}
				}
				var refreshErr error
				if !served && r.modelRefresh != nil {
					// The discovery cache can be older than the upstream: a model
					// added there since is only known after a live look. One
					// bounded, deduplicated rediscovery decides before refusing.
					if refreshed, err := r.modelRefresh(binding.ProfileID); err != nil {
						refreshErr = err
						if len(refreshed.Entries) > 0 {
							catalog = refreshed
						}
					} else {
						catalog = refreshed
					}
					served = catalogServesModel(catalog, requestModel)
					if !served {
						var failed bool
						if served, failed = standInAlias(); failed {
							writeRouteError(w, http.StatusBadRequest, ErrRequestBodyMalformed)
							return
						}
					}
				}
				if !served && side && refreshErr == nil {
					if standIn, ok := claudeStandIn(requestModel, standInCandidates(catalog.Entries), firstNonEmpty(binding.UpstreamModel, binding.ClientModel)); ok {
						logger.Debug("model stands in for one the connection does not offer", "route", binding.RouteID, "stand_in", standIn, "model", requestModel, "connection", catalog.Connection)
						if rewritten, err = rewriteRequestModel(rewritten, standIn); err != nil {
							writeRouteError(w, http.StatusBadRequest, ErrRequestBodyMalformed)
							return
						}
						requestModel, served = standIn, true
					}
				}
				if !served {
					writeModelRefusal(w, requestModel, catalog.Connection, refreshErr != nil)
					return
				}
				servedEntries = catalog.Entries
			}
		}

		if usage != nil {
			usage.asked = requestModel
		}
		requestEffort, requestEffortPresent := requestEffortFromBody(body)
		explicitModelSwitch, signalErr := requestHasModelSwitchSignal(body)
		if signalErr != nil {
			writeRouteError(w, http.StatusBadRequest, ErrRequestBodyMalformed)
			return
		}
		if explicitModelSwitch && parsed.Endpoint == EndpointResponses {
			if r.modelSwitch == nil {
				writeRouteError(w, http.StatusServiceUnavailable, fmt.Errorf("%w: terminal model switch unavailable", ErrInvalid))
				return
			}
			// This lease has not reached an upstream. Release it before applying
			// the explicit mutation so route activation cannot mistake the local
			// Router parse phase for an old-provider in-flight response and enable
			// portable-history degradation unnecessarily.
			if err := r.table.EndRouteFlight(parsed.RouteID, flightToken, false); err != nil {
				writeRouteError(w, http.StatusBadGateway, ErrUpstreamInvalid)
				return
			}
			completed = true
			if err := r.modelSwitch(binding.RouteID, requestModel, codexEffortOfWire(requestEffort), requestEffortPresent); err != nil {
				writeRouteError(w, http.StatusBadRequest, fmt.Errorf("%w: terminal model switch: %v", ErrInvalid, err))
				return
			}
			binding, flightToken, err = r.table.BeginRouteFlight(parsed.RouteID)
			if err != nil {
				writeRouteError(w, http.StatusNotFound, ErrRouteNotFound)
				return
			}
			completed = false
		}

		// Fragment-less native convergence: a same-model effort change (or any
		// other native thread-settings change that carries no reserved
		// model-switch fragment) is invisible in the request body alone. For
		// live-control sessions the authoritative native settings snapshot
		// (persistent app-server subscription) decides: when the native thread
		// itself confirms the request's model/effort, the route is converged
		// BEFORE forwarding (same mutation path as the reserved signal); when
		// the native thread still matches the binding, the request is a stale
		// in-flight payload and is normalized to the binding. Unavailable or
		// ambiguous evidence fails closed to the binding.
		//
		// A Session launched with no model chosen holds the connection's
		// placeholder and no pinned model. When Codex starts on that same
		// model (the preset default), the body matches the binding, yet the
		// route has never been told what the thread runs on: the thread's
		// confirmation pins it, so the Session's model sheet shows it.
		unpinned := normalizeSpace(binding.UpstreamModel) == ""
		if !explicitModelSwitch && parsed.Endpoint == EndpointResponses && r.nativeSettings != nil &&
			(unpinned || requestBodyDiffersFromBinding(binding, requestModel, requestEffort, requestEffortPresent)) {
			if settings, ok := r.nativeSettings(binding.RouteID); ok {
				// The thread names the model as the agent does; the route holds
				// the name the connection lists.
				nativeModel := settings.Model
				if aliasedFrom != "" && nativeModel == aliasedFrom {
					nativeModel = requestModel
				}
				if nativeModel != binding.ClientModel ||
					normalizeID(settings.Effort) != normalizeID(binding.ReasoningEffort) ||
					(unpinned && nativeModel == requestModel) {
					// Pending native change: converge the route, then re-begin
					// the flight so the rewrite block normalizes to the new
					// binding. A generation-CAS conflict means a concurrent
					// mutation won; the re-read below fails closed to the
					// authoritative binding.
					if r.modelSwitch != nil {
						if err := r.table.EndRouteFlight(parsed.RouteID, flightToken, false); err != nil {
							writeRouteError(w, http.StatusBadGateway, ErrUpstreamInvalid)
							return
						}
						completed = true
						// A failed convergence (including a lost generation
						// race) leaves the old binding authoritative; the
						// re-read below serves from it. Log it once so a
						// binding that keeps refusing is visible.
						r.switchLog.Note("model route "+binding.RouteID+" native settings convergence",
							r.modelSwitch(binding.RouteID, nativeModel, settings.Effort, settings.Effort != ""))
						binding, flightToken, err = r.table.BeginRouteFlight(parsed.RouteID)
						if err != nil {
							writeRouteError(w, http.StatusNotFound, ErrRouteNotFound)
							return
						}
						completed = false
					}
				}
			}
		}

		// Model selection is request-level for both managed Agents. Preserve the
		// client's exact model and let the exposed catalog (when reliable) or the
		// upstream decide whether it is served; never rewrite to a Provider
		// preset/placeholder identity.
		bindingEffort := normalizeID(binding.ReasoningEffort)
		if parsed.Endpoint == EndpointResponses {
			requestEffort, requestEffortPresent = requestEffortFromBody(rewritten)
			if bindingEffort != "" {
				if !requestEffortPresent || requestEffort != bindingEffort {
					rewritten, err = rewriteRequestEffort(rewritten, bindingEffort)
					if err != nil {
						writeRouteError(w, http.StatusBadRequest, ErrRequestBodyMalformed)
						return
					}
				}
			} else if requestEffortPresent && !isModelDefaultEffort(servedEntries, requestModel, requestEffort) {
				// An empty binding means the model's default effect. Remove a
				// stale explicit effect rather than letting it mutate the Session.
				// The model's own default is not stale: Codex sends it for a
				// thread at the default (Astra's "low"), and without it the
				// upstream would apply its API default instead.
				rewritten, err = clearRequestEffort(rewritten)
				if err != nil {
					writeRouteError(w, http.StatusBadRequest, ErrRequestBodyMalformed)
					return
				}
			}
		}
		if normalizeID(binding.HistoryPortability) == HistoryPortabilityStripOpaque {
			if normalizeID(binding.RouteProtocol) == RouteProtocolAnthropicMessages {
				if parsed.Endpoint == EndpointAnthropicMessages || parsed.Endpoint == EndpointAnthropicCountTokens {
					routeID, domain := binding.RouteID, binding.HistoryDomain
					rewritten, _, err = dropForeignAnthropicThinking(rewritten, func(sig string) bool {
						return r.thinking.issued(routeID, domain, sig)
					})
					if err != nil {
						writeRouteError(w, http.StatusBadRequest, ErrRequestBodyMalformed)
						return
					}
				}
			} else {
				rewritten, _, err = normalizePortableHistoryBody(binding.RouteProtocol, rewritten)
				if err != nil {
					if errors.Is(err, ErrRequestBodyNotPortable) {
						writeRouteError(w, http.StatusBadRequest, ErrRequestBodyNotPortable)
						return
					}
					writeRouteError(w, http.StatusBadRequest, ErrRequestBodyMalformed)
					return
				}
			}
		}
		if adapt := responsesAdapterFor(binding); parsed.Endpoint == EndpointResponses && adapt != nil {
			rewritten, err = adapt(rewritten)
			if err != nil {
				if errors.Is(err, ErrResponsesFeatureUnsupported) {
					writeRouteError(w, http.StatusBadRequest, ErrResponsesFeatureUnsupported)
					return
				}
				writeRouteError(w, http.StatusBadRequest, ErrRequestBodyMalformed)
				return
			}
		}
	}

	if parsed.Endpoint == EndpointAnthropicMessages || parsed.Endpoint == EndpointAnthropicCountTokens {
		rewritten = dropClaudeBillingLine(rewritten)
	}

	// A model request may go to the connection's fallback: straight away
	// while the connection rests, or when it fails before the agent heard
	// anything.
	moveable := r.failover != nil && modelRequest
	via := forwardVia{client: r.client, creds: r.creds, lookup: r.credentialLookup()}
	moved := func(body []byte) failoverRequest {
		return failoverRequest{
			from:      GatewayUpstream{ProfileID: binding.ProfileID, Name: binding.ProfileName, Protocol: binding.Protocol},
			clientAPI: apiOfEndpoint(parsed.Endpoint), apiPath: parsed.APIPath, body: body, model: agentModel, side: side, inbound: req.Header,
		}
	}
	if moveable && r.failover.resting(binding.ProfileID) && r.failover.send(req.Context(), w, via, moved(rewritten)) {
		return
	}
	failure := func(status int, header http.Header, raw []byte, err error) bool {
		return moveable && r.failover.fromFailure(req.Context(), w, via, moved(rewritten), status, header, raw, err)
	}

	// A Provider that speaks another API than the agent gets the request
	// translated, and the agent its reply in its own API.
	if clientAPI, upstreamAPI := apiOfEndpoint(parsed.Endpoint), apiOfProtocol(binding.Protocol); clientAPI != upstreamAPI && translate.Supported(clientAPI, upstreamAPI) {
		if parsed.Endpoint == EndpointAnthropicCountTokens {
			writeEstimatedTokenCount(w, rewritten)
			return
		}
		translatedForward{
			client: r.client, clientAPI: clientAPI, upstreamAPI: upstreamAPI,
			baseURL: binding.UpstreamBaseURL, provider: binding.ProfileName, inbound: req.Header, body: rewritten,
			applyAuth: func(h http.Header) error {
				return applyUpstreamAuth(h, binding, inboundAuth, r.credentialLookup(), r.creds)
			},
			answered: func(status int) {
				_ = r.table.EndRouteFlight(parsed.RouteID, flightToken, status >= 200 && status < 300)
				completed = true
				if moveable && status >= 200 && status < 300 {
					r.failover.rests.ok(binding.ProfileID)
				}
			},
			failover: failure,
		}.serve(req.Context(), w)
		return
	}

	// An upstream that speaks the agent's own API must not see what a
	// translated Provider left in the agent's history.
	if api := apiOfEndpoint(parsed.Endpoint); api != "" && api == apiOfProtocol(binding.Protocol) {
		rewritten = translate.NativeHistory(api, rewritten)
	}

	upstreamURL, err := UpstreamRequestURL(binding.UpstreamBaseURL, parsed.APIPath)
	if err != nil {
		writeRouteError(w, http.StatusBadGateway, ErrUpstreamInvalid)
		return
	}
	upstreamURL, err = withRawQuery(upstreamURL, req.URL.RawQuery)
	if err != nil {
		writeRouteError(w, http.StatusBadGateway, ErrUpstreamInvalid)
		return
	}

	upReq, err := http.NewRequestWithContext(req.Context(), http.MethodPost, upstreamURL, bytes.NewReader(rewritten))
	if err != nil {
		writeRouteError(w, http.StatusBadGateway, ErrUpstreamInvalid)
		return
	}
	copyInboundHeaders(upReq.Header, req.Header)
	// The body was decompressed at the router boundary; never forward the
	// original Content-Encoding with plain JSON bytes.
	if decodedEncoding {
		upReq.Header.Del("Content-Encoding")
	}
	// Switched Anthropic routes learn the signatures the new upstream issues,
	// and every model reply is read for its usage. Dropping the client's
	// Accept-Encoding lets the transport negotiate and decode compression
	// itself, so the recorders see plain SSE/JSON.
	learnThinking := parsed.Endpoint == EndpointAnthropicMessages &&
		normalizeID(binding.RouteProtocol) == RouteProtocolAnthropicMessages &&
		normalizeID(binding.HistoryPortability) == HistoryPortabilityStripOpaque
	if learnThinking || usage != nil {
		upReq.Header.Del("Accept-Encoding")
	}
	if err := applyUpstreamAuth(upReq.Header, binding, inboundAuth, r.credentialLookup(), r.creds); err != nil {
		writeRouteError(w, http.StatusBadGateway, forProvider(ErrCredentialNotReady, binding.ProfileName, ""))
		return
	}
	if len(rewritten) > 0 {
		upReq.Header.Set("Content-Type", firstNonEmpty(req.Header.Get("Content-Type"), "application/json"))
		upReq.Header.Set("Content-Length", fmt.Sprintf("%d", len(rewritten)))
		upReq.ContentLength = int64(len(rewritten))
	}

	resp, err := sendUpstream(r.client, upReq, rewritten, true)
	if err != nil {
		if failure(0, nil, nil, err) {
			return
		}
		status, typed := classifyUpstreamDoError(err)
		writeRouteError(w, status, forProvider(typed, binding.ProfileName, upstreamReachReason(err)))
		return
	}
	defer resp.Body.Close()
	if moveable && resp.StatusCode >= 400 {
		if failure(resp.StatusCode, resp.Header, peekFailure(resp), nil) {
			return
		}
	} else if moveable && resp.StatusCode < 300 {
		r.failover.rests.ok(binding.ProfileID)
	}

	// Only a successful 2xx upstream response may mark opaque history, and only
	// after headers are about to be forwarded (never on local/network failure).
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		if err := r.table.EndRouteFlight(parsed.RouteID, flightToken, true); err != nil {
			writeRouteError(w, http.StatusBadGateway, ErrUpstreamInvalid)
			return
		}
		completed = true
	} else {
		_ = r.table.EndRouteFlight(parsed.RouteID, flightToken, false)
		completed = true
	}

	copySafeResponseHeaders(w.Header(), resp.Header)
	w.WriteHeader(resp.StatusCode)
	var src io.Reader = resp.Body
	var recorder *anthropicThinkingRecorder
	if learnThinking && resp.StatusCode >= 200 && resp.StatusCode < 300 && resp.Header.Get("Content-Encoding") == "" {
		routeID, domain := binding.RouteID, binding.HistoryDomain
		recorder = newAnthropicThinkingRecorder(resp.Header.Get("Content-Type"), func(sig string) {
			r.thinking.record(routeID, domain, sig)
		})
		src = recordingReader(resp.Body, recorder)
	}
	if err := streamCopyFlush(w, src); err != nil {
		return
	}
	if recorder != nil {
		recorder.Finish()
	}
}

// normalizeClaudeContextModel removes Claude Code's explicit one-million
// token context display suffix. It is intentionally narrow: only Claude model
// IDs on Anthropic endpoints with the exact `[1m]` suffix are normalized.
func normalizeClaudeContextModel(model string) (string, bool) {
	const suffix = "[1m]"
	if !strings.HasPrefix(model, "claude-") || !strings.HasSuffix(model, suffix) {
		return model, false
	}
	base := strings.TrimSuffix(model, suffix)
	if base == "claude-" {
		return model, false
	}
	return base, true
}

// serveRouteWebSocket transparently proxies a Codex Responses-over-WebSocket
// Upgrade for an admitted per-session route. The route binding elects the
// upstream; frames pass byte-for-byte in both directions (no model/effort
// rewrite — the same transparency contract as the machine-level Gateway, and
// the Codex client uses exactly one transport per process). The upstream must
// reach 101 before the client handshake completes; any other outcome is an
// honest HTTP error so Codex falls back to HTTPS POST through the same route.
// GET /v1/models is local-only and never upgraded.
func (r *Router) serveRouteWebSocket(w http.ResponseWriter, req *http.Request, parsed ParsedRouteRequest) {
	if r == nil || r.table == nil {
		writeRouteError(w, http.StatusServiceUnavailable, ErrRouteNotFound)
		return
	}
	if parsed.Endpoint != EndpointResponses {
		// No client speaks WebSocket for other endpoints; keep the honest 501
		// marker instead of silently accepting an unsupported upgrade.
		writeRouteError(w, http.StatusNotImplemented, ErrRouteWebSocket)
		return
	}
	// A Provider that does not speak Responses is translated per request
	// over HTTP: 426 sends Codex to HTTP, as an upstream without WebSocket
	// does.
	if binding, ok := r.table.GetByRouteID(parsed.RouteID); ok && apiOfProtocol(binding.Protocol) != translate.APIResponses {
		writeRouteError(w, http.StatusUpgradeRequired, ErrRouteWebSocket)
		return
	}
	resolve := func(turn bool) (wsProxyTarget, error) {
		var binding RouteBinding
		var flightToken string
		var err error
		if turn {
			binding, flightToken, err = r.table.BeginRouteFlight(parsed.RouteID)
		} else {
			var ok bool
			binding, ok = r.table.GetByRouteID(parsed.RouteID)
			if !ok {
				err = ErrRouteNotFound
			}
		}
		if err != nil {
			return wsProxyTarget{}, err
		}
		release := func(bool) {}
		if turn {
			var once sync.Once
			release = func(markOpaque bool) {
				once.Do(func() { _ = r.table.EndRouteFlight(parsed.RouteID, flightToken, markOpaque) })
			}
		}
		fail := func(err error) (wsProxyTarget, error) {
			release(false)
			return wsProxyTarget{}, err
		}
		if !EndpointAllowedForProtocol(binding.RouteProtocol, parsed.Endpoint) {
			return fail(ErrRouteProtocolMismatch)
		}
		upstreamURL, urlErr := UpstreamRequestURL(binding.UpstreamBaseURL, parsed.APIPath)
		if urlErr != nil {
			return fail(ErrUpstreamInvalid)
		}
		upstreamURL, urlErr = withRawQuery(upstreamURL, req.URL.RawQuery)
		if urlErr != nil {
			return fail(ErrUpstreamInvalid)
		}
		wsURL, urlErr := wsUpstreamURL(upstreamURL)
		if urlErr != nil {
			return fail(ErrUpstreamInvalid)
		}
		headers := buildWebSocketUpstreamHeaders(req.Header)
		if authErr := applyUpstreamAuth(headers, binding, captureInboundAuth(req.Header), r.credentialLookup(), r.creds); authErr != nil {
			return fail(ErrCredentialNotReady)
		}
		target := wsProxyTarget{
			key: fmt.Sprintf("%s:%d", binding.ProfileID, binding.Generation),
			url: wsURL, headers: headers, done: release,
		}
		if turn && r.usage != nil {
			target.usage = newUsageTurn(r.usage, ClientCodex, binding.ProfileID)
		}
		return target, nil
	}
	proxyWebSocketToUpstream(req.Context(), w, req, resolve, r.ws)
}

// serveLocalModels answers GET /v1/models with the synced model catalog of
// the route's connection as a standard OpenAI list payload. Only available
// models are listed — the same set the App picker and default binding use.
// serveLocalModels serves the Codex-expected ModelsResponse shape
// (`{"models":[...]}` — NOT the OpenAI list `data` shape): daemon-known
// metadata for the route connection's available models. Unknown models are
// never projected; the Codex picker therefore only ever offers identities the
// daemon can launch and route truthfully.
func (r *Router) serveLocalModels(w http.ResponseWriter, binding RouteBinding) {
	if r.models == nil && r.modelCatalog == nil {
		writeRouteError(w, http.StatusServiceUnavailable, fmt.Errorf("%w: model catalog not configured", ErrInvalid))
		return
	}
	var entries []ProviderModelEntry
	var err error
	if r.modelCatalog != nil {
		catalog, catalogErr := r.modelCatalog(binding.ProfileID)
		entries, err = catalog.Entries, catalogErr
	} else if r.models != nil {
		entries, err = r.models(binding.ProfileID)
	}
	if err != nil {
		// The route's connection is gone: the catalog cannot resolve.
		if errors.Is(err, ErrRouteNotFound) || errors.Is(err, ErrNotFound) {
			writeRouteError(w, http.StatusNotFound, ErrRouteNotFound)
			return
		}
		writeRouteError(w, http.StatusServiceUnavailable, fmt.Errorf("%w: model catalog: %v", ErrInvalid, err))
		return
	}
	available := make([]ProviderModelEntry, 0, len(entries)+1)
	seen := map[string]struct{}{}
	for _, entry := range entries {
		if entry.Available {
			available = append(available, entry)
			seen[normalizeSpace(entry.ID)] = struct{}{}
		}
	}
	// The running identity always appears so the CLI never loses it.
	if model := normalizeSpace(binding.UpstreamModel); model != "" {
		if _, ok := seen[model]; !ok {
			available = append(available, ProviderModelEntry{ID: model, Available: true, Source: ModelSourceManual})
		}
	}
	payload, err := json.Marshal(CodexModelsResponseForEntries(available))
	if err != nil {
		writeRouteError(w, http.StatusInternalServerError, fmt.Errorf("%w: model list encode: %v", ErrInvalid, err))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(payload)
}

func isWebSocketUpgrade(req *http.Request) bool {
	if req == nil {
		return false
	}
	if !strings.EqualFold(req.Header.Get("Upgrade"), "websocket") {
		return false
	}
	for _, token := range strings.Split(req.Header.Get("Connection"), ",") {
		if strings.EqualFold(strings.TrimSpace(token), "Upgrade") {
			return true
		}
	}
	return strings.Contains(strings.ToLower(req.Header.Get("Connection")), "upgrade")
}

// streamCopyFlush streams an upstream body to the client. It returns the
// client's write error. An upstream body that breaks before its end aborts the
// client response instead of returning: once headers are sent, a handler that
// returns ends a chunked response cleanly, and the client takes the truncated
// bytes for a whole answer (a cut zstd SSE stream reaches Claude Code as
// ZstdDecompressionError, a cut plain one as a reply that silently stops).
// The abort breaks the client connection the way the upstream broke, so the
// client sees a lost connection and retries.
func streamCopyFlush(w http.ResponseWriter, src io.Reader) error {
	flusher, canFlush := w.(http.Flusher)
	buf := make([]byte, 32*1024)
	for {
		n, readErr := src.Read(buf)
		if n > 0 {
			if _, writeErr := w.Write(buf[:n]); writeErr != nil {
				return writeErr
			}
			if canFlush {
				flusher.Flush()
			}
		}
		if readErr != nil {
			if readErr == io.EOF {
				return nil
			}
			panic(http.ErrAbortHandler)
		}
	}
}

// readBoundedBody reads the request body with a hard byte bound and applies
// request Content-Encoding decoding at the router boundary. The second return
// reports whether the body was decoded (caller must strip Content-Encoding
// before forwarding the rewritten plain JSON upstream).
func readBoundedBody(req *http.Request, max int64) ([]byte, bool, error) {
	if max <= 0 {
		max = MaxRouteRequestBodyBytes
	}
	limited := io.LimitReader(req.Body, max+1)
	body, err := io.ReadAll(limited)
	if err != nil {
		return nil, false, fmt.Errorf("%w: %v", ErrRequestBodyMalformed, err)
	}
	if int64(len(body)) > max {
		return nil, false, ErrRequestBodyTooLarge
	}
	decoded, isDecoded, err := decodeBodyEncoding(req.Header.Get("Content-Encoding"), body, max)
	if err != nil {
		return nil, false, err
	}
	return decoded, isDecoded, nil
}

func copyInboundHeaders(dst, src http.Header) {
	for name, values := range src {
		canon := http.CanonicalHeaderKey(name)
		if canon == "Authorization" || canon == "Proxy-Authorization" ||
			canon == "X-Api-Key" || canon == "Api-Key" ||
			isHopByHopHeaderName(canon) || canon == "Content-Length" || canon == "Host" {
			continue
		}
		for _, value := range values {
			dst.Add(name, value)
		}
	}
	stripInboundAuthAndHopByHop(dst)
}

func isLoopbackRemoteAddr(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

// standInCandidates are the models a stand-in may be picked from: those the
// Provider itself listed. The connection's list also carries the agent's own
// model id and bundled rows, which the Provider may not serve.
func standInCandidates(entries []ProviderModelEntry) []string {
	var ids []string
	for _, entry := range entries {
		if entry.Available && (entry.Source == ModelSourceDiscovered || entry.Source == ModelSourceLKG) {
			ids = append(ids, normalizeSpace(entry.ID))
		}
	}
	return ids
}

func catalogServesModel(catalog RouteModelCatalog, model string) bool {
	for _, entry := range catalog.Entries {
		if entry.Available && normalizeSpace(entry.ID) == model {
			return true
		}
	}
	return false
}

// writeModelRefusal answers a request for a model the connection's model list
// does not contain. It names the model and the connection (never a URL or key)
// so the person sees what to change instead of a generic "request failed".
func writeModelRefusal(w http.ResponseWriter, model, connection string, listStale bool) {
	if ValidateModelID(model) != nil {
		model = "the requested model"
	} else {
		model = strconv.Quote(model)
	}
	name := "this connection"
	if connection = normalizeSpace(connection); connection != "" {
		name = "connection " + strconv.Quote(connection)
	}
	message := fmt.Sprintf("Model %s is not offered by %s. Pick a model from its model list.", model, name)
	if listStale {
		message = fmt.Sprintf("Model %s is not in the last known model list of %s, and the list could not be refreshed from the provider just now. Try again shortly or pick a listed model.", model, name)
	}
	payload, err := json.Marshal(map[string]any{"error": map[string]string{"type": "model_not_found", "message": message}})
	if err != nil {
		writeRouteError(w, http.StatusNotFound, ErrModelUnsupported)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusNotFound)
	_, _ = w.Write(payload)
}

func classifyUpstreamDoError(err error) (int, error) {
	if err == nil {
		return http.StatusBadGateway, ErrUpstreamInvalid
	}
	if errors.Is(err, ErrUpstreamRedirect) {
		return http.StatusBadGateway, ErrUpstreamRedirect
	}
	if errors.Is(err, ErrUpstreamSSRF) {
		return http.StatusBadGateway, ErrUpstreamSSRF
	}
	if errors.Is(err, context.Canceled) {
		return http.StatusBadGateway, ErrUpstreamInvalid
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return http.StatusGatewayTimeout, ErrUpstreamInvalid
	}
	msg := err.Error()
	if strings.Contains(msg, "blocked") || strings.Contains(msg, "ssrf") {
		return http.StatusBadGateway, ErrUpstreamSSRF
	}
	return http.StatusBadGateway, ErrUpstreamInvalid
}

// isModelDefaultEffort reports whether effort is the default effort the
// connection's list gives model.
func isModelDefaultEffort(entries []ProviderModelEntry, model, effort string) bool {
	effort = normalizeID(effort)
	if effort == "" {
		return false
	}
	for _, entry := range entries {
		if normalizeSpace(entry.ID) == normalizeSpace(model) {
			return normalizeID(entry.ReasoningEffortDefault) == effort
		}
	}
	return false
}

// requestBodyDiffersFromBinding reports whether the request's model/effort
// identity differs from the acknowledged route binding. Effort follows Mewla
// semantics: absent and the native "none" both mean model default ("").
func requestBodyDiffersFromBinding(binding RouteBinding, requestModel, requestEffort string, requestEffortPresent bool) bool {
	if requestModel != binding.ClientModel {
		return true
	}
	bodyEffort := ""
	if requestEffortPresent {
		bodyEffort = normalizeID(requestEffort)
		if bodyEffort == ReasoningEffortNone {
			bodyEffort = ""
		}
	}
	return bodyEffort != normalizeID(binding.ReasoningEffort)
}
