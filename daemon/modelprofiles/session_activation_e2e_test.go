package modelprofiles

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// e2eUpstream records the rewritten runtime identity of every request it
// serves and answers 2xx like a real Responses endpoint.
type e2eUpstream struct {
	mu     sync.Mutex
	calls  []upstreamCall
	server *httptest.Server
	// hold, when non-nil, blocks each request until released.
	hold chan struct{}
}

type upstreamCall struct {
	auth   string
	model  string
	effort string
}

func newE2EUpstream(t *testing.T, hold chan struct{}) *e2eUpstream {
	t.Helper()
	u := &e2eUpstream{hold: hold}
	u.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		var obj struct {
			Model     string `json:"model"`
			Reasoning struct {
				Effort string `json:"effort"`
			} `json:"reasoning"`
		}
		_ = json.Unmarshal(body, &obj)
		u.mu.Lock()
		u.calls = append(u.calls, upstreamCall{auth: r.Header.Get("Authorization"), model: obj.Model, effort: obj.Reasoning.Effort})
		u.mu.Unlock()
		if hold != nil {
			<-hold
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"id":"r_e2e","object":"response","output":[]}`)
	}))
	t.Cleanup(u.server.Close)
	return u
}

func (u *e2eUpstream) snapshot() []upstreamCall {
	u.mu.Lock()
	defer u.mu.Unlock()
	out := append([]upstreamCall{}, u.calls...)
	return out
}

func (u *e2eUpstream) last() (upstreamCall, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if len(u.calls) == 0 {
		return upstreamCall{}, false
	}
	return u.calls[len(u.calls)-1], true
}

// seedModelCatalogs writes per-connection synced model catalogs so launch and
// activation admission resolve deterministically.
func seedModelCatalogs(t *testing.T, owner *Owner, models map[string][]string) {
	t.Helper()
	owner.mu.Lock()
	defer owner.mu.Unlock()
	if owner.discovery == nil {
		owner.discovery = newModelDiscoveryCache()
	}
	for id, ids := range models {
		owner.discovery.put(id, ids, nil)
	}
	if owner.discoveryPath != "" {
		if serr := owner.discovery.save(owner.discoveryPath); serr != nil {
			t.Fatal(serr)
		}
	}
}

// postLoopback routes one request through the Mewla loopback and asserts the
// response is 200.
func postLoopback(t *testing.T, routerAddr, routeID, model string) {
	t.Helper()
	base, err := LoopbackCodexBaseURL(routerAddr, routeID)
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodPost, base+"/responses", bytes.NewReader([]byte(`{"model":"`+model+`","input":[]}`)))
	req.Header.Set("Authorization", "Bearer "+LoopbackAuthPlaceholder)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("route %s status=%d", routeID, resp.StatusCode)
	}
}

func connectionByName(t *testing.T, proj ProviderCatalogProjection, name string) ProviderConnection {
	t.Helper()
	for _, c := range proj.Connections {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("connection %q not in projection: %#v", name, proj.Connections)
	return ProviderConnection{}
}

func e2eCustomInput(id, name, baseURL, model string) ProviderConnectionInput {
	return ProviderConnectionInput{
		ID: id, Name: name, Client: ClientCodex,
		PresetID: ProviderPresetCustom, BaseURL: baseURL,
		ModelID: model, Advanced: true,
	}
}
