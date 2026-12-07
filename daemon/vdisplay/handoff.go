package vdisplay

import "strings"

// HandoffName is how Screen names a window left for the person: what the
// agent said it is, with its page's host, or the host alone.
func HandoffName(what, page string) string {
	host := strings.TrimPrefix(page, "www.")
	switch {
	case what != "" && host != "" && !strings.Contains(strings.ToLower(what), strings.ToLower(host)):
		return what + " · " + host
	case what != "":
		return what
	case host != "":
		return host
	}
	return "A page left for you"
}

func clip(text string, n int) string {
	runes := []rune(text)
	if len(runes) <= n {
		return text
	}
	return string(runes[:n-1]) + "…"
}

func handoffName(what, page string) string { return HandoffName(what, page) }
