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
	text := err.Error()
	switch {
	case offline(err):
		return "No network"
	case errors.Is(err, syscall.ENOSPC), errors.Is(err, syscall.EDQUOT), fullRe.MatchString(text):
		return "The disk is full"
	case errors.Is(err, fs.ErrPermission), deniedRe.MatchString(text):
		return "No permission to write there"
	case errors.Is(err, errCheckLate), errors.Is(err, context.DeadlineExceeded):
		return "It took too long"
	}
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

// noVerdict reports that a program could not be asked, which says nothing
// about it: it ran out of time, was killed (memory), or this disk or user may
// not start programs there.
func noVerdict(err error) bool {
	if errors.Is(err, errCheckLate) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) ||
		errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.ENOMEM) {
		return true
	}
	var exit *exec.ExitError
	return errors.As(err, &exit) && !exit.Exited()
}
