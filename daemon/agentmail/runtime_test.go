package agentmail_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"net/http/httptest"
	"net/smtp"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/agentmail"
	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/linkproto"
	"github.com/daoleno/mewla/daemon/mailsvc"
)

type staticGrants struct {
	key     ed25519.PrivateKey
	daemon  string
	machine string
}

func (g staticGrants) Grant(context.Context) (string, error) {
	now := time.Now()
	return linkproto.SignRouteGrant(g.key, linkproto.RouteGrant{
		AccountID: "acct-1", MachineID: g.machine, RouteID: strings.Repeat("b", 32), Label: "box-one",
		DaemonPublicKey: g.daemon, IssuedAtMS: now.UnixMilli(), ExpiresAtMS: now.Add(time.Hour).UnixMilli(),
	})
}

// rig is the hosted service on loopback (API and SMTP) and one computer's
// runtime fetching from it.
type rig struct {
	smtpAddr string
	runtime  *agentmail.Runtime
}

func newRig(t *testing.T, options ...func(*agentmail.Runtime)) *rig {
	t.Helper()
	return newRigWith(t, nil, options...)
}

func newRigWith(t *testing.T, configure func(*mailsvc.Config), options ...func(*agentmail.Runtime)) *rig {
	t.Helper()
	public, private, _ := ed25519.GenerateKey(rand.Reader)
	store, err := mailsvc.OpenStore(filepath.Join(t.TempDir(), "svc.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	config := mailsvc.Config{Store: store, Domain: "mail.test", GrantKeys: []ed25519.PublicKey{public}, Logf: t.Logf}
	if configure != nil {
		configure(&config)
	}
	service, err := mailsvc.New(config)
	if err != nil {
		t.Fatal(err)
	}
	api := httptest.NewServer(service.Handler())
	t.Cleanup(api.Close)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := mailsvc.NewSMTPServer(service, mailsvc.SMTPConfig{Hostname: "mx.mail.test"})
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })

	manager, err := auth.NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	client := &agentmail.Client{BaseURL: api.URL, Auth: manager, Grants: staticGrants{key: private, daemon: manager.PublicKeyHex(), machine: "m-1"}}
	runtime := &agentmail.Runtime{
		Dir:       filepath.Join(t.TempDir(), "mail"),
		NewClient: func(context.Context) (*agentmail.Client, error) { return client, nil },
		Logf:      t.Logf,
	}
	for _, option := range options {
		option(runtime)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = runtime.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done; _ = runtime.Close() })
	return &rig{smtpAddr: listener.Addr().String(), runtime: runtime}
}

const signupMail = "From: =?UTF-8?B?MEcgTGFicw==?= <no-reply@0g.test>\r\n" +
	"To: you\r\n" +
	"Subject: Your sign-in code\r\n" +
	"MIME-Version: 1.0\r\n" +
	"Content-Type: multipart/alternative; boundary=b1\r\n" +
	"\r\n" +
	"--b1\r\n" +
	"Content-Type: text/html; charset=utf-8\r\n" +
	"Content-Transfer-Encoding: quoted-printable\r\n" +
	"\r\n" +
	"<html><head><style>p{color:red}</style></head><body><p>Welcome to the app, built in 2026.</p>\r\n" +
	"<p>Your verification code is <b>739104</b></p>\r\n" +
	"<a href=3D\"https://app.0g.test/verify?t=3Dabc\">Verify</a></body></html>\r\n" +
	"--b1--\r\n"

func TestAgentWaitsForASignUpCode(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	box, err := r.runtime.Create(ctx, "0G sign-up test", "worker-1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(box.Address, "0g-sign-up-") {
		t.Fatalf("address %q", box.Address)
	}

	go func() {
		time.Sleep(300 * time.Millisecond)
		if err := smtp.SendMail(r.smtpAddr, nil, "bounce@0g.test", []string{box.Address}, []byte(signupMail)); err != nil {
			t.Errorf("send: %v", err)
		}
	}()
	start := time.Now()
	view, err := r.runtime.Wait(ctx, agentmail.WaitQuery{Address: box.Address, From: "0g.test", Timeout: 10 * time.Second})
	if err != nil {
		t.Fatalf("wait: %v", err)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("mail took %s to reach the agent", took)
	}
	if view.Subject != "Your sign-in code" || view.From != "0G Labs <no-reply@0g.test>" {
		t.Fatalf("view %+v", view.Summary)
	}
	if len(view.Codes) == 0 || view.Codes[0] != "739104" {
		t.Fatalf("codes %v", view.Codes)
	}
	if len(view.Links) != 1 || view.Links[0] != "https://app.0g.test/verify?t=abc" {
		t.Fatalf("links %v", view.Links)
	}
	if !strings.Contains(view.Text, "Your verification code is 739104") || strings.Contains(view.Text, "color:red") {
		t.Fatalf("text %q", view.Text)
	}
	if view.Notice != agentmail.ThirdPartyNotice || !view.HasHTML {
		t.Fatalf("notice/html %q %v", view.Notice, view.HasHTML)
	}

	// The same mail is not returned twice; the next wait times out.
	if _, err := r.runtime.Wait(ctx, agentmail.WaitQuery{Address: box.Address, Timeout: 300 * time.Millisecond}); !errors.Is(err, agentmail.ErrWaitTimeout) {
		t.Fatalf("second wait: %v", err)
	}
	listed, err := r.runtime.Mailboxes(ctx, false)
	if err != nil || len(listed) != 1 || listed[0].Messages != 1 || listed[0].Unread != 0 || listed[0].Purpose != "0G sign-up test" {
		t.Fatalf("mailboxes %+v %v", listed, err)
	}

	// Released: mail to it is refused, what it received stays readable.
	if err := r.runtime.Release(ctx, box.Address); err != nil {
		t.Fatal(err)
	}
	err = smtp.SendMail(r.smtpAddr, nil, "bounce@0g.test", []string{box.Address}, []byte(signupMail))
	if err == nil || !strings.HasPrefix(err.Error(), "550") {
		t.Fatalf("send after release: %v", err)
	}
	if _, err := r.runtime.Read(ctx, view.ID, true); err != nil {
		t.Fatalf("read after release: %v", err)
	}
	if open, _ := r.runtime.Mailboxes(ctx, false); len(open) != 0 {
		t.Fatalf("released mailbox still open: %+v", open)
	}
}

