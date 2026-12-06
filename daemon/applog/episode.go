package applog

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

// SummaryEvery is how often a failure that goes on is said again.
const SummaryEvery = 5 * time.Minute

// Episode reports a failure that comes back on every retry (a service the
// network cannot reach) as three kinds of line: the first failure, a summary
// at most every SummaryEvery while it lasts ("failures=14 eof=9 tls=5"), and
// one "recovered" when it works again. Failures are counted by class (see
// ErrorClass), not by their text, so a connection that fails as EOF one time
// and as a TLS timeout the next is one problem. The zero value is ready.
type Episode struct {
	mu      sync.Mutex
	active  bool
	started time.Time
	last    time.Time // the last line written
	count   int       // failures since last
	total   int
	classes map[string]int
	// Now replaces the clock (tests).
	Now func() time.Time
}

func (e *Episode) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

// Fail records one failure and writes a line when it is the first of the
// episode or a summary is due. It says whether it wrote one.
func (e *Episode) Fail(l *slog.Logger, msg string, err error, attrs ...any) bool {
	if err == nil {
		return false
	}
	now := e.now()
	class := ErrorClass(err)
	e.mu.Lock()
	first := !e.active
	if first {
		e.active, e.started, e.last, e.count, e.total, e.classes = true, now, now, 0, 0, map[string]int{}
	}
	e.count++
	e.total++
	e.classes[class]++
	if !first && now.Sub(e.last) < SummaryEvery {
		e.mu.Unlock()
		return false
	}
	count, classes := e.count, e.classes
	e.last, e.count, e.classes = now, 0, map[string]int{}
	since := e.started
	e.mu.Unlock()
	if first {
		l.Log(context.Background(), slog.LevelWarn, msg, append([]any{Err(err), slog.String("class", class)}, attrs...)...)
		return true
	}
	l.Log(context.Background(), slog.LevelWarn, msg+", still failing", append([]any{
		Err(err), slog.Int("failures", count), slog.String("classes", classCounts(classes)),
		slog.Duration("for", now.Sub(since).Round(time.Second)),
	}, attrs...)...)
	return true
}

// Recovered ends the episode. It writes one line when there was one.
func (e *Episode) Recovered(l *slog.Logger, msg string, attrs ...any) bool {
	now := e.now()
	e.mu.Lock()
	if !e.active {
		e.mu.Unlock()
		return false
	}
	total, since := e.total, e.started
	e.active, e.classes = false, nil
	e.mu.Unlock()
	l.Log(context.Background(), slog.LevelInfo, msg, append([]any{
		slog.Int("failures", total), slog.Duration("after", now.Sub(since).Round(time.Second)),
	}, attrs...)...)
	return true
}

func classCounts(classes map[string]int) string {
	names := make([]string, 0, len(classes))
	for name := range classes {
		names = append(names, name)
	}
	// Most frequent first, then by name.
	for i := 1; i < len(names); i++ {
		for j := i; j > 0 && (classes[names[j]] > classes[names[j-1]] || classes[names[j]] == classes[names[j-1]] && names[j] < names[j-1]); j-- {
			names[j], names[j-1] = names[j-1], names[j]
		}
	}
	parts := make([]string, len(names))
	for i, name := range names {
		parts[i] = fmt.Sprintf("%s=%d", name, classes[name])
	}
	return strings.Join(parts, " ")
}

var digits = regexp.MustCompile(`[0-9]+`)

// ErrorClass names what kind of failure err is: "tls", "timeout", "eof",
// "connection" (refused, reset, unreachable, no such host), "canceled", or
// "other:<text without numbers>". It is for grouping, not for deciding.
func ErrorClass(err error) string {
	if err == nil {
		return ""
	}
	text := strings.ToLower(err.Error())
	var (
		certInvalid x509.CertificateInvalidError
		unknownAuth x509.UnknownAuthorityError
		hostname    x509.HostnameError
		record      tls.RecordHeaderError
		netErr      net.Error
		dnsErr      *net.DNSError
		opErr       *net.OpError
	)
	switch {
	case errors.As(err, &certInvalid), errors.As(err, &unknownAuth), errors.As(err, &hostname), errors.As(err, &record),
		strings.Contains(text, "tls"), strings.Contains(text, "x509"):
		return "tls"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &netErr) && netErr.Timeout(), strings.Contains(text, "timeout"), strings.Contains(text, "timed out"):
		return "timeout"
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF), strings.HasSuffix(text, ": eof"), text == "eof":
		return "eof"
	case errors.As(err, &dnsErr), errors.As(err, &opErr),
		errors.Is(err, syscall.ECONNREFUSED), errors.Is(err, syscall.ECONNRESET), errors.Is(err, syscall.EPIPE),
		errors.Is(err, syscall.ENETUNREACH), errors.Is(err, syscall.EHOSTUNREACH),
		strings.Contains(text, "connection refused"), strings.Contains(text, "connection reset"), strings.Contains(text, "no such host"):
		return "connection"
	}
	root := err
	for {
		next := errors.Unwrap(root)
		if next == nil {
			break
		}
		root = next
	}
	text = digits.ReplaceAllString(strings.ToLower(root.Error()), "N")
	if len(text) > 60 {
		text = text[:60]
	}
	return "other:" + text
}
