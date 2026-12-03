package connections

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"pgregory.net/rapid"
)

// Bug 98756e139: a call that got no answer (a network blip, a timeout) or a
// 5xx/429 marked the account "error", as if the account were at fault, and it
// stayed so. Property: over any sequence of call outcomes, the account's status
// after each call is decided by the last outcome that says something about
// the account: a success is connected, a 401 is authorization_required, any
// other refusal (4xx) is error; no answer, a timeout, a 5xx or a 429 leave it
// as it was.
func TestPropTransientFailureLeavesAccountStatus(t *testing.T) {
	type outcome struct {
		name      string
		status    int   // HTTP status, 0 for no answer
		err       error // transport error when status is 0
		transient bool
		want      string
	}
	outcomes := []outcome{
		{name: "ok", status: 200, want: "connected"},
		{name: "unauthorized", status: 401, want: "authorization_required"},
		{name: "400", status: 400, want: "error"},
		{name: "422", status: 422, want: "error"},
		{name: "network", err: errors.New("dial tcp: i/o timeout"), transient: true},
		{name: "reset", err: errors.New("read tcp: connection reset by peer"), transient: true},
		{name: "timeout", err: context.DeadlineExceeded, transient: true},
		{name: "429", status: 429, transient: true},
	}
	for code := 500; code <= 504; code++ {
		outcomes = append(outcomes, outcome{name: fmt.Sprint(code), status: code, transient: true})
	}
	m := testManager(t, func(*http.Request) (*http.Response, error) { return reply(200, `{"id":1,"name":"alice"}`), nil })
	a := addNotion(t, m, "personal", "secret")
	rapid.Check(t, func(rt *rapid.T) {
		// Each sequence starts from a call that worked.
		m.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) { return reply(200, `{"id":1,"name":"alice"}`), nil })
		if _, err := m.Handle(context.Background(), Request{Action: "invoke", ID: a.ID, Tool: "get_me"}); err != nil {
			rt.Fatalf("first call: %v", err)
		}
		want := "connected"
		steps := rapid.IntRange(1, 6).Draw(rt, "steps")
		for i := 0; i < steps; i++ {
			o := rapid.SampledFrom(outcomes).Draw(rt, fmt.Sprintf("outcome%d", i))
			m.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
				if o.status == 0 {
					return nil, o.err
				}
				return reply(o.status, `{"id":1,"name":"alice"}`), nil
			})
			_, _ = m.Handle(context.Background(), Request{Action: "invoke", ID: a.ID, Tool: "get_me"})
			if !o.transient {
				want = o.want
			}
			got, err := m.Handle(context.Background(), Request{Action: "get", ID: a.ID})
			if err != nil {
				rt.Fatalf("get: %v", err)
			}
			if got.Account.Status != want {
				rt.Fatalf("after %s (step %d): status %q, want %q", o.name, i, got.Account.Status, want)
			}
		}
	})
}
