// Package applog is the daemon's one logger.
//
// Every log line in the daemon goes through log/slog and ends here. The line
// has a level, a component (brain, server, watcher, ...), a plain-English
// message and a few key=value pairs from a fixed set (session, work,
// computer, err; see the Key constants). What the person sees:
//
//   - On a terminal: "17:24:43 WARN  brain   message  key=val", colored by
//     level, no JSON. NO_COLOR and TERM=dumb turn the color off.
//   - Anywhere else (a pipe, a file, journald) or with MEWLA_LOG_FORMAT=json:
//     one JSON object per line.
//   - The state directory's logs/daemon.log gets the plain text form with the
//     date and no color; JSON when MEWLA_LOG_FORMAT=json.
//
// Levels: info is what a person cares about (start and stop, Sessions, Works,
// errors with their cause); debug is per-tick and per-request detail, off
// unless MEWLA_LOG_LEVEL=debug (or the older MEWLA_LOG_VERBOSE=1). warn is a
// problem the daemon works around, error one it could not.
//
// The same line repeated within half a minute is printed once and then as
// "… ×N". Secrets (tokens, keys, pairing links) are removed from every line.
//
// The standard library log package is routed here too: its lines are mapped
// to a level (a "WARN " or "ERROR " prefix) and a component (a leading
// "name: " or first word), so code not yet moved to slog still looks right.
package applog

import (
	"context"
	"io"
	"log"
	"log/slog"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/term"
)

// The fixed set of keys. Use these, not variants ("sess", "workId", "error").
const (
	KeyComponent = "component"
	KeySession   = "session"
	KeyWork      = "work"
	KeyComputer  = "computer"
	KeyErr       = "err"
)

// Err is the attribute for a failure's real cause. Joined errors are
// flattened onto one line when the line is written.
func Err(err error) slog.Attr { return slog.Any(KeyErr, err) }

// Session, Work and Computer name the thing a line is about.
func Session(id string) slog.Attr    { return slog.String(KeySession, id) }
func Work(id string) slog.Attr       { return slog.String(KeyWork, id) }
func Computer(name string) slog.Attr { return slog.String(KeyComputer, name) }

// Format is how a line is written to a stream.
type Format int

const (
	// FormatText is the human console line.
	FormatText Format = iota
	// FormatJSON is one JSON object per line.
	FormatJSON
)

// Config describes the sinks. The zero value logs nothing below info and
// writes nowhere; use FromEnv for the daemon's real setup.
type Config struct {
	// Console is where lines go (usually os.Stderr); nil writes none there.
	Console io.Writer
	// ConsoleFormat is how Console lines are written.
	ConsoleFormat Format
	// Color colors text lines on Console.
	Color bool
	// File gets a second copy as plain text (or JSON with FileFormat).
	File       io.Writer
	FileFormat Format
	// Level is the lowest level written.
	Level slog.Level
	// NoTime leaves the time out of text lines (tests).
	NoTime bool
	// Window is how long an identical line is held back (default 30s).
	Window time.Duration
	// Now replaces the clock (tests).
	Now func() time.Time
}

// FromEnv is the daemon's setup from its stderr and environment:
// MEWLA_LOG_FORMAT=json|text (default: text on a terminal, json elsewhere),
// MEWLA_LOG_LEVEL=debug|info|warn|error, MEWLA_LOG_VERBOSE=1 (debug),
// NO_COLOR, TERM=dumb.
func FromEnv(stderr *os.File) Config {
	isTTY := stderr != nil && term.IsTerminal(int(stderr.Fd()))
	cfg := Config{Level: levelFromEnv()}
	if stderr != nil {
		cfg.Console = stderr
	}
	format := strings.ToLower(strings.TrimSpace(os.Getenv("MEWLA_LOG_FORMAT")))
	switch format {
	case "json":
		cfg.ConsoleFormat, cfg.FileFormat = FormatJSON, FormatJSON
	case "text", "console":
		cfg.ConsoleFormat = FormatText
	default:
		if !isTTY {
			cfg.ConsoleFormat = FormatJSON
		}
	}
	cfg.Color = cfg.ConsoleFormat == FormatText && isTTY &&
		os.Getenv("NO_COLOR") == "" && !strings.EqualFold(os.Getenv("TERM"), "dumb")
	return cfg
}

func levelFromEnv() slog.Level {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("MEWLA_LOG_LEVEL"))) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	case "info":
		return slog.LevelInfo
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("MEWLA_LOG_VERBOSE"))) {
	case "1", "t", "true", "yes", "on":
		return slog.LevelDebug
	}
	return slog.LevelInfo
}

// sink is the live logger state. It is replaced whole by Setup.
type sink struct {
	cfg   Config
	level *slog.LevelVar

	mu       sync.Mutex
	file     io.Writer
	fileJSON bool
	console  io.Writer
	rep      *repeats
}

