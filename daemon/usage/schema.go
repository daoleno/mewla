// Package usage is Mewla's anonymous usage counts: the one schema both the
// sender (the daemon) and the receiver (the account service) check.
//
// Every property is an enum, a bucket, a version or a random id. Nothing free
// form is accepted, so content, prompts, paths, file names, host names and
// error text cannot travel even by mistake: a value outside the schema is
// refused on both ends. docs/security-and-privacy.md#usage-counts lists the
// same events for people.
package usage

import (
	"fmt"
	"sort"
	"strings"

	"github.com/daoleno/mewla/daemon/lazyre"
)

// Event is one count. Props hold only schema values.
type Event struct {
	Name  string            `json:"name"`
	Props map[string]string `json:"props,omitempty"`
}

// Batch is what a computer sends: its random install id, the UTC day the
// events happened on and the events. There is no time of day.
type Batch struct {
	InstallID string  `json:"install_id"`
	Day       string  `json:"day"`
	Events    []Event `json:"events"`
}

// Limits on what one request may carry.
const (
	MaxEventsPerBatch = 200
	MaxBatchBytes     = 64 << 10
)

type check func(string) bool

func oneOf(values ...string) check {
	set := make(map[string]bool, len(values))
	for _, v := range values {
		set[v] = true
	}
	return func(v string) bool { return set[v] }
}

// setOf accepts a sorted, comma-separated subset of values without repeats
// ("" is the empty set).
func setOf(values ...string) check {
	one := oneOf(values...)
	return func(v string) bool {
		if v == "" {
			return true
		}
		parts := strings.Split(v, ",")
		if len(parts) > len(values) || !sort.StringsAreSorted(parts) {
			return false
		}
		for i, p := range parts {
			if !one(p) || (i > 0 && parts[i-1] == p) {
				return false
			}
		}
		return true
	}
}

var (
	versionPattern = lazyre.New(`^(dev|[0-9]{1,3}\.[0-9]{1,3}\.[0-9]{1,4}(-[0-9A-Za-z.]{1,20})?)$`)
	idPattern      = lazyre.New(`^[0-9a-f]{32}$`)
	dayPattern     = lazyre.New(`^20[0-9]{2}-[01][0-9]-[0-3][0-9]$`)
	osMajorPattern = lazyre.New(`^[0-9]{1,2}$`)
)

func version(v string) bool { return versionPattern.MatchString(v) }

// ValidID reports whether id is a random install or app id (32 hex).
func ValidID(id string) bool { return idPattern.MatchString(id) }

// ValidDay reports whether day is a UTC calendar day (YYYY-MM-DD).
func ValidDay(day string) bool { return dayPattern.MatchString(day) }

// Enums shared by the sender and the receiver.
var (
	OSes          = []string{"darwin", "linux", "windows", "other"}
	Arches        = []string{"amd64", "arm64", "other"}
	InstallVia    = []string{"script", "mac_app", "source", "other"}
	AgentKinds    = []string{"antigravity", "claude", "codex", "gemini", "grok", "opencode", "pi", "other"}
	Features      = []string{"brain", "browser", "calendar", "computer_use", "files", "friends", "phone", "relay", "screen", "skills", "terminal", "triggers", "watch", "work"}
	Transports    = []string{"lan", "relay", "tailscale", "tunnel", "loopback", "other"}
	Platforms     = []string{"android", "ios", "mac", "web", "other"}
	LoginFailures = []string{"denied", "expired", "network", "quota", "conflict", "other"}
	PairFailures  = []string{"expired", "admission", "pin", "network", "denied", "timeout", "other"}
	ReplyFailures = []string{"no_agent", "provider_auth", "model", "timeout", "quota", "other"}
	// HostProblems are brain.HostProblem codes: why Brain has no agent that answers.
	HostProblems = []string{"not_installed", "unsupported", "start_failed", "not_started", "not_ready", "other"}
	Components   = []string{"daemon", "brain", "session", "terminal", "screen", "update", "relay", "app"}
	ErrorClasses = []string{"panic", "crash", "start_failed", "lost_connection", "other"}
	Results      = []string{"ok", "failed"}
	// UpdateFailures say where an update was refused or undone: the new
	// app could not be unpacked, is not Mewla, is not signed as the installed
	// one, or its daemon does not run here (unpack, wrong_app, signature,
	// daemon_wont_run); the databases could not be backed up (backup); the
	// apps or binaries could not be swapped (swap); the update's guard could
	// not start (guard_start); the new version did not answer or ended
	// (no_answer, exited); Mewla stopped meanwhile (stopped).
	UpdateFailures = []string{"unpack", "wrong_app", "signature", "daemon_wont_run", "backup", "swap", "guard_start", "no_answer", "exited", "stopped", "other"}
	// UpdateStates are what a computer's own updater is at, once a day: up
	// to date, a newer release known and on its way, staged and waiting for
	// a quiet point, its last check or download failed, the newest release
	// refused, not checked yet, or off and why (the app's launchd job does
	// not run this daemon, its folder is not writable, the app has no update
	// source, MEWLA_NO_AUTOUPDATE, a build that never updates itself, another
	// reason).
	UpdateStates = []string{"current", "downloading", "waiting", "check_failed", "download_failed", "refused", "unchecked",
		"off_not_job", "off_not_writable", "off_no_source", "off_env", "off_not_release", "off_other", "other"}
	Buckets       = []string{"0", "1", "2-3", "4-9", "10+"}
	Durations     = []string{"<1m", "1-5m", "5-30m", "30m-2h", "2h-1d", ">1d"}
	ModelFamilies = []string{"claude-opus", "claude-sonnet", "claude-haiku", "claude-fable", "gpt", "gemini", "grok", "glm", "kimi", "qwen", "deepseek", "local", "other"}
	Referrers     = []string{"direct", "github", "google", "bing", "duckduckgo", "baidu", "x", "hackernews", "reddit", "v2ex", "producthunt", "linkedin", "youtube", "linuxdo", "jike", "zhihu", "juejin", "sspai", "bilibili", "mewla", "other"}
	Pages         = []string{"home", "docs", "download", "app", "share", "privacy", "support", "other"}
	Bools         = []string{"true", "false"}
)

