package phonedata

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
)

// Health: what other apps shared with the phone's own health store (Health Connect on Android). The phone adds the
// records up into days, so what leaves it is what was asked for and no more.

const (
	healthDefaultDays = 7
	healthMaxDays     = 92
	healthSampleDays  = 3
	// healthKeep is how long a day's totals stay on this computer after the phone gave them.
	healthKeep = 7 * 24 * time.Hour
	dateLayout = "2006-01-02"
)

// healthKinds are the kinds of record an agent can ask for, and the App's words for them.
var healthKinds = []string{"steps", "distance", "active_calories", "sleep", "heart_rate", "oxygen", "workouts"}

func healthTool() Tool {
	schema, _ := json.Marshal(map[string]any{
		"type": "object", "additionalProperties": false,
		"properties": map[string]any{
			"kinds": map[string]any{"type": "array", "items": map[string]any{"type": "string", "enum": healthKinds}, "description": "What to read; everything the person allowed when omitted. Ask only for what the question needs."},
			"from":  map[string]any{"type": "string", "pattern": `^\d{4}-\d{2}-\d{2}$`, "description": "First day, YYYY-MM-DD on the phone's calendar. Seven days up to `to` when omitted."},
			"to":    map[string]any{"type": "string", "pattern": `^\d{4}-\d{2}-\d{2}$`, "description": "Last day, YYYY-MM-DD; today when omitted."},
			"detail": map[string]any{"type": "string", "enum": []string{"days", "samples"}, "default": "days",
				"description": fmt.Sprintf("days: totals per day, up to %d days. samples: also heart rate by the hour and each night's sleep stages, up to %d days.", healthMaxDays, healthSampleDays)},
		},
	})
	return Tool{
		Kind: KindHealth, Name: "health",
		Description: "The person's own health data from their phone, read only: steps, distance, active calories, sleep, heart rate, blood oxygen and workouts, as day totals. " +
			"A night of sleep belongs to the day it ended; asleep_min is its sleep and also lists naps; today is so far. sources names the app behind each kind and its newest record: older than the question means that app has not synced, not that nothing happened. " +
			"missing says what is not there and why; a kind that no app shares is not a zero. earliest, when present, is the first day the phone shows Mewla: say nothing about days before it. from_copy means the phone did not answer and these are the totals it gave at copied_at: say so. " +
			"Say what the numbers show and compare them; do not diagnose, and send the person to a doctor for medical questions. Never copy health data into a file, a message to others or a public place unless the person asks for exactly that.",
		InputSchema: schema,
		run:         func(m *Manager, ctx context.Context, args map[string]any) (any, error) { return m.health(ctx, args) },
	}
}

// healthArgs is what the phone is asked.
type healthArgs struct {
	Kinds  []string `json:"kinds"`
	From   string   `json:"from"`
	To     string   `json:"to"`
	Detail string   `json:"detail"`
}

// HealthSource is the app behind a kind.
type HealthSource struct {
	Kind   string `json:"kind"`
	App    string `json:"app"`
	Newest string `json:"newest"`
}

// HealthMissing is a kind without data, and why: "not_allowed", "no_data", or "too_many" (only the newest days fit).
type HealthMissing struct {
	Kind string `json:"kind"`
	Why  string `json:"why"`
	Note string `json:"note,omitempty"`
}

// HealthAnswer is the phone's answer, and the tool's.
type HealthAnswer struct {
	Phone    string `json:"phone,omitempty"`
	Timezone string `json:"timezone,omitempty"`
	From     string `json:"from"`
	To       string `json:"to"`
	// Days are the days with something in them, oldest first: "date", then a field per kind.
	Days    []map[string]json.RawMessage `json:"days"`
	Samples json.RawMessage              `json:"samples,omitempty"`
	Sources []HealthSource               `json:"sources,omitempty"`
	Missing []HealthMissing              `json:"missing,omitempty"`
	// Earliest is the first day the phone lets Mewla see, when that is after From.
	Earliest string `json:"earliest,omitempty"`
	// FromCopy: the phone did not answer (Why says how); the days are those it gave at CopiedAt.
	FromCopy bool   `json:"from_copy,omitempty"`
	CopiedAt string `json:"copied_at,omitempty"`
	Why      string `json:"why,omitempty"`
}

