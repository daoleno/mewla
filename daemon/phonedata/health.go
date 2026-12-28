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
		Kind: KindHealth, Name: "health", Read: true,
		Description: "The person's own health data from their phone, read only: steps, distance, active calories, sleep, heart rate, blood oxygen and workouts, as day totals. " +
			"A night of sleep belongs to the day it ended; asleep_min is all sleep of that day in one sum, from and to are its longest stretch, and also lists the others (naps, a broken night), already counted; today is so far. sources names the app behind each kind and its newest record: older than the question means that app has not synced since: that day may be half a day and the days after it are unknown, not that nothing happened. " +
			"missing says what is not there and why; a kind that no app shares is not a zero. earliest, when present, is the first day the phone shows Mewla: say nothing about days before it. from_copy means the phone did not answer and these are totals it gave earlier: say so. Each day then has its copied_at, and unfinished names the kinds copied before that day was over, which are too low. not_copied lists the days and kinds this computer has no copy of: unknown, not zero, so never count or compare over them. " +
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
	// FromCopy: the phone did not answer (Why says how); each day is as it gave it at its "copied_at", and "unfinished"
	// are the kinds copied before that day was over.
	FromCopy bool   `json:"from_copy,omitempty"`
	Why      string `json:"why,omitempty"`
	// NotCopied is what was asked for and is not in the copy.
	NotCopied []HealthGap `json:"not_copied,omitempty"`
}

// HealthGap are days, first to last, that the copy says nothing about for these kinds.
type HealthGap struct {
	From  string   `json:"from"`
	To    string   `json:"to"`
	Kinds []string `json:"kinds"`
}

// healthCopy is the day totals this computer keeps for when the phone is away.
type healthCopy struct {
	// Days: date, then kind.
	Days map[string]map[string]copied `json:"days"`
	// Sources: the newest record of each kind and app the phone ever named, for as long as days of that kind are kept.
	Sources []HealthSource `json:"sources,omitempty"`
}

// copied is one kind of one day. Without a value the phone had none for it: known, and not a gap once that day was over.
type copied struct {
	Value json.RawMessage `json:"v,omitempty"`
	At    int64           `json:"at"`
}

func (m *Manager) health(ctx context.Context, raw map[string]any) (*HealthAnswer, error) {
	m.mu.Lock()
	c, ok := m.state.Kinds[KindHealth]
	forgot := m.forgot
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
	answer.FromCopy, answer.Why, answer.NotCopied = false, "", nil
	if answer.Days == nil {
		answer.Days = []map[string]json.RawMessage{}
	}
	for i := range answer.Missing {
		answer.Missing[i].Note = missingNote(answer.Missing[i].Why)
	}
	m.keepHealth(&answer, args, forgot)
	return &answer, nil
}

func missingNote(why string) string {
	switch why {
	case "not_allowed":
		return "The person did not allow Mewla to read this. They can in Mewla on the phone: Extensions, Phone, Health."
	case "no_data":
		return "No app has shared any for these days. An app on their phone has to share with Health Connect, and not every watch or band app does; Extensions, Phone, Health in Mewla on the phone shows the apps that could."
	case "too_many":
		return "So many readings that only the newest of these days are here; ask for fewer days."
	}
	return ""
}

// phoneZone is the phone's time zone; this computer's own when the phone names none it knows.
func phoneZone(name string) *time.Location {
	if name != "" {
		if zone, err := time.LoadLocation(name); err == nil {
			return zone
		}
	}
	return time.Local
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
	today, _ := time.Parse(dateLayout, now.In(phoneZone(timezone)).Format(dateLayout))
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

// keepHealth keeps what the phone just gave, also that it had nothing for a day. What it could not say (a kind it may
// not read, days before the first it shows, days cut off) is left out, so that it is a gap later. forgot is m.forgot
// from before the question: a copy deleted since stays deleted.
func (m *Manager) keepHealth(answer *HealthAnswer, args healthArgs, forgot int) {
	from := map[string]string{}
	for _, kind := range args.Kinds {
		from[kind] = max(args.From, answer.Earliest)
	}
	given := map[string]map[string]json.RawMessage{}
	for _, day := range answer.Days {
		var date string
		if json.Unmarshal(day["date"], &date) == nil {
			given[date] = day
		}
	}
	for _, missing := range answer.Missing {
		switch missing.Why {
		case "no_data":
		case "too_many": // the newest days are whole
			first := "~"
			for date, day := range given {
				if day[missing.Kind] != nil {
					first = min(first, date)
				}
			}
			from[missing.Kind] = first
		default:
			delete(from, missing.Kind)
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.forgot != forgot {
		return // turned off or disconnected while the phone was answering
	}
	if m.state.Health == nil {
		m.state.Health = &healthCopy{Days: map[string]map[string]copied{}}
	}
	kept, now := m.state.Health.Days, m.opts.Now().UnixMilli()
	for _, date := range datesOf(args.From, args.To) {
		for _, kind := range args.Kinds {
			delete(kept[date], kind)
			if first, ok := from[kind]; !ok || date < first {
				continue
			}
			if kept[date] == nil {
				kept[date] = map[string]copied{}
			}
			kept[date][kind] = copied{given[date][kind], now}
		}
	}
	m.state.Health.keepSources(answer.Sources)
	m.pruneLocked()
	_ = m.saveLocked()
}

// keepSources takes the newer of what is kept and what the phone just said: asked about older days, it names older records.
func (c *healthCopy) keepSources(said []HealthSource) {
	for _, source := range said {
		at, ok := sourceTime(source.Newest)
		if !ok {
			continue
		}
		i := slices.IndexFunc(c.Sources, func(s HealthSource) bool { return s.Kind == source.Kind && s.App == source.App })
		if i < 0 {
			c.Sources = append(c.Sources, source)
		} else if kept, _ := sourceTime(c.Sources[i].Newest); at.After(kept) {
			c.Sources[i] = source
		}
	}
}

// sourceTime reads the phone's time, which leaves out seconds that are zero.
func sourceTime(text string) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04Z07:00"} {
		if at, err := time.Parse(layout, text); err == nil {
			return at, true
		}
	}
	return time.Time{}, false
}

// datesOf lists the days from first to last.
func datesOf(first, last string) []string {
	var dates []string
	day, err := time.Parse(dateLayout, first)
	for ; err == nil && day.Format(dateLayout) <= last; day = day.AddDate(0, 0, 1) {
		dates = append(dates, day.Format(dateLayout))
	}
	return dates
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
		return gone
	}
	held := map[string]bool{}
	for _, fields := range m.state.Health.Days {
		for kind := range fields {
			held[kind] = true
		}
	}
	m.state.Health.Sources = slices.DeleteFunc(m.state.Health.Sources, func(s HealthSource) bool { return !held[s.Kind] })
	return gone
}