// Schema is every event and its properties. A property not listed, or a
// value its check refuses, makes the event invalid.
var Schema = map[string]map[string]check{
	// The first start of this install.
	"install": {"os": oneOf(OSes...), "arch": oneOf(Arches...), "version": version, "via": oneOf(InstallVia...)},
	// Once a UTC day while Mewla runs.
	"daily": {
		"os": oneOf(OSes...), "arch": oneOf(Arches...), "version": version,
		"signed_in": oneOf(Bools...), "devices": oneOf(Buckets...),
		"agents": setOf(AgentKinds...), "features": setOf(Features...),
		"update": oneOf(UpdateStates...),
	},
	"login_started":  {},
	"login_finished": {},
	"login_failed":   {"reason": oneOf(LoginFailures...)},
	"pair_shown":     {"transport": oneOf(Transports...)},
	"pair_ok":        {"transport": oneOf(Transports...), "platform": oneOf(Platforms...)},
	"pair_failed":    {"reason": oneOf(PairFailures...)},
	// The onboarding steps after pairing, each once per install: Brain's agent
	// up for the first time (its Host took its activation), each reason it had
	// none, the person's first message to Brain, and Brain's first reply to a
	// person (after: since install; wait: since that first message).
	"host_ready":      {"after": oneOf(Durations...), "agent": oneOf(AgentKinds...)},
	"host_problem":    {"code": oneOf(HostProblems...), "agent": oneOf(AgentKinds...)},
	"first_ask":       {"after": oneOf(Durations...)},
	"first_reply":     {"after": oneOf(Durations...), "agent": oneOf(AgentKinds...), "wait": oneOf(Durations...)},
	"reply_failed":    {"class": oneOf(ReplyFailures...), "agent": oneOf(AgentKinds...)},
	"session_started": {"agent": oneOf(AgentKinds...), "model": oneOf(ModelFamilies...)},
	"update":          {"from": version, "to": version, "result": oneOf(Results...), "reason": oneOf(UpdateFailures...)},
	"error":           {"component": oneOf(Components...), "class": oneOf(ErrorClasses...)},
	// A paired app's day, sent through its computer.
	"app_daily": {"app": ValidID, "platform": oneOf(Platforms...), "os_major": osMajorPattern.MatchString, "version": version},
}

// Validate checks one event against the schema.
func Validate(e Event) error {
	props, ok := Schema[e.Name]
	if !ok {
		return fmt.Errorf("unknown event %q", clip(e.Name))
	}
	for key, value := range e.Props {
		valid, ok := props[key]
		if !ok {
			return fmt.Errorf("%s: unknown property %q", e.Name, clip(key))
		}
		if !valid(value) {
			return fmt.Errorf("%s: %s is not a schema value", e.Name, key)
		}
	}
	return nil
}

// ValidateBatch checks a whole batch; one bad event refuses all of it.
func ValidateBatch(b Batch) error {
	if !ValidID(b.InstallID) {
		return fmt.Errorf("install id is not 32 hex")
	}
	if !ValidDay(b.Day) {
		return fmt.Errorf("day is not YYYY-MM-DD")
	}
	if len(b.Events) == 0 || len(b.Events) > MaxEventsPerBatch {
		return fmt.Errorf("a batch holds 1 to %d events", MaxEventsPerBatch)
	}
	for _, e := range b.Events {
		if err := Validate(e); err != nil {
			return err
		}
	}
	return nil
}

// Visit is one page view of mewla.ai: the page kind and where the visitor
// came from, as enums. No address, cookie, user agent or time of day.
type Visit struct {
	Page     string `json:"page"`
	Referrer string `json:"ref"`
}

// ValidateVisit checks a site visit.
func ValidateVisit(v Visit) error {
	if !oneOf(Pages...)(v.Page) || !oneOf(Referrers...)(v.Referrer) {
		return fmt.Errorf("visit is not schema values")
	}
	return nil
}

// Bucket puts a count in its bucket ("0", "1", "2-3", "4-9", "10+").
func Bucket(n int) string {
	switch {
	case n <= 0:
		return "0"
	case n == 1:
		return "1"
	case n <= 3:
		return "2-3"
	case n <= 9:
		return "4-9"
	default:
		return "10+"
	}
}

// Set joins enum values into a schema set: sorted, without repeats or
// values the enum does not know.
func Set(values []string, allowed []string) string {
	known := oneOf(allowed...)
	seen := map[string]bool{}
	out := []string{}
	for _, v := range values {
		if known(v) && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	sort.Strings(out)
	return strings.Join(out, ",")
}

// OneOf returns v when allowed lists it and "other" otherwise.
func OneOf(v string, allowed []string) string {
	if oneOf(allowed...)(v) {
		return v
	}
	return "other"
}

func clip(s string) string {
	if len(s) > 24 {
		return s[:24] + "…"
	}
	return s
}
