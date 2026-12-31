package agentuse

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/daoleno/mewla/daemon/agentstep"
)

type fakeGate struct {
	mu      sync.Mutex
	refuse  error
	notes   []string
	begins  int
	ends    int
	pending int
	steps   []agentstep.Step
}

func (g *fakeGate) Begin(step *agentstep.Step) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.refuse != nil {
		return g.refuse
	}
	g.begins++
	g.pending++
	if step != nil {
		g.steps = append(g.steps, *step)
	}
	return nil
}
func (g *fakeGate) End() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ends++
	g.pending--
	notes := g.notes
	g.notes = nil
	return notes
}

// The person's take over refuses a call before Playwright sees it, with the
// reason, and the call is not ended since it never began.
func TestAGateRefusalAnswersTheCallWithItsReasonAndPlaywrightNeverSeesIt(t *testing.T) {
	gate := &fakeGate{refuse: errors.New("The person took over this browser")}
	s := superviseFakeGated(t, gate)
	got := s.call(t, 7, "browser_navigate")
	if !strings.Contains(got, `"id":7`) || !strings.Contains(got, `"isError":true`) || !strings.Contains(got, "took over") {
		t.Fatalf("answer %s", got)
	}
	_ = s.in.Close()
	log, _ := s.finish(t)
	if log != "tabs=0 closes=0" || gate.ends != 0 {
		t.Fatalf("Playwright saw %s; ends %d", log, gate.ends)
	}
}

// closingGate is a gate that hears of calls that end the page, before Playwright has them.
type closingGate struct {
	fakeGate
	closing int
}

func (g *closingGate) Closing() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.closing++
}

func TestAGateHearsOfACallThatEndsThePage(t *testing.T) {
	gate := &closingGate{}
	s := superviseFakeGated(t, gate)
	_ = s.call(t, 1, "browser_navigate")
	if gate.closing != 0 {
		t.Fatal("a page being opened was taken for one that ends")
	}
	_ = s.call(t, 2, "browser_close")
	if gate.closing != 1 || gate.begins != 2 {
		t.Fatalf("closing %d, begins %d", gate.closing, gate.begins)
	}
}

// What the person did is added to the result as one more block of text, once.
func TestAGateTellsTheAgentWhatThePersonDidWithTheResult(t *testing.T) {
	gate := &fakeGate{notes: []string{"The person used the page while you worked in it: 2 clicks."}}
	s := superviseFakeGated(t, gate)
	got := s.call(t, 1, "browser_navigate")
	if !strings.Contains(got, "2 clicks") || !strings.Contains(got, `"content"`) {
		t.Fatalf("answer %s", got)
	}
	if got := s.call(t, 2, "browser_navigate"); strings.Contains(got, "clicks") {
		t.Fatalf("told twice: %s", got)
	}
	if gate.begins != 2 || gate.ends != 2 || gate.pending != 0 {
		t.Fatalf("begins %d ends %d", gate.begins, gate.ends)
	}
	if len(gate.steps) != 2 || gate.steps[0].Do != "open" {
		t.Fatalf("the gate heard steps %+v", gate.steps)
	}
	_ = s.in.Close()
	s.finish(t)
}

// browser_read is Mewla's one added tool: it is listed, and answers with the
// page's address and text.
func TestBrowserReadIsListedAndAnswersWithThePageText(t *testing.T) {
	s := superviseFakeGated(t, &fakeGate{})
	list := s.call(t, 1, "browser_snapshot") // answered; the list is asked next
	_ = list
	raw := `{"jsonrpc":"2.0","id":"l","method":"tools/list"}` + "\n"
	if _, err := s.in.Write([]byte(raw)); err != nil {
		t.Fatal(err)
	}
	if !s.out.Scan() || !strings.Contains(s.out.Text(), `"browser_read"`) {
		t.Fatalf("browser_read is not listed: %s", s.out.Text())
	}
	got := s.call(t, 2, "browser_read")
	if !strings.Contains(got, "Page: http://example.test/post") || !strings.Contains(got, "first line\\nsecond line") || strings.Contains(got, "### Result") {
		t.Fatalf("answer %s", got)
	}
	_ = s.in.Close()
	s.finish(t)
}

// leavingGate is a gate that keeps the window an agent leaves for the person.
type leavingGate struct {
	fakeGate
	what string
	left bool
}

func (g *leavingGate) Leave(what string) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if what == "" {
		return "", errors.New("say what the page is")
	}
	g.what, g.left = what, true
	return "Left for the person.", nil
}

func (g *leavingGate) Kept() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.left
}

func (s *supervised) callWith(t *testing.T, id any, tool string, args map[string]any) string {
	t.Helper()
	raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": "tools/call", "params": map[string]any{"name": tool, "arguments": args}})
	if _, err := s.in.Write(append(raw, '\n')); err != nil {
		t.Fatal(err)
	}
	if !s.out.Scan() {
		t.Fatal("no answer")
	}
	return s.out.Text()
}

// A window the agent left for the person keeps its tabs when the agent goes:
// browser_leave_for_person is answered by Mewla, never Playwright, and the
// cleanup that closes an agent's tabs is skipped.
func TestAWindowLeftForThePersonKeepsItsTabs(t *testing.T) {
	g := &leavingGate{}
	s := superviseFakeGated(t, g)
	s.call(t, 1, "browser_navigate")
	if got := s.callWith(t, 2, leaveToolName, map[string]any{}); !strings.Contains(got, `"isError":true`) || !strings.Contains(got, "say what the page is") {
		t.Fatalf("leave with nothing said = %s", got)
	}
	if got := s.callWith(t, 3, leaveToolName, map[string]any{"what": "Google sign-in"}); strings.Contains(got, "isError") || !strings.Contains(got, "Left for the person.") || !strings.Contains(got, `"id":3`) {
		t.Fatalf("leave = %s", got)
	}
	if g.what != "Google sign-in" || g.begins != 1 {
		t.Fatalf("gate saw what %q, %d begins", g.what, g.begins)
	}
	_ = s.in.Close()
	log, _ := s.finish(t)
	if log != "tabs=1 closes=0" {
		t.Fatalf("Playwright saw %s: the tab left for the person was closed", log)
	}
}

// A gate that cannot keep a window (an older daemon, a Mac) refuses the call
// in words, and the tabs close as before.
func TestLeaveWithoutAHandoffGateSaysSo(t *testing.T) {
	s := superviseFakeGated(t, &fakeGate{})
	s.call(t, 1, "browser_navigate")
	if got := s.callWith(t, 2, leaveToolName, map[string]any{"what": "Google sign-in"}); !strings.Contains(got, `"isError":true`) || !strings.Contains(got, "keep your Session open") {
		t.Fatalf("leave = %s", got)
	}
	_ = s.in.Close()
	if log, _ := s.finish(t); log != "tabs=0 closes=1" {
		t.Fatalf("Playwright saw %s", log)
	}
}
