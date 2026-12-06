package modelprofiles

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/modelprofiles/translate"
)

// upstreamAPIProbeTimeout bounds each endpoint probe.
const upstreamAPIProbeTimeout = 8 * time.Second

// detectUpstreamAPI finds which API a custom endpoint speaks, without asking
// a model anything: each candidate endpoint is sent an empty request, which
// one that exists refuses as invalid (400/422) and one that does not answers
// 404 or 405. The agent's own API is tried first, so an endpoint that speaks
// it is never translated. For Codex, Anthropic Messages comes before Chat
// Completions: thinking and prompt caching survive it, and an Anthropic
// endpoint often offers a lossy Chat one beside it. It returns the profile
// protocol to store ("" for the agent's own) and whether it could tell.
func detectUpstreamAPI(ctx context.Context, client *http.Client, executorID, baseURL, secret string) (string, bool) {
	var order []string
	switch executorID {
	case ExecutorCodex:
		order = []string{ProtocolOpenAIResponses, ProtocolAnthropicMessages, ProtocolOpenAIChat}
	case ExecutorClaude:
		order = []string{ProtocolAnthropicMessages, ProtocolOpenAIChat}
	default:
		return "", false
	}
	for i, protocol := range order {
		served, answered := probeUpstreamAPI(ctx, client, baseURL, apiOfProtocol(protocol), secret)
		if !answered {
			return "", false
		}
		if served {
			if i == 0 {
				return "", true
			}
			return protocol, true
		}
	}
	return "", false
}

func probeUpstreamAPI(ctx context.Context, client *http.Client, baseURL, api, secret string) (served, answered bool) {
	path, body := translate.ProbeEndpoint(api)
	target, err := UpstreamRequestURL(baseURL, "/v1"+path)
	if err != nil {
		return false, false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, strings.NewReader(body))
	if err != nil {
		return false, false
	}
	req.Header.Set("Content-Type", "application/json")
	if api == translate.APIAnthropic {
		req.Header.Set("Anthropic-Version", "2023-06-01")
	}
	if secret != "" { // a local server takes no key
		if api == translate.APIAnthropic {
			req.Header.Set("X-Api-Key", secret)
		} else {
			req.Header.Set("Authorization", "Bearer "+secret)
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		return false, false
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<10))
	return translate.EndpointServed(resp.StatusCode, bytes.TrimSpace(raw))
}

// detectSavedUpstreamAPIs finds, once at start, the API of custom
// connections saved before Mewla looked (upstream_api empty), so a Chat-only
// or Anthropic-only endpoint the person added earlier works without being
// saved again. Only another API than the agent's own is written; an endpoint
// that speaks the agent's own, or does not answer, stays as it was. An edit
// made meanwhile wins (the catalog revision no longer matches).
func (o *Owner) detectSavedUpstreamAPIs(ctx context.Context) {
	if o == nil || o.store == nil || o.creds == nil || o.upstreamAPIDetect == nil {
		return
	}
	found := false
	for _, profile := range o.store.Catalog().Profiles {
		if ctx.Err() != nil {
			return
		}
		if !detectsUpstreamAPI(profile) || !isAccountConnection(profile) || profile.UpstreamAPI != "" {
			continue
		}
		secret, _, _ := o.creds.Get(activeCredentialRef(profile))
		if secret = strings.TrimSpace(secret); secret == "" && !keyless(profile) {
			continue
		}
		api, sure := o.upstreamAPIDetect(ctx, executorFromClient(profile.Client), profile.BaseURL, secret)
		secret = ""
		if !sure || api == "" || ctx.Err() != nil {
			continue
		}
		revision := o.store.Catalog().Revision
		current, err := o.store.Get(profile.ID)
		if err != nil || current.UpstreamAPI != "" || strings.TrimRight(current.BaseURL, "/") != strings.TrimRight(profile.BaseURL, "/") {
			continue
		}
		current.UpstreamAPI = api
		if _, err := o.store.Update(current, revision); err != nil && !errors.Is(err, ErrPersistDirSync) {
			continue
		}
		logger.Info("connection speaks another API; requests to it are translated", "connection", current.Name, "api", api)
		found = true
	}
	if found && ctx.Err() == nil {
		o.refreshGateway("")
	}
}

// detectsUpstreamAPI reports whether a connection's API is found by asking
// it: a Custom Gateway's or a local server's. A curated vendor's is known.
func detectsUpstreamAPI(profile Profile) bool {
	if normalizeID(profile.ProviderID) == ProviderPresetCustom {
		return true
	}
	spec, ok := lookupPreset(inferPresetID(profile))
	return ok && spec.Local
}

// keyless reports whether a connection is a local server, which takes no key.
func keyless(profile Profile) bool {
	spec, ok := lookupPreset(inferPresetID(profile))
	return ok && spec.Local
}
