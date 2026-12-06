package mailsvc

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/emersion/go-smtp"
)

// SMTPConfig configures the receiving SMTP server.
type SMTPConfig struct {
	// Hostname is the server's own name in its greeting and Received lines,
	// such as mx.mewlamail.com.
	Hostname string
	// TLS, when set, offers STARTTLS.
	TLS *tls.Config
	// MaxConnections caps open SMTP connections; MaxPerIP caps one source
	// address's share.
	MaxConnections int
	MaxPerIP       int
}

// NewSMTPServer returns an SMTP server that takes mail for s's mailboxes. It
// only receives: there is no AUTH and no relaying.
func NewSMTPServer(s *Service, config SMTPConfig) *smtp.Server {
	server := smtp.NewServer(&backend{service: s, hostname: config.Hostname})
	server.Domain = config.Hostname
	server.MaxMessageBytes = s.MaxMessageBytes()
	server.MaxRecipients = 20
	server.ReadTimeout = 60 * time.Second
	server.WriteTimeout = 60 * time.Second
	server.TLSConfig = config.TLS
	server.EnableSMTPUTF8 = true
	server.ErrorLog = discardLogger{}
	return server
}

// LimitListener caps connections in total and per source address. A
// connection over a cap gets a 421 greeting and is closed.
func LimitListener(inner net.Listener, total, perIP int) net.Listener {
	if total <= 0 {
		total = 200
	}
	if perIP <= 0 {
		perIP = 10
	}
	return &limitListener{Listener: inner, total: total, perIP: perIP, byIP: map[string]int{}}
}

type limitListener struct {
	net.Listener
	total, perIP int
	mu           sync.Mutex
	open         int
	byIP         map[string]int
}

func (l *limitListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		ip := hostOf(conn.RemoteAddr())
		l.mu.Lock()
		if l.open >= l.total || l.byIP[ip] >= l.perIP {
			l.mu.Unlock()
			_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
			_, _ = io.WriteString(conn, "421 4.7.0 Too many connections, try again later\r\n")
			_ = conn.Close()
			continue
		}
		l.open++
		l.byIP[ip]++
		l.mu.Unlock()
		return &limitConn{Conn: conn, release: func() {
			l.mu.Lock()
			l.open--
			if l.byIP[ip]--; l.byIP[ip] <= 0 {
				delete(l.byIP, ip)
			}
			l.mu.Unlock()
		}}, nil
	}
}

type limitConn struct {
	net.Conn
	once    sync.Once
	release func()
}

func (c *limitConn) Close() error {
	c.once.Do(c.release)
	return c.Conn.Close()
}

type backend struct {
	service  *Service
	hostname string
}

func (b *backend) NewSession(c *smtp.Conn) (smtp.Session, error) {
	return &session{backend: b, conn: c}, nil
}

type session struct {
	backend    *backend
	conn       *smtp.Conn
	from       string
	recipients []Recipient
}

func (s *session) Reset() {
	s.from = ""
	s.recipients = nil
}

func (s *session) Logout() error { return nil }

func (s *session) Mail(from string, _ *smtp.MailOptions) error {
	s.from = from
	s.recipients = nil
	return nil
}

func (s *session) Rcpt(to string, _ *smtp.RcptOptions) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	recipient, err := s.backend.service.Accept(ctx, to)
	if err != nil {
		logger.Debug("recipient refused", applog.Err(err), slog.String("ip", hostOf(s.remote())))
		return smtpError(err)
	}
	for _, existing := range s.recipients {
		if existing.Address == recipient.Address {
			return nil
		}
	}
	s.recipients = append(s.recipients, recipient)
	return nil
}

func (s *session) Data(r io.Reader) error {
	if len(s.recipients) == 0 {
		_, _ = io.Copy(io.Discard, r)
		return &smtp.SMTPError{Code: 554, EnhancedCode: smtp.EnhancedCode{5, 5, 1}, Message: "No valid recipients"}
	}
	var buf bytes.Buffer
	buf.WriteString(s.receivedLine())
	if _, err := io.Copy(&buf, r); err != nil {
		var smtpErr *smtp.SMTPError
		if errors.As(err, &smtpErr) {
			return smtpErr
		}
		return &smtp.SMTPError{Code: 451, EnhancedCode: smtp.EnhancedCode{4, 3, 0}, Message: "Could not read the message"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := s.backend.service.Deliver(ctx, s.from, s.recipients, buf.Bytes()); err != nil {
		logger.Warn("delivery failed", applog.Err(err), slog.String("ip", hostOf(s.remote())))
		return smtpError(err)
	}
	logger.Info("message delivered", slog.String("ip", hostOf(s.remote())), slog.Int("recipients", len(s.recipients)), slog.Int("size", buf.Len()))
	return nil
}

func (s *session) remote() net.Addr {
	if s.conn == nil || s.conn.Conn() == nil {
		return nil
	}
	return s.conn.Conn().RemoteAddr()
}

// receivedLine records where the message came from, as every receiving
// server does (RFC 5321 section 4.4).
func (s *session) receivedLine() string {
	helo := ""
	if s.conn != nil {
		helo = s.conn.Hostname()
	}
	with := "SMTP"
	if s.conn != nil {
		if _, ok := s.conn.TLSConnectionState(); ok {
			with = "ESMTPS"
		}
	}
	return fmt.Sprintf("Received: from %s ([%s])\r\n\tby %s with %s;\r\n\t%s\r\n",
		sanitizeHeader(helo), hostOf(s.remote()), s.backend.hostname, with,
		s.backend.service.now().UTC().Format(time.RFC1123Z))
}

func smtpError(err error) error {
	var refusal *Refusal
	if errors.As(err, &refusal) {
		if refusal.Temporary {
			return &smtp.SMTPError{Code: 451, EnhancedCode: smtp.EnhancedCode{4, 2, 1}, Message: refusal.Reason}
		}
		return &smtp.SMTPError{Code: 550, EnhancedCode: smtp.EnhancedCode{5, 1, 1}, Message: refusal.Reason}
	}
	return &smtp.SMTPError{Code: 451, EnhancedCode: smtp.EnhancedCode{4, 3, 0}, Message: "Try again later"}
}

func hostOf(addr net.Addr) string {
	if addr == nil {
		return "-"
	}
	host, _, err := net.SplitHostPort(addr.String())
	if err != nil {
		return addr.String()
	}
	return host
}

func sanitizeHeader(value string) string {
	value = strings.Map(func(r rune) rune {
		if r < 0x21 || r > 0x7e || r == '(' || r == ')' {
			return -1
		}
		return r
	}, value)
	if value == "" {
		return "unknown"
	}
	return truncate(value, 100)
}

type discardLogger struct{}

func (discardLogger) Printf(string, ...any) {}
func (discardLogger) Println(...any)        {}
