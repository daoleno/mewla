package computers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/daoleno/mewla/daemon/actor"
	"github.com/daoleno/mewla/daemon/atomicfile"
)

// A computer's own rules ("ask before anything on the screen while I'm in a
// call", "no builds on battery") live in one place on that computer, travel
// with it (every other computer sees them in its caps), and reach every
// Worker started there, whoever started it. Only the person writes them: in
// the app, or in a terminal of their own on that computer. Never another
// computer, a Worker or Brain (review fix 8). They carry who wrote them and
// when, and a Worker reads them as that, not as permission.

const (
	rulesFile = "rules.json"
	// MaxRules keeps the rules short enough to ride every hello and every
	// Worker's brief.
	MaxRules = 4000
)

// RulesRecord is the rules and where they came from.
type RulesRecord struct {
	Text string    `json:"text"`
	By   string    `json:"by,omitempty"`
	At   time.Time `json:"at,omitempty"`
	// Session is the Session that wrote them; zero when the person did.
	Session actor.Actor `json:"session,omitzero"`
}

func (m *Manager) rulesRecord() RulesRecord {
	raw, err := os.ReadFile(filepath.Join(m.dir, rulesFile))
	if err != nil {
		return RulesRecord{}
	}
	var record RulesRecord
	if json.Unmarshal(raw, &record) != nil {
		return RulesRecord{}
	}
	record.Text = strings.TrimSpace(record.Text)
	return record
}

// RulesWrittenAt is when the rules were last written.
func (m *Manager) RulesWrittenAt() (time.Time, bool) {
	record := m.rulesRecord()
	return record.At, !record.At.IsZero()
}

// Rules is this computer's rules, as last written; empty when none.
func (m *Manager) Rules() string { return m.rulesRecord().Text }

// RulesBy says who wrote the rules, as a brief shows it.
func (m *Manager) RulesBy() string {
	record := m.rulesRecord()
	return rulesSource(record.By, record.At)
}

func rulesSource(by string, at time.Time) string {
	if by == "" {
		return ""
	}
	if at.IsZero() {
		return by
	}
	return by + ", " + at.Local().Format("Jan 2")
}

// SetRules replaces this computer's rules (empty clears them), as written by
// by ("the person, in the app (Pixel)", "the person, in a terminal here"), and
// tells the connected computers at once.
func (m *Manager) SetRules(text, by string, session actor.Actor) error {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if !utf8.ValidString(text) {
		return errors.New("rules must be text")
	}
	if len(text) > MaxRules {
		return fmt.Errorf("rules are %d bytes; keep them under %d", len(text), MaxRules)
	}
	if err := os.MkdirAll(m.dir, 0o700); err != nil {
		return err
	}
	path := filepath.Join(m.dir, rulesFile)
	if text == "" {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	} else {
		raw, _ := json.Marshal(RulesRecord{Text: text, By: by, At: time.Now().UTC(), Session: session})
		if err := atomicfile.Write(path, raw, 0o600); err != nil {
			return err
		}
	}
	m.tellCaps()
	return nil
}

func (m *Manager) tellCaps() {
	m.mu.Lock()
	conns := make(map[string]*peerConn, len(m.conns))
	for key, conn := range m.conns {
		conns[key] = conn
	}
	m.mu.Unlock()
	for key, conn := range conns {
		hello := m.helloFor(key)
		if err := conn.write(frame{Type: "hello", Hello: &hello}); err != nil {
			conn.ws.Close()
		}
	}
	m.changed()
}

// serveRules lets a paired computer of the same person write this
// computer's rules (the person's Brain lives there; see policies).

// handleRules shows the rules of this computer (no computer named) or of
// another one, and writes this computer's: the control socket lets only the
// person's own shell write, and the app route only a device the person paired.
func (m *Manager) handleRules(_ context.Context, req Request) (Result, error) {
	computer := strings.TrimSpace(req.Computer)
	if computer == "" || strings.EqualFold(computer, m.name()) {
		if req.Rules != nil {
			by := "the person, " + strings.TrimSpace(req.Asker)
			switch {
			case !req.By.IsZero():
				by = "Session " + req.By.Label()
			case strings.TrimSpace(req.Asker) == "":
				by = "the person"
			case strings.TrimSpace(req.Asker) == "this computer's shell":
				by = "the person, in a terminal on this computer"
			}
			if err := m.SetRules(*req.Rules, by, req.By); err != nil {
				return Result{}, err
			}
		}
		rules := m.Rules()
		return Result{Rules: &rules, RulesBy: m.RulesBy(), RulesSession: m.rulesRecord().Session}, nil
	}
	if req.Rules != nil {
		return Result{}, fmt.Errorf("%s's rules are written on %s: in the app with %s as the current computer, or in a terminal there", computer, computer, computer)
	}
	m.mu.Lock()
	key, _, err := m.resolveLocked(computer)
	var caps Caps
	if err == nil {
		caps = m.hellos[key].Caps
	}
	m.mu.Unlock()
	if err != nil {
		return Result{}, err
	}
	rules := caps.Rules
	return Result{Rules: &rules, RulesBy: caps.RulesBy}, nil
}

// WithRules puts a computer's rules in a Worker's brief, so every Worker
// started there knows them whoever started it, with who wrote them.
func WithRules(prompt, rules, by, computer string) string {
	rules = strings.TrimSpace(rules)
	if rules == "" {
		return prompt
	}
	source := "its owner"
	if by != "" {
		source = by
	}
	section := fmt.Sprintf("Rules of this computer (%s), written by %s; follow them for everything you do here:\n%s", computer, source, rules)
	if strings.TrimSpace(prompt) == "" {
		return section
	}
	return strings.TrimSpace(prompt) + "\n\n" + section
}
