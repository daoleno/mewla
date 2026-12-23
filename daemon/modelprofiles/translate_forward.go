package modelprofiles

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/lazyre"
	"github.com/daoleno/mewla/daemon/modelprofiles/translate"
)

// apiOfProtocol is the translate API a profile protocol speaks.
func apiOfProtocol(protocol string) string {
	switch normalizeID(protocol) {
	case ProtocolAnthropicMessages:
		return translate.APIAnthropic
	case ProtocolOpenAIChat:
		return translate.APIChat
	case ProtocolOpenAIResponses, ProtocolOpenAINative:
		return translate.APIResponses
	}
	return ""
}

// apiOfEndpoint is the API an agent speaks on a route endpoint.
func apiOfEndpoint(endpoint RouteEndpoint) string {
	switch endpoint {
	case EndpointResponses:
		return translate.APIResponses
	case EndpointAnthropicMessages, EndpointAnthropicCountTokens:
		return translate.APIAnthropic
	}
	return ""
}

// translatedForward carries one request an agent sent in its own API to a
// Provider that speaks another, and the reply back.
type translatedForward struct {
	client      *http.Client
	clientAPI   string
	upstreamAPI string
	baseURL     string
	provider    string // the connection's name, for errors
	inbound     http.Header
	body        []byte
	// applyAuth puts the Provider's key on the upstream request.
	applyAuth func(http.Header) error
	// answered is told the upstream's status once it answered (0 when it
	// could not be reached), before anything is written to the client.
	answered func(status int)
	// failover, when set, is offered a failure before the agent is told:
	// it returns true when it answered the agent itself (see failover).
	failover func(status int, header http.Header, body []byte, err error) bool
}

func (t translatedForward) serve(ctx context.Context, w http.ResponseWriter) {
	answered := func(status int) {
		if t.answered != nil {
			t.answered(status)
			t.answered = nil
		}
	}
	defer answered(0)
	x, err := translate.Prepare(t.clientAPI, t.upstreamAPI, t.body, "")
	if err != nil {
		writeRouteError(w, http.StatusBadRequest, ErrRequestBodyMalformed)
		return
	}
	target, err := UpstreamRequestURL(t.baseURL, "/v1"+translate.UpstreamPath(t.upstreamAPI))
	if err != nil {
		writeRouteError(w, http.StatusBadGateway, forProvider(ErrUpstreamInvalid, t.provider, ""))
		return
	}
	upReq, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(x.Body))
	if err != nil {
		writeRouteError(w, http.StatusBadGateway, forProvider(ErrUpstreamInvalid, t.provider, ""))
		return
	}
	// The agent's own headers are for its own API (anthropic-beta,
	// OpenAI-Beta, session ids); the Provider gets a plain request.
	upReq.Header.Set("Content-Type", "application/json")
	upReq.Header.Set("Accept", "text/event-stream")
	if ua := t.inbound.Get("User-Agent"); ua != "" {
		upReq.Header.Set("User-Agent", ua)
	}
	if t.upstreamAPI == translate.APIAnthropic {
		upReq.Header.Set("Anthropic-Version", firstNonEmpty(t.inbound.Get("Anthropic-Version"), "2023-06-01"))
	}
	upReq.ContentLength = int64(len(x.Body))
	if err := t.applyAuth(upReq.Header); err != nil {
		writeRouteError(w, http.StatusBadGateway, forProvider(ErrCredentialNotReady, t.provider, ""))
		return
	}
	resp, err := sendUpstream(t.client, upReq, x.Body, true)
	if err != nil {
		if t.failover != nil && t.failover(0, nil, nil, err) {
			return
		}
		status, typed := classifyUpstreamDoError(err)
		writeRouteError(w, status, forProvider(typed, t.provider, upstreamReachReason(err)))
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 && t.failover != nil {
		if t.failover(resp.StatusCode, resp.Header, peekFailure(resp), nil) {
			return
		}
	}
	answered(resp.StatusCode)
	usage, replyErr := x.Reply(w, resp)
	logger.Debug("translated reply sent", "client_api", t.clientAPI, "upstream_api", t.upstreamAPI, "status", resp.StatusCode,
		"input", usage.Input, "output", usage.Output, "cache_read", usage.CacheRead, "cache_write", usage.CacheWrite, applog.Err(replyErr))
}

// writeEstimatedTokenCount answers count_tokens for a Provider that cannot
// count: Claude Code decides when to compact from it.
func writeEstimatedTokenCount(w http.ResponseWriter, body []byte) {
	out, err := translate.CountTokens(body)
	if err != nil {
		writeRouteError(w, http.StatusBadRequest, ErrRequestBodyMalformed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out)
}

// plainModelIDRE is a model id as Claude Code names its own models; a
// marked or mangled one (claude-opus-5-6[2m]) is refused, not replaced.
var plainModelIDRE = lazyre.New(`^[A-Za-z0-9._:-]+$`)

var claudeFamilyRE = lazyre.New(`^claude-(?:[0-9.-]+-)?(haiku|sonnet|opus|fable)\b`)

// An unfamiliar id alone cannot distinguish a new selection (including
// /model in a terminal) from Claude Code doing work of its own. Only use
// positive signals, never the person's message, model family or token limit.
func claudeSideCall(header http.Header, body []byte) bool {
	if strings.TrimSpace(header.Get("X-Claude-Code-Agent-Id")) != "" {
		return true
	}
	const title = "You are naming a coding session"
	const subagent = "cc_is_subagent=true"
	if !bytes.Contains(body, []byte(title)) && !bytes.Contains(body, []byte(subagent)) {
		return false
	}
	var req struct {
		System json.RawMessage `json:"system"`
	}
	if json.Unmarshal(body, &req) != nil {
		return false
	}
	var blocks []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(req.System, &blocks) != nil {
		var text string
		return json.Unmarshal(req.System, &text) == nil && strings.HasPrefix(text, title)
	}
	for _, block := range blocks {
		if strings.HasPrefix(block.Text, title) || (strings.HasPrefix(block.Text, claudeBillingPrefix) && strings.Contains(block.Text, subagent)) {
			return true
		}
	}
	return false
}

// Claude 3 put the version before the family. Newer releases put it
// after. Compare numbers, keeping an optional snapshot date last.
var claudeVersionRE = lazyre.New(`[0-9]+`)

func claudeVersion(id string) []int {
	version := make([]int, 3)
	for i, n := range claudeVersionRE.FindAllString(id, 3) {
		if len(n) == 8 {
			i = 2
		}
		version[i], _ = strconv.Atoi(n)
	}
	return version
}

// claudeStandIn is only for a known side call after successful discovery.
// A list is usually alphabetical, which puts retired models first.
func claudeStandIn(requested string, served []string, fallback string) (string, bool) {
	m := claudeFamilyRE.FindStringSubmatch(strings.ToLower(requested))
	if m == nil || !plainModelIDRE.MatchString(requested) || len(served) == 0 {
		return "", false
	}
	best := ""
	var version []int
	sameFamily := false
	for _, id := range served {
		candidate := claudeFamilyRE.FindStringSubmatch(strings.ToLower(id))
		if candidate == nil {
			continue
		}
		same := candidate[1] == m[1]
		if sameFamily && !same {
			continue
		}
		if v := claudeVersion(id); same != sameFamily || slices.Compare(v, version) > 0 {
			best, version, sameFamily = id, v, same
		}
	}
	if !sameFamily && !claudeFamilyRE.MatchString(strings.ToLower(fallback)) && slices.Contains(served, fallback) {
		return fallback, true
	}
	return firstNonEmpty(best, served[0]), true
}
