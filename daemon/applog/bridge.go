package applog

import (
	"log/slog"
	"regexp"
	"strings"
	"time"
)

// bridge receives what the standard log package prints (log.Printf and
// friends) and writes it as a log line of the right level and component.
// Code that has not moved to slog keeps working and looks the same.
type bridge struct{}

var (
	// "name: rest": a short lowercase prefix naming the part of the daemon.
	prefixColon = regexp.MustCompile(`^([a-z][a-z0-9._-]*(?: [a-z][a-z0-9._-]*){0,2}): (.+)$`)
	// "brain durable Work change ...": the first word names the part.
	firstWord = regexp.MustCompile(`^([a-z][a-z0-9_-]{1,15}) (.+)$`)
)

func (bridge) Write(p []byte) (int, error) {
	n := len(p)
	text := strings.TrimRight(string(p), "\r\n")
	if strings.TrimSpace(text) == "" {
		return n, nil
	}
	level := slog.LevelInfo
	switch {
	case strings.HasPrefix(text, "ERROR "):
		level, text = slog.LevelError, strings.TrimPrefix(text, "ERROR ")
	case strings.HasPrefix(text, "WARN "):
		level, text = slog.LevelWarn, strings.TrimPrefix(text, "WARN ")
	case strings.HasPrefix(text, "WARNING "):
		level, text = slog.LevelWarn, strings.TrimPrefix(text, "WARNING ")
	case strings.HasPrefix(text, "INFO "):
		text = strings.TrimPrefix(text, "INFO ")
	case strings.HasPrefix(text, "DEBUG "):
		level, text = slog.LevelDebug, strings.TrimPrefix(text, "DEBUG ")
	}
	s := current.Load()
	if level < s.level.Level() {
		return n, nil
	}
	component, msg := splitComponent(text)
	s.write(entry{Time: time.Now(), Level: level, Component: component, Msg: msg})
	return n, nil
}

func splitComponent(text string) (component, msg string) {
	first := text
	if i := strings.IndexByte(text, '\n'); i >= 0 {
		first = text[:i]
	}
	if m := prefixColon.FindStringSubmatch(first); m != nil && len(m[1]) <= 28 {
		return strings.ReplaceAll(m[1], " ", "-"), strings.TrimPrefix(text, m[1]+": ")
	}
	if m := firstWord.FindStringSubmatch(first); m != nil && knownComponent(m[1]) {
		return m[1], strings.TrimPrefix(text, m[1]+" ")
	}
	return "", text
}

// knownComponent: first words of the daemon's older log lines that name a part.
func knownComponent(word string) bool {
	switch word {
	case "brain", "push", "client", "watcher", "websocket", "screen", "display", "agent", "codex",
		"update", "pprof", "calendar", "browser", "conversation", "computers", "plugins", "worker",
		"delegated", "spawn", "permission", "relay", "gateway", "http", "watch", "session", "work",
		"terminal", "auth", "pairing", "mewla":
		return true
	}
	return false
}
