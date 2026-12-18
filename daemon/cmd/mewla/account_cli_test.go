package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/account"
	"github.com/daoleno/mewla/daemon/remote"
)

type quietDNS struct{}

func (quietDNS) SetTXT(context.Context, string, string) error   { return nil }
func (quietDNS) ClearTXT(context.Context, string, string) error { return nil }
func (quietDNS) SetA(context.Context, string, string) error     { return nil }
func (quietDNS) ClearA(context.Context, string) error           { return nil }

// codeMailer hands each code it sends to whoever waits for it.
type codeMailer struct {
	mu    sync.Mutex
	codes chan string
	to    []string
}

func (m *codeMailer) Send(_ context.Context, to, _, body string) error {
	m.mu.Lock()
	m.to = append(m.to, to)
	m.mu.Unlock()
	m.codes <- regexp.MustCompile(`\d{6}`).FindString(body)
	return nil
}

// startAccountService runs the real account service with an email method.
func startAccountService(t *testing.T) (*httptest.Server, *codeMailer) {
	t.Helper()
	store, err := account.OpenStore(filepath.Join(t.TempDir(), "account.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	mailer := &codeMailer{codes: make(chan string, 4)}
	var service *account.Service
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { service.Handler().ServeHTTP(w, r) }))
	t.Cleanup(server.Close)
	fake := &account.FakeProvider{VerificationURI: server.URL + "/device/dev", Interval: time.Second}
	service, err = account.New(account.Config{
		Store: store, Identity: fake, DeviceHandler: fake, DNS: quietDNS{}, GrantKey: key,
		ClientDomain: "m.example.test", Relays: []account.Relay{{Name: "main", ControlAddress: "127.0.0.1:1", ControlServerName: "relay.test"}},
		PublicURL: server.URL, DeviceVerificationURI: fake.VerificationURI, Mailer: mailer,
	})
	if err != nil {
		t.Fatal(err)
	}
	return server, mailer
}

// TestEmailLoginInTheTerminal signs a computer with no browser in by a code
// typed in the terminal, then lists its account's methods.
func TestEmailLoginInTheTerminal(t *testing.T) {
	server, mailer := startAccountService(t)
	stateDir := t.TempDir()
	input, typing := io.Pipe()
	go func() {
		// The person types a wrong code, then the one in the email.
		code := <-mailer.codes
		wrong := "000000"
		if code == wrong {
			wrong = "111111"
		}
		_, _ = io.WriteString(typing, wrong+"\n"+code+"\n")
	}()
	var out bytes.Buffer
	config, err := remoteLogin(context.Background(), &out, stateDir, remoteLoginOptions{
		serviceURL: server.URL, email: "Pat@Example.com", input: input,
	})
	if err != nil {
		t.Fatalf("login: %v\n%s", err, out.String())
	}
	if config.Machine.AccountLogin != "pat@example.com" || config.Machine.Provider != "email" {
		t.Fatalf("machine = %+v", config.Machine)
	}
	for _, want := range []string{"A code went to Pat@Example.com.", "That code isn't right."} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("terminal lacks %q:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "Open:") {
		t.Fatalf("an email sign-in showed the page:\n%s", out.String())
	}

	out.Reset()
	if err := runAccountCommand([]string{"-state-dir", stateDir}, &out); err != nil {
		t.Fatalf("account: %v", err)
	}
	if !strings.Contains(out.String(), "Mewla account pat@example.com") || !strings.Contains(out.String(), "Email    pat@example.com") {
		t.Fatalf("account output:\n%s", out.String())
	}
	out.Reset()
	if err := runAccountCommand([]string{"remove", "email", "-state-dir", stateDir}, &out); err == nil || !strings.Contains(err.Error(), "at least one") {
		t.Fatalf("removing the last method = %v", err)
	}
}

// TestLoginShowsTheChosenMethodPage opens the page on the asked method.
func TestLoginShowsTheChosenMethodPage(t *testing.T) {
	start := remote.LoginStart{UserCode: "ABCD-EFGH", VerificationURI: "https://connect.example/device",
		VerificationURIComplete: "https://connect.example/device?user_code=ABCD-EFGH", Methods: []string{"google", "github", "email"}}
	if got := signInPage(start, "google"); got != "https://connect.example/device?user_code=ABCD-EFGH&method=google" {
		t.Fatalf("page = %s", got)
	}
	if got := signInPage(start, "apple"); got != start.VerificationURIComplete {
		t.Fatalf("an unoffered method = %s", got)
	}
	var out bytes.Buffer
	showSignIn(&out, start, "", false, "Sign in.")
	if !strings.Contains(out.String(), "With:  Google, GitHub or email") {
		t.Fatalf("terminal:\n%s", out.String())
	}
}
