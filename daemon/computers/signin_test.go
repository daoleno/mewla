package computers_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/account"
	"github.com/daoleno/mewla/daemon/computers"
	"github.com/daoleno/mewla/daemon/link"
	"github.com/daoleno/mewla/daemon/remote"
)

type noDNS struct{}

func (noDNS) SetTXT(context.Context, string, string) error   { return nil }
func (noDNS) ClearTXT(context.Context, string, string) error { return nil }
func (noDNS) SetA(context.Context, string, string) error     { return nil }
func (noDNS) ClearA(context.Context, string) error           { return nil }

// accountService is the Mewla account service with its fake device page.
type accountService struct {
	t    *testing.T
	url  string
	fake *account.FakeProvider
}

func newAccountService(t *testing.T) *accountService {
	t.Helper()
	store, err := account.OpenStore(filepath.Join(t.TempDir(), "account.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	_, grantKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	fake := &account.FakeProvider{Interval: time.Second, Now: time.Now}
	service, err := account.New(account.Config{
		Store: store, Identity: fake, DNS: noDNS{}, GrantKey: grantKey,
		ClientDomain:  "link.example.com",
		Relays:        []account.Relay{{Name: "eu", ControlAddress: "relay.example.com:8443", ControlServerName: "relay.example.com"}},
		DeviceHandler: fake,
	})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(service.Handler())
	t.Cleanup(server.Close)
	fake.VerificationURI = server.URL + "/device/dev"
	return &accountService{t: t, url: server.URL, fake: fake}
}

// signIn signs c in as username the way a person does: the device page.
func (s *accountService) signIn(c *computer, username string) {
	s.t.Helper()
	client, err := remote.NewClient(s.url, "", c.auth)
	if err != nil {
		s.t.Fatal(err)
	}
	identity, err := link.LoadOrCreateTransportIdentity(c.auth.StorageDir(), nil)
	if err != nil {
		s.t.Fatal(err)
	}
	ctx := context.Background()
	start, err := client.StartLogin(ctx, c.name, identity.RouteID)
	if err != nil {
		s.t.Fatal(err)
	}
	response, err := http.PostForm(s.url+"/device/dev", url.Values{"user_code": {start.UserCode}, "username": {username}})
	if err != nil {
		s.t.Fatal(err)
	}
	response.Body.Close()
	var machine remote.Machine
	eventually(s.t, "device sign-in", func() bool {
		machine, err = client.PollLogin(ctx, start.LoginID)
		return err == nil
	})
	if err := remote.SaveConfig(c.auth.StorageDir(), remote.Config{ServiceURL: s.url, RemoteAccess: true, Machine: machine}); err != nil {
		s.t.Fatal(err)
	}
}

// The owner asked (12-11) why only he can sign a new computer in: the device
// page needs his session. A computer already signed in approves the sign-in
// of a computer it is paired with, with its own credential: no browser, no
// person; the phone hears of it, and asking again is the same sign-in.
func TestASignedInComputerSignsInAPairedComputer(t *testing.T) {
	t.Cleanup(computers.FastTimings())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	service := newAccountService(t)
	linux := newComputer(t, ctx, "linux")
	mac := newComputer(t, ctx, "mac")
	p := pairPhone(t, linux, mac)
	connectWithPhone(t, p, linux, mac)
	letUse(t, p, linux, mac)
	eventually(t, "channel up", func() bool { return linux.peer("mac").Online })

	if _, err := linux.manager.SignInComputer(ctx, "mac", ""); err == nil || !strings.Contains(err.Error(), "not signed in") {
		t.Fatalf("a signed-out computer approves nothing, got %v", err)
	}
	service.signIn(linux, "alice")

	result, err := linux.manager.SignInComputer(ctx, "mac", "studio")
	if err != nil {
		t.Fatal(err)
	}
	if !result.Finished || result.Account != "alice" || !strings.Contains(result.Address, "studio") {
		t.Fatalf("sign-in = %+v, want finished as alice at a studio address", result)
	}
	config, ok, err := remote.LoadRemote(mac.auth.StorageDir())
	if err != nil || !ok || config.Machine.AccountLogin != "alice" || !config.RemoteAccess {
		t.Fatalf("mac's remote access = %+v %v %v, want on as alice", config, ok, err)
	}
	linux.mu.Lock()
	notices := strings.Join(linux.notices, "\n")
	linux.mu.Unlock()
	if !strings.Contains(notices, "mac joined your Mewla account") {
		t.Fatalf("the phone was not told: %q", notices)
	}

	again, err := linux.manager.SignInComputer(ctx, "mac", "")
	if err != nil || !again.Already {
		t.Fatalf("asked again = %+v %v, want already signed in", again, err)
	}
}

// Only into the approver's own account: a computer signed in as someone else
// stays theirs, and a computer that does not let this one use it is not asked.
func TestSigningInAPairedComputerStaysInItsScope(t *testing.T) {
	t.Cleanup(computers.FastTimings())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	service := newAccountService(t)
	linux := newComputer(t, ctx, "linux")
	mac := newComputer(t, ctx, "mac")
	p := pairPhone(t, linux, mac)
	connectWithPhone(t, p, linux, mac)
	eventually(t, "channel up", func() bool { return linux.peer("mac").Online })
	service.signIn(linux, "alice")

	if _, err := linux.manager.SignInComputer(ctx, "mac", ""); err == nil {
		t.Fatal("a computer that did not allow this one was signed in")
	}
	letUse(t, p, linux, mac)
	service.signIn(mac, "bob")
	if _, err := linux.manager.SignInComputer(ctx, "mac", ""); err == nil || !strings.Contains(err.Error(), "another account") {
		t.Fatalf("a computer of another account: %v, want refused", err)
	}
	if config, _, _ := remote.LoadRemote(mac.auth.StorageDir()); config.Machine.AccountLogin != "bob" {
		t.Fatalf("mac moved to %q", config.Machine.AccountLogin)
	}
}

// 12-11: asks repeated over a dropping link each started a sign-in on the
// mini (F36) until the service refused the address. Asking again while one is
// pending answers that one.
func TestAskingASignInAgainAnswersThePendingOne(t *testing.T) {
	t.Cleanup(computers.FastTimings())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	service := newAccountService(t)
	linux := newComputer(t, ctx, "linux")
	mac := newComputer(t, ctx, "mac")
	p := pairPhone(t, linux, mac)
	connectWithPhone(t, p, linux, mac)
	letUse(t, p, linux, mac)
	eventually(t, "channel up", func() bool { return linux.peer("mac").Online })
	key, _, err := linux.manager.PeerKey("mac")
	if err != nil {
		t.Fatal(err)
	}
	ask := computers.SignInRequest{ServiceURL: service.url}
	var first, second computers.SignInState
	if err := linux.manager.Call(ctx, key, "account.signin", ask, &first); err != nil {
		t.Fatal(err)
	}
	if err := linux.manager.Call(ctx, key, "account.signin", ask, &second); err != nil {
		t.Fatal(err)
	}
	if first.LoginID == "" || second.LoginID != first.LoginID || first.DaemonPublicKey != mac.auth.PublicKeyHex() {
		t.Fatalf("asked twice: %+v then %+v, want one sign-in with mac's key", first, second)
	}
	var confirm computers.SignInState
	if err := linux.manager.Call(ctx, key, "account.signin", computers.SignInRequest{ServiceURL: service.url, Confirm: true}, &confirm); err != nil || confirm.LoginID != first.LoginID {
		t.Fatalf("confirm = %+v %v", confirm, err)
	}
}
