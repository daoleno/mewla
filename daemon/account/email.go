package account

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"net/url"
	"strings"
	"time"
)

// Sign-in by email: the person gives an address, gets a six-digit code there
// and types it. A code holds for emailCodeTTL and dies after
// emailCodeAttempts wrong tries; a sign-in sends at most emailCodeSends
// codes, an address gets at most emailSendsPerHour an hour and a client
// address emailSendsPerIPHour. The answer never says whether an address
// already has an account.
const (
	emailCodeTTL        = 10 * time.Minute
	emailCodeAttempts   = 5
	emailCodeSends      = 3
	emailSendsPerHour   = 5
	emailSendsPerIPHour = 10
	emailCodeDigits     = 6
	maxEmailLength      = 254
)

// Mailer sends one plain-text email.
type Mailer interface {
	Send(ctx context.Context, to, subject, body string) error
}

// SMTPMailer sends through an SMTP server: smtps:// (implicit TLS, such as
// Cloudflare Email Service's smtp.mx.cloudflare.net:465) or smtp:// (STARTTLS
// when offered), with the URL's user and password for AUTH PLAIN.
type SMTPMailer struct {
	URL  *url.URL
	From mail.Address
	// HelloName is the name said in EHLO; default the From domain.
	HelloName string
}

// NewSMTPMailer parses rawURL and from ("Mewla <signin@mail.mewla.ai>").
func NewSMTPMailer(rawURL, from string) (*SMTPMailer, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Host == "" || (parsed.Scheme != "smtp" && parsed.Scheme != "smtps") {
		return nil, errors.New("the SMTP URL must be smtp://host:port or smtps://user:password@host:port")
	}
	address, err := mail.ParseAddress(from)
	if err != nil {
		return nil, fmt.Errorf("sender address: %w", err)
	}
	return &SMTPMailer{URL: parsed, From: *address}, nil
}

func (m *SMTPMailer) Send(ctx context.Context, to, subject, body string) error {
	host := m.URL.Hostname()
	port := m.URL.Port()
	if port == "" {
		port = map[string]string{"smtps": "465", "smtp": "587"}[m.URL.Scheme]
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(30 * time.Second)
	}
	dialer := &net.Dialer{Deadline: deadline}
	var conn net.Conn
	var err error
	if m.URL.Scheme == "smtps" {
		conn, err = tls.DialWithDialer(dialer, "tcp", net.JoinHostPort(host, port), &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12})
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", net.JoinHostPort(host, port))
	}
	if err != nil {
		return fmt.Errorf("smtp dial: %w", err)
	}
	_ = conn.SetDeadline(deadline)
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		_ = conn.Close()
		return fmt.Errorf("smtp hello: %w", err)
	}
	defer client.Close()
	hello := m.HelloName
	if hello == "" {
		hello = domainOf(m.From.Address)
	}
	if err := client.Hello(hello); err != nil {
		return fmt.Errorf("smtp ehlo: %w", err)
	}
	if m.URL.Scheme == "smtp" {
		if ok, _ := client.Extension("STARTTLS"); ok {
			if err := client.StartTLS(&tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}); err != nil {
				return fmt.Errorf("smtp starttls: %w", err)
			}
		}
	}
	if user := m.URL.User; user != nil {
		password, _ := user.Password()
		if err := client.Auth(smtp.PlainAuth("", user.Username(), password, host)); err != nil {
			return fmt.Errorf("smtp auth: %w", err)
		}
	}
	if err := client.Mail(m.From.Address); err != nil {
		return fmt.Errorf("smtp mail from: %w", err)
	}
	if err := client.Rcpt(to); err != nil {
		return fmt.Errorf("smtp rcpt: %w", err)
	}
	writer, err := client.Data()
	if err != nil {
		return fmt.Errorf("smtp data: %w", err)
	}
	if _, err := writer.Write(buildMessage(m.From, to, subject, body, time.Now())); err != nil {
		return fmt.Errorf("smtp write: %w", err)
	}
	if err := writer.Close(); err != nil {
		return fmt.Errorf("smtp send: %w", err)
	}
	return client.Quit()
}

func buildMessage(from mail.Address, to, subject, body string, now time.Time) []byte {
	id, _ := randomHex(16)
	var b strings.Builder
	b.WriteString("From: " + from.String() + "\r\n")
	b.WriteString("To: " + to + "\r\n")
	b.WriteString("Subject: " + mime.QEncoding.Encode("utf-8", subject) + "\r\n")
	b.WriteString("Date: " + now.UTC().Format(time.RFC1123Z) + "\r\n")
	b.WriteString("Message-ID: <" + id + "@" + domainOf(from.Address) + ">\r\n")
	b.WriteString("MIME-Version: 1.0\r\n")
	b.WriteString("Content-Type: text/plain; charset=utf-8\r\n")
	b.WriteString("Content-Transfer-Encoding: 8bit\r\n")
	b.WriteString("Auto-Submitted: auto-generated\r\n")
	b.WriteString("\r\n")
	b.WriteString(strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\n", "\r\n"))
	return []byte(b.String())
}

func domainOf(address string) string {
	if at := strings.LastIndexByte(address, '@'); at >= 0 {
		return address[at+1:]
	}
	return "localhost"
}

// cleanEmail accepts one plain address (no name, no list), lower-cased.
func cleanEmail(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > maxEmailLength || strings.ContainsAny(raw, " <>,;\"\r\n") {
		return "", false
	}
	parsed, err := mail.ParseAddress(raw)
	if err != nil || parsed.Address != raw {
		return "", false
	}
	at := strings.LastIndexByte(raw, '@')
	if at < 1 || !strings.Contains(raw[at+1:], ".") {
		return "", false
	}
	return normalizeEmail(raw), true
}

// newEmailCode is six random digits.
func newEmailCode() (string, error) {
	limit := big.NewInt(1_000_000)
	value, err := rand.Int(rand.Reader, limit)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", value.Int64()), nil
}

// codeHash binds a code to its sign-in, so a hash says nothing alone.
func codeHash(loginID, code string) string {
	mac := hmac.New(sha256.New, []byte(loginID))
	mac.Write([]byte(code))
	return hex.EncodeToString(mac.Sum(nil))
}

func cleanCode(raw string) string {
	var b strings.Builder
	for _, character := range raw {
		if character >= '0' && character <= '9' {
			b.WriteRune(character)
		}
	}
	return b.String()
}

func emailCodeMessage(code string) (subject, body string) {
	return code + " is your Mewla code",
		"Your Mewla sign-in code is " + code + "\n\n" +
			"It works for 10 minutes. Don't share it with anyone: Mewla never asks for it.\n" +
			"If you did not ask for it, ignore this email.\n"
}

// methodChangeMessage tells an account's owner a way to sign in was added or
// removed, so a change they did not make does not go unseen.
func methodChangeMessage(added bool, method string) (subject, body string) {
	name := map[string]string{MethodGoogle: "Google", MethodApple: "Apple", MethodGitHub: "GitHub", MethodEmail: "an email address"}[method]
	if name == "" {
		name = method
	}
	if added {
		return "A new way to sign in to your Mewla account",
			"You can now sign in to your Mewla account with " + name + ".\n\n" +
				"If this wasn't you, sign in on one of your computers and run: mewla account\n"
	}
	return "A way to sign in was removed from your Mewla account",
		"You can no longer sign in to your Mewla account with " + name + ".\n\n" +
			"If this wasn't you, sign in on one of your computers and run: mewla account\n"
}
