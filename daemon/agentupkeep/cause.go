package agentupkeep

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"os/exec"
	"regexp"
	"strings"
	"syscall"
)

// toolError is a command of an updater that failed, with its last words.
type toolError struct {
	command string
	err     error
	words   string
}

func (e *toolError) Error() string { return e.command + ": " + e.err.Error() + ": " + e.words }
func (e *toolError) Unwrap() error { return e.err }

var (
	offlineRe = regexp.MustCompile(`(?i)ENOTFOUND|EAI_AGAIN|ETIMEDOUT|ECONNREFUSED|ECONNRESET|ENETUNREACH|EHOSTUNREACH|getaddrinfo|could ?n[o']t resolve host|could not resolve|failed to connect to|network is unreachable|no such host|ConnectionRefused|DNSResolveFailed|FailedToOpenSocket`)
	fullRe    = regexp.MustCompile(`(?i)ENOSPC|no space left|disk quota|EDQUOT`)
	deniedRe  = regexp.MustCompile(`(?i)EACCES|EPERM|EROFS|permission denied|operation not permitted|read-only file system`)
	// noiseRe is what npm, pnpm and bun put before the words that matter.
	noiseRe     = regexp.MustCompile(`^(?i)(npm (error|err!)|error:?|err_pnpm_\S*|\[err\S*\]|curl: \(\d+\))\s*`)
	pointlessRe = regexp.MustCompile(`(?i)^(code|errno|syscall|path|dest|a complete log|npm (notice|warn))\b`)
	userInfoRe  = regexp.MustCompile(`//[^/@\s]+@`)
)

// offline reports that err is the way to the source, not the source's answer.
func offline(err error) bool {
	var dns *net.DNSError
	var op *net.OpError
	if errors.As(err, &dns) || errors.As(err, &op) {
		return true
	}
	var tool *toolError
	return errors.As(err, &tool) && offlineRe.MatchString(tool.words)
}

// cause is err in a few words, for the person.
func cause(err error) string {
	if err == nil {
		return ""
	}
	if known := knownCause(err); known != "" {
		return known
	}
	text := err.Error()
	var tool *toolError
	if errors.As(err, &tool) {
		text = tool.words
	}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(noiseRe.ReplaceAllString(strings.TrimSpace(line), ""))
		if line == "" || pointlessRe.MatchString(line) {
			continue
		}
		line = userInfoRe.ReplaceAllString(line, "//")
		if runes := []rune(line); len(runes) > 120 {
			line = string(runes[:119]) + "…"
		}
		return line
	}
	return ""
}

func knownCause(err error) string {
	if err == nil {
		return ""
	}
	text := err.Error()
	signal := endedBy(err)
	switch {
	case offline(err):
		return "No network"
	case errors.Is(err, syscall.ENOSPC), errors.Is(err, syscall.EDQUOT), fullRe.MatchString(text):
		return "The disk is full"
	case errors.Is(err, fs.ErrPermission), deniedRe.MatchString(text):
		return "No permission to write there"
	case errors.Is(err, errCheckLate), errors.Is(err, context.DeadlineExceeded):
		return "It took too long"
	case errors.Is(err, errAlwaysStopped):
		return "It is stopped each time it starts"
	case signal != 0 && !stopping(signal):
		return "It crashes"
	}
	return ""
}

// causeOf says why nothing came of an install: what the updater ran into when
// that is plain, else why the program does not start, else the updater's words.
func causeOf(installErr, startErr error) string {
	if known := knownCause(installErr); known != "" {
		return known
	}
	if startErr != nil {
		return cause(startErr)
	}
	return cause(installErr)
}

// endedBy is the signal a program ended by, 0 when none: its own, or in a
// shell's words for a program it ran (128 + the signal).
func endedBy(err error) syscall.Signal {
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return 0
	}
	if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return status.Signal()
	}
	if code := exit.ExitCode(); code > 128 && code < 128+32 {
		return syscall.Signal(code - 128)
	}
	return 0
}

// stopping reports whether signal comes from outside: someone ends the
// program, or the system does for want of memory. Any other is a crash, and a
// program cut in half crashes. macOS also kills one with a broken signature,
// each time: see errAlwaysStopped.
func stopping(signal syscall.Signal) bool {
	switch signal {
	case syscall.SIGKILL, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP:
		return true
	}
	return false
}

// errAlwaysStopped: it was stopped from outside each of a few times in a row,
// which is no accident any more.
var errAlwaysStopped = errors.New("it is stopped each time it starts")

// noVerdict reports that a program could not be asked, which says nothing
// about it: it ran out of time, was stopped from outside, or this disk or user
// may not start programs there.
func noVerdict(err error) bool {
	if errors.Is(err, errCheckLate) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) ||
		errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.ENOMEM) {
		return true
	}
	return stopping(endedBy(err))
}
