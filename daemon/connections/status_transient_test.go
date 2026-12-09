package connections

import (
	"context"
	"errors"
	"net/http"
	"testing"
)

// One network blip must not leave an account in "error": the status is for
// faults only the account's own state explains. Failure, then an expired
// sign-in, then success walks the whole cycle.
func TestNetworkFailureKeepsAccountConnectedUntilAuthFails(t *testing.T) {
	m := testManager(t, func(r *http.Request) (*http.Response, error) { return reply(200, `{"id":1,"name":"alice"}`), nil })
	a := addNotion(t, m, "personal", "secret")
	q := Request{Action: "invoke", ID: a.ID, Tool: "get_me"}
	status := func() *Account { return mustHandle(t, m, Request{Action: "get", ID: a.ID}).Account }
	serve := func(rt roundTripFunc) { m.http.Transport = rt }

	for name, rt := range map[string]roundTripFunc{
		"network": func(*http.Request) (*http.Response, error) { return nil, errors.New("dial tcp: i/o timeout") },
		"5xx":     func(*http.Request) (*http.Response, error) { return reply(503, `down`), nil },
		"429":     func(*http.Request) (*http.Response, error) { return reply(429, `slow`), nil },
	} {
		serve(rt)
		if _, err := m.Handle(context.Background(), q); err == nil {
			t.Fatalf("%s: want an error", name)
		}
		if got := status(); got.Status != "connected" || got.History[0].Status != "error" {
			t.Fatalf("%s: status %q, history %+v", name, got.Status, got.History[0])
		}
	}

	serve(func(*http.Request) (*http.Response, error) { return reply(401, `no`), nil })
	if _, err := m.Handle(context.Background(), q); !errors.Is(err, errAuth) {
		t.Fatal(err)
	}
	if got := status().Status; got != "authorization_required" {
		t.Fatalf("auth failure: %q", got)
	}

	// A blip while the sign-in is already lost does not hide that.
	serve(func(*http.Request) (*http.Response, error) { return nil, errors.New("dial tcp: i/o timeout") })
	_, _ = m.Handle(context.Background(), q)
	if got := status().Status; got != "authorization_required" {
		t.Fatalf("network failure over auth failure: %q", got)
	}

	serve(func(*http.Request) (*http.Response, error) { return reply(200, `{"id":1}`), nil })
	if _, err := m.Handle(context.Background(), q); err != nil {
		t.Fatal(err)
	}
	if got := status(); got.Status != "connected" || got.VerifiedAt == nil {
		t.Fatalf("after success: %+v", got)
	}
}

func TestSlackRejectionCodesAreClassified(t *testing.T) {
	for _, code := range []string{"invalid_auth", "token_revoked", "not_authed", "account_inactive"} {
		if err := slackRejected(code); !errors.Is(err, errAuth) {
			t.Fatalf("%s: %v", code, err)
		}
	}
	for _, code := range []string{"ratelimited", "service_unavailable", "internal_error"} {
		if err := slackRejected(code); !transientFailure(err) || errors.Is(err, errAuth) {
			t.Fatalf("%s: %v", code, err)
		}
	}
	if err := slackRejected("channel_not_found"); transientFailure(err) || errors.Is(err, errAuth) {
		t.Fatal(err)
	}
	if _, mark := statusAfterFailure(slackRejected("channel_not_found")); mark {
		t.Fatal("a channel that is not there marks the account")
	}
	if status, mark := statusAfterFailure(slackRejected("missing_scope")); !mark || status != "error" {
		t.Fatalf("missing_scope: %q %v", status, mark)
	}
}
