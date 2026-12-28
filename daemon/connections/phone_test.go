package connections

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/phonedata"
)

type fakePhone struct {
	change  func([]phonedata.Connected)
	dropped int
	forgot  int
	off     bool
	block   chan struct{}
	err     error
}

func (f *fakePhone) OnChange(change func([]phonedata.Connected)) { f.change = change; change(nil) }
func (f *fakePhone) Drop(...string)                              { f.dropped++ }

// Like the real one: said again, it changes nothing.
func (f *fakePhone) Enable(on bool) {
	if !on && !f.off {
		f.forgot++
	}
	f.off = !on
}
func (f *fakePhone) Invoke(ctx context.Context, tool string, args map[string]any) ([]byte, error) {
	if f.block != nil {
		<-f.block
	}
	if f.err != nil {
		return nil, f.err
	}
	return []byte(`{"days":[{"date":"2026-03-10","steps":4321}]}`), nil
}

func healthOn() []phonedata.Connected {
	return []phonedata.Connected{{KindState: phonedata.KindState{Kind: phonedata.KindHealth, Since: 1}, Device: "d1", Model: "Pixel 8"}}
}

func phoneFixture(t *testing.T) (*Manager, *fakePhone) {
	t.Helper()
	m, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	phone := &fakePhone{}
	m.SetPhone(phone)
	return m, phone
}

func phoneAccount(t *testing.T, m *Manager) *Account {
	t.Helper()
	for _, a := range mustHandle(t, m, Request{Action: "list"}).Accounts {
		if a.Integration == "phone" {
			// The list carries no tools; the account itself does.
			return mustHandle(t, m, Request{Action: "get", ID: a.ID}).Account
		}
	}
	return nil
}

func TestThePhoneMakesAndEndsItsAccount(t *testing.T) {
	m, phone := phoneFixture(t)
	if phoneAccount(t, m) != nil {
		t.Fatal("an account before anything was connected")
	}
	// Only the phone connects, whoever asks: a client's Connect says where.
	for _, q := range []Request{
		{Action: "add", Input: &Input{Integration: "phone", Name: "x"}},
		{Action: "connect_start", Input: &Input{Integration: "phone"}},
	} {
		if _, err := m.Handle(context.Background(), q); err == nil || !strings.Contains(err.Error(), "on the phone itself") {
			t.Fatalf("%s: %v", q.Action, err)
		}
	}
	phone.change(healthOn())
	a := phoneAccount(t, m)
	if a == nil || a.Status != "connected" || !a.Enabled || a.Identity != "Pixel 8 · Health" || len(a.Tools) != 1 || !a.Tools[0].Allowed || a.Access.Read != "allowed" || a.Access.Write != "none" {
		t.Fatalf("account %+v", a)
	}
	result := mustHandle(t, m, Request{Action: "invoke", ID: a.ID, Tool: "health", Arguments: json.RawMessage(`{"kinds":["steps"]}`)})
	if !strings.Contains(string(result.Result), "4321") {
		t.Fatalf("result %s", result.Result)
	}
	phone.change(nil)
	if a := phoneAccount(t, m); a != nil {
		t.Fatalf("still there: %+v", a)
	}
}

func TestWhatThePersonSwitchedOffStaysOffWhenThePhoneReconnects(t *testing.T) {
	m, phone := phoneFixture(t)
	phone.change(healthOn())
	id := phoneAccount(t, m).ID
	mustHandle(t, m, Request{Action: "policy", ID: id, Tool: "health", Allowed: false})
	phone.change(healthOn())
	if phoneAccount(t, m).Tools[0].Allowed {
		t.Fatal("a blocked tool came back")
	}
	mustHandle(t, m, Request{Action: "policy", ID: id, Tool: "health", Allowed: true})
	mustHandle(t, m, Request{Action: "disable", ID: id})
	phone.change(healthOn())
	if a := phoneAccount(t, m); a.Enabled || phone.forgot != 1 || phone.dropped != 0 {
		t.Fatalf("switched off: %+v, forgot %d, dropped %d", a, phone.forgot, phone.dropped)
	}
	if _, err := m.Handle(context.Background(), Request{Action: "invoke", ID: id, Tool: "health"}); err == nil {
		t.Fatal("an account that is off answered")
	}
}

func TestDisconnectHereTellsThePhoneAndConnectingAgainWorks(t *testing.T) {
	m, phone := phoneFixture(t)
	phone.change(healthOn())
	mustHandle(t, m, Request{Action: "disconnect", ID: phoneAccount(t, m).ID})
	if phone.dropped != 1 {
		t.Fatalf("dropped %d", phone.dropped)
	}
	phone.change(healthOn())
	if a := phoneAccount(t, m); a == nil || a.Status != "connected" || !a.Enabled || !a.Tools[0].Allowed {
		t.Fatalf("connected again: %+v", a)
	}
}

func TestAWaitingPhoneHoldsNothingAndTheHistoryHoldsNoValue(t *testing.T) {
	m, phone := phoneFixture(t)
	phone.change(healthOn())
	id := phoneAccount(t, m).ID
	phone.block = make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := m.Handle(context.Background(), Request{Action: "invoke", ID: id, Tool: "health"})
		done <- err
	}()
	time.Sleep(50 * time.Millisecond)
	listed := make(chan error, 1)
	go func() { _, err := m.Handle(context.Background(), Request{Action: "get", ID: id}); listed <- err }()
	select {
	case err := <-listed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("a question to the phone held the manager")
	}
	close(phone.block)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	phone.block, phone.err = nil, &phonedata.Error{Code: phonedata.CodeAway, Message: "The phone is not reachable right now."}
	if _, err := m.Handle(context.Background(), Request{Action: "invoke", ID: id, Tool: "health"}); !errors.Is(err, phone.err) {
		t.Fatal(err)
	}
	a := phoneAccount(t, m)
	if len(a.History) != 2 || a.History[0].Message == "" || a.Status != "connected" {
		t.Fatalf("history %+v, status %s", a.History, a.Status)
	}
	if raw, _ := json.Marshal(a); strings.Contains(string(raw), "4321") {
		t.Fatal("a value is in the account")
	}
}
