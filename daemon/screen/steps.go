package screen

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// A batch runs several actions in one call. It is a list, not a program:
// each step passes the same gates and leaves its own audit line, and the
// whole batch has a bound.
const (
	maxSteps     = 20
	stepsBudget  = 40 * time.Second // inside the relay's 60 seconds
	waitForMax   = 10 * time.Second
	waitForEvery = 500 * time.Millisecond
)

// ElementMatch names an element by what it is: its role, and its name or
// value, matched without case, whole first and then as part. Empty asks for
// an element with no value, such as a new note's text before anything is
// written over it.
type ElementMatch struct {
	Role  string `json:"role,omitempty"`
	Title string `json:"title,omitempty"`
	Value string `json:"value,omitempty"`
	Empty bool   `json:"empty,omitempty"`
	// Focused asks for the element that has the keyboard.
	Focused bool `json:"focused,omitempty"`
}

func (m ElementMatch) String() string {
	parts := []string{}
	if m.Role != "" {
		parts = append(parts, strings.TrimPrefix(m.Role, "AX"))
	}
	if m.Title != "" {
		parts = append(parts, `"`+m.Title+`"`)
	}
	if m.Value != "" {
		parts = append(parts, `= "`+m.Value+`"`)
	}
	if m.Empty {
		parts = append(parts, "(empty)")
	}
	if m.Focused {
		parts = append(parts, "(focused)")
	}
	return strings.Join(parts, " ")
}

// names says whether m names anything at all.
func (m ElementMatch) names() bool {
	return m.Role != "" || m.Title != "" || m.Value != "" || m.Empty || m.Focused
}

// matchIDs are the ids of the elements m names, those whose title is the
// whole one first, and when there are none, those whose title only holds it.
func (t *ElementTree) matchIDs(m ElementMatch) ([]int, error) {
	if !m.names() {
		return nil, errors.New("a match needs a role, title or value")
	}
	if m.Empty && m.Value != "" {
		return nil, errors.New("a match is either empty or has a value")
	}
	role := strings.TrimPrefix(strings.ToLower(m.Role), "ax")
	var whole, part []int
	for i, e := range t.Elements {
		if role != "" && strings.TrimPrefix(strings.ToLower(e.Role), "ax") != role {
			continue
		}
		if m.Focused && !e.Focused {
			continue
		}
		value := e.Value
		if e.secureField() {
			value = ""
		}
		if m.Value != "" && !strings.Contains(strings.ToLower(value), strings.ToLower(m.Value)) {
			continue
		}
		// A password's value is never read, so it can't be known empty.
		if m.Empty && (e.Value != "" || e.secureField()) {
			continue
		}
		switch {
		case m.Title == "" || strings.EqualFold(e.Title, m.Title):
			whole = append(whole, t.id(i))
		case strings.Contains(strings.ToLower(e.Title), strings.ToLower(m.Title)):
			part = append(part, t.id(i))
		}
	}
	if len(whole) > 0 {
		return whole, nil
	}
	return part, nil
}

// match finds the element m names in the tree and returns its id. With
// one, several equally good matches are an error rather than a guess.
func (t *ElementTree) match(m ElementMatch, one bool) (int, error) {
	if !m.names() {
		return 0, errors.New("a match needs a role, title or value")
	}
	found, err := t.matchIDs(m)
	if err != nil {
		return 0, err
	}
	switch {
	case len(found) == 0:
		return 0, fmt.Errorf("no element matches %s", m)
	case len(found) > 1 && one:
		ids := make([]string, len(found))
		for i, id := range found {
			ids[i] = fmt.Sprintf("[%d]", id)
		}
		return 0, fmt.Errorf("%d elements match %s: %s; name one by id", len(found), m, strings.Join(ids, ", "))
	}
	return found[0], nil
}

// waitFor reads an app until an element matching appears, for up to
// Duration seconds (at most waitForMax), and leaves that read's ids. Between
// reads it watches a cheap fingerprint of the app instead of reading it every
// waitForEvery: it reads again when that changes and has gone quiet, and
// anyway every waitForRecheck, since a change deep in the app may not show in
// it. Where an app can't be fingerprinted it reads every waitForEvery.
func (a *agentSession) waitFor(ctx context.Context, action AgentAction) (AgentResult, error) {
	if action.Match == nil {
		return AgentResult{}, errors.New("wait_for needs match")
	}
	limit := time.Duration(action.Duration * float64(time.Second))
	if limit <= 0 || limit > waitForMax {
		limit = waitForMax
	}
	until := strings.ToLower(strings.TrimSpace(action.Until))
	if until != "" && until != "appears" && until != "gone" && until != "enabled" {
		return AgentResult{}, fmt.Errorf("wait_for until takes appears, gone or enabled, not %q", action.Until)
	}
	if until == "appears" {
		until = ""
	}
	deadline := time.Now().Add(limit)
	printer, _ := a.apps.(appPrinter)
	pid := 0
	for {
		// Fingerprinted before the read, so a change during it isn't missed.
		var before AppPrint
		known := false
		if pid != 0 && printer != nil {
			var err error
			before, err = printer.PrintApp(ctx, pid)
			known = err == nil
		}
		result, err := a.appState(ctx, action.App, appScope{Match: action.Match})
		if err != nil {
			return AgentResult{}, err
		}
		a.appMu.Lock()
		id, matchErr := a.tree.match(*action.Match, false)
		enabled := true
		if matchErr == nil {
			if i := a.tree.index(id); i >= 0 {
				enabled = a.tree.Elements[i].Enabled
			}
		}
		appPID := a.treeApp.PID
		a.appMu.Unlock()
		switch until {
		case "gone":
			if matchErr != nil {
				return AgentResult{Text: fmt.Sprintf("%s is gone.", action.Match)}, nil
			}
		case "enabled":
			if matchErr == nil && enabled {
				result.Text = fmt.Sprintf("Found [%d], enabled.\n", id) + result.Text
				return result, nil
			}
		default:
			if matchErr == nil {
				result.Text = fmt.Sprintf("Found [%d].\n", id) + result.Text
				return result, nil
			}
		}
		if time.Now().After(deadline) {
			what := map[string]string{"": "appear", "gone": "go away", "enabled": "become enabled"}[until]
			return AgentResult{}, fmt.Errorf("%s did not %s within %s", action.Match, what, limit.Round(time.Second))
		}
		if pid == 0 && printer != nil {
			var err error
			pid = appPID
			before, err = printer.PrintApp(ctx, pid)
			known = err == nil
		}
		if err := a.awaitChange(ctx, appPID, before, known, deadline); err != nil {
			return AgentResult{}, err
		}
	}
}

