package mailsvc_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"net/http/httptest"
	"net/smtp"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/agentmail"
	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/linkproto"
	"github.com/daoleno/mewla/daemon/mailsvc"
)

const domain = "mail.test"

type harness struct {
	store    *mailsvc.Store
	t        *testing.T
	service  *mailsvc.Service
	api      *httptest.Server
	smtpAddr string
	grantKey ed25519.PrivateKey
	now      atomic.Int64
}

func newHarness(t *testing.T, mutate ...func(*mailsvc.Config)) *harness {
	t.Helper()
	h := &harness{t: t}
	h.now.Store(time.Now().UnixMilli())
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	h.grantKey = private
	store, err := mailsvc.OpenStore(filepath.Join(t.TempDir(), "mail.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	h.store = store
	config := mailsvc.Config{
		Store:     store,
		Domain:    domain,
		GrantKeys: []ed25519.PublicKey{public},
		Now:       func() time.Time { return time.UnixMilli(h.now.Load()) },
		Logf:      t.Logf,
	}
	for _, m := range mutate {
		m(&config)
	}
	h.service, err = mailsvc.New(config)
	if err != nil {
		t.Fatal(err)
	}
	h.api = httptest.NewServer(h.service.Handler())
	t.Cleanup(h.api.Close)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := mailsvc.NewSMTPServer(h.service, mailsvc.SMTPConfig{Hostname: "mx." + domain})
	go func() { _ = server.Serve(mailsvc.LimitListener(listener, 20, 5)) }()
	t.Cleanup(func() { _ = server.Close() })
	h.smtpAddr = listener.Addr().String()
	return h
}

// grants issues route grants on the service's clock, as the account service
// would.
type grants struct {
	h       *harness
	key     string
	account string
	machine string
}

func (g grants) Grant(context.Context) (string, error) {
	now := time.UnixMilli(g.h.now.Load())
	return linkproto.SignRouteGrant(g.h.grantKey, linkproto.RouteGrant{
		AccountID: g.account, MachineID: g.machine, RouteID: strings.Repeat("a", 32), Label: "test-box",
		DaemonPublicKey: g.key, IssuedAtMS: now.UnixMilli(), ExpiresAtMS: now.Add(time.Hour).UnixMilli(),
	})
}

func (h *harness) computer(account, machine string) *agentmail.Client {
	h.t.Helper()
	manager, err := auth.NewManager(h.t.TempDir())
	if err != nil {
		h.t.Fatal(err)
	}
	return &agentmail.Client{
		BaseURL: h.api.URL,
		Auth:    manager,
		Grants:  grants{h: h, key: manager.PublicKeyHex(), account: account, machine: machine},
	}
}

func (h *harness) send(from string, to []string, body string) error {
	return smtp.SendMail(h.smtpAddr, nil, from, to, []byte(body))
}

func message(to, subject, text string) string {
	return "From: Example <noreply@sender.test>\r\nTo: " + to + "\r\nSubject: " + subject +
		"\r\nMessage-ID: <1@sender.test>\r\n\r\n" + text + "\r\n"
}

func TestMailArrivesAtItsComputerAndOnlyThere(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	mine := h.computer("acct-1", "machine-1")
	other := h.computer("acct-1", "machine-2")

	box, err := mine.Create(ctx, "Sign up: 0G!", 0)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(box.Address, "sign-up-0g-") || !strings.HasSuffix(box.Address, "@"+domain) {
		t.Fatalf("address %q", box.Address)
	}
	if got := time.UnixMilli(box.ExpiresAt).Sub(time.UnixMilli(box.CreatedAt)); got != mailsvc.DefaultMailboxTTL {
		t.Fatalf("default lifetime %s", got)
	}

	// A held request returns as soon as the mail is stored.
	type result struct {
		messages []agentmail.Fetched
		err      error
	}
	done := make(chan result, 1)
	go func() {
		messages, err := mine.Inbox(ctx, 20*time.Second)
		done <- result{messages, err}
	}()
	time.Sleep(200 * time.Millisecond)
	// Upper case and a plus part reach the same mailbox.
	plus := strings.Replace(strings.ToUpper(box.Address), "@", "+news@", 1)
	if err := h.send("bounce@sender.test", []string{plus}, message(box.Address, "Your code", "Code: 482913")); err != nil {
		t.Fatalf("send: %v", err)
	}
	var got result
	select {
	case got = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("held inbox request did not return on delivery")
	}
	if got.err != nil || len(got.messages) != 1 {
		t.Fatalf("inbox = %+v, %v", got.messages, got.err)
	}
	fetched := got.messages[0]
	if fetched.Address != box.Address || fetched.MailFrom != "bounce@sender.test" {
		t.Fatalf("fetched %+v", fetched)
	}
	raw := string(fetched.Raw)
	if !strings.HasPrefix(raw, "Received: from ") || !strings.Contains(raw, "Code: 482913") {
		t.Fatalf("raw message:\n%s", raw)
	}

	// The other computer of the same account sees nothing of it.
	if messages, err := other.Inbox(ctx, 0); err != nil || len(messages) != 0 {
		t.Fatalf("other computer inbox = %d, %v", len(messages), err)
	}
	if err := other.Release(ctx, box.Address); !isCode(err, "no_mailbox") {
		t.Fatalf("other computer released it: %v", err)
	}

	// Until acked it is handed out again; after, it is gone from the service.
	if again, _ := mine.Inbox(ctx, 0); len(again) != 1 {
		t.Fatalf("unacked message handed out %d times", len(again))
	}
	if err := mine.Ack(ctx, []string{fetched.ID}); err != nil {
		t.Fatal(err)
	}
	if again, _ := mine.Inbox(ctx, 0); len(again) != 0 {
		t.Fatalf("acked message still waiting")
	}
}

func TestReleasedOrUnknownAddressIsRefusedAtRcpt(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	mine := h.computer("acct-1", "machine-1")
	box, err := mine.Create(ctx, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	local := strings.TrimSuffix(box.Address, "@"+domain)
	if len(local) != 10 {
		t.Fatalf("random local part %q", local)
	}
	for _, to := range []string{"nobody@" + domain, local + "@elsewhere.test"} {
		if err := h.send("a@sender.test", []string{to}, message(to, "x", "y")); !isSMTP(err, "550") {
			t.Fatalf("send to %s: %v (want 550)", to, err)
		}
	}
	if err := h.send("a@sender.test", []string{box.Address}, message(box.Address, "before", "y")); err != nil {
		t.Fatal(err)
	}
	if err := mine.Release(ctx, box.Address); err != nil {
		t.Fatal(err)
	}
	if err := h.send("a@sender.test", []string{box.Address}, message(box.Address, "after", "y")); !isSMTP(err, "550") {
		t.Fatalf("send after release: %v (want 550)", err)
	}
	// What waited is dropped with the mailbox, and the address is never reused.
	if messages, _ := mine.Inbox(ctx, 0); len(messages) != 0 {
		t.Fatalf("released mailbox's mail still waiting")
	}
	if boxes, _ := mine.List(ctx); len(boxes) != 0 {
		t.Fatalf("released mailbox listed: %+v", boxes)
	}
}

func TestExpiryKeepAndRetention(t *testing.T) {
	h := newHarness(t, func(c *mailsvc.Config) { c.MaxPerMailboxDay = 2 })
	ctx := context.Background()
	mine := h.computer("acct-1", "machine-1")
	box, err := mine.Create(ctx, "short", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mine.Extend(ctx, box.Address, 30*24*time.Hour); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := h.send("a@sender.test", []string{box.Address}, message(box.Address, "n", "y")); err != nil {
			t.Fatal(err)
		}
	}
	// The day's cap asks the sender to come back later, not to give up.
	if err := h.send("a@sender.test", []string{box.Address}, message(box.Address, "n", "y")); !isSMTP(err, "451") {
		t.Fatalf("third mail today: %v (want 451)", err)
	}
	// Unfetched mail is dropped after the retention.
	h.now.Add(int64(25 * time.Hour / time.Millisecond))
	h.service.Expire(ctx)
	if messages, _ := mine.Inbox(ctx, 0); len(messages) != 0 {
		t.Fatalf("%d messages outlived the retention", len(messages))
	}
	// Past its lifetime a mailbox refuses mail.
	h.now.Add(int64(31 * 24 * time.Hour / time.Millisecond))
	if err := h.send("a@sender.test", []string{box.Address}, message(box.Address, "late", "y")); !isSMTP(err, "550") {
		t.Fatalf("send after expiry: %v (want 550)", err)
	}
	// Whose it was is known for a while after it closed, then only the address stays.
	h.service.Expire(ctx)
	if account, machine, _ := h.store.OwnerOf(ctx, box.Address); account != "acct-1" || machine != "machine-1" {
		t.Fatalf("owner forgotten too soon: %q %q", account, machine)
	}
	h.now.Add(int64(mailsvc.ForgetAfter/time.Millisecond) + 1)
	h.service.Expire(ctx)
	if account, machine, err := h.store.OwnerOf(ctx, box.Address); err != nil || account != "" || machine != "" {
		t.Fatalf("owner kept past ForgetAfter: %q %q %v", account, machine, err)
	}
	// The bare address is still never given out again, and still refuses mail.
	if err := h.send("a@sender.test", []string{box.Address}, message(box.Address, "later", "y")); !isSMTP(err, "550") {
		t.Fatalf("send to a forgotten mailbox: %v (want 550)", err)
	}
}

func TestRequestsNeedTheGrantOfTheSigningKey(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	mine := h.computer("acct-1", "machine-1")
	thief := h.computer("acct-1", "machine-1")
	// The thief presents a grant for a key it does not hold.
	thief.Grants = mine.Grants
	if _, err := thief.Create(ctx, "", 0); !isCode(err, "grant") {
		t.Fatalf("create with another key's grant: %v", err)
	}
	// A grant signed by an unknown key is refused too.
	_, stranger, _ := ed25519.GenerateKey(rand.Reader)
	forged := h.computer("acct-1", "machine-1")
	g := forged.Grants.(grants)
	forged.Grants = grantFunc(func(ctx context.Context) (string, error) {
		now := time.UnixMilli(h.now.Load())
		return linkproto.SignRouteGrant(stranger, linkproto.RouteGrant{
			AccountID: g.account, MachineID: g.machine, RouteID: strings.Repeat("a", 32), Label: "test-box",
			DaemonPublicKey: g.key, IssuedAtMS: now.UnixMilli(), ExpiresAtMS: now.Add(time.Hour).UnixMilli(),
		})
	})
	if _, err := forged.Create(ctx, "", 0); !isCode(err, "grant") {
		t.Fatalf("create with a forged grant: %v", err)
	}
}

func TestMailboxLimitPerAccount(t *testing.T) {
	h := newHarness(t, func(c *mailsvc.Config) { c.MaxMailboxesPerAccount = 2 })
	ctx := context.Background()
	a := h.computer("acct-1", "machine-1")
	b := h.computer("acct-1", "machine-2")
	if _, err := a.Create(ctx, "", 0); err != nil {
		t.Fatal(err)
	}
	box, err := b.Create(ctx, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Create(ctx, "", 0); !isCode(err, "mailbox_limit") {
		t.Fatalf("third mailbox: %v", err)
	}
	if err := b.Release(ctx, box.Address); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Create(ctx, "", 0); err != nil {
		t.Fatalf("after a release: %v", err)
	}
}

func TestTooLargeMessageIsRefused(t *testing.T) {
	h := newHarness(t, func(c *mailsvc.Config) { c.MaxMessageBytes = 2048 })
	box, err := h.computer("acct-1", "machine-1").Create(context.Background(), "", 0)
	if err != nil {
		t.Fatal(err)
	}
	big := message(box.Address, "big", strings.Repeat(strings.Repeat("x", 70)+"\r\n", 60))
	if err := h.send("a@sender.test", []string{box.Address}, big); !isSMTP(err, "552") {
		t.Fatalf("large message: %v (want 552)", err)
	}
}

type grantFunc func(context.Context) (string, error)

func (f grantFunc) Grant(ctx context.Context) (string, error) { return f(ctx) }

func isCode(err error, code string) bool {
	var serviceError *agentmail.ServiceError
	return errors.As(err, &serviceError) && serviceError.Code == code
}

func isSMTP(err error, code string) bool {
	return err != nil && strings.HasPrefix(err.Error(), code)
}
