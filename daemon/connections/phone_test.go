package connections

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/phonedata"
)

type fakePhone struct {
	change  func([]phonedata.Connected)
	dropped int
	forgot  int
	off     bool
	mu      sync.Mutex
	now     []phonedata.Connected
	asked   []string // kinds that were off when an agent called their tool
	block   chan struct{}
	err     error
}

func (f *fakePhone) OnChange(change func([]phonedata.Connected)) {
	f.change = func(list []phonedata.Connected) {
		f.mu.Lock()
		f.now = list
		f.mu.Unlock()
		change(list)
	}
	change(nil)
}
func (f *fakePhone) Connected() []phonedata.Connected {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}

func (f *fakePhone) Drop(...string) { f.dropped++ }

// Like the real one: said again, it changes nothing.
func (f *fakePhone) Enable(on bool) {
	if !on && !f.off {
		f.forgot++
	}
	f.off = !on
}
func (f *fakePhone) Off(_ context.Context, kind string) error {
	f.asked = append(f.asked, kind)
	return errors.New(kind + " is off")
}
func (f *fakePhone) Invoke(ctx context.Context, tool string, args map[string]any) ([]byte, error) {
	if f.block != nil {
		<-f.block
	}
	if f.err != nil {
		return nil, f.err
	}
	return []byte(`{"days":[{"date":"2026-03-10","steps":"` + phoneValue + `"}]}`), nil
}

// What the fake phone answers: words, so that no id or time in an account can hold it by accident, as they can a number.
const phoneValue = "steps the phone counted"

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
	if !strings.Contains(string(result.Result), phoneValue) {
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
	if raw, _ := json.Marshal(a); strings.Contains(string(raw), phoneValue) {
		t.Fatal("a value is in the account")
	}
}

// A tool of a kind nobody connected is known by its name alone, with an account or without one, and its call says how
// the kind is offered. The phone is not asked.
func TestAToolOfAKindThatIsOffSaysSo(t *testing.T) {
	m, phone := phoneFixture(t)
	call := func(id, tool string) error {
		_, err := m.Handle(context.Background(), Request{Action: "invoke", ID: id, Tool: tool, Arguments: json.RawMessage(`{}`)})
		return err
	}
	if err := call("", "sms_find"); err == nil || err.Error() != "sms is off" {
		t.Fatalf("nothing connected: %v", err)
	}
	phone.change(healthOn())
	id := phoneAccount(t, m).ID
	if err := call(id, "sms_find"); err == nil || err.Error() != "sms is off" {
		t.Fatalf("health connected: %v", err)
	}
	// Without an id the phone's account is found.
	if err := call("", "health"); err != nil {
		t.Fatal(err)
	}
	mustHandle(t, m, Request{Action: "disable", ID: id})
	if err := call(id, "sms_find"); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("the Extension is off: %v", err)
	}
	if err := call("", "no_such_tool"); err == nil || len(phone.asked) != 2 {
		t.Fatalf("%v, asked %v", err, phone.asked)
	}
}

// Who hears it may come after the phone, and what was connected while the Extension was off is news when it is turned on.
func TestWhoIsToldWhatThePhoneConnected(t *testing.T) {
	m, phone := phoneFixture(t)
	phone.change(healthOn())
	id := phoneAccount(t, m).ID
	heard := make(chan string, 10)
	next := func() string {
		select {
		case kind := <-heard:
			return kind
		case <-time.After(2 * time.Second):
			return "nothing"
		}
	}
	m.OnPhoneConnected(func(list []phonedata.Connected) {
		for _, c := range list {
			heard <- c.Kind
		}
	})
	if got := next(); got != "health" {
		t.Fatalf("at once: %s", got)
	}
	mustHandle(t, m, Request{Action: "disable", ID: id})
	phone.change([]phonedata.Connected{{KindState: phonedata.KindState{Kind: phonedata.KindSMS, Since: 2}, Device: "d1"}})
	m.TellPhoneConnected()
	time.Sleep(20 * time.Millisecond)
	if len(heard) != 0 {
		t.Fatal("told with the Extension off")
	}
	mustHandle(t, m, Request{Action: "enable", ID: id})
	if got := next(); got != "sms" {
		t.Fatalf("turned on: %s", got)
	}
	m.TellPhoneConnected()
	if got := next(); got != "sms" {
		t.Fatalf("again: %s", got)
	}
}