// healthCopy is the day totals this computer keeps for when the phone is away.
type healthCopy struct {
	// Days: date, then kind.
	Days map[string]map[string]copied `json:"days"`
}

type copied struct {
	Value json.RawMessage `json:"v"`
	At    int64           `json:"at"`
}

func (m *Manager) health(ctx context.Context, raw map[string]any) (*HealthAnswer, error) {
	m.mu.Lock()
	c, ok := m.state.Kinds[KindHealth]
	m.mu.Unlock()
	if !ok {
		return nil, refusal(Result{Code: CodeNotConnected})
	}
	args, err := healthRange(raw, m.opts.Now(), c.Timezone)
	if err != nil {
		return nil, err
	}
	data, err := m.ask(ctx, KindHealth, args)
	if err != nil {
		var refused *Error
		if !errors.As(err, &refused) || !slices.Contains([]string{CodeAway, CodeOpenApp, CodeLocked}, refused.Code) {
			return nil, err
		}
		if kept := m.healthFromCopy(args, c, refused); kept != nil {
			return kept, nil
		}
		return nil, &Error{refused.Code, refused.Message + " Mewla has no copy of these days. Ask the person to open Mewla on their phone, then ask again."}
	}
	var answer HealthAnswer
	if err := json.Unmarshal(data, &answer); err != nil {
		return nil, &Error{CodeFailed, "The phone's answer could not be read; the Mewla app and this computer may be too far apart in version."}
	}
	answer.Phone, answer.From, answer.To = c.Model, args.From, args.To
	answer.FromCopy, answer.CopiedAt, answer.Why = false, "", ""
	if answer.Days == nil {
		answer.Days = []map[string]json.RawMessage{}
	}
	for i := range answer.Missing {
		answer.Missing[i].Note = missingNote(answer.Missing[i].Why)
	}
	m.keepHealth(answer.Days, args)
	return &answer, nil
}

func missingNote(why string) string {
	switch why {
	case "not_allowed":
		return "The person did not allow Mewla to read this. They can in Mewla on the phone: Extensions, Phone, Health."
	case "no_data":
		return "No app has shared any for these days. The app their watch or band uses has to share with Health Connect; Extensions, Phone, Health in Mewla on the phone shows the way."
	case "too_many":
		return "So many readings that only the newest of these days are here; ask for fewer days."
	}
	return ""
}

// healthRange fills in and checks the days asked for, on the phone's calendar.
func healthRange(raw map[string]any, now time.Time, timezone string) (healthArgs, error) {
	args := healthArgs{Detail: "days"}
	bad := func(format string, a ...any) (healthArgs, error) {
		return healthArgs{}, &Error{CodeBad, fmt.Sprintf(format, a...)}
	}
	if list, ok := raw["kinds"].([]any); ok {
		for _, item := range list {
			kind, _ := item.(string)
			if !slices.Contains(healthKinds, kind) {
				return bad("unknown kind %q; the kinds are %s", kind, strings.Join(healthKinds, ", "))
			}
			if !slices.Contains(args.Kinds, kind) {
				args.Kinds = append(args.Kinds, kind)
			}
		}
	}
	if len(args.Kinds) == 0 {
		args.Kinds = healthKinds
	}
	if detail, _ := raw["detail"].(string); detail != "" {
		args.Detail = detail
	}
	zone := time.Local
	if timezone != "" {
		if z, err := time.LoadLocation(timezone); err == nil {
			zone = z
		}
	}
	today, _ := time.Parse(dateLayout, now.In(zone).Format(dateLayout))
	to, from := today, time.Time{}
	var err error
	if v, _ := raw["to"].(string); v != "" {
		if to, err = time.Parse(dateLayout, v); err != nil {
			return bad("to must be a day such as %s", today.Format(dateLayout))
		}
	}
	from = to.AddDate(0, 0, 1-healthDefaultDays)
	if args.Detail == "samples" {
		from = to.AddDate(0, 0, 1-healthSampleDays)
	}
	if v, _ := raw["from"].(string); v != "" {
		if from, err = time.Parse(dateLayout, v); err != nil {
			return bad("from must be a day such as %s", today.Format(dateLayout))
		}
	}
	if from.After(to) {
		return bad("from is after to")
	}
	if from.After(today) {
		return bad("these days have not happened yet; today is %s on the phone", today.Format(dateLayout))
	}
	days := int(to.Sub(from).Hours()/24) + 1
	if days > healthMaxDays {
		return bad("that is %d days; ask for up to %d at a time", days, healthMaxDays)
	}
	if args.Detail == "samples" && days > healthSampleDays {
		return bad("samples cover up to %d days at a time; days covers up to %d", healthSampleDays, healthMaxDays)
	}
	args.From, args.To = from.Format(dateLayout), to.Format(dateLayout)
	return args, nil
}