var current atomic.Pointer[sink]

// exit is os.Exit; tests replace it.
var exit = os.Exit

func init() {
	Setup(FromEnv(os.Stderr))
}

// Setup replaces the logger's sinks. The standard log package and slog's
// default logger are pointed at it, so call it once, early.
func Setup(cfg Config) {
	if cfg.Window <= 0 {
		cfg.Window = 30 * time.Second
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	s := &sink{cfg: cfg, level: new(slog.LevelVar), file: cfg.File, fileJSON: cfg.FileFormat == FormatJSON, console: cfg.Console}
	s.level.Set(cfg.Level)
	s.rep = newRepeats(s, cfg.Window, cfg.Now)
	if old := current.Swap(s); old != nil {
		old.rep.flush()
	}
	slog.SetDefault(slog.New(&handler{}))
	// slog.SetDefault points the log package at its own writer; ours goes
	// on top, and the handler never writes through log (no loop).
	log.SetFlags(0)
	log.SetOutput(bridge{})
}

// AttachFile adds the daemon log file as a second sink. With console false
// the terminal gets nothing more (stderr is not where people read).
func AttachFile(w io.Writer, console bool) {
	s := current.Load()
	s.mu.Lock()
	s.file = w
	if !console {
		s.console = nil
	}
	s.mu.Unlock()
}

// DetachFile stops writing to the file and gives the terminal its lines back.
func DetachFile() {
	s := current.Load()
	s.rep.flush()
	s.mu.Lock()
	s.file = nil
	s.console = s.cfg.Console
	s.mu.Unlock()
}

// SetConsole points the terminal sink somewhere else (a command's own stderr).
func SetConsole(w io.Writer) {
	s := current.Load()
	s.mu.Lock()
	s.console, s.cfg.Console = w, w
	s.mu.Unlock()
}

// SetLevel changes the lowest level written.
func SetLevel(level slog.Level) { current.Load().level.Set(level) }

// Flush writes the "… ×N" lines still held back. Call it before exiting.
func Flush() { current.Load().rep.flush() }

// Component is a logger whose lines carry component=name. It is safe to keep
// in a package variable: it finds the live sinks on every line, so a Setup
// after it was made still applies.
func Component(name string) *slog.Logger {
	return slog.New(&handler{component: name})
}

// handler is the slog.Handler every logger shares.
type handler struct {
	component string
	groups    []string
	attrs     []slog.Attr
}

func (h *handler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= current.Load().level.Level()
}

func (h *handler) Handle(_ context.Context, r slog.Record) error {
	e := entry{Time: r.Time, Level: r.Level, Component: h.component, Msg: r.Message}
	if e.Time.IsZero() {
		e.Time = time.Now()
	}
	e.Attrs = append(e.Attrs, h.attrs...)
	prefix := strings.Join(h.groups, ".")
	r.Attrs(func(a slog.Attr) bool {
		e.Attrs = append(e.Attrs, qualify(prefix, a))
		return true
	})
	current.Load().write(e)
	return nil
}

func (h *handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	next := *h
	next.attrs = append(append([]slog.Attr(nil), h.attrs...), qualifyAll(strings.Join(h.groups, "."), attrs)...)
	return &next
}

func (h *handler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	next := *h
	next.groups = append(append([]string(nil), h.groups...), name)
	return &next
}

func qualifyAll(prefix string, attrs []slog.Attr) []slog.Attr {
	out := make([]slog.Attr, len(attrs))
	for i, a := range attrs {
		out[i] = qualify(prefix, a)
	}
	return out
}

func qualify(prefix string, a slog.Attr) slog.Attr {
	if prefix != "" {
		a.Key = prefix + "." + a.Key
	}
	return a
}

// entry is one line before it is rendered.
type entry struct {
	Time      time.Time
	Level     slog.Level
	Component string
	Msg       string
	Attrs     []slog.Attr
	Repeats   int
}

// write cleans an entry (one line, no secrets), lets the repeat filter hold
// it back when it is the same as a recent one, and writes it out.
func (s *sink) write(e entry) {
	e.Time = s.cfg.Now()
	e = clean(e)
	if s.rep.hold(e) {
		return
	}
	s.emit(e)
}

func (s *sink) emit(e entry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.console != nil {
		line := render(e, renderOptions{json: s.cfg.ConsoleFormat == FormatJSON, color: s.cfg.Color, noTime: s.cfg.NoTime})
		_, _ = io.WriteString(s.console, line)
	}
	if s.file != nil {
		line := render(e, renderOptions{json: s.fileJSON, date: true, noTime: s.cfg.NoTime})
		_, _ = io.WriteString(s.file, line)
	}
}
