// Package agentstep says in one small, structured value what an agent does on
// its screen now, for the app to put in words beside the picture.
package agentstep

import (
	"encoding/json"
	"net/url"
	"strings"
	"unicode"

	"github.com/daoleno/mewla/daemon/lazyre"
)

// Step is one thing an agent does on its screen.
type Step struct {
	// Do is open, back, click, type, choose, scroll, read, wait, key or work
	// (anything else on the page).
	Do string `json:"do"`
	// What it is done to, in the agent's or the page's own words: a site for
	// open, a control's name for click, type and choose. Never what was typed.
	What string `json:"what,omitempty"`
}

// maxWhat bounds What, in characters: it is one part of one line.
const maxWhat = 60

// goTo finds the address a page script opens first.
var goTo = lazyre.New("goto\\(\\s*['\"`](https?://[^'\"`\\s]+)")

// scrolls is what a page script that moves down the page has in it.
var scrolls = lazyre.New(`scrollBy|scrollTo|scrollIntoView|mouse\.wheel|PageDown`)

// OfBrowser is the step a call of a browser tool takes, with false for one
// that is no step to tell of (closing, tab lists, asking for the console).
func OfBrowser(tool string, raw json.RawMessage) (Step, bool) {
	var a struct {
		URL     string `json:"url"`
		Element string `json:"element"`
		Key     string `json:"key"`
		Code    string `json:"code"`
		Script  string `json:"function"`
		Action  string `json:"action"`
	}
	_ = json.Unmarshal(raw, &a)
	switch strings.TrimPrefix(tool, "browser_") {
	case "navigate":
		return Step{Do: "open", What: site(a.URL)}, true
	case "navigate_back":
		return Step{Do: "back"}, true
	case "click", "drag", "drop", "hover":
		return Step{Do: "click", What: words(a.Element)}, true
	case "type":
		return Step{Do: "type", What: words(a.Element)}, true
	case "fill_form":
		return Step{Do: "type"}, true
	case "select_option":
		return Step{Do: "choose", What: words(a.Element)}, true
	case "press_key":
		switch a.Key {
		case "PageDown", "PageUp", "End", "Home", "ArrowDown", "ArrowUp", "Space", " ":
			return Step{Do: "scroll"}, true
		}
		return Step{Do: "key"}, true
	case "read", "snapshot", "find", "take_screenshot":
		return Step{Do: "read"}, true
	case "wait_for":
		return Step{Do: "wait"}, true
	case "tabs":
		if a.Action == "new" && a.URL != "" {
			return Step{Do: "open", What: site(a.URL)}, true
		}
		return Step{}, false
	case "run_code_unsafe", "evaluate":
		code := a.Code + a.Script
		if found := goTo.FindStringSubmatch(code); found != nil {
			return Step{Do: "open", What: site(found[1])}, true
		}
		if scrolls.MatchString(code) {
			return Step{Do: "scroll"}, true
		}
		return Step{Do: "work"}, true
	}
	return Step{}, false
}

// closesPage finds a page script that closes its page.
var closesPage = lazyre.New(`\b(page|context|p|tab)\w*(\(\))?\.close\(`)

// Closes says whether a call of a browser tool may end the page the agent's
// window shows: its tab or browser closed, or left for an empty page.
func Closes(tool string, raw json.RawMessage) bool {
	var a struct {
		URL    string `json:"url"`
		Code   string `json:"code"`
		Action string `json:"action"`
	}
	_ = json.Unmarshal(raw, &a)
	switch strings.TrimPrefix(tool, "browser_") {
	case "close":
		return true
	case "tabs":
		return a.Action == "close"
	case "navigate":
		return strings.HasPrefix(strings.TrimSpace(a.URL), "about:")
	case "run_code_unsafe":
		return closesPage.MatchString(a.Code)
	}
	return false
}

// OfDisplay is the step an action on an agent's own display takes; program is
// what open starts.
func OfDisplay(action, program string) (Step, bool) {
	switch action {
	case "open":
		return Step{Do: "open", What: words(program)}, true
	case "click", "double_click":
		return Step{Do: "click"}, true
	case "scroll", "type", "key":
		return Step{Do: action}, true
	case "screenshot":
		return Step{Do: "read"}, true
	}
	return Step{}, false
}

// site is an address's host without www, "" when it is no web address.
func site(address string) string {
	u, err := url.Parse(strings.TrimSpace(address))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	return words(strings.TrimPrefix(u.Hostname(), "www."))
}

// words is a name on one line, cut to maxWhat.
func words(s string) string {
	s = strings.Join(strings.FieldsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
	if r := []rune(s); len(r) > maxWhat {
		s = strings.TrimSpace(string(r[:maxWhat-1])) + "…"
	}
	return s
}
