package connections

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
)

// slackThread answers auth.test as a working token and every thread read with
// the given Web API answer.
type slackThread struct{ answer string }

func (s *slackThread) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Path == "/api/conversations.replies" {
		return reply(200, s.answer), nil
	}
	res := reply(200, `{"ok":true,"team":"Team","user":"paul","user_id":"U1"}`)
	res.Header.Set("X-OAuth-Scopes", strings.Join(slackReadScopes, ","))
	return res, nil
}

func slackAccount(t *testing.T) (*Manager, *Account, *slackThread) {
	t.Helper()
	wire := &slackThread{}
	m := testManager(t, wire.RoundTrip)
	a := mustHandle(t, m, Request{Action: "add", Input: &Input{Integration: "slack", Name: "S", Credential: slackTestToken}}).Account
	return m, a, wire
}

func readThread(m *Manager, id string) error {
	_, err := m.Handle(context.Background(), Request{Action: "invoke", ID: id, Tool: "thread_replies", Arguments: json.RawMessage(`{"query":{"channel":"C1","ts":"1.0"}}`)})
	return err
}

func accountStatus(t *testing.T, m *Manager, id string) *Account {
	t.Helper()
	return mustHandle(t, m, Request{Action: "get", ID: id}).Account
}

// One call's "that thread does not exist" says nothing about the account: its
// status stays as it was, the call alone reports the answer, and the words
// say what happened rather than sending the person to check authorization.
func TestRequestLevelAnswersLeaveTheAccountConnected(t *testing.T) {
	for code, want := range map[string]string{
		"thread_not_found":    "that thread does not exist",
		"channel_not_found":   "that channel does not exist",
		"message_not_found":   "that message does not exist",
		"file_not_found":      "that file does not exist",
		"invalid_arguments":   "invalid_arguments",
		"not_in_channel":      "not_in_channel",
		"some_new_slack_code": "some_new_slack_code",
	} {
		m, a, wire := slackAccount(t)
		wire.answer = `{"ok":false,"error":"` + code + `"}`
		err := readThread(m, a.ID)
		if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "("+code+")") {
			t.Fatalf("%s: %v", code, err)
		}
		if strings.Contains(err.Error(), "authorization") || errors.Is(err, errAuth) {
			t.Fatalf("%s sends the person to authorization: %v", code, err)
		}
		if got := accountStatus(t, m, a.ID); got.Status != "connected" {
			t.Fatalf("%s marked the account %q", code, got.Status)
		}
	}
	m, a, wire := slackAccount(t)
	wire.answer = `{"ok":false}`
	if err := readThread(m, a.ID); err == nil || strings.Contains(err.Error(), "authorization") || accountStatus(t, m, a.ID).Status != "connected" {
		t.Fatalf("an answer without a code: %v", err)
	}
}

// The same holds for plain HTTP answers: a missing page, a bad request or a
// refused one is that call's answer.
func TestRequestLevelHTTPAnswersLeaveTheAccountConnected(t *testing.T) {
	for _, status := range []int{400, 403, 404, 409, 410, 422} {
		m := testManager(t, func(*http.Request) (*http.Response, error) { return reply(200, `{"id":1,"name":"alice"}`), nil })
		a := addNotion(t, m, "personal", "secret")
		m.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) { return reply(status, `{}`), nil })
		var got StatusError
		if _, err := m.Handle(context.Background(), Request{Action: "invoke", ID: a.ID, Tool: "get_me"}); !errors.As(err, &got) || got.Status != status {
			t.Fatalf("%d: %v", status, err)
		}
		if st := accountStatus(t, m, a.ID).Status; st != "connected" {
			t.Fatalf("HTTP %d marked the account %q", status, st)
		}
	}
}

// What does change the account: a lost sign-in, a missing scope. A later
// success clears either, and the reason with it.
func TestAccountLevelAnswersMarkTheAccountAndASuccessClearsIt(t *testing.T) {
	m, a, wire := slackAccount(t)
	for code, want := range map[string]string{"invalid_auth": "authorization_required", "token_revoked": "authorization_required", "account_inactive": "authorization_required", "missing_scope": "error"} {
		wire.answer = `{"ok":false,"error":"` + code + `"}`
		if err := readThread(m, a.ID); err == nil {
			t.Fatalf("%s: want an error", code)
		}
		got := accountStatus(t, m, a.ID)
		if got.Status != want {
			t.Fatalf("%s: status %q, want %q", code, got.Status, want)
		}
		if want == "error" && !strings.Contains(got.StatusReason, "Reconnect Slack") || got.Unavailable != "" {
			t.Fatalf("%s: Extensions would not show the cause: %q / %q", code, got.StatusReason, got.Unavailable)
		}
		// A request-level answer afterwards does not hide it, nor heal it.
		wire.answer = `{"ok":false,"error":"thread_not_found"}`
		_ = readThread(m, a.ID)
		if now := accountStatus(t, m, a.ID).Status; now != want {
			t.Fatalf("%s then thread_not_found: %q, want %q", code, now, want)
		}
		wire.answer = `{"ok":true,"messages":[]}`
		if err := readThread(m, a.ID); err != nil {
			t.Fatal(err)
		}
		if healed := accountStatus(t, m, a.ID); healed.Status != "connected" || healed.StatusReason != "" || healed.VerifiedAt == nil {
			t.Fatalf("%s: after success %+v", code, healed)
		}
	}
}
