package applog

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"unicode/utf8"
)

type renderOptions struct {
	json   bool
	color  bool
	date   bool // text lines carry the date (the log file)
	noTime bool
}

// componentWidth aligns the message column for the usual component names.
const componentWidth = 9

const (
	ansiReset = "\x1b[0m"
	ansiDim   = "\x1b[2m"
	ansiBold  = "\x1b[1m"
)

func levelWord(l slog.Level) string {
	switch {
	case l >= slog.LevelError:
		return "ERROR"
	case l >= slog.LevelWarn:
		return "WARN"
	case l >= slog.LevelInfo:
		return "INFO"
	}
	return "DEBUG"
}

func levelColor(l slog.Level) string {
	switch {
	case l >= slog.LevelError:
		return "\x1b[1;31m"
	case l >= slog.LevelWarn:
		return "\x1b[33m"
	case l >= slog.LevelInfo:
		return "\x1b[32m"
	}
	return "\x1b[90m"
}

// render writes one line, newline included.
func render(e entry, o renderOptions) string {
	if o.json {
		return renderJSON(e)
	}
	return renderText(e, o)
}

func paint(o renderOptions, code, text string) string {
	if !o.color || text == "" {
		return text
	}
	return code + text + ansiReset
}

func renderText(e entry, o renderOptions) string {
	var b strings.Builder
	if !o.noTime {
		layout := "15:04:05"
		if o.date {
			layout = "2006-01-02 15:04:05"
		}
		b.WriteString(paint(o, ansiDim, e.Time.In(e.Time.Location()).Format(layout)))
		b.WriteByte(' ')
	}
	level := levelWord(e.Level)
	b.WriteString(paint(o, levelColor(e.Level), fmt.Sprintf("%-5s", level)))
	b.WriteByte(' ')
	component := e.Component
	if component == "" {
		component = "daemon"
	}
	pad := componentWidth - utf8.RuneCountInString(component)
	b.WriteString(paint(o, "\x1b[36m", component))
	if pad > 0 {
		b.WriteString(strings.Repeat(" ", pad))
	}
	b.WriteString("  ")
	if e.Level >= slog.LevelError {
		b.WriteString(paint(o, ansiBold, e.Msg))
	} else {
		b.WriteString(e.Msg)
	}
	for _, a := range e.Attrs {
		b.WriteString("  ")
		value := a.Value.String()
		key := a.Key
		if key == KeyErr {
			b.WriteString(paint(o, ansiDim, key+"="))
			b.WriteString(paint(o, "\x1b[31m", quoteIfNeeded(value)))
			continue
		}
		b.WriteString(paint(o, ansiDim, key+"="))
		b.WriteString(quoteIfNeeded(value))
	}
	if e.Repeats > 0 {
		b.WriteString("  ")
		b.WriteString(paint(o, ansiDim, fmt.Sprintf("… ×%d", e.Repeats)))
	}
	b.WriteByte('\n')
	return b.String()
}

func quoteIfNeeded(s string) string {
	if s == "" {
		return `""`
	}
	if strings.ContainsAny(s, " \t\"=") {
		return strconv.Quote(s)
	}
	return s
}

func renderJSON(e entry) string {
	var b strings.Builder
	b.WriteString(`{"time":`)
	writeJSON(&b, e.Time.UTC().Format("2006-01-02T15:04:05.000Z07:00"))
	b.WriteString(`,"level":`)
	writeJSON(&b, strings.ToLower(levelWord(e.Level)))
	component := e.Component
	if component == "" {
		component = "daemon"
	}
	b.WriteString(`,"component":`)
	writeJSON(&b, component)
	b.WriteString(`,"msg":`)
	writeJSON(&b, e.Msg)
	for _, a := range e.Attrs {
		switch a.Key {
		case "time", "level", "component", "msg", "repeats":
			continue
		}
		b.WriteByte(',')
		writeJSON(&b, a.Key)
		b.WriteByte(':')
		writeJSON(&b, a.Value.String())
	}
	if e.Repeats > 0 {
		b.WriteString(`,"repeats":`)
		b.WriteString(strconv.Itoa(e.Repeats))
	}
	b.WriteString("}\n")
	return b.String()
}

func writeJSON(b *strings.Builder, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		data = []byte(`""`)
	}
	b.Write(data)
}
