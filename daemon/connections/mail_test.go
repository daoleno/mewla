package connections

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

type fakeMail struct {
	signedIn bool
	off      int
	on       int
	health   string
	calls    []string
	block    chan struct{}
}

func (f *fakeMail) SignedIn() bool { return f.signedIn }

func (f *fakeMail) TurnedOff() { f.off++ }

func (f *fakeMail) TurnedOn() { f.on++ }

func (f *fakeMail) Health() string { return f.health }

func (f *fakeMail) Invoke(ctx context.Context, tool string, args map[string]any) ([]byte, error) {
	f.calls = append(f.calls, tool)
	if tool == "wait_for_mail" && f.block != nil {
		select {
		case <-f.block:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return json.Marshal(map[string]any{"tool": tool, "args": args})
}

func TestMailTurnsOnWithOneTapAndRoutesItsTools(t *testing.T) {
	m, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// Before the daemon connects the runtime, Mail cannot be turned on.
	if _, err := m.Handle(context.Background(), Request{Action: "add", Input: &Input{Integration: "mail"}}); err == nil {
		t.Fatal("added Mail without a runtime")
	}
	backend := &fakeMail{}
	m.SetMail(backend)
	// Not signed in: the app is told to sign in first.
	_, err = m.Handle(context.Background(), Request{Action: "add", Input: &Input{Integration: "mail"}})
	if err == nil || !strings.HasPrefix(err.Error(), "mail_signin_required") {
		t.Fatalf("add while signed out: %v", err)
	}
	backend.signedIn = true
	added := mustHandle(t, m, Request{Action: "add", Input: &Input{Integration: "mail"}})
	if added.Account == nil || added.Account.Integration != "mail" || added.Account.Status != "connected" {
		t.Fatalf("added %+v", added.Account)
	}
	for _, tool := range added.Account.Tools {
		if !tool.Allowed {
			t.Fatalf("tool %s is off after turning Mail on", tool.Name)
		}
	}
	// Turning it on again keeps the one account.
	again := mustHandle(t, m, Request{Action: "add", Input: &Input{Integration: "mail"}})
	if again.Account.ID != added.Account.ID {
		t.Fatalf("second account %s, want %s", again.Account.ID, added.Account.ID)
	}

	result := mustHandle(t, m, Request{Action: "invoke", ID: added.Account.ID, Tool: "create_mailbox", Arguments: json.RawMessage(`{"for":"sign-up"}`)})
	if !strings.Contains(string(result.Result), `"for":"sign-up"`) {
		t.Fatalf("create result %s", result.Result)
	}

	// A long wait runs outside the manager lock: other calls go on meanwhile.
	backend.block = make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := m.Handle(context.Background(), Request{Action: "invoke", ID: added.Account.ID, Tool: "wait_for_mail", Arguments: json.RawMessage(`{"address":"a-b@mewlamail.com","wait_s":300}`)})
		done <- err
	}()
	time.Sleep(100 * time.Millisecond)
	listed := make(chan error, 1)
	go func() {
		_, err := m.Handle(context.Background(), Request{Action: "list"})
		listed <- err
	}()
	select {
	case err := <-listed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("a waiting Mail call held the manager")
	}
	close(backend.block)
	if err := <-done; err != nil {
		t.Fatalf("wait: %v", err)
	}
	if _, err := m.Handle(context.Background(), Request{Action: "invoke", ID: added.Account.ID, Tool: "send_mail", Arguments: json.RawMessage(`{}`)}); err == nil {
		t.Fatal("an unknown tool ran")
	} else if errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}

func TestAnOlderAppsConnectTurnsMailOn(t *testing.T) {
	dir := t.TempDir()
	m, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	backend := &fakeMail{}
	m.SetMail(backend)
	// An app from before Mail sends Connect as a sign-in flow.
	start := Request{Action: "connect_start", Input: &Input{Integration: "mail"}}
	if _, err := m.Handle(context.Background(), start); err == nil || !strings.HasPrefix(err.Error(), "mail_signin_required") {
		t.Fatalf("connect_start while signed out: %v", err)
	}
	backend.signedIn = true
	got := mustHandle(t, m, start)
	if got.Flow == nil || got.Flow.Status != "connected" || got.Account == nil || got.Flow.AccountID != got.Account.ID || got.Account.Integration != "mail" {
		t.Fatalf("connect_start: flow %+v account %+v", got.Flow, got.Account)
	}
	if on, err := MailOn(dir); err != nil || !on {
		t.Fatalf("MailOn after connect_start: %v %v", on, err)
	}
}

func TestTurningMailOffTellsTheRuntime(t *testing.T) {
	m, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	backend := &fakeMail{signedIn: true}
	m.SetMail(backend)
	// Every paired app hears it, whoever turned it on or off (an open Agent Mail page shows what is true).
	var told []bool
	m.SetChanged(func(r Response) {
		for _, a := range r.Accounts {
			if a.Integration == "mail" {
				told = append(told, a.Enabled && a.Status != "disconnected")
			}
		}
	})
	added := mustHandle(t, m, Request{Action: "add", Input: &Input{Integration: "mail"}})
	mustHandle(t, m, Request{Action: "disable", ID: added.Account.ID})
	if backend.off != 1 {
		t.Fatalf("off after disable: %d", backend.off)
	}
	mustHandle(t, m, Request{Action: "enable", ID: added.Account.ID})
	if backend.off != 1 {
		t.Fatalf("turning on told the runtime it was off: %d", backend.off)
	}
	// On (the first time, and again) starts fetching at once.
	if backend.on != 2 {
		t.Fatalf("on told %d times, want 2 (add, enable)", backend.on)
	}
	mustHandle(t, m, Request{Action: "disconnect", ID: added.Account.ID})
	if backend.off != 2 {
		t.Fatalf("off after disconnect: %d", backend.off)
	}
	if want := []bool{true, false, true, false}; !equalBools(told, want) {
		t.Fatalf("told %v, want %v (add, disable, enable, disconnect)", told, want)
	}
}

func equalBools(a, b []bool) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// A computer that turned Mail on before the name was chosen shows Agent Mail after the update, and the file
// is rewritten once so the next start has nothing to change.
func TestMailAccountSavedUnderTheOldNameShowsTheNewOne(t *testing.T) {
	dir := t.TempDir()
	m, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	backend := &fakeMail{signedIn: true}
	m.SetMail(backend)
	added := mustHandle(t, m, Request{Action: "add", Input: &Input{Integration: "mail"}})
	if added.Account.Name != MailName || MailName != "Agent Mail" {
		t.Fatalf("a new account is named %q, want Agent Mail", added.Account.Name)
	}
	m.mu.Lock()
	m.records[added.Account.ID].Account.Name = "Mail"
	err = m.save()
	m.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	again, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := again.records[added.Account.ID].Account.Name; got != MailName {
		t.Fatalf("after the update the account is named %q", got)
	}
	third, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	if third.renameMail() {
		t.Fatal("the new name was not saved")
	}
}

// On is not Connected while no mail can come: Agent Mail's account says why in
// the words every Extension uses, and every paired app hears the change. Its
// tools still answer (the page reads its addresses to offer Sign in).
func TestMailAccountSaysItsHealth(t *testing.T) {
	m, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	backend := &fakeMail{signedIn: true}
	m.SetMail(backend)
	var told []string
	m.SetChanged(func(r Response) {
		for _, a := range r.Accounts {
			if a.Integration == "mail" {
				told = append(told, a.Status+"|"+a.Unavailable)
			}
		}
	})
	added := mustHandle(t, m, Request{Action: "add", Input: &Input{Integration: "mail"}})
	status := func() string {
		for _, a := range mustHandle(t, m, Request{Action: "list"}).Accounts {
			if a.ID == added.Account.ID {
				return a.Status + "|" + a.Unavailable
			}
		}
		return "missing"
	}
	if got := status(); got != "connected|" {
		t.Fatalf("healthy = %q", got)
	}
	backend.health = "signed_out"
	m.MailChanged()
	if got := status(); got != "authorization_required|" {
		t.Fatalf("signed out = %q", got)
	}
	if _, err := m.Handle(context.Background(), Request{Action: "invoke", ID: added.Account.ID, Tool: "list_mailboxes"}); err != nil {
		t.Fatalf("its page can't read that it is signed out: %v", err)
	}
	backend.health = "unreachable"
	m.MailChanged()
	if got := status(); got != "error|"+MailUnreachable {
		t.Fatalf("unreachable = %q", got)
	}
	if _, err := m.Handle(context.Background(), Request{Action: "invoke", ID: added.Account.ID, Tool: "list_mailboxes"}); err != nil {
		t.Fatalf("its tools stop answering while unreachable: %v", err)
	}
	backend.health = ""
	m.MailChanged()
	m.MailChanged() // nothing changed: nothing told
	want := []string{"connected|", "authorization_required|", "error|" + MailUnreachable, "connected|"}
	if strings.Join(told, ",") != strings.Join(want, ",") {
		t.Fatalf("told %v, want %v", told, want)
	}
}
