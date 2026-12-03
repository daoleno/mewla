package screen

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

// Bug 0fc215d4e: an app read numbered its elements by position, so once an
// element went away or a new one came in front of it, an id the agent still
// held named another element, and acting on it pressed the wrong thing.
// Property: over any sequence of an app's elements coming and going and the
// agent reading the app, an id, once it names an element, never names another
// one in any later read. (Each element here has a role of its own, which is
// how the fake backend tells one live element from another.)
func TestPropElementIdNeverNamesAnotherElement(t *testing.T) {
	s, backend, _ := newAgentService(t)
	line := regexp.MustCompile(`^\s*\[(\d+)\] (\S+)`)
	iteration := 0
	rapid.Check(t, func(t *rapid.T) {
		iteration++
		pid := 7000 + iteration
		name := fmt.Sprintf("PropApp%d", iteration)
		next := 0
		element := func() Element {
			next++
			return Element{Depth: 1, Role: fmt.Sprintf("AXR%d", next), Title: fmt.Sprintf("T%d", next), Enabled: true, Actions: []string{"AXPress"}}
		}
		elements := []Element{{Role: "AXWindow", Title: name, Enabled: true}}
		for i := rapid.IntRange(1, 5).Draw(t, "n"); i > 0; i-- {
			elements = append(elements, element())
		}
		backend.mu.Lock()
		backend.RunningApps = []FakeApp{{App: App{Name: name, PID: pid}, Elements: elements}}
		backend.mu.Unlock()

		named := map[int]string{} // id -> the role it first named
		read := func(step int) {
			result, err := s.Act(context.Background(), "%7", AgentAction{Action: "app_state", App: name})
			if err != nil {
				t.Fatalf("step %d: app_state: %v", step, err)
			}
			for _, l := range strings.Split(result.Text, "\n") {
				m := line.FindStringSubmatch(l)
				if m == nil {
					continue
				}
				id, _ := strconv.Atoi(m[1])
				if first, ok := named[id]; ok && first != m[2] {
					t.Fatalf("step %d: id [%d] named %s and now names %s:\n%s", step, id, first, m[2], result.Text)
				}
				named[id] = m[2]
			}
		}
		read(0)
		steps := rapid.IntRange(1, 8).Draw(t, "steps")
		for step := 1; step <= steps; step++ {
			backend.mu.Lock()
			app := &backend.RunningApps[0]
			switch op := rapid.IntRange(0, 2).Draw(t, fmt.Sprintf("op%d", step)); {
			case op == 0 && len(app.Elements) > 1:
				i := rapid.IntRange(1, len(app.Elements)-1).Draw(t, fmt.Sprintf("remove%d", step))
				app.Elements = append(app.Elements[:i:i], app.Elements[i+1:]...)
			case op == 1:
				i := rapid.IntRange(1, len(app.Elements)).Draw(t, fmt.Sprintf("insert%d", step))
				app.Elements = append(app.Elements[:i:i], append([]Element{element()}, app.Elements[i:]...)...)
			}
			backend.mu.Unlock()
			read(step)
		}
	})
}
