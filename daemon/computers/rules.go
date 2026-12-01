package computers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/daoleno/mewla/daemon/atomicfile"
)

// A computer's own rules ("ask before anything on the screen while he is in a
// call", "no builds on battery") live in one place on that computer, travel
// with it (every other computer sees them in its caps), and reach every
// Worker started there, whoever started it. They are the person's words,
// written here, through this computer's Brain, the app, or a paired computer
// of the same person; text a Worker reads elsewhere never writes them.

const (
	rulesFile = "rules.md"
	// MaxRules keeps the rules short enough to ride every hello and every
	// Worker's brief.
	MaxRules     = 4000
	methodRules  = "rules.set"
	rulesTimeout = 30 * time.Second
)

type rulesArgs struct {
	Text string `json:"text"`
}

// Rules is this computer's rules, as last written; empty when none.
func (m *Manager) Rules() string {
	raw, err := os.ReadFile(filepath.Join(m.dir, rulesFile))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

// SetRules replaces this computer's rules (empty clears them) and tells the
// connected computers at once.
func (m *Manager) SetRules(text string) error {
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
	} else if err := atomicfile.Write(path, []byte(text+"\n"), 0o600); err != nil {
		return err
	}
	m.tellCaps()
	return nil
}

// tellCaps sends a fresh hello on every open channel, so the other computers
// list what changed now rather than at the next minute's check.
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
func (m *Manager) serveRules(_ context.Context, peer Peer, raw json.RawMessage) (any, error) {
	var in rulesArgs
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	if err := m.SetRules(in.Text); err != nil {
		return nil, CodedError("invalid_rules", "%v", err)
	}
	log.Printf("computers: %s set this computer's rules (%d bytes)", peer.Name, len(strings.TrimSpace(in.Text)))
	return map[string]string{"rules": m.Rules()}, nil
}

// handleRules shows or writes the rules of this computer (no computer named)
// or of another one.
func (m *Manager) handleRules(ctx context.Context, req Request) (Result, error) {
	computer := strings.TrimSpace(req.Computer)
	if computer == "" || strings.EqualFold(computer, m.name()) {
		if req.Rules != nil {
			if err := m.SetRules(*req.Rules); err != nil {
				return Result{}, err
			}
		}
		rules := m.Rules()
		return Result{Rules: &rules}, nil
	}
	if req.Rules == nil {
		m.mu.Lock()
		key, _, err := m.resolveLocked(computer)
		var rules string
		if err == nil {
			rules = m.hellos[key].Caps.Rules
		}
		m.mu.Unlock()
		if err != nil {
			return Result{}, err
		}
		return Result{Rules: &rules}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, rulesTimeout)
	defer cancel()
	var out map[string]string
	if err := m.CallComputer(ctx, computer, methodRules, rulesArgs{Text: *req.Rules}, &out); err != nil {
		return Result{}, err
	}
	rules := out["rules"]
	return Result{Rules: &rules}, nil
}

// WithRules puts this computer's rules in a Worker's brief, so every Worker
// started here knows them whoever started it.
func WithRules(prompt, rules, computer string) string {
	rules = strings.TrimSpace(rules)
	if rules == "" {
		return prompt
	}
	section := fmt.Sprintf("Rules of this computer (%s), set by its owner; they hold for everything you do here:\n%s", computer, rules)
	if strings.TrimSpace(prompt) == "" {
		return section
	}
	return strings.TrimSpace(prompt) + "\n\n" + section
}
