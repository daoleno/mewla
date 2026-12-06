package applog

import (
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxMessageRunes = 400
	maxValueRunes   = 1200
	redacted        = "[redacted]"
)

// clean turns an entry into what is safe and readable to print: one line per
// field, no secrets, no dumps.
func clean(e entry) entry {
	e.Msg = oneLine(redact(e.Msg), maxMessageRunes)
	attrs := make([]slog.Attr, 0, len(e.Attrs))
	for _, a := range e.Attrs {
		attrs = append(attrs, cleanAttr(a)...)
	}
	e.Attrs = attrs
	return e
}

func cleanAttr(a slog.Attr) []slog.Attr {
	v := a.Value.Resolve()
	if v.Kind() == slog.KindGroup {
		var out []slog.Attr
		for _, member := range v.Group() {
			if a.Key != "" {
				member.Key = a.Key + "." + member.Key
			}
			out = append(out, cleanAttr(member)...)
		}
		return out
	}
	if a.Key == "" {
		return nil
	}
	if secretKey(a.Key) {
		return []slog.Attr{slog.String(a.Key, redacted)}
	}
	return []slog.Attr{slog.String(a.Key, oneLine(redact(valueText(v)), maxValueRunes))}
}

func valueText(v slog.Value) string {
	switch v.Kind() {
	case slog.KindString:
		return v.String()
	case slog.KindInt64, slog.KindUint64, slog.KindFloat64, slog.KindBool:
		return v.String()
	case slog.KindDuration:
		return v.Duration().Round(time.Millisecond).String()
	case slog.KindTime:
		return v.Time().Format(time.RFC3339)
	}
	switch x := v.Any().(type) {
	case nil:
		return ""
	case error:
		return ErrorText(x)
	case fmt.Stringer:
		return x.String()
	default:
		return fmt.Sprint(x)
	}
}

// ErrorText is an error on one line. A joined error (errors.Join, or
// anything with Unwrap() []error) is listed once per distinct cause: fifteen
// Sessions failing the same way read "<cause> (and 14 more like it)", not
// fifteen lines.
func ErrorText(err error) string {
	if err == nil {
		return ""
	}
	return groupLines(strings.Split(err.Error(), "\n"))
}

// idLike matches the ids that differ between otherwise identical failures:
// uuids, and prefixed hex ids such as rw-4d5e6f7a8b9c0d1e2f.
var idLike = regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b|\b[a-z]{1,6}-[0-9a-f]{8,}\b`)

// groupLines joins lines with "; ", folding lines that differ only by an id.
func groupLines(lines []string) string {
	type group struct {
		first string
		count int
	}
	var order []string
	groups := map[string]*group{}
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		key := idLike.ReplaceAllString(line, "·")
		g := groups[key]
		if g == nil {
			g = &group{first: line}
			groups[key] = g
			order = append(order, key)
		}
		g.count++
	}
	parts := make([]string, 0, len(order))
	for _, key := range order {
		g := groups[key]
		if g.count > 1 {
			parts = append(parts, fmt.Sprintf("%s (and %d more like it)", g.first, g.count-1))
		} else {
			parts = append(parts, g.first)
		}
	}
	return strings.Join(parts, "; ")
}

// oneLine puts text on one line: lines folded as in groupLines, runs of
// spaces squeezed, control characters dropped, long text cut with "…".
func oneLine(text string, max int) string {
	if strings.ContainsAny(text, "\r\n") {
		text = groupLines(strings.Split(strings.ReplaceAll(text, "\r", ""), "\n"))
	}
	text = strings.Map(func(r rune) rune {
		if r == '\t' {
			return ' '
		}
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, text)
	text = strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(text) > max {
		runes := []rune(text)
		text = string(runes[:max]) + "…"
	}
	return text
}

var secretWords = []string{"token", "secret", "password", "passwd", "authorization", "cookie", "apikey", "api_key", "api-key", "privatekey", "private_key", "credential", "bearer", "signature"}

// secretKey: a key whose value is never printed. A key that only names how
// many or which ("token_count", "has_token") still prints.
func secretKey(key string) bool {
	k := strings.ToLower(key)
	for _, suffix := range []string{"_count", "count", "_len", "_length", "_present", "_set", "_ok"} {
		if strings.HasSuffix(k, suffix) {
			return false
		}
	}
	for _, prefix := range []string{"has_", "has", "no_", "is_"} {
		if strings.HasPrefix(k, prefix) {
			return false
		}
	}
	for _, word := range secretWords {
		if strings.Contains(k, word) {
			return true
		}
	}
	return k == "key" || strings.HasSuffix(k, "_key") || strings.HasSuffix(k, ".key")
}

var secretPatterns = []*regexp.Regexp{
	// Authorization: Bearer abc / Basic abc.
	regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/=-]{8,}`),
	// token=..., "secret": "...", password: ... (key words followed by a value).
	regexp.MustCompile(`(?i)\b([A-Za-z0-9_.-]*(?:token|secret|password|passwd|api[_-]?key|apikey|authorization|signature|credential)[A-Za-z0-9_.-]*)(["']?\s*[=:]\s*["']?)[^\s"',;&)}\]]{4,}`),
	// Well-known key shapes.
	regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{16,}`),
	regexp.MustCompile(`\bxox[abprs]-[A-Za-z0-9-]{10,}`),
	regexp.MustCompile(`\b(?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{20,}`),
	regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{20,}`),
	regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`),
	regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{30,}`),
	// JWTs.
	regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{4,}`),
	// Pairing links carry the one-time token in their payload.
	regexp.MustCompile(`(?i)\bmewla://[^\s"']*`),
	// A URL's secret-looking query parameters.
	regexp.MustCompile(`(?i)([?&](?:token|secret|key|code|sig|signature|password|auth|access_token)=)[^&\s"']+`),
	// A password inside a URL (scheme://user:pass@host).
	regexp.MustCompile(`(?i)(://[^/\s:@]+:)[^@\s/]+(@)`),
	// A long hex string after "token"-ish context is covered above; a bare
	// 64-hex value is a daemon token or key.
	regexp.MustCompile(`\b[0-9a-fA-F]{64}\b`),
}

// plainWord: a value that is a flag or a placeholder, never a secret
// ("token=true" says a token exists; it is not one).
func plainWord(value string) bool {
	switch strings.ToLower(value) {
	case "true", "false", "null", "nil", "none", "yes", "no", "ok", "set", "unset", "empty", "missing", "present", "[redacted]":
		return true
	}
	return false
}

// redact removes secrets from free text.
func redact(text string) string {
	if text == "" {
		return text
	}
	for i, pattern := range secretPatterns {
		switch i {
		case 0:
			text = pattern.ReplaceAllString(text, "$1 "+redacted)
		case 1:
			text = pattern.ReplaceAllStringFunc(text, func(match string) string {
				parts := pattern.FindStringSubmatch(match)
				value := strings.TrimPrefix(match, parts[1]+parts[2])
				if plainWord(value) {
					return match
				}
				return parts[1] + parts[2] + redacted
			})
		case 10:
			text = pattern.ReplaceAllString(text, "$1"+redacted)
		case 11:
			text = pattern.ReplaceAllString(text, "${1}"+redacted+"$2")
		default:
			text = pattern.ReplaceAllString(text, redacted)
		}
	}
	return text
}
