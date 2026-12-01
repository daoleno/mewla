package mailsvc_test

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/mailsvc"
)

const operatorAccount = "operator-acct"

func withOperator(c *mailsvc.Config) { c.OperatorAccountID = operatorAccount }

func TestStandingAddressesReachTheOperatorsComputers(t *testing.T) {
	h := newHarness(t, withOperator)
	ctx := context.Background()
	laptop := h.computer(operatorAccount, "op-laptop")
	server := h.computer(operatorAccount, "op-server")
	stranger := h.computer("acct-9", "machine-9")

	// Any case, a plus part, and either name.
	for _, to := range []string{"postmaster@" + domain, "ABUSE@" + strings.ToUpper(domain), "Postmaster+report@" + domain} {
		if err := h.send("owner@site.test", []string{to}, message(to, "Complaint", "A sign-up came from your address")); err != nil {
			t.Fatalf("send to %s: %v", to, err)
		}
	}

	// A computer of another account gets nothing and cannot take it away.
	if got, err := stranger.Inbox(ctx, 0); err != nil || len(got) != 0 {
		t.Fatalf("stranger inbox = %d, %v", len(got), err)
	}
	got, err := laptop.Inbox(ctx, 0)
	if err != nil || len(got) != 3 {
		t.Fatalf("operator laptop inbox = %d, %v", len(got), err)
	}
	addresses := map[string]bool{}
	var ids []string
	for _, m := range got {
		addresses[m.Address] = true
		ids = append(ids, m.ID)
		if !strings.Contains(string(m.Raw), "A sign-up came from your address") {
			t.Fatalf("raw message:\n%s", m.Raw)
		}
	}
	if !addresses["postmaster@"+domain] || !addresses["abuse@"+domain] || len(addresses) != 2 {
		t.Fatalf("addresses %v", addresses)
	}
	if err := stranger.Ack(ctx, ids); err != nil {
		t.Fatal(err)
	}
	// Every computer of the operator's account gets its own copy: another
	// computer's ack (or a stranger's) never takes it from the rest.
	if again, _ := server.Inbox(ctx, 0); len(again) != 3 {
		t.Fatalf("stranger's ack removed standing mail: %d left", len(again))
	}
	if err := server.Ack(ctx, ids); err != nil {
		t.Fatal(err)
	}
	if again, _ := server.Inbox(ctx, 0); len(again) != 0 {
		t.Fatalf("acked standing mail still waits for the computer that acked it: %d", len(again))
	}
	if again, _ := laptop.Inbox(ctx, 0); len(again) != 3 {
		t.Fatalf("the server's ack took the laptop's copy: %d left", len(again))
	}
	// A computer that signs in later still reads what is kept.
	if late, _ := h.computer(operatorAccount, "op-new").Inbox(ctx, 0); len(late) != 3 {
		t.Fatalf("a new computer of the account sees %d of 3", len(late))
	}
	if err := laptop.Ack(ctx, ids); err != nil {
		t.Fatal(err)
	}
	if again, _ := laptop.Inbox(ctx, 0); len(again) != 0 {
		t.Fatalf("acked standing mail still waits: %d", len(again))
	}
}