// expect checks that an element matching is in the latest read, reading the
// app first when one is named.
func (a *agentSession) expect(ctx context.Context, action AgentAction) (AgentResult, error) {
	if action.Match == nil {
		return AgentResult{}, errors.New("expect needs match")
	}
	if action.App != "" {
		if _, err := a.appState(ctx, action.App, appScope{}); err != nil {
			return AgentResult{}, err
		}
	}
	a.appMu.Lock()
	defer a.appMu.Unlock()
	if a.tree == nil {
		return AgentResult{}, errors.New("read an app with app_state first")
	}
	id, err := a.tree.match(*action.Match, false)
	if err != nil {
		return AgentResult{}, fmt.Errorf("expected %s: %w", action.Match, err)
	}
	return AgentResult{Text: fmt.Sprintf("As expected: [%d] matches %s", id, action.Match)}, nil
}

// runSteps runs a batch in order and stops at the first step that fails,
// which fails the batch. The answer lists each step's outcome, then the last
// step's own result.
func (s *Service) runSteps(ctx context.Context, worker string, steps []AgentAction) (AgentResult, error) {
	if len(steps) == 0 || len(steps) > maxSteps {
		return AgentResult{}, fmt.Errorf("steps takes 1 to %d actions", maxSteps)
	}
	for i, step := range steps {
		if step.Action == "steps" || len(step.Steps) > 0 {
			return AgentResult{}, fmt.Errorf("step %d: steps can't hold steps", i+1)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, stepsBudget)
	defer cancel()
	var b strings.Builder
	var last AgentResult
	var notes []string
	changed := false
	for i, step := range steps {
		// Only the last step's picture is handed back. A click after a step that changed the screen was
		// planned for a screen the agent hadn't seen (a menu's item after the menu): it isn't checked
		// against the picture the batch was decided on.
		step.noShot = i < len(steps)-1
		step.noCheck = changed
		changed = changed || changesSomething(step)
		// A Stop ends the batch before this step sends anything: act refuses an ended call, and
		// agentFor, under the lock a Stop is taken in, builds no session for it.
		result, err := s.act(ctx, worker, step)
		if err != nil {
			if cause := context.Cause(ctx); stopCause(cause) && errors.Is(err, context.Canceled) {
				err = cause
			}
			if ctx.Err() != nil && errors.Is(err, context.DeadlineExceeded) {
				err = fmt.Errorf("the steps ran out of their %s", stepsBudget)
			}
			fmt.Fprintf(&b, "%d. %s: failed: %v\nStopped there; the steps after it did not run.", i+1, step.Action, err)
			return AgentResult{}, &stepsError{text: b.String(), err: err}
		}
		if result.dropped {
			// Decided on a screen that changed: this step and the rest are not sent.
			fmt.Fprintf(&b, "%d. %s: %s\nStopped there; the steps after it did not run.", i+1, step.Action, result.Text)
			return AgentResult{Text: b.String(), Image: result.Image, Width: result.Width, Height: result.Height, frame: result.frame, dropped: true,
				notes: strings.TrimSpace(strings.Join(append(notes, result.notes), " "))}, nil
		}
		fmt.Fprintf(&b, "%d. %s: done\n", i+1, step.Action)
		if result.notes != "" {
			notes = append(notes, result.notes)
		}
		last = result
	}
	if cause := context.Cause(ctx); stopCause(cause) {
		// The Stop came while the last step was under way, which then finished: its input was out
		// already. The agent hears it here, not from its next call.
		fmt.Fprintf(&b, "\nEvery step ran, but the screen was stopped while the last one was under way. %v", cause)
		return AgentResult{}, &stepsError{text: b.String(), err: cause}
	}
	if last.Text != "" {
		b.WriteString("\n" + last.Text)
	}
	return AgentResult{Text: b.String(), Image: last.Image, Width: last.Width, Height: last.Height, frame: last.frame, notes: strings.Join(notes, " ")}, nil
}

// stepsError is a batch that failed: which steps ran and where it stopped, as text, and the error that
// stopped it, which errors.Is sees (a Stop must be told as one).
type stepsError struct {
	text string
	err  error
}

func (e *stepsError) Error() string { return e.text }
func (e *stepsError) Unwrap() error { return e.err }
