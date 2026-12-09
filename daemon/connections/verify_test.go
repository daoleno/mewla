package connections

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// authTest answers auth.test as the given body says, for every other call
// like a working Slack.
func authTest(body string) roundTripFunc {
	return func(r *http.Request) (*http.Response, error) {
		res := reply(200, body)
		res.Header.Set("X-OAuth-Scopes", strings.Join(slackReadScopes, ","))
		return res, nil
	}
}

const authTestOK = `{"ok":true,"team":"Team","user":"paul","user_id":"U1"}`

// An account in error that no call touches again (a reader that stops while
// the account is not connected) connects again when the service answers the
// daemon's own question, and the real cause shows until then.
func TestErroredAccountConnectsAgainByItself(t *testing.T) {
	m := testManager(t, authTest(authTestOK))
	a := mustHandle(t, m, Request{Action: "add", Input: &Input{Integration: "slack", Name: "S", Credential: slackTestToken}}).Account

	m.http.Transport = authTest(`{"ok":false,"error":"weird_failure"}`)
	if _, err := m.Handle(context.Background(), Request{Action: "refresh", ID: a.ID}); err == nil {
		t.Fatal("want the refresh to fail")
	}
	got := accountStatus(t, m, a.ID)
	if got.Status != "error" || !strings.Contains(got.StatusReason, "weird_failure") || got.Unavailable != "" || len(got.History) != 1 {
		t.Fatalf("after a failed refresh: %+v", got)
	}

	// Still failing: nothing changes, nothing is written to the history.
	if n := m.verifyErrored(context.Background()); n != 0 {
		t.Fatalf("connected %d accounts that still fail", n)
	}
	if got := accountStatus(t, m, a.ID); got.Status != "error" || len(got.History) != 1 {
		t.Fatalf("after a failed check: %+v", got)
	}

	m.http.Transport = authTest(authTestOK)
	if n := m.verifyErrored(context.Background()); n != 1 {
		t.Fatalf("connected %d, want 1", n)
	}
	got = accountStatus(t, m, a.ID)
	if got.Status != "connected" || got.StatusReason != "" || got.VerifiedAt == nil || len(got.Tools) == 0 {
		t.Fatalf("after the check: %+v", got)
	}
	if m.verifyErrored(context.Background()) != 0 {
		t.Fatal("a connected account was asked")
	}
}

// The check proves a sign-in works, not that a scope was granted, and not
// that an uploaded spec or a switched-off account is fine.
func TestVerifyLeavesWhatItCannotProve(t *testing.T) {
	m := testManager(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "slack.com" {
			return authTest(authTestOK)(r)
		}
		return reply(200, `{"id":1,"name":"alice"}`), nil
	})
	scope := mustHandle(t, m, Request{Action: "add", Input: &Input{Integration: "slack", Name: "S", Credential: slackTestToken}}).Account
	off := addNotion(t, m, "off", "secret")
	api := mustHandle(t, m, Request{Action: "add", Input: &Input{Integration: "openapi", Name: "custom", Endpoint: "https://example.com/api", Credential: "custom-secret", Spec: json.RawMessage(fixtureSpec)}}).Account
	m.edit(func() {
		m.records[scope.ID].Account.Status, m.records[scope.ID].Account.StatusReason = "error", "Slack refused the call (missing_scope): reconnect"
		m.records[off.ID].Account.Status, m.records[off.ID].Account.Enabled = "error", false
		m.records[api.ID].Account.Status = "error"
	})
	if n := m.verifyErrored(context.Background()); n != 0 {
		t.Fatalf("connected %d accounts the check cannot prove", n)
	}
	for _, id := range []string{scope.ID, off.ID, api.ID} {
		if got := accountStatus(t, m, id).Status; got != "error" {
			t.Fatalf("%s: %q", id, got)
		}
	}
}