func TestStandingRetentionIsLongerThanOrdinary(t *testing.T) {
	h := newHarness(t, withOperator)
	ctx := context.Background()
	operator := h.computer(operatorAccount, "op-laptop")
	box, err := operator.Create(ctx, "", 30*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for _, to := range []string{"postmaster@" + domain, box.Address} {
		if err := h.send("a@sender.test", []string{to}, message(to, "n", "y")); err != nil {
			t.Fatal(err)
		}
	}
	// A weekend with the computers off: ordinary mail is gone, standing mail waits.
	h.now.Add(int64(72 * time.Hour / time.Millisecond))
	h.service.Expire(ctx)
	got, _ := operator.Inbox(ctx, 0)
	if len(got) != 1 || got[0].Address != "postmaster@"+domain {
		t.Fatalf("after 72 h: %+v", got)
	}
	h.now.Add(int64(26 * 24 * time.Hour / time.Millisecond))
	h.service.Expire(ctx)
	if got, _ := operator.Inbox(ctx, 0); len(got) != 1 {
		t.Fatalf("after 29 days: %d", len(got))
	}
	h.now.Add(int64(2 * 24 * time.Hour / time.Millisecond))
	h.service.Expire(ctx)
	if got, _ := operator.Inbox(ctx, 0); len(got) != 0 {
		t.Fatalf("standing mail outlived its 30 days: %d", len(got))
	}
}

func TestStandingAddressesAreToldToTheOperatorsComputersOnly(t *testing.T) {
	h := newHarness(t, withOperator)
	ctx := context.Background()
	got, err := h.computer(operatorAccount, "op-new").Standing(ctx)
	if err != nil || len(got) != 2 || got[0] != "postmaster@"+domain || got[1] != "abuse@"+domain {
		t.Fatalf("operator told %v, %v", got, err)
	}
	if got, err := h.computer("acct-9", "m9").Standing(ctx); err != nil || len(got) != 0 {
		t.Fatalf("stranger told %v, %v", got, err)
	}
	none := newHarness(t)
	if got, err := none.computer(operatorAccount, "m").Standing(ctx); err != nil || len(got) != 0 {
		t.Fatalf("no operator set, told %v, %v", got, err)
	}
}

func TestStandingMailWakesAHeldRequest(t *testing.T) {
	h := newHarness(t, withOperator)
	laptop := h.computer(operatorAccount, "op-laptop")
	done := make(chan int, 1)
	go func() {
		got, _ := laptop.Inbox(context.Background(), 20*time.Second)
		done <- len(got)
	}()
	time.Sleep(200 * time.Millisecond)
	if err := h.send("owner@site.test", []string{"postmaster@" + domain}, message("postmaster@"+domain, "x", "y")); err != nil {
		t.Fatal(err)
	}
	select {
	case n := <-done:
		if n != 1 {
			t.Fatalf("woken with %d messages", n)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("held inbox request did not return on standing mail")
	}
}

// The SMTP library refuses a recipient path with no domain (RCPT TO:<Postmaster>,
// RFC 5321 section 4.5.1) before the service sees it, so only the full forms work.
func TestPostmasterRecipientForms(t *testing.T) {
	h := newHarness(t, withOperator)
	ctx := context.Background()
	for _, rcpt := range []string{"<Postmaster@" + domain + ">", "<POSTMASTER@" + strings.ToUpper(domain) + ">", "<postmaster+x@" + domain + ">"} {
		reply := dialog(t, h.smtpAddr, "MAIL FROM:<a@sender.test>", "RCPT TO:"+rcpt)
		if !strings.HasPrefix(reply, "250") {
			t.Fatalf("RCPT TO:%s -> %q", rcpt, reply)
		}
	}
	for _, rcpt := range []string{"<hostmaster@" + domain + ">", "<root@" + domain + ">", "<nobody@" + domain + ">"} {
		reply := dialog(t, h.smtpAddr, "MAIL FROM:<a@sender.test>", "RCPT TO:"+rcpt)
		if !strings.HasPrefix(reply, "550") {
			t.Fatalf("RCPT TO:%s -> %q (want a refusal)", rcpt, reply)
		}
	}
	if got, _ := h.computer(operatorAccount, "m").Inbox(ctx, 0); len(got) != 0 {
		t.Fatalf("a dialog that never sent DATA stored %d messages", len(got))
	}
}

func TestStandingNamesAreRefusedWithoutAnOperator(t *testing.T) {
	h := newHarness(t)
	for _, name := range []string{"postmaster", "abuse", "hostmaster", "webmaster", "admin", "root", "security", "noreply", "mailer-daemon"} {
		to := name + "@" + domain
		if err := h.send("a@sender.test", []string{to}, message(to, "x", "y")); !isSMTP(err, "550") {
			t.Fatalf("send to %s: %v (want 550)", to, err)
		}
	}
}

func TestOtherReservedNamesStayRefusedWithAnOperator(t *testing.T) {
	h := newHarness(t, withOperator)
	for _, name := range []string{"hostmaster", "webmaster", "admin", "administrator", "root", "security", "noreply", "no-reply", "mailer-daemon", "unknown"} {
		to := name + "@" + domain
		if err := h.send("a@sender.test", []string{to}, message(to, "x", "y")); !isSMTP(err, "550") {
			t.Fatalf("send to %s: %v (want 550)", to, err)
		}
	}
}

func TestNobodyCanClaimOrChangeAStandingAddress(t *testing.T) {
	h := newHarness(t, withOperator)
	ctx := context.Background()
	operator := h.computer(operatorAccount, "op-laptop")
	// No hint turns into a reserved name: the random part is always added.
	for _, hint := range []string{"postmaster", "abuse", "Postmaster!", "root", "admin", "mailer-daemon", "no-reply"} {
		box, err := operator.Create(ctx, hint, 0)
		if err != nil {
			t.Fatal(err)
		}
		local := strings.TrimSuffix(box.Address, "@"+domain)
		if mailsvc.Reserved(local) || local == hint {
			t.Fatalf("hint %q gave the reserved address %q", hint, box.Address)
		}
	}
	// The standing addresses are not mailboxes: no API call changes or closes them.
	for _, name := range mailsvc.StandingNames {
		address := name + "@" + domain
		if err := operator.Release(ctx, address); !isCode(err, "no_mailbox") {
			t.Fatalf("release %s: %v", address, err)
		}
		if _, err := operator.Extend(ctx, address, time.Hour); !isCode(err, "no_mailbox") {
			t.Fatalf("extend %s: %v", address, err)
		}
	}
	boxes, _ := operator.List(ctx)
	for _, box := range boxes {
		if mailsvc.StandingAddress(box.Address, domain) {
			t.Fatalf("listed standing address %s", box.Address)
		}
	}
	if err := h.send("a@sender.test", []string{"postmaster@" + domain}, message("postmaster@"+domain, "still", "open")); err != nil {
		t.Fatalf("standing address closed by the calls above: %v", err)
	}
}

func TestStandingMailKeepsTheOrdinaryLimits(t *testing.T) {
	h := newHarness(t, withOperator, func(c *mailsvc.Config) {
		c.MaxPerMailboxDay = 2
		c.MaxMessageBytes = 2048
	})
	to := "abuse@" + domain
	for i := 0; i < 2; i++ {
		if err := h.send("a@sender.test", []string{to}, message(to, "n", "y")); err != nil {
			t.Fatal(err)
		}
	}
	// The day's cap is per address and asks the sender to retry; the other name is unaffected.
	if err := h.send("a@sender.test", []string{to}, message(to, "n", "y")); !isSMTP(err, "451") {
		t.Fatalf("third mail today: %v (want 451)", err)
	}
	if err := h.send("a@sender.test", []string{"postmaster@" + domain}, message("postmaster@"+domain, "n", "y")); err != nil {
		t.Fatalf("postmaster after abuse hit its cap: %v", err)
	}
	// Size.
	big := message("postmaster@"+domain, "big", strings.Repeat(strings.Repeat("x", 70)+"\r\n", 60))
	if err := h.send("a@sender.test", []string{"postmaster@" + domain}, big); !isSMTP(err, "552") {
		t.Fatalf("large message: %v (want 552)", err)
	}
	// The next day the cap resets.
	h.now.Add(int64(25 * time.Hour / time.Millisecond))
	if err := h.send("a@sender.test", []string{to}, message(to, "n", "y")); err != nil {
		t.Fatalf("next day: %v", err)
	}
}

func TestStandingMailHasItsOwnStorageBudget(t *testing.T) {
	h := newHarness(t, withOperator, func(c *mailsvc.Config) { c.MaxPendingPerAccount = 600 })
	to := "postmaster@" + domain
	body := message(to, "n", strings.Repeat("x", 300))
	if err := h.send("a@sender.test", []string{to}, body); err != nil {
		t.Fatal(err)
	}
	if err := h.send("a@sender.test", []string{to}, body); err != nil {
		t.Fatal(err)
	}
	if err := h.send("a@sender.test", []string{to}, body); !isSMTP(err, "451") {
		t.Fatalf("over the standing mail's storage: %v (want 451)", err)
	}
	// A flood to postmaster@ never starves the operator's ordinary mailboxes.
	box, err := h.computer(operatorAccount, "op-laptop").Create(context.Background(), "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.send("a@sender.test", []string{box.Address}, body); err != nil {
		t.Fatalf("ordinary mailbox while standing mail is full: %v", err)
	}
}

// dialog opens an SMTP connection, sends each command and returns the reply
// to the last one. It never sends DATA.
func dialog(t *testing.T, addr string, commands ...string) string {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	reader := bufio.NewReader(conn)
	read := func() string {
		var last string
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				t.Fatalf("read: %v", err)
			}
			last = strings.TrimRight(line, "\r\n")
			if len(last) < 4 || last[3] != '-' {
				return last
			}
		}
	}
	read()
	fmt.Fprintf(conn, "EHLO test.example\r\n")
	read()
	var reply string
	for _, command := range commands {
		fmt.Fprintf(conn, "%s\r\n", command)
		reply = read()
	}
	fmt.Fprintf(conn, "QUIT\r\n")
	return reply
}