func TestASessionsAddressesGoWithItUnlessKept(t *testing.T) {
	var ended sync.Map
	var released []string
	var mu sync.Mutex
	r := newRig(t, func(rt *agentmail.Runtime) {
		rt.SessionEnded = func(owner string) bool { _, ok := ended.Load(owner); return ok }
		rt.OnSessionRelease = func(address, owner string) { mu.Lock(); released = append(released, address); mu.Unlock() }
	})
	ctx := context.Background()
	plain, err := r.runtime.Create(ctx, "sign-up", "mh-1", 0)
	if err != nil {
		t.Fatal(err)
	}
	kept, err := r.runtime.Create(ctx, "alerts", "mh-1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.runtime.Keep(ctx, kept.Address, 14*24*time.Hour); err != nil {
		t.Fatal(err)
	}
	other, err := r.runtime.Create(ctx, "other", "mh-2", 0)
	if err != nil {
		t.Fatal(err)
	}
	// While the Session lives nothing goes.
	r.runtime.ReleaseEndedSessions(ctx)
	if boxes, _ := r.runtime.Mailboxes(ctx, false); len(boxes) != 3 {
		t.Fatalf("open %d, want 3", len(boxes))
	}
	ended.Store("mh-1", true)
	r.runtime.ReleaseEndedSessions(ctx)
	boxes, _ := r.runtime.Mailboxes(ctx, false)
	open := map[string]bool{}
	for _, b := range boxes {
		open[b.Address] = true
	}
	if open[plain.Address] || !open[kept.Address] || !open[other.Address] {
		t.Fatalf("after mh-1 ended, open: %v", open)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(released) != 1 || released[0] != plain.Address {
		t.Fatalf("released %v", released)
	}
	// The service refuses mail to it from now on.
	if err := smtp.SendMail(r.smtpAddr, nil, "a@x.test", []string{plain.Address}, []byte(signupMail)); err == nil || !strings.Contains(err.Error(), "550") {
		t.Fatalf("send to a Session's released address: %v", err)
	}
}

func TestTurningMailOffReleasesEveryAddress(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	var boxes []agentmail.Mailbox
	for _, purpose := range []string{"one", "two"} {
		box, err := r.runtime.Create(ctx, purpose, "mh-1", 0)
		if err != nil {
			t.Fatal(err)
		}
		boxes = append(boxes, box)
	}
	if _, err := r.runtime.Keep(ctx, boxes[1].Address, 30*24*time.Hour); err != nil {
		t.Fatal(err)
	}
	n, err := r.runtime.ReleaseAll(ctx)
	if err != nil || n != 2 {
		t.Fatalf("released %d: %v", n, err)
	}
	if open, _ := r.runtime.Mailboxes(ctx, false); len(open) != 0 {
		t.Fatalf("open after Mail off: %+v", open)
	}
	// Kept or not, the service refuses mail to every one of them.
	for _, box := range boxes {
		if err := smtp.SendMail(r.smtpAddr, nil, "a@x.test", []string{box.Address}, []byte(signupMail)); err == nil || !strings.Contains(err.Error(), "550") {
			t.Fatalf("send to %s after Mail off: %v", box.Address, err)
		}
	}
	// A computer that never had a mailbox opens nothing.
	idle := &agentmail.Runtime{Dir: filepath.Join(t.TempDir(), "mail")}
	if n, err := idle.ReleaseAll(ctx); n != 0 || err != nil {
		t.Fatalf("idle release: %d %v", n, err)
	}
	if _, err := os.Stat(idle.Dir); !os.IsNotExist(err) {
		t.Fatalf("ReleaseAll created the mail store: %v", err)
	}
}

func TestParseAttachmentsAndCharsets(t *testing.T) {
	raw := "From: a@b.test\r\nSubject: =?GB2312?B?0enWpMLr?=\r\nMIME-Version: 1.0\r\n" +
		"Content-Type: multipart/mixed; boundary=x\r\n\r\n" +
		"--x\r\nContent-Type: text/plain; charset=gb2312\r\nContent-Transfer-Encoding: base64\r\n\r\n" +
		"xPq1xNHp1qTC68rHIDQ4MjkxMw==\r\n" +
		"--x\r\nContent-Type: application/pdf; name=\"invoice.pdf\"\r\nContent-Disposition: attachment; filename=\"invoice.pdf\"\r\nContent-Transfer-Encoding: base64\r\n\r\n" +
		"JVBERi0xLjQK\r\n--x--\r\n"
	parsed := agentmail.Parse([]byte(raw))
	if parsed.Subject != "验证码" {
		t.Fatalf("subject %q", parsed.Subject)
	}
	if parsed.Text != "您的验证码是 482913" {
		t.Fatalf("text %q", parsed.Text)
	}
	if len(parsed.Codes) != 1 || parsed.Codes[0] != "482913" {
		t.Fatalf("codes %v", parsed.Codes)
	}
	if len(parsed.Attachments) != 1 || parsed.Attachments[0].Filename != "invoice.pdf" || parsed.Attachments[0].Size != 9 {
		t.Fatalf("attachments %+v", parsed.Attachments)
	}
	if data, ok := parsed.AttachmentData(1); !ok || string(data) != "%PDF-1.4\n" {
		t.Fatalf("attachment data %q", data)
	}
}

func TestCodesPreferTheLineThatNamesThem(t *testing.T) {
	cases := []struct {
		subject, text string
		want          []string
	}{
		{"Welcome", "Order 20251130 shipped.\nYour code: 123 456", []string{"123456"}},
		{"Sign in to Example", "Use AB12CD to sign in.\nCall 5551234 for help.", []string{"AB12CD"}},
		{"Hello", "Nothing to see in 2026.", nil},
		{"Your one-time passcode is 9087", "", []string{"9087"}},
	}
	for _, c := range cases {
		raw := "From: a@b.test\r\nSubject: " + c.subject + "\r\n\r\n" + strings.ReplaceAll(c.text, "\n", "\r\n") + "\r\n"
		got := agentmail.Parse([]byte(raw)).Codes
		if strings.Join(got, ",") != strings.Join(c.want, ",") {
			t.Errorf("%q / %q: codes %v, want %v", c.subject, c.text, got, c.want)
		}
	}
}

// The operator's computer learns its standing addresses from the service, with
// no mailbox ever opened, and fetches the mail to them by itself.
func TestOperatorComputerFetchesStandingMailWithNoOtherMailbox(t *testing.T) {
	r := newRigWith(t, func(c *mailsvc.Config) { c.OperatorAccountID = "acct-1" })
	ctx := context.Background()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if boxes, _ := r.runtime.Mailboxes(ctx, false); len(boxes) == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the standing addresses were never opened")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err := smtp.SendMail(r.smtpAddr, nil, "owner@site.test", []string{"Postmaster@mail.test"}, []byte(signupMail)); err != nil {
		t.Fatalf("send: %v", err)
	}
	for {
		boxes, _ := r.runtime.Mailboxes(ctx, false)
		for _, box := range boxes {
			if box.Address == "postmaster@mail.test" && box.Messages == 1 && box.Unread == 1 {
				messages, err := r.runtime.Messages(ctx, box.Address, 10)
				if err != nil || len(messages) != 1 || messages[0].Subject != "Your sign-in code" {
					t.Fatalf("messages = %+v, %v", messages, err)
				}
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("postmaster@ mail never arrived: %+v", boxes)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// A computer of any other account, with no mailbox, opens nothing.
func TestOtherComputerOpensNothingWithoutAMailbox(t *testing.T) {
	r := newRigWith(t, func(c *mailsvc.Config) { c.OperatorAccountID = "someone-else" })
	time.Sleep(500 * time.Millisecond)
	if _, err := os.Stat(r.runtime.Dir); !os.IsNotExist(err) {
		t.Fatalf("a non-operator computer opened a local store: %v", err)
	}
}

// Mail turned off asks nothing, not even for the standing addresses.
func TestMailOffAsksForNoStandingAddresses(t *testing.T) {
	r := newRigWith(t, func(c *mailsvc.Config) { c.OperatorAccountID = "acct-1" }, func(rt *agentmail.Runtime) { rt.Off = func() bool { return true } })
	time.Sleep(500 * time.Millisecond)
	if _, err := os.Stat(r.runtime.Dir); !os.IsNotExist(err) {
		t.Fatalf("Mail off opened a local store: %v", err)
	}
}