// keepHealth keeps what the phone just gave, replacing the same kinds of the same days: a day it no longer has
// anything for loses its copy too.
func (m *Manager) keepHealth(days []map[string]json.RawMessage, args healthArgs) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.state.Kinds[KindHealth]; !ok {
		return // turned off while the phone was answering
	}
	if m.state.Health == nil {
		m.state.Health = &healthCopy{Days: map[string]map[string]copied{}}
	}
	kept := m.state.Health.Days
	for date, fields := range kept {
		if date >= args.From && date <= args.To {
			for _, kind := range args.Kinds {
				delete(fields, kind)
			}
		}
	}
	now := m.opts.Now().UnixMilli()
	for _, day := range days {
		var date string
		if json.Unmarshal(day["date"], &date) != nil || date < args.From || date > args.To {
			continue
		}
		for kind, value := range day {
			if !slices.Contains(healthKinds, kind) {
				continue
			}
			if kept[date] == nil {
				kept[date] = map[string]copied{}
			}
			kept[date][kind] = copied{value, now}
		}
	}
	m.pruneLocked()
	_ = m.saveLocked()
}

// pruneLocked deletes what was copied longer than healthKeep ago and reports whether anything went.
func (m *Manager) pruneLocked() bool {
	if m.state.Health == nil {
		return false
	}
	before, gone := m.opts.Now().Add(-healthKeep).UnixMilli(), false
	for date, fields := range m.state.Health.Days {
		for kind, c := range fields {
			if c.At <= before {
				delete(fields, kind)
				gone = true
			}
		}
		if len(fields) == 0 {
			delete(m.state.Health.Days, date)
		}
	}
	if len(m.state.Health.Days) == 0 {
		m.state.Health = nil
	}
	return gone
}

// Run deletes old copies on time, asked for or not, until ctx ends.
func (m *Manager) Run(ctx context.Context) {
	for {
		m.mu.Lock()
		if m.pruneLocked() {
			_ = m.saveLocked()
		}
		m.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Hour):
		}
	}
}

// healthFromCopy answers from what is kept, or nil when nothing asked for is.
func (m *Manager) healthFromCopy(args healthArgs, c Connected, why *Error) *HealthAnswer {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneLocked()
	if m.state.Health == nil {
		return nil
	}
	answer := &HealthAnswer{Phone: c.Model, Timezone: c.Timezone, From: args.From, To: args.To, FromCopy: true, Why: why.Message}
	oldest := int64(0)
	for date, fields := range m.state.Health.Days {
		if date < args.From || date > args.To {
			continue
		}
		day := map[string]json.RawMessage{}
		for _, kind := range args.Kinds {
			if f, ok := fields[kind]; ok {
				day[kind] = f.Value
				if oldest == 0 || f.At < oldest {
					oldest = f.At
				}
			}
		}
		if len(day) > 0 {
			day["date"], _ = json.Marshal(date)
			answer.Days = append(answer.Days, day)
		}
	}
	if len(answer.Days) == 0 {
		return nil
	}
	sort.Slice(answer.Days, func(i, j int) bool { return string(answer.Days[i]["date"]) < string(answer.Days[j]["date"]) })
	answer.CopiedAt = time.UnixMilli(oldest).UTC().Format(time.RFC3339)
	return answer
}
