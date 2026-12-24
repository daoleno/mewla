package server

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/agentupkeep"
	"github.com/daoleno/mewla/daemon/auth"
)

type fakeAgentKeeper struct{ retries int }

func (*fakeAgentKeeper) Agents(context.Context) []agentupkeep.Status {
	return []agentupkeep.Status{{ID: "claude", Version: "2.1.351"}, {ID: "codex", Version: "0.177.4", Latest: "0.180.0", Reason: agentupkeep.ReasonFailed}}
}
func (f *fakeAgentKeeper) Retry() { f.retries++ }

func TestAgentVersionsAreForASignedPhoneAndTryAgainNeedsItsOwnSignature(t *testing.T) {
	manager, privateKey, deviceID := sessionFileAuthFixture(t)
	srv := New(manager, nil, nil, nil, nil, nil, nil)
	do := func(method, purpose string) (int, string) {
		request := httptest.NewRequest(method, "/agent-updates", nil)
		if purpose != "" {
			nonce := make([]byte, 16)
			_, _ = rand.Read(nonce)
			timestamp := strconv.FormatInt(time.Now().UnixMilli(), 10)
			signature := ed25519.Sign(privateKey, auth.BuildSignaturePayload(purpose, manager.DaemonID(), deviceID, timestamp, hex.EncodeToString(nonce)))
			request.Header.Set("Authorization", auth.AuthorizationHeaderPrefix+"v1:"+deviceID+":"+manager.DaemonID()+":"+timestamp+":"+hex.EncodeToString(nonce)+":"+hex.EncodeToString(signature))
		}
		response := httptest.NewRecorder()
		srv.Handler().ServeHTTP(response, request)
		return response.Code, response.Body.String()
	}
	const read, retry = "mewla-agent-updates:GET:/agent-updates", "mewla-agent-updates:POST:/agent-updates"
	if code, _ := do(http.MethodGet, read); code != http.StatusServiceUnavailable {
		t.Fatalf("with nothing that keeps the agents: %d", code)
	}
	keeper := &fakeAgentKeeper{}
	srv.SetAgentKeeper(keeper)
	if code, _ := do(http.MethodGet, ""); code != http.StatusUnauthorized {
		t.Fatalf("unsigned read: %d", code)
	}
	if code, _ := do(http.MethodPost, read); code != http.StatusUnauthorized || keeper.retries != 0 {
		t.Fatalf("a read signature looks for updates: %d (%d)", code, keeper.retries)
	}
	if code, body := do(http.MethodGet, read); code != http.StatusOK || keeper.retries != 0 || !strings.Contains(body, `{"id":"codex","version":"0.177.4","latest":"0.180.0","reason":"failed"}`) {
		t.Fatalf("read: %d %s", code, body)
	}
	if code, _ := do(http.MethodPost, retry); code != http.StatusOK || keeper.retries != 1 {
		t.Fatalf("try again: %d (%d)", code, keeper.retries)
	}
}