// Run deletes old copies on time, asked for or not, until ctx ends.
func (m *Manager) Run(ctx context.Context) {
	for {
		m.prunePhotos()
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

// healthFromCopy answers from what is kept, or nil when it holds nothing asked for.
func (m *Manager) healthFromCopy(args healthArgs, c Connected, why *Error) *HealthAnswer {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneLocked()
	if m.state.Health == nil {
		return nil
	}
	zone := phoneZone(c.Timezone)
	answer := &HealthAnswer{Phone: c.Model, Timezone: c.Timezone, From: args.From, To: args.To, FromCopy: true, Why: why.Message, Days: []map[string]json.RawMessage{}}
	told, valued := map[string]bool{}, map[string]bool{} // kinds the copy says something about, and has something of
	gaps := map[string][]string{}                        // "from to" to the kinds missing just then
	open := map[string]string{}                          // kind to the first day of the gap it is in
	dates := datesOf(args.From, args.To)
	for i, date := range dates {
		over, _ := time.ParseInLocation(dateLayout, date, zone)
		over = over.AddDate(0, 0, 1)
		day := map[string]json.RawMessage{}
		var oldest int64
		var unfinished []string
		for _, kind := range args.Kinds {
			f, known := m.state.Health.Days[date][kind]
			if len(f.Value) == 0 && f.At < over.UnixMilli() {
				known = false // none so far, that day
			}
			told[kind] = told[kind] || known
			if first := open[kind]; known && first != "" {
				gaps[first+" "+dates[i-1]] = append(gaps[first+" "+dates[i-1]], kind)
				delete(open, kind)
			} else if !known && first == "" {
				open[kind] = date
			}
			if len(f.Value) == 0 {
				continue
			}
			day[kind], valued[kind] = f.Value, true
			if oldest == 0 || f.At < oldest {
				oldest = f.At
			}
			if f.At < over.UnixMilli() {
				unfinished = append(unfinished, kind)
			}
		}
		if len(day) == 0 {
			continue
		}
		day["date"], _ = json.Marshal(date)
		day["copied_at"], _ = json.Marshal(time.UnixMilli(oldest).In(zone).Format(time.RFC3339))
		if len(unfinished) > 0 {
			day["unfinished"], _ = json.Marshal(unfinished)
		}
		answer.Days = append(answer.Days, day)
	}
	// As in a live answer: who shares each kind and how new it is, and the kinds with nothing on any of these days.
	for _, kind := range args.Kinds {
		if told[kind] && !valued[kind] {
			answer.Missing = append(answer.Missing, HealthMissing{kind, "no_data", missingNote("no_data")})
		}
		for _, source := range m.state.Health.Sources {
			if source.Kind == kind && (told[kind] || valued[kind]) {
				answer.Sources = append(answer.Sources, source)
			}
		}
	}
	if len(answer.Days)+len(answer.Missing) == 0 {
		return nil
	}
	for _, kind := range args.Kinds {
		if first := open[kind]; first != "" {
			gaps[first+" "+args.To] = append(gaps[first+" "+args.To], kind)
		}
	}
	for days, kinds := range gaps {
		from, to, _ := strings.Cut(days, " ")
		answer.NotCopied = append(answer.NotCopied, HealthGap{from, to, kinds})
	}
	sort.Slice(answer.NotCopied, func(i, j int) bool {
		a, b := answer.NotCopied[i], answer.NotCopied[j]
		return a.From+a.To < b.From+b.To
	})
	return answer
}
